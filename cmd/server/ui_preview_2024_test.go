package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestUIPreviewServesOnlyTheDesktopPreview: the saved design copies are gone (owner, Dec 15 2026): every address under /preview/
// answers 404. /preview itself, the desktop design preview, is checked through the whole server in TestPostgresAppShell (live_table_2024_test.go).
func TestUIPreviewServesOnlyTheDesktopPreview(t *testing.T) {
	get := func(path string) int {
		r := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		handleUIPreview(w, r)
		return w.Code
	}
	for _, p := range []string{"/preview/old/", "/preview/index.html", "/preview/gui-2026-11-21/", "/preview/gui-2026-11-25/", "/preview/../main.go"} {
		if c := get(p); c != http.StatusNotFound {
			t.Fatalf("%s: got %d, want 404", p, c)
		}
	}
}
