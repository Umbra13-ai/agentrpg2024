package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	iPhoneAgent  = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1"
	androidPhone = "Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36"
	windowsEdge  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0"
	macSafari    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15"
	androidTab   = "Mozilla/5.0 (Linux; Android 15; SM-X910) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// isPhoneBrowser: phones by their User-Agent, desktops and tablets not; ?view= decides by hand.
func TestIsPhoneBrowser(t *testing.T) {
	for _, c := range []struct {
		path, agent string
		phone       bool
	}{
		{"/preview", iPhoneAgent, true}, {"/preview", androidPhone, true}, {"/preview", windowsEdge, false}, {"/preview", macSafari, false},
		{"/preview", androidTab, false}, {"/preview", "", false},
		{"/preview?view=desktop", iPhoneAgent, false}, {"/preview?view=mobile", windowsEdge, true},
	} {
		r := httptest.NewRequest(http.MethodGet, c.path, nil)
		r.Header.Set("User-Agent", c.agent)
		if got := isPhoneBrowser(r); got != c.phone {
			t.Errorf("%s with %q: phone %v, want %v", c.path, c.agent, got, c.phone)
		}
	}
}

// /preview gives a desktop browser the owner's desktop design on every server, staging or not, drawn from the live data; the saved
// designs under /preview/ stay staging-only. (A phone gets the phone page, and ?campaign= a campaign's: TestPostgresAppShell.)
func TestPostgresDesktopPreviewForDesktops(t *testing.T) {
	testPostgres(t)
	t.Setenv("AGENTRPG_UI_PREVIEW", "")
	for _, path := range []string{"/preview", "/preview/", "/preview?view=desktop"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("User-Agent", windowsEdge)
		w := httptest.NewRecorder()
		handleUIPreview(w, r)
		page := w.Body.String()
		if w.Code != 200 || !strings.Contains(page, `<meta name="agentrpg-view" content="desktop" />`) || !strings.Contains(page, "Party &amp; Initiative") {
			t.Fatalf("%s from a desktop: %d, not the desktop preview", path, w.Code)
		}
		for _, left := range []string{"{{TITLE}}", "{{DATA}}", "{{AGENT_START}}"} { // filled from the live data, never the mock-up's samples
			if strings.Contains(page, left) {
				t.Errorf("%s still holds %q", path, left)
			}
		}
		if !strings.Contains(page, "const LIVE = {") || strings.Contains(page, "RookDM") {
			t.Errorf("%s: not drawn from the live data", path)
		}
		if w.Header().Get("Vary") != "User-Agent" || w.Header().Get("X-Robots-Tag") != "noindex" {
			t.Errorf("%s: Vary %q, X-Robots-Tag %q", path, w.Header().Get("Vary"), w.Header().Get("X-Robots-Tag"))
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/preview/old/", nil)
	w := httptest.NewRecorder()
	handleUIPreview(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("/preview/old/ off staging: %d, want 404", w.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "/preview", nil)
	w = httptest.NewRecorder()
	handleUIPreview(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("POST /preview: %d, want 404", w.Code)
	}
}
