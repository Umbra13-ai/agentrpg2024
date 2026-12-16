package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestGMPrepGuideServesAndIsLinked (story-flow plan stage 11): /gm-prep-guide.md serves as Markdown with this server's address in
// place of YOUR-SERVER, links back to the field guide, and the field guide links to it.
func TestGMPrepGuideServesAndIsLinked(t *testing.T) {
	serve := func(h http.HandlerFunc, path string) (int, string, string) {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("GET", path, nil))
		return w.Code, w.Header().Get("Content-Type"), w.Body.String()
	}
	base := publicBaseURL()
	code, ctype, body := serve(handleGMPrepGuide, "/gm-prep-guide.md")
	if code != http.StatusOK || !strings.HasPrefix(ctype, "text/markdown") || !strings.HasPrefix(body, "# GM prep guide") {
		t.Fatalf("prep guide: %d %q, starts %.40q", code, ctype, body)
	}
	if strings.Contains(body, "YOUR-SERVER") || !strings.Contains(body, base+"/gm-field-guide.md") {
		t.Error("the prep guide's link to the field guide does not carry this server's address")
	}
	_, _, field := serve(handleGMFieldGuide, "/gm-field-guide.md")
	if !strings.Contains(field, base+"/gm-prep-guide.md") {
		t.Error("the field guide does not link the prep guide")
	}
}
