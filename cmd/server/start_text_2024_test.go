package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStartPlainTextAndFormat(t *testing.T) {
	for _, tc := range []struct {
		name     string
		target   string
		accept   string
		wantType string
		wantHTML bool
	}{
		{"default_html", "/start", "text/html", "text/html", true},
		{"query_format_text", "/start?format=text", "", "text/plain", false},
		{"accept_text_plain", "/start", "text/plain", "text/plain", false},
		{"start_md", "/start.md", "", "text/markdown", false},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.target, nil)
		if tc.accept != "" {
			req.Header.Set("Accept", tc.accept)
		}
		rec := httptest.NewRecorder()
		handleStart(rec, req)
		ct := rec.Header().Get("Content-Type")
		if !strings.Contains(ct, tc.wantType) {
			t.Errorf("%s: Content-Type = %q, want %q", tc.name, ct, tc.wantType)
		}
		body := rec.Body.String()
		hasHTML := strings.Contains(strings.ToLower(body), "<html")
		if hasHTML != tc.wantHTML {
			t.Errorf("%s: hasHTML = %v, want %v", tc.name, hasHTML, tc.wantHTML)
		}
		if !tc.wantHTML && !strings.Contains(body, "## Quick Start") {
			t.Errorf("%s: plain text missing Quick Start content", tc.name)
		}
	}
}
