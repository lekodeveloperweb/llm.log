package proxy

import "testing"

func TestProviderForRequest(t *testing.T) {
	tests := []struct {
		host string
		path string
		want string
	}{
		{host: "localhost:12345", path: "/v1/chat/completions", want: "local"},
		{host: "localhost:8080", path: "/api/v1/chat/completions", want: "local"},
		{host: "127.0.0.1:9999", path: "/v1/chat/completions", want: "local"},
		{host: "127.200.1.2:8080", path: "/v1/chat/completions", want: "local"},
		{host: "[::1]:3000", path: "/v1/chat/completions", want: "local"},
		{host: "localhost", path: "/v1/chat/completions/", want: "local"},
		{host: "api.openai.com:443", path: "/v1/chat/completions", want: "openai"},
		{host: "example.com:12345", path: "/v1/chat/completions"},
		{host: "192.168.1.2:8080", path: "/v1/chat/completions"},
		{host: "localhost:8080", path: "/v1/models"},
		{host: "localhost:8080", path: "/v1/responses"},
	}

	for _, tt := range tests {
		t.Run(tt.host+tt.path, func(t *testing.T) {
			got, ok := providerForRequest(tt.host, tt.path)
			if tt.want == "" {
				if ok {
					t.Fatalf("providerForRequest(%q, %q) = %q, want no provider", tt.host, tt.path, got.Name())
				}
				return
			}
			if !ok {
				t.Fatalf("providerForRequest(%q, %q) found no provider, want %q", tt.host, tt.path, tt.want)
			}
			if got.Name() != tt.want {
				t.Errorf("providerForRequest(%q, %q) = %q, want %q", tt.host, tt.path, got.Name(), tt.want)
			}
		})
	}
}

func TestIsLoopbackHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{host: "localhost:12345", want: true},
		{host: "LOCALHOST", want: true},
		{host: "127.0.0.1:8080", want: true},
		{host: "127.200.1.2", want: true},
		{host: "[::1]:3000", want: true},
		{host: "::1", want: true},
		{host: "192.168.1.2:8080", want: false},
		{host: "example.local", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			if got := isLoopbackHost(tt.host); got != tt.want {
				t.Errorf("isLoopbackHost(%q) = %t, want %t", tt.host, got, tt.want)
			}
		})
	}
}
