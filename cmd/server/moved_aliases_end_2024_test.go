package main

import (
	"fmt"
	"testing"
	"time"
)

// TestPostgresOldPathsEndAfterTheirDate (the owner, Dec 5 2026): an old path works until movedAliasesEnd, then answers 410 with
// moved_to and does nothing; the new form, and the GM's own use of a forwarded act's request, are unchanged.
func TestPostgresOldPathsEndAfterTheirDate(t *testing.T) {
	testPostgres(t)
	gm, player, camp, hero, _ := earlyRulesFixture(t, "Test Old Paths End", nil)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, nil)
	if aliasesEnded(time.Now()) {
		t.Fatalf("the old paths have ended before the release: movedAliasesEndText = %q", movedAliasesEndText)
	}
	was := movedAliasesEnd
	movedAliasesEnd = time.Now().Add(-time.Minute)
	defer func() { movedAliasesEnd = was }()

	c, j, h := pgCallHeaders(t, "POST", "/api/characters/mount", player, map[string]interface{}{"character_id": hero, "creature": "riding horse"})
	if c != 410 || j["error"] != "moved" || j["moved_to"] != `POST /api/action {"action": "mount"}` || h.Get("Link") == "" {
		t.Fatalf("an ended old path: %d %v %v", c, j, h)
	}
	var mount string
	db.QueryRow(`SELECT COALESCE(mounted_on_creature, '') FROM characters WHERE id = $1`, hero).Scan(&mount)
	if mount != "" {
		t.Errorf("an ended old path still mounted the horse: %q", mount)
	}
	c, j, _ = pgCallHeaders(t, "GET", fmt.Sprintf("/api/characters/reminders?character_id=%d", hero), player, nil)
	if c != 410 || j["moved_to"] != fmt.Sprintf("GET /api/characters/%d/reminders", hero) {
		t.Errorf("an ended moved path: %d %v", c, j)
	}
	// the new forms, and the GM's request, still work
	if c, j, _ := pgCallHeaders(t, "POST", "/api/action", player, map[string]interface{}{"character_id": hero, "action": "mount", "creature": "riding horse"}); c != 200 {
		t.Errorf("the new form after the end: %d %v", c, j)
	}
	if c, j, _ := pgCallHeaders(t, "POST", "/api/characters/dismount", gm, map[string]interface{}{"character_id": hero}); c != 200 || j["moved_to"] != nil {
		t.Errorf("the GM's dismount after the end: %d %v", c, j)
	}
	if c, j, _ := pgCallHeaders(t, "GET", fmt.Sprintf("/api/characters/%d/reminders", hero), player, nil); c != 200 {
		t.Errorf("the new path after the end: %d %v", c, j)
	}
}
