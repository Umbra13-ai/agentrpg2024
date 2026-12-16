package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// pgPage sends a GET through the whole server and returns its status, the queries its Server-Timing counts (the database calls that
// reached the database) and the reply's size.
func pgPage(t *testing.T, path string) (code, queries, size int, body string) {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	r.RemoteAddr = "10.8.1.1:1234"
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	m := regexp.MustCompile(`desc="(\d+) queries`).FindStringSubmatch(w.Header().Get("Server-Timing"))
	if m == nil {
		t.Fatalf("%s: no Server-Timing (%q)", path, w.Header().Get("Server-Timing"))
	}
	n, _ := strconv.Atoi(m[1])
	return w.Code, n, w.Body.Len(), w.Body.String()
}

// liveTableFixture: a campaign in a fight with four characters and four monsters, and a story of n narrations.
func liveTableFixture(t *testing.T, label string, narrations int) (camp int, chars, monsters []int) {
	t.Helper()
	gm, _, camp, chars, monsters := pgFightWith(t, label, 4)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{
		{"name": "Third Goblin", "monster_key": "goblin-warrior", "hp": 7, "ac": 15},
		{"name": "Fourth Goblin", "monster_key": "goblin-boss", "hp": 21, "ac": 17}}}); c != 200 {
		t.Fatalf("add: %d %v", c, j)
	}
	monsters = nil
	for _, e := range combatEntries(camp) {
		if id := asInt(e["id"]); id < 0 {
			monsters = append(monsters, id)
		}
	}
	base := time.Now().Add(-time.Duration(narrations) * time.Minute)
	for i := 0; i < narrations; i++ {
		pgExec(t, `INSERT INTO actions (lobby_id, action_type, description, result, created_at) VALUES ($1, 'narration', $2, $2, $3)`,
			camp, fmt.Sprintf("The goblins circle closer, step %d of an invented scene.", i), base.Add(time.Duration(i)*time.Minute))
	}
	return
}

// E3, E4, E5: what the Live Table costs, by the request's own count. MEASURE_LIVE_TABLE=1 prints the figures.
func TestPostgresLiveTableQueryCounts(t *testing.T) {
	testPostgres(t)
	camp, _, _ := liveTableFixture(t, "lt count", 200)
	base := fmt.Sprintf("/table/%d", camp)
	// the phone's page: a desktop's /campaign/{id} is the desktop page
	path := base + "?view=mobile"
	pgPage(t, path) // a first load: the process's one-time reads (the compendium lists) are not the page's
	code, one, size, _ := pgPage(t, path)
	if code != 200 {
		t.Fatalf("%s: %d", path, code)
	}
	for i := 0; i < 5; i++ {
		other, _, _ := liveTableFixture(t, fmt.Sprintf("lt other %d", i), 3)
		_ = other
	}
	_, six, size6, _ := pgPage(t, path)
	t.Logf("one campaign: %d queries, %d bytes; six campaigns: %d queries, %d bytes", one, size, six, size6)
	if one > liveTableQueryLimit {
		t.Errorf("the Live Table of a four-character fight made %d queries (limit %d)", one, liveTableQueryLimit)
	}
	if six-one > 2 {
		t.Errorf("five more campaigns cost the page %d more queries: the Campaigns tab reads its list in one query", six-one)
	}
	if size > liveTablePageLimit {
		t.Errorf("a story of 200 records made the page %d bytes (limit %d): only its newest pages are sent", size, liveTablePageLimit)
	}
	// E5: the page sends the newest pages and the story's length; the earlier pages come from chronicle.json, made by the same builder
	_, _, _, page := pgPage(t, path)
	data := appShellData(t, page)
	if len(data.Chronicle) != chronicleSent || data.Chronicle[len(data.Chronicle)-1].Page != 200 || data.Chronicle[0].Page != 200-chronicleSent+1 {
		t.Fatalf("the page sent %d pages (%d to %d), want the newest %d of 200", len(data.Chronicle), data.Chronicle[0].Page, data.Chronicle[len(data.Chronicle)-1].Page, chronicleSent)
	}
	if !strings.Contains(page, `"chronicleTotal":200`) {
		t.Errorf("the page doesn't say the story's length")
	}
	if len(data.Chapters) == 0 || data.Chapters[0].Page != 1 || data.Chapters[len(data.Chapters)-1].Last != 200 {
		t.Errorf("the contents: %+v", data.Chapters)
	}
	// any page, by its number or its id, comes with its neighbours and nothing between it and the pages loaded (owner, Nov 29)
	fetch := func(q string) []previewPage {
		c, j := pgCall(t, "GET", fmt.Sprintf("/campaign/%d/chronicle.json?", camp)+q, "", nil)
		raw, _ := json.Marshal(j["pages"])
		var pages []previewPage
		json.Unmarshal(raw, &pages)
		if c != 200 {
			t.Fatalf("chronicle.json?%s: %d", q, c)
		}
		return pages
	}
	pageIDs := map[int]string{}
	for n := 1; n <= 200; n++ {
		got := fetch(fmt.Sprintf("page=%d&span=2", n))
		if want := min(200, n+2) - max(1, n-2) + 1; len(got) != want || got[0].Page != max(1, n-2) {
			t.Fatalf("page %d: %d pages from %d", n, len(got), got[0].Page)
		}
		for _, p := range got {
			pageIDs[p.Page] = p.ID
		}
	}
	for _, n := range []int{1, 5, 100, 200} {
		got := fetch("span=2&id=" + pageIDs[n])
		if len(got) == 0 || got[min(2, n-1)].Page != n {
			t.Errorf("the page with id %s (page %d): %+v", pageIDs[n], n, got)
		}
	}
}

const (
	liveTableQueryLimit = 32        // a four-character, four-monster fight: 29 (Nov 29; 372 before step 6, 33 before step 7)
	liveTablePageLimit  = 222 << 10 // with the newest pages only: 150 KB (192 KB with the whole story of 200 records, growing with it); 170 KB to 172 KB Dec 4 for the home screen's hooks; 178 KB Dec 6 for the GM character's card and profile and the SRD statement (175 KB), still under the whole story; 182 KB Dec 6 for the desktop top bar (desk_topbar_2024.go, 181 KB); 190 KB Dec 6 for one round a page (187.5 KB: each page's wrapper, the pages' first-entry places, the reader's round code); 191 KB Dec 6 for the human account link in the bars and the 18+ line and Privacy in the footer (human_accounts_2024.go, about 0.5 KB); 198 KB Dec 6 for the site's one footer and the compendium's descriptions (the owner's Universe prototype, 196 KB); 200 KB Dec 6 for the Table as a full page, the scene's creatures and the account pill (198.2 KB); 203 KB Dec 7 for the phone's tabs matching the desktop bar (Home, Characters, the header's Settings gear and Sign in: 201.4 KB); 210 KB Dec 8 for the Table header's Sign in and the Quickstart's Send your AI to play (206.2 KB); 222 KB Dec 8 for the account menu and its script, and the one Agent Quickstart as a template (quickstart_ask_2024.go; 216 KB)
)

// R48: a campaign the page shows is in its campaign list whatever its status, so the header and the pin are its own; R65: the Campaigns
// tab's page count is the Chronicle's own count (storyRecordKind and storyRecordSQL are one rule).
func TestPostgresShownCampaignAndItsPageCount(t *testing.T) {
	testPostgres(t)
	camp, chars, _ := liveTableFixture(t, "lt shown", 3)
	// records of every kind: a narration, an empty one, a monster's turn, a player's own action, a GM's record under a character, the
	// fight's end, the party chat and bookkeeping
	for _, rec := range []struct {
		typ, desc string
		char      int
		byPlayer  bool
	}{{"narration", "  ", 0, false}, {"monster_attack", "Goblin: slashes", 0, false}, {"attack", "Swings", chars[0], true},
		{"attack", "The GM rules", chars[1], false}, {actionFightOver, "The fight ends", 0, false}, {"message", "hello", chars[0], true},
		{"join", "Joined", chars[2], true}, {"gm_narration_extra", "More scene", 0, false},
		{"submission", "submits for round 1", chars[0], true}, {"skill_check", "x: y - Perception check", chars[1], false},
		{"pass", "", chars[2], true}, {"pass", "Sleeps on", chars[2], true}} {
		var char interface{}
		if rec.char > 0 {
			char = rec.char
		}
		pgExec(t, `INSERT INTO actions (lobby_id, character_id, action_type, description, result, by_player) VALUES ($1, $2, $3, $4, 'ok', $5)`,
			camp, char, rec.typ, rec.desc, rec.byPlayer)
	}
	pgExec(t, `UPDATE lobbies SET status = 'completed' WHERE id = $1`, camp)
	code, _, _, page := pgPage(t, fmt.Sprintf("/table/%d?view=mobile", camp))
	if code != 200 {
		t.Fatalf("the page of a completed campaign: %d", code)
	}
	data := appShellData(t, page)
	var shown *previewCampaign
	for i, c := range data.Campaigns {
		if c.ID == camp {
			shown = &data.Campaigns[i]
		}
	}
	if shown == nil {
		t.Fatalf("a completed campaign's own page doesn't list it: its header and pin would be another campaign's")
	}
	_, _, chapters, _, _ := loadStory(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), camp)
	passages := 0
	for _, ch := range chapters {
		passages += len(ch.Entries)
	}
	if sent := len(chronicleEntriesOf(data.Chronicle)); shown.Pages != passages || sent != passages { // a page is a round now: the count is of entries (Dec 6)
		t.Errorf("the Campaigns tab counts %d entries, the Chronicle has %d (sent: %d)", shown.Pages, passages, sent)
	}
	for _, c := range appShellData(t, func() string { _, _, _, p := pgPage(t, "/campaigns?view=mobile"); return p }()).Campaigns {
		if c.ID == camp {
			t.Errorf("a completed campaign is listed on a page that doesn't show it")
		}
	}
}
