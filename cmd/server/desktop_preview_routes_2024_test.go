package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// previewStart: the view an address of /preview names (ROUTING_SPEC, Dec 6): a known tab, a character by its number, a sheet tab
// from the four, an agent's name HTML-escaped and cut at 64 runes; anything else is dropped and the default stands.
func TestPreviewStart(t *testing.T) {
	get := func(q string) map[string]interface{} {
		return previewStart(httptest.NewRequest(http.MethodGet, "/preview?"+q, nil), "current")
	}
	for q, want := range map[string]string{"": "current", "tab=home": "home", "tab=table": "current", "tab=campaigns": "campaigns",
		"tab=characters": "characters", "tab=pinned": "pinned", "tab=profile": "profile", "tab=settings": "current", "tab=<b>": "current"} {
		if got := get(q)["startTab"]; got != want {
			t.Errorf("?%s: startTab %v, want %s", q, got, want)
		}
	}
	s := get("tab=characters&char=12&sheet=spells")
	if s["startChar"] != 12 || s["startSheet"] != "spells" {
		t.Errorf("char and sheet: %v", s)
	}
	for _, q := range []string{"char=0", "char=-3", "char=x", "char=12abc", "sheet=secrets", "sheet=<script>", "agent=", "agent=%20%20"} {
		s := get(q)
		if _, ok := s["startChar"]; ok {
			t.Errorf("?%s kept startChar: %v", q, s)
		}
		if _, ok := s["startSheet"]; ok {
			t.Errorf("?%s kept startSheet: %v", q, s)
		}
		if _, ok := s["startAgent"]; ok {
			t.Errorf("?%s kept startAgent: %v", q, s)
		}
	}
	if a := get("tab=profile&agent=" + strings.Repeat("é", 80) + "<")["startAgent"].(string); len([]rune(a)) != 64 || strings.Contains(a, "<") {
		t.Errorf("a long agent name: %q", a)
	}
	if a := get(`tab=profile&agent=<script>alert("x")</script>`)["startAgent"]; a != "&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt;" {
		t.Errorf("agent not escaped: %v", a)
	}
}

// The page carries the start fields in LIVE (the desktop) or the phone's tab (initialTab); an agent's name never reaches the page raw;
// the nav and the campaign cards are real links; the watch gate and ?view= still decide first.
func TestPostgresDesktopPreviewStartFields(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "previewroutes", 1)
	type live struct {
		StartTab   string `json:"startTab"`
		StartChar  int    `json:"startChar"`
		StartSheet string `json:"startSheet"`
		StartAgent string `json:"startAgent"`
		InitialTab string `json:"initialTab"`
	}
	get := func(path, agent string) (int, string, live) {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = "10.9.1.4:1234"
		r.Header.Set("User-Agent", agent)
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		page := w.Body.String()
		var l live
		if i := strings.Index(page, "const LIVE = "); i >= 0 {
			json.NewDecoder(strings.NewReader(page[i+len("const LIVE = "):])).Decode(&l)
		}
		return w.Code, page, l
	}
	path := fmt.Sprintf("/preview?tab=characters&campaign=%d&char=%d&sheet=spells&agent=%%3Cscript%%3Ealert(1)%%3C/script%%3E", camp, chars[0])
	c, page, l := get(path, windowsEdge)
	if c != 200 || l.StartTab != "characters" || l.StartChar != chars[0] || l.StartSheet != "spells" {
		t.Fatalf("%s: %d, LIVE %+v", path, c, l)
	}
	if l.StartAgent != "&lt;script&gt;alert(1)&lt;/script&gt;" || strings.Contains(page, "<script>alert(1)") {
		t.Errorf("the agent's name isn't escaped: %q", l.StartAgent)
	}
	for _, want := range []string{`data-nav="characters" href="?tab=characters" data-route`, `data-nav="pinned" href="?tab=pinned" data-route`,
		"function syncUrl(", "history.pushState(", "addEventListener('popstate'",
		// the top links go to the server's own pages (owner, Dec 6), never a placeholder
		`data-nav="home" href="/"`, `data-nav="campaigns" href="/campaigns"`, "CID ? `/campaign/${CID}` : '/live'", "`/profile/${gmId}`", `href="/campaign/${ch.campaignId}"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if _, _, l := get(fmt.Sprintf("/preview?tab=table&campaign=%d", camp), windowsEdge); l.StartTab != "current" {
		t.Errorf("tab=table opens %q, want the table", l.StartTab)
	}
	if _, _, l := get(fmt.Sprintf("/preview?tab=bogus&campaign=%d&char=x&sheet=nope", camp), windowsEdge); l.StartTab != "current" || l.StartChar != 0 || l.StartSheet != "" {
		t.Errorf("bad values kept: %+v", l)
	}
	if _, _, l := get("/preview?tab=campaigns", iPhoneAgent); l.InitialTab != "campaigns" {
		t.Errorf("a phone's tab=campaigns opens %q", l.InitialTab)
	}
	if _, page, _ := get(fmt.Sprintf("/preview?tab=characters&campaign=%d&view=mobile", camp), windowsEdge); strings.Contains(page, `content="desktop"`) {
		t.Errorf("?view=mobile with a tab didn't give the phone page")
	}
	if c, _, _ := get("/preview?tab=characters&campaign=99999999", windowsEdge); c != http.StatusNotFound {
		t.Errorf("an unknown campaign with a tab: %d, want 404", c)
	}
}

// The sheet's attunement: the attuned items' names and the limit, on the public sheet the Characters tab reads.
func TestPostgresSheetHasAttunement(t *testing.T) {
	testPostgres(t)
	_, _, _, chars, _ := pgFightWith(t, "sheetattune", 1)
	c, s := pgCall(t, "GET", fmt.Sprintf("/api/characters/%d", chars[0]), "", nil)
	if c != 200 {
		t.Fatalf("GET the sheet: %d", c)
	}
	if a, ok := s["attuned_items"].([]interface{}); !ok || len(a) != 0 {
		t.Errorf("attuned_items: %#v, want an empty list", s["attuned_items"])
	}
	if m, ok := s["attunement_max"].(float64); !ok || m < 3 {
		t.Errorf("attunement_max: %#v", s["attunement_max"])
	}
}
