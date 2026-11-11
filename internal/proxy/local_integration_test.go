package proxy

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestLocalHTTPChatCompletionsAreLogged(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"model":"test-local-model","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":3}}`)
	}))
	defer upstream.Close()

	store := &mockStore{}
	p, err := New("", t.TempDir(), store, nil)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	proxyServer := httptest.NewServer(p.server.Handler)
	t.Cleanup(func() {
		proxyServer.Close()
		if err := p.Shutdown(); err != nil {
			t.Errorf("Shutdown() error = %v", err)
		}
	})

	proxyURL, err := url.Parse(proxyServer.URL)
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	defer client.CloseIdleConnections()

	body := []byte(`{"model":"test-local-model","messages":[{"role":"user","content":"hello"}]}`)
	resp, err := client.Post(upstream.URL+"/v1/chat/completions", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST through proxy: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("response status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	deadline := time.Now().Add(3 * time.Second)
	for store.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.saved) != 1 {
		t.Fatalf("saved %d records, want 1", len(store.saved))
	}
	got := store.saved[0]
	if got.Provider != "local" {
		t.Errorf("provider = %q, want local", got.Provider)
	}
	if got.Model != "test-local-model" {
		t.Errorf("model = %q, want test-local-model", got.Model)
	}
	if got.InputTokens != 12 || got.OutputTokens != 3 {
		t.Errorf("tokens = (%d, %d), want (12, 3)", got.InputTokens, got.OutputTokens)
	}

	if !bytes.Equal(got.RequestBody, body) {
		t.Errorf("saved request body = %q, want %q", got.RequestBody, body)
	}
}
