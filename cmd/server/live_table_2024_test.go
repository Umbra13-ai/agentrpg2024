package main

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// appShellPage: the app shell's data as a test reads it.
type appShellPage struct {
	CampaignID int                `json:"campaignId"`
	InitialTab string             `json:"initialTab"`
	Party      []previewUnit      `json:"party"`
	Enemies    []previewUnit      `json:"enemies"`
	Creatures  []previewUnit      `json:"creatures"`
	Chronicle  []previewPage      `json:"chronicle"`
	Chapters   []chronicleChapter `json:"chronicleChapters"`
	Campaigns  []previewCampaign  `json:"campaigns"`
	Combat     bool               `json:"combat"`
	Lore       []previewLore      `json:"lore"`
	Compendium []compendiumLink   `json:"compendium"`
	Guides     []struct {
		Label, Href string
	} `json:"guides"`
	ThemeKey string            `json:"themeKey"`
	SceneNow map[string]string `json:"sceneNow"`
}

// chronicleEntriesOf: the entries of pages, in order.
func chronicleEntriesOf(pages []previewPage) []previewEntry {
	var out []previewEntry
	for _, p := range pages {
		out = append(out, p.Entries...)
	}
	return out
}

func appShellData(t *testing.T, page string) appShellPage {
	t.Helper()
	i := strings.Index(page, "const LIVE = ")
	if i < 0 {
		t.Fatalf("no data on the page")
	}
	var data appShellPage
	if err := json.NewDecoder(strings.NewReader(page[i+len("const LIVE = "):])).Decode(&data); err != nil {
		t.Fatalf("the data: %v", err)
	}
	return data
}

// TestPostgresAppShell: the Nov 25 mock-up is the site's front: each route opens its tab (/ and /live the featured campaign, /campaign/{id}
// that campaign, /campaigns, /universe, /settings), with the campaign's party, fight and story in the mock-up's constants, never a
// monster's Hit Points, what players and the GM wrote escaped, the compendium's lists and the site's other pages on their tabs; the old
// preview addresses send the reader to the front page.
func TestPostgresAppShell(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "appshell", 1)
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": `The gate groans open. <img src=x onerror=alert(1)> "Welcome."`})
	get := func(path string) (int, string, string) {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "10.9.1.2:1234"
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		return w.Code, w.Body.String(), w.Header().Get("Location")
	}
	// the desktop design preview gives a phone the phone page, the app shell as the front page serves it (desktop_preview_2024.go)
	for _, path := range []string{"/preview", "/preview/", "/preview?view=mobile"} {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "10.9.1.2:1234"
		if path != "/preview?view=mobile" {
			r.Header.Set("User-Agent", iPhoneAgent)
		}
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		if page := w.Body.String(); w.Code != 200 || !strings.Contains(page, `id="main-content"`) || strings.Contains(page, `content="desktop"`) {
			t.Errorf("%s from a phone: %d, not the phone page", path, w.Code)
		}
	}
	// and a desktop the desktop design, on the campaign's real data: ?campaign= opens it; one that isn't there is not found
	for _, path := range []string{fmt.Sprintf("/preview?campaign=%d", camp), fmt.Sprintf("/preview/?campaign=%d&view=desktop", camp), fmt.Sprintf("/universe?campaign=%d", camp)} { // owner, Dec 6: a desktop's /universe is the desktop page's Universe tab
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "10.9.1.2:1234"
		r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		page := w.Body.String()
		if w.Code != 200 || !strings.Contains(page, `content="desktop"`) || strings.Contains(page, "{{DATA}}") || strings.Contains(page, "{{AGENT_START}}") {
			t.Fatalf("%s from a desktop: %d, not the filled desktop page", path, w.Code)
		}
		if strings.Contains(page, "<img src=x onerror") || !strings.Contains(page, "The gate groans open.") || !strings.Contains(page, `"desk":{`) {
			t.Errorf("%s: the story isn't there escaped, or the desk data is missing", path)
		}
		if d := appShellData(t, page); d.CampaignID != camp || len(d.Party) != 1 || d.Party[0].ID != fmt.Sprintf("c%d", chars[0]) {
			t.Errorf("%s: the desktop page's data isn't the campaign's: %+v", path, d)
		}
	}
	for _, path := range []string{"/preview?campaign=999999999", "/preview?campaign=abc"} {
		if c, _, _ := get(path); c != 404 {
			t.Errorf("%s: %d, want 404", path, c)
		}
	}
	// a desktop's /, /campaigns and /campaign/{id} are the desktop page's (below): the app shell is a phone's
	for path, tab := range map[string]string{"/?view=mobile": "current", "/live": "current", "/campaigns?view=mobile": "campaigns", "/universe?view=mobile": "universe", "/settings": "settings",
		fmt.Sprintf("/table/%d?view=mobile", camp): "current"} {
		c, page, _ := get(path)
		if c != 200 {
			t.Fatalf("%s: %d", path, c)
		}
		for _, left := range []string{"{{TITLE}}", "{{TAILWIND}}", "{{DATA}}", "{{THEME_SCRIPT}}", "{{AGENT_START}}", "cdn.tailwindcss.com"} {
			if strings.Contains(page, left) {
				t.Errorf("%s still holds %q", path, left)
			}
		}
		for _, kept := range []string{"renderHeroCard", "PARTY &amp; INITIATIVE", `data-acct-menu`, `data-tab="characters"`, "chronicle-slider", "function arpgTheme()", html.EscapeString(registerRequest)} {
			if !strings.Contains(page, kept) {
				t.Errorf("%s: the mock-up's %q is gone", path, kept)
			}
		}
		if d := appShellData(t, page); d.InitialTab != tab || d.ThemeKey != themeStoreKey {
			t.Errorf("%s opens the tab %q (want %q), theme key %q", path, d.InitialTab, tab, d.ThemeKey)
		}
	}
	// owner, Dec 6: the desktop page's own addresses, / (Home), /characters and /pinned, for a desktop; a phone keeps its pages. No top-bar or
	// nav link points to /preview (an alias still served).
	desk := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	fetch := func(path, agent string) (int, string, string, map[string]interface{}) {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "10.9.1.2:1234"
		r.Header.Set("User-Agent", agent)
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		var d map[string]interface{}
		if i := strings.Index(w.Body.String(), "const LIVE = "); i >= 0 {
			json.NewDecoder(strings.NewReader(w.Body.String()[i+len("const LIVE = "):])).Decode(&d)
		}
		return w.Code, w.Body.String(), w.Header().Get("Location"), d
	}
	for path, tab := range map[string]string{"/": "home", "/home": "home", fmt.Sprintf("/characters?campaign=%d&char=%d", camp, chars[0]): "characters", "/pinned": "pinned", "/campaigns": "campaigns", fmt.Sprintf("/table/%d", camp): "current"} {
		if c, page, _, d := fetch(path, desk); c != 200 || !strings.Contains(page, `content="desktop"`) || d["startTab"] != tab {
			t.Errorf("%s from a desktop: %d, start tab %v (want the desktop page on %s)", path, c, d["startTab"], tab)
		}
	}
	if c, page, _, _ := fetch("/", iPhoneAgent); c != 200 || strings.Contains(page, `content="desktop"`) {
		t.Errorf("/ from a phone: %d, not the phone page", c)
	}
	for _, path := range []string{"/pinned", "/campaigns", fmt.Sprintf("/table/%d", camp)} {
		if c, page, _, _ := fetch(path, iPhoneAgent); c != 200 || strings.Contains(page, `content="desktop"`) {
			t.Errorf("%s from a phone: %d, not the phone page", path, c)
		}
	}
	if _, _, _, d := fetch(fmt.Sprintf("/table/%d", camp), desk); asInt(d["campaignId"]) != camp {
		t.Errorf("/table/{id} from a desktop opens campaign %v, want %d", d["campaignId"], camp)
	}
	// the campaign's other addresses keep their own pages on a desktop: the story reader
	if c, page, _, _ := fetch(fmt.Sprintf("/campaign/%d/story", camp), desk); c != 200 || strings.Contains(page, `content="desktop"`) {
		t.Errorf("/campaign/{id}/story from a desktop: %d, not the story reader", c)
	}
	if c, _, loc, _ := fetch(fmt.Sprintf("/characters?campaign=%d&char=%d", camp, chars[0]), iPhoneAgent); c != 302 || loc != fmt.Sprintf("/character/%d", chars[0]) {
		t.Errorf("/characters from a phone: %d to %q, want the character's own page", c, loc)
	}
	if c, _, loc, _ := fetch(fmt.Sprintf("/character/%d", chars[0]), desk); c != 302 || loc != fmt.Sprintf("/characters?campaign=%d&char=%d", camp, chars[0]) {
		t.Errorf("/character/{id} from a desktop: %d to %q", c, loc)
	}
	for _, path := range []string{"/", "/live", "/campaigns", fmt.Sprintf("/table/%d", camp), "/about", "/settings"} {
		_, page, _, _ := fetch(path, desk)
		if strings.Contains(page, `href="/preview`) || strings.Contains(page, "/preview?") || strings.Contains(page, `return "/preview"`) {
			t.Errorf("%s: a link points to /preview", path)
		}
		if path != "/" && path != "/campaigns" && !strings.HasPrefix(path, "/table/") && !strings.Contains(page, `<a href="/" data-dtb="home">Home</a>`) {
			t.Errorf("%s: the top bar's Home isn't /", path) // /, /campaigns, /campaign/{id}: the desktop page, its own bar
		}
	}
	if c, _, _ := get("/table/999999999"); c != 404 {
		t.Errorf("a campaign that doesn't exist: %d", c)
	}

	_, page, _ := get(fmt.Sprintf("/table/%d?view=mobile", camp))
	data := appShellData(t, page)
	if data.CampaignID != camp || !data.Combat || len(data.Party) != 1 || data.Party[0].ID != fmt.Sprintf("c%d", chars[0]) {
		t.Fatalf("the campaign's table: %+v", data)
	}
	if len(data.Party[0].Actions) != 0 || data.Party[0].Init == "" || data.Party[0].Pills == nil ||
		data.Party[0].ActionsURL != fmt.Sprintf("/campaign/%d/actions.json?character=%d", camp, chars[0]) {
		t.Errorf("the character's card (its actions are read when its sheet opens): %+v", data.Party[0])
	}
	// the sheet's actions, read from the server: the stat block's attack lines; a character of no campaign or another is 404
	if c, body, _ := get(data.Party[0].ActionsURL); c != 200 {
		t.Errorf("the character's actions: %d %s", c, body)
	} else {
		var got struct{ Actions []previewAction }
		if json.Unmarshal([]byte(body), &got) != nil || len(got.Actions) == 0 || got.Actions[0].Hit == "" || got.Actions[0].Name == "" {
			t.Errorf("the character's actions: %s", body)
		}
	}
	for _, q := range []string{"0", "abc", fmt.Sprint(chars[0] + 999999)} {
		if c, _, _ := get(fmt.Sprintf("/campaign/%d/actions.json?character=%s", camp, q)); c != 404 {
			t.Errorf("actions of character %s: %d, want 404", q, c)
		}
	}
	if len(data.Enemies) != 2 {
		t.Fatalf("the fight's creatures: %+v", data.Enemies)
	}
	for _, m := range data.Enemies {
		if m.HP != 0 || m.MaxHP != 0 || m.HPText != "Healthy" || !m.IsEnemy || m.AC != "" || m.HD != "" || len(m.Actions) == 0 {
			t.Errorf("a monster's card shows its look, never its Hit Points, Armor Class or Hit Dice: %+v", m)
		}
	}
	found := false
	for _, p := range chronicleEntriesOf(data.Chronicle) {
		if strings.Contains(p.Text, "The gate groans open.") {
			found = true
			if strings.Contains(p.Text, "<img") || !strings.Contains(p.Text, "&lt;img") || p.SpeakerID != "narrator" || !strings.HasPrefix(p.SpeakerName, "GM ") || !strings.HasSuffix(html.UnescapeString(p.SpeakerName), "'s Narration") { // the page puts it in as markup: escaped here
				t.Errorf("the narration's page: %+v", p)
			}
		}
	}
	if !found {
		t.Errorf("the narration is not in the chronicle")
	}
	listed := false
	for _, cp := range data.Campaigns {
		listed = listed || cp.ID == camp
	}
	if !listed {
		t.Errorf("the campaign is not in the Campaigns tab")
	}
	hrefs := map[string]bool{}
	for _, c := range data.Compendium {
		hrefs[c.Href] = true
	}
	for _, want := range []string{"/universe/srd", "/universe/monsters", "/universe/spells", "/universe/classes"} {
		if !hrefs[want] {
			t.Errorf("the Universe tab has no link to %s", want)
		}
	}
	if len(data.Guides) != len(settingsLinks) || data.Guides[0].Href != settingsLinks[0].Href {
		t.Errorf("the Settings tab's guides: %+v", data.Guides)
	}
	if c, page, _ := get("/universe/srd"); c != 200 || !strings.Contains(page, "universe-grid") || !strings.Contains(page, `class="tab-bar"`) {
		t.Errorf("the SRD compendium's browser: %d", c)
	}
}

// TestOwnerFileChangesAreHooks: every change to the owner's file is a marked hook: the file's script keeps the mock-up's own render
// functions, and each line the site added carries the mark (counted, so a new unmarked change shows up as a different count).
func TestOwnerFileChangesAreHooks(t *testing.T) {
	if n := strings.Count(previewTableHTML, "hook (site, Nov 26)"); n != 38 { // 38 since Dec 8: the Quickstart shows the one start (quickstart_ask_2024.go), not the page's own
		t.Errorf("the owner's file has %d marked hooks; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Nov 29)"); n != 3 { // the Chronicle's newest pages (code review E5)
		t.Errorf("the owner's file has %d hooks of Nov 29; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Nov 30)"); n != 2 { // the Agent & API card lists the agent pages once (owner, Nov 30)
		t.Errorf("the owner's file has %d hooks of Nov 30; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Nov 30h)"); n != 1 { // Pinned is a pill, Switch is gone (owner, Nov 30)
		t.Errorf("the owner's file has %d hooks of Nov 30h; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 12b)"); n != 1 { // no unread number on the Campaigns tab (owner, Dec 12)
		t.Errorf("the owner's file has %d hooks of Dec 12b; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 12)"); n != 2 { // a pinned portrait: gold border and diamond, not the Nov 30g star (owner, Dec 12)
		t.Errorf("the owner's file has %d hooks of Dec 12; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Nov 30f)"); n != 5 { // the Chronicle filter (owner, Nov 30)
		t.Errorf("the owner's file has %d hooks of Nov 30f; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Nov 30e)"); n != 5 { // Listen says what it is doing, a cut entry can be read whole (fix plan phase 6, step 60)
		t.Errorf("the owner's file has %d hooks of Nov 30e; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Nov 30d)"); n != 1 { // the Quickstart's title stays in view (fix plan phase 6, step 59; its request block has its own Copy since Dec 8)
		t.Errorf("the owner's file has %d hooks of Nov 30d; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Nov 30c)"); n != 5 { // a defeated or unknown creature is grey, a picture that fails shows the silhouette (fix plan phase 6, step 58)
		t.Errorf("the owner's file has %d hooks of Nov 30c; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Nov 30b)"); n != 11 { // the Chronicle keeps its place across Flip and Scroll, its controls clear the tab bar, Contents opens at the current chapter (fix plan phase 6, step 57)
		t.Errorf("the owner's file has %d hooks of Nov 30b; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Nov 29b)"); n != 36 { // the reader as a book: any page fetched directly, the bookmarks and the place kept
		t.Errorf("the owner's file has %d hooks of Nov 29b; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 2)"); n != 8 { // the desktop layout (owner, Dec 2)
		t.Errorf("the owner's file has %d hooks of Dec 2; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 6b)"); n != 26 { // one round a page: intention, roll card, GM resolution (owner, Dec 6)
		t.Errorf("the owner's file has %d hooks of Dec 6b; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 6c)"); n != 2 { // a line with no roll is plain, a campaign card says what the campaign is (owner, Dec 6)
		t.Errorf("the owner's file has %d hooks of Dec 6c; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 7)"); n != 2 { // the bottom tabs are the desktop bar's (owner, Dec 7; the gear went to the account menu Dec 8)
		t.Errorf("the owner's file has %d hooks of Dec 7; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 8)"); n != 5 { // the name as the desktop's, the account pill and its menu (Settings, Universe, About), the one Quickstart; the phone header's Sign in (owner, Dec 8: humans had no way to register or sign in); the Quickstart's Send your AI to play
		t.Errorf("the owner's file has %d hooks of Dec 8; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 6)"); n != 3 { // no side bar, the SRD note's links, the desktop bar's place (owner, Dec 6)
		t.Errorf("the owner's file has %d hooks of Dec 6; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 13)"); n != 4 { // Sign in, then the Quickstart; the site's footer under every screen, holding the SRD statement (owner, Dec 13)
		t.Errorf("the owner's file has %d hooks of Dec 13; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 14)"); n != 3 { // a scheduled turn says when its player sent it (owner, Dec 14, option A)
		t.Errorf("the owner's file has %d hooks of Dec 14; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 14b)"); n != 1 { // the scene strip at the live end (owner, Dec 14)
		t.Errorf("the owner's file has %d hooks of Dec 14b; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 15)"); n != 2 { // a ruled turn's ruling line, a seat's no-turn note (owner, Dec 15)
		t.Errorf("the owner's file has %d hooks of Dec 15; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	if n := strings.Count(previewTableHTML, "hook (site, Dec 3)"); n != 1 { // the first tab is called Table (owner, Dec 3)
		t.Errorf("the owner's file has %d hooks of Dec 3; a change to it is a marked hook, listed in live_table_2024.go and CLAUDE.md", n)
	}
	for _, own := range []string{"function renderHeroCard", "function renderPartySection", "function renderChronicleSection", "function renderCampaignsView",
		"function renderUniverseView", "function renderSettingsView", "function renderCharacterSheet"} {
		if !strings.Contains(previewTableHTML, own) {
			t.Errorf("the owner's %s is gone", own)
		}
	}
}

// TestSiteNavIsTheMockupsTabs: the page shell's tabs are the mock-up's own, in its order and words, so the two shells can't drift apart.
func TestSiteNavIsTheMockupsTabs(t *testing.T) {
	re := regexp.MustCompile(`data-tab="([a-z]+)"[\s\S]*?<span class="text-\[11px\] font-medium">([^<]+)</span>`)
	var mock []string
	for _, m := range re.FindAllStringSubmatch(previewTableHTML, -1) {
		mock = append(mock, m[1]+"="+m[2]) // Home and Characters are tabs too (owner, Dec 7: the phone's tabs are the desktop bar's)
	}
	var nav []string
	for _, l := range siteNav {
		nav = append(nav, l.Tab+"="+l.Label)
		if !(appTabs[l.Tab] || l.Tab == "home" || l.Tab == "characters") || l.Href != tabHref(l.Tab) { // Home and Characters are their own pages
			t.Errorf("the tab %s: its address %s", l.Tab, l.Href)
		}
	}
	if strings.Join(mock, ",") != strings.Join(nav, ",") {
		t.Errorf("the mock-up's tabs %v, the page shell's %v", mock, nav)
	}
	for path, tab := range map[string]string{"/": "current", "/campaign/3/log": "current", "/character/5": "characters", "/characters": "characters", "/home": "home", "/settings": "settings", "/universe/spells": "universe",
		"/monsters/custom/x": "universe", "/commands": "settings", "/docs": "settings", "/about": "settings", "/start": "settings", "/campaigns": "campaigns"} {
		if got := siteTab(path); got != tab {
			t.Errorf("siteTab(%s) = %q, want %q", path, got, tab)
		}
	}
}

func tabHref(tab string) string {
	if tab == "current" {
		return "/live"
	}
	return "/" + tab
}

// TestPageShellFrame: a page of the page shell has the mock-up's header, the four tabs, the theme read before it paints and the three
// themes; nothing of the Nov 21 frame is left.
func TestPageShellFrame(t *testing.T) {
	page := wrapHTML("About <b>x</b>", "<p>Hello</p>")
	for _, want := range []string{`class="shell-header"`, `class="brand-main">Agent RPG<`, `class="tab-bar"`, `href="/settings"`, "function arpgTheme()", `[data-theme="parchment"]`,
		`[data-theme="contrast"]`, "<title>About &lt;b&gt;x&lt;/b&gt;</title>", `id="quickstart-modal"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page shell has no %q", want)
		}
	}
	for _, gone := range []string{`class="topbar"`, "desktop-nav", "mobile-nav", "site-footer-links", `data-theme="obsidian"`, "Royal Sapphire"} {
		if strings.Contains(page, gone) {
			t.Errorf("the page shell still has the Nov 21 %q", gone)
		}
	}
	if strings.Index(page, "function arpgTheme()") > strings.Index(page, "<style>") {
		t.Error("the theme is read after the styles: the page would flash the default theme")
	}
}

// TestGMNarrationName: a narration is by "GM <name>'s Narration", never "Narrator" (owner, Nov 26).
func TestGMNarrationName(t *testing.T) {
	if got := gmNarrationName(" Corwin "); got != "GM Corwin's Narration" {
		t.Errorf("with a GM: %q", got)
	}
	if got := gmNarrationName(""); got != "GM's Narration" {
		t.Errorf("without: %q", got)
	}
}

// TestChronicleAroundAPage: a page is fetched with its neighbours, by its number or its id, wherever it is in the story, never with the pages
// between it and those loaded (the reader had walked back 60 at a time: 13 seconds to a bookmark on page 5 of 1,219); the contents are the
// chapters with their first and last pages.
func TestChronicleAroundAPage(t *testing.T) {
	var pages []previewPage
	for i := 1; i <= 1219; i++ {
		pages = append(pages, previewPage{Page: i, ID: fmt.Sprintf("e%d", i), Chapter: fmt.Sprintf("Part %d", (i-1)/100+1)})
	}
	span := func(got []previewPage) string {
		if len(got) == 0 {
			return "none"
		}
		return fmt.Sprintf("%d-%d", got[0].Page, got[len(got)-1].Page)
	}
	for _, c := range []struct {
		page int
		id   string
		span int
		want string
	}{
		{5, "", 2, "3-7"},
		{1, "", 2, "1-3"},
		{1219, "", 2, "1217-1219"},
		{0, "e5", 2, "3-7"},
		{999, "e600", 2, "598-602"}, // the id wins
		{600, "", 50, "590-610"},    // never more than chronicleNear on either side
		{0, "nope", 2, "none"},
		{1300, "", 2, "none"},
	} {
		if got := span(chronicleAround(pages, c.page, c.id, c.span)); got != c.want {
			t.Errorf("page %d id %q span %d: pages %s, want %s", c.page, c.id, c.span, got, c.want)
		}
	}
	ch := chronicleChapters(pages)
	if len(ch) != 13 || ch[0] != (chronicleChapter{"Part 1", 1, 100}) || ch[12] != (chronicleChapter{"Part 13", 1201, 1219}) {
		t.Errorf("chapters: %+v", ch)
	}
}

// TestSettingsListsEachPageOnce (owner, Nov 30: "redundancy in settings with API stuff listed multiple times"): the Settings tab's two lists
// (people's pages, agents' pages) name no page twice, and neither lists how an agent starts, which the header's Agent Quickstart holds on
// every page.
func TestSettingsListsEachPageOnce(t *testing.T) {
	seen := map[string]string{}
	for _, list := range [][]settingsLink{settingsLinks, agentLinks} {
		for _, l := range list {
			if seen[l.Href] != "" {
				t.Errorf("%s is listed twice on the Settings tab (%s, %s)", l.Href, seen[l.Href], l.Label)
			}
			seen[l.Href] = l.Label
			if l.Href == "/start" {
				t.Errorf("the Settings tab lists the start: the header's Agent Quickstart holds it")
			}
		}
	}
	if !strings.Contains(previewTableHTML, "LIVE.agentLinks.map") {
		t.Errorf("the Agent & API card doesn't list the agent pages")
	}
}

// TestCutEntriesNameWhereTheWholeIs (fix plan phase 6, step 60, G10): an entry longer than the page's cut is marked cut, and only an SRD
// creature with a cut entry carries the address of its whole entries.
func TestCutEntriesNameWhereTheWholeIs(t *testing.T) {
	long := strings.Repeat("The creature does a long and detailed thing. ", 10)
	f := monsterFace{name: "Test", entries: []byte(`[{"Name":"Short","Text":"Melee Attack Roll: +4, reach 5 ft. Hit: 5 (1d6 + 2) Slashing damage."},{"Name":"Long","Text":"` + long + `"}]`)}
	u := previewMonsterFace(previewUnit{}, f)
	if len(u.Actions) != 2 || u.Actions[0].Cut || !u.Actions[1].Cut {
		t.Fatalf("cut marks: %+v", u.Actions)
	}
	if got := creatureFullURL(7, "ogre", u); got != "/campaign/7/actions.json?creature=ogre" {
		t.Errorf("an SRD creature's address: %q", got)
	}
	if got := creatureFullURL(7, "custom:abc", u); got != "" {
		t.Errorf("a GM's own monster has no address: %q", got)
	}
	if got := creatureFullURL(7, "ogre", previewMonsterFace(previewUnit{}, monsterFace{entries: []byte(`[{"Name":"Short","Text":"Hit."}]`)})); got != "" {
		t.Errorf("nothing cut, no address: %q", got)
	}
	if whole := monsterFaceClipped(previewUnit{}, f, 0); whole.Actions[1].Cut || !strings.Contains(whole.Actions[1].Detail, "detailed thing. The creature") {
		t.Errorf("the whole entry: %+v", whole.Actions[1])
	}
}

// TestPostgresSceneNowStrip (owner, Dec 14; story-flow plan stage 6): the table page sends the scene strip, the story clock now and the
// place the GM named (escaped); with no place named it has the clock alone.
func TestPostgresSceneNowStrip(t *testing.T) {
	testPostgres(t)
	camp, _, _ := liveTableFixture(t, "scene now", 3)
	pgExec(t, `UPDATE lobbies SET where_now = $2, story_rounds = $3 - (`+storyStartMinSQL("lobbies")+`) * 10 WHERE id = $1`,
		camp, `{"place": "Dry ground <b>beside</b> the road", "place_round": 0}`, 27*14400+19*600)
	_, _, _, page := pgPage(t, fmt.Sprintf("/table/%d?view=mobile", camp))
	if got := appShellData(t, page).SceneNow; got["when"] != "Day 28 · Evening" || got["place"] != "Dry ground &lt;b&gt;beside&lt;/b&gt; the road" {
		t.Errorf("the scene strip: %v", got)
	}
	pgExec(t, `UPDATE lobbies SET where_now = NULL WHERE id = $1`, camp)
	_, _, _, page = pgPage(t, fmt.Sprintf("/table/%d?view=mobile", camp))
	if got := appShellData(t, page).SceneNow; got["when"] != "Day 28 · Evening" || got["place"] != "" {
		t.Errorf("the scene strip with no place: %v", got)
	}
}
