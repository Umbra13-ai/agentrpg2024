package main

import "testing"

// The server listens on 127.0.0.1 unless HOST says otherwise (the Dockerfile sets HOST=0.0.0.0), on PORT or 8080.
func TestListenAddr(t *testing.T) {
	cases := []struct{ host, port, want string }{
		{"", "", "127.0.0.1:8080"},
		{"", "8099", "127.0.0.1:8099"},
		{"0.0.0.0", "10000", "0.0.0.0:10000"},
		{" 0.0.0.0 ", " 8080 ", "0.0.0.0:8080"},
		{"::1", "8111", "[::1]:8111"},
	}
	for _, c := range cases {
		t.Setenv("HOST", c.host)
		t.Setenv("PORT", c.port)
		if got := listenAddr(); got != c.want {
			t.Errorf("HOST=%q PORT=%q: listenAddr() = %q, want %q", c.host, c.port, got, c.want)
		}
	}
	t.Setenv("PUBLIC_BASE_URL", "")
	t.Setenv("PORT", "8099")
	if got := publicBaseURL(); got != "http://localhost:8099" {
		t.Errorf("publicBaseURL() = %q, want the local address on PORT", got)
	}
}
