package cli

import "testing"

func TestProxyEnvVarsConfigureHTTPAndHTTPS(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	got := make(map[string]string)
	for _, kv := range proxyEnvVars() {
		got[kv.k] = kv.v
	}

	for _, key := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy"} {
		if got[key] != "http://127.0.0.1:9922" {
			t.Errorf("%s = %q, want %q", key, got[key], "http://127.0.0.1:9922")
		}
	}
}
