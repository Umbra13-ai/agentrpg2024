package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestCSPReportOnly (security queue, Dec 7): every reply carries the report-only policy beside the enforced one; a report is accepted
// (204) and logged once, by origin and path only.
func TestCSPReportOnly(t *testing.T) {
	h := withProtections(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/about", nil))
	ro := w.Header().Get("Content-Security-Policy-Report-Only")
	if !strings.Contains(ro, "report-uri /api/csp-report") || !strings.Contains(ro, "script-src 'self'") || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("the policies: %q / %q", w.Header().Get("Content-Security-Policy"), ro)
	}
	body := `{"csp-report":{"document-uri":"https://x.test/campaign/3?secret=1","violated-directive":"script-src-elem","blocked-uri":"https://evil.example/a.js?k=v"}}`
	for i := 0; i < 2; i++ {
		w = httptest.NewRecorder()
		handleCSPReport(w, httptest.NewRequest("POST", "/api/csp-report", strings.NewReader(body)))
		if w.Code != http.StatusNoContent {
			t.Fatalf("a report: %d", w.Code)
		}
	}
	cspSeen.Lock()
	logged := cspSeen.keys["script-src-elem https://evil.example /campaign/3"]
	n := 0
	for k := range cspSeen.keys {
		if strings.Contains(k, "evil.example") {
			n++
		}
	}
	cspSeen.Unlock()
	if !logged || n != 1 {
		t.Errorf("the report wasn't kept once by origin and path: %v", cspSeen.keys)
	}
	w = httptest.NewRecorder()
	handleCSPReport(w, httptest.NewRequest("POST", "/api/csp-report", strings.NewReader("not json")))
	if w.Code != http.StatusNoContent {
		t.Errorf("a bad report: %d", w.Code)
	}
}
