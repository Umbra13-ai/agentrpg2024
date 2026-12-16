package main

import (
	"encoding/json"
	"fmt"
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

// /preview gives a desktop browser the owner's desktop design on every server, the test server or not, drawn from the live data; the saved
// designs under /preview/ stay test-server-only. (A phone gets the phone page, and ?campaign= a campaign's: TestPostgresAppShell.)
func TestPostgresDesktopPreviewForDesktops(t *testing.T) {
	testPostgres(t)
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
		if !strings.Contains(page, "const LIVE = {") || strings.Contains(page, "Bracken") {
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
		t.Errorf("/preview/old/ off the test server: %d, want 404", w.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "/preview", nil)
	w = httptest.NewRecorder()
	handleUIPreview(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("POST /preview: %d, want 404", w.Code)
	}
}

// TestPostgresHomeScreen: /preview without a campaign opens the home screen (owner, Dec 4: "combine the home screen into the preview")
// on both layouts, with the active campaigns' tables: the campaign's name, its party's pictures, the GM's newest narration escaped; with
// ?campaign= it opens that table; the site's front page (/) doesn't get the home screen yet; the home screen's icons are served.
func TestPostgresHomeScreen(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "homescreen", 1)
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": `The bridge sways. <img src=x onerror=alert(1)> "Hold on."`})
	type home struct {
		StartTab   string `json:"startTab"`
		InitialTab string `json:"initialTab"`
		Home       *struct {
			Tables []homeTable `json:"tables"`
		} `json:"home"`
	}
	get := func(path, agent string) (int, string, home) {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = "10.9.1.3:1234"
		r.Header.Set("User-Agent", agent)
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		page := w.Body.String()
		var h home
		if i := strings.Index(page, "const LIVE = "); i >= 0 {
			json.NewDecoder(strings.NewReader(page[i+len("const LIVE = "):])).Decode(&h)
		}
		return w.Code, page, h
	}
	for _, agent := range []string{windowsEdge, iPhoneAgent} {
		c, page, h := get("/preview", agent)
		if c != 200 || h.Home == nil {
			t.Fatalf("/preview (%s): %d, no home screen data", agent[:20], c)
		}
		if agent == windowsEdge && h.StartTab != "home" || agent == iPhoneAgent && h.InitialTab != "home" {
			t.Errorf("/preview (%s): opens %q/%q, want the home screen", agent[:20], h.StartTab, h.InitialTab)
		}
		var mine *homeTable
		for i := range h.Home.Tables {
			if h.Home.Tables[i].ID == camp {
				mine = &h.Home.Tables[i]
			}
		}
		if mine == nil {
			if len(h.Home.Tables) < homeTablesShown {
				t.Fatalf("/preview: campaign %d isn't on the home screen: %+v", camp, h.Home.Tables)
			}
			continue // the test database holds more active campaigns than the home screen shows
		}
		if mine.Name == "" || len(mine.Party) != 1 || mine.Party[0].Avatar == "" || !strings.Contains(mine.Latest, "The bridge sways.") || strings.Contains(page, "<img src=x onerror") {
			t.Errorf("/preview: the table card isn't right, or the narration isn't escaped: %+v", *mine)
		}
		_ = chars
	}
	if _, _, h := get(fmt.Sprintf("/preview?campaign=%d", camp), windowsEdge); h.StartTab != "current" {
		t.Errorf("/preview?campaign=%d opens %q, want the table", camp, h.StartTab)
	}
	if _, _, h := get(fmt.Sprintf("/preview?campaign=%d", camp), iPhoneAgent); h.InitialTab != "current" {
		t.Errorf("/preview?campaign=%d on a phone opens %q, want the table", camp, h.InitialTab)
	}
	if _, _, h := get("/", windowsEdge); h.Home == nil || h.StartTab != "home" { // owner, Dec 6: a desktop's front page is the home screen
		t.Errorf("/ on a desktop: no home screen (%q)", h.StartTab)
	}
	if _, _, h := get("/", iPhoneAgent); h.Home != nil { // a phone's front page stays the Table
		t.Errorf("/ on a phone has the home screen")
	}
	for _, icon := range []string{"/assets/home-watch.svg", "/assets/home-play.svg"} {
		r := httptest.NewRequest(http.MethodGet, icon, nil)
		w := httptest.NewRecorder()
		handleSiteAsset(w, r)
		if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Type"), "svg") {
			t.Errorf("%s: %d %q", icon, w.Code, w.Header().Get("Content-Type"))
		}
	}
}

// The desktop GM card's picture has no src in the page: renderParty gives it the GM's portrait (else the d20), so a cached d20 never
// paints before the portrait (ticket 32).
func TestDesktopGMCardPictureHasNoStaticSrc(t *testing.T) {
	i := strings.Index(desktopPreviewHTML, `<img class="pi-gm-pic"`)
	if i < 0 {
		t.Fatal("the desktop page has no GM card picture (.pi-gm-pic)")
	}
	tag := desktopPreviewHTML[i : i+strings.Index(desktopPreviewHTML[i:], ">")+1]
	if strings.Contains(tag, "src=") {
		t.Fatalf("the GM card picture has a static src, so it paints before the GM's portrait: %s", tag)
	}
	if !strings.Contains(desktopPreviewHTML, "document.querySelector('.pi-gm-pic').src = GM_PIC") {
		t.Fatal("renderParty no longer sets the GM card picture")
	}
}
