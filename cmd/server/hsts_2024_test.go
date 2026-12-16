package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestHSTSOverHTTPS (security review item 7): a request that came over HTTPS (the host's X-Forwarded-Proto) gets Strict-Transport-Security;
// a plain HTTP one (a local server) doesn't.
func TestHSTSOverHTTPS(t *testing.T) {
	h := withProtections(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for proto, want := range map[string]string{"https": "max-age=63072000; includeSubDomains", "": ""} {
		req := httptest.NewRequest("GET", "/health", nil)
		if proto != "" {
			req.Header.Set("X-Forwarded-Proto", proto)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Header().Get("Strict-Transport-Security"); got != want {
			t.Errorf("X-Forwarded-Proto %q: Strict-Transport-Security %q, want %q", proto, got, want)
		}
	}
}
