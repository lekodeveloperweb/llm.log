package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elazarl/goproxy"
	"github.com/lanesket/llm.log/internal/provider"
	"github.com/lanesket/llm.log/internal/provider/wire"
	"github.com/lanesket/llm.log/internal/storage"
)

// awaitRecords waits (batches flush asynchronously) until n records are saved.
func (m *mockStore) awaitRecords(t *testing.T, n int, timeout time.Duration) []*storage.Record {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		got := len(m.saved)
		m.mu.Unlock()
		if got >= n {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.saved) < n {
		t.Fatalf("awaitRecords: got %d records, want %d within %v", len(m.saved), n, timeout)
	}
	return m.saved[:n]
}

// mitmTestProvider serves the Responses format on a fake domain so tests can
// drive the full HTTPS MITM path without touching a real provider.
type mitmTestProvider struct{ domain string }

func (m *mitmTestProvider) Name() string           { return "mitmtest" }
func (m *mitmTestProvider) Domains() []string      { return []string{m.domain} }
func (m *mitmTestProvider) Formats() []wire.Format { return []wire.Format{wire.Responses} }

// sseResponsesStream builds a Responses-API SSE stream whose first data line
// exceeds bufio's 64KB default token limit (mirrors OpenAI embedding the full
// instructions object inside response.created).
func sseResponsesStream(pad int) string {
	return "event: response.created\n" +
		"data: {\"type\":\"response.created\",\"response\":{\"instructions\":\"" +
		strings.Repeat("x", pad) + "\",\"status\":\"in_progress\"}}\n\n" +
		"event: response.completed\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"model\":\"mitm-test-model\"," +
		"\"usage\":{\"input_tokens\":1234,\"output_tokens\":56}}}\n\n"
}

// startResponsesUpstream runs a TLS server streaming SSE on /v1/responses.
func startResponsesUpstream(t *testing.T, contentType string, pad int) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-cache")
		flusher := w.(http.Flusher)
		for _, chunk := range strings.Split(sseResponsesStream(pad), "\n") {
			fmt.Fprintln(w, chunk)
			flusher.Flush()
		}
	}))
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// TestMITMStreamingResponsesRecordsTokens drives a streaming
// /v1/responses request through the real goproxy MITM path and asserts the
// saved record has streaming=true with parsed token usage. Regression for
// openai/gpt-6-luna records saved with 0 tokens.
func TestMITMStreamingResponsesRecordsTokens(t *testing.T) {
	const domain = "mitm-responses.test"
	provider.Register(&mitmTestProvider{domain: domain})

	upstream := startResponsesUpstream(t, "text/event-stream", 100*1024)
	host, port, err := net.SplitHostPort(strings.TrimPrefix(upstream.URL, "https://"))
	if err != nil {
		t.Fatalf("parse upstream URL: %v", err)
	}

	dir := t.TempDir()
	store := &mockStore{}
	p, err := New("", dir, store, nil)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	gp := p.server.Handler.(*goproxy.ProxyHttpServer)
	gp.Tr = &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr == domain+":443" {
				addr = net.JoinHostPort(host, port)
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}

	proxySrv := httptest.NewServer(p.server.Handler)
	t.Cleanup(func() {
		proxySrv.Close()
		if err := p.Shutdown(); err != nil {
			t.Errorf("Shutdown() error = %v", err)
		}
	})

	caPEM, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil {
		t.Fatalf("read CA: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("failed to add CA to pool")
	}
	proxyURL, _ := url.Parse(proxySrv.URL)
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: pool},
		},
	}
	defer client.CloseIdleConnections()

	req, err := http.NewRequest(http.MethodPost, "https://"+domain+"/v1/responses",
		strings.NewReader(`{"model":"mitm-test-model","stream":true,"input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request through MITM proxy: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "response.completed") {
		t.Fatalf("client did not receive SSE passthrough: %q", string(body)[:min(200, len(body))])
	}

	recs := store.awaitRecords(t, 1, 3*time.Second)
	rec := recs[0]
	if !rec.Streaming {
		t.Errorf("record.Streaming = false, want true (streaming detection must see text/event-stream through MITM)")
	}
	if rec.InputTokens != 1234 || rec.OutputTokens != 56 {
		t.Errorf("tokens = %d/%d, want 1234/56 (ParseSSE must handle >64KB data lines)",
			rec.InputTokens, rec.OutputTokens)
	}
}

// TestMITMStreamingResponsesWithoutEventStreamHeader covers providers that
// stream SSE under a generic Content-Type: the proxy must still parse usage
// instead of failing json.Unmarshal on the raw SSE text.
func TestMITMStreamingResponsesWithoutEventStreamHeader(t *testing.T) {
	const domain = "mitm-plain-sse.test"
	provider.Register(&mitmTestProvider{domain: domain})

	upstream := startResponsesUpstream(t, "application/json", 0)
	host, port, err := net.SplitHostPort(strings.TrimPrefix(upstream.URL, "https://"))
	if err != nil {
		t.Fatalf("parse upstream URL: %v", err)
	}

	dir := t.TempDir()
	store := &mockStore{}
	p, err := New("", dir, store, nil)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	gp := p.server.Handler.(*goproxy.ProxyHttpServer)
	gp.Tr = &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr == domain+":443" {
				addr = net.JoinHostPort(host, port)
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}

	proxySrv := httptest.NewServer(p.server.Handler)
	t.Cleanup(func() {
		proxySrv.Close()
		if err := p.Shutdown(); err != nil {
			t.Errorf("Shutdown() error = %v", err)
		}
	})

	caPEM, _ := os.ReadFile(filepath.Join(dir, "ca.pem"))
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	proxyURL, _ := url.Parse(proxySrv.URL)
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: pool},
		},
	}
	defer client.CloseIdleConnections()

	req, _ := http.NewRequest(http.MethodPost, "https://"+domain+"/v1/responses",
		strings.NewReader(`{"model":"mitm-test-model","stream":true,"input":"hi"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request through MITM proxy: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	recs := store.awaitRecords(t, 1, 3*time.Second)
	rec := recs[0]
	if rec.InputTokens != 1234 || rec.OutputTokens != 56 {
		t.Errorf("tokens = %d/%d, want 1234/56 (SSE sniffed from body when Content-Type lies)",
			rec.InputTokens, rec.OutputTokens)
	}
}
