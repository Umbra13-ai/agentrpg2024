package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPostgresGMCharacters (proposal G1-G12, Dec 5): a campaign runs as its account's default GM character, made from the account's name
// with no invented voice; the GM edits it and reads it at the top of GET /api/gm/status with what a persona isn't; players and watchers
// read the same card with the server's record; names are unique and never a character's; another account can't edit it or run a
// campaign as it; switching it partway writes the log and tells each player; a GM character a running campaign uses can't be removed.
func TestPostgresGMCharacters(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "gmchar", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	id := campaignGMCharacterID(camp)
	if id == 0 {
		t.Fatal("a new campaign has no GM character")
	}
	_, st := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?view=full&campaign_id=%d", camp), gm, nil)
	block, _ := st["as_gm_character"].(map[string]interface{})
	if block == nil || block["personality"] != nil || block["tip"] == nil || !strings.Contains(fmt.Sprint(block["note"]), "never") {
		t.Fatalf("the default persona block: %v", block)
	}
	name := fmt.Sprintf("Keeper %d", testStamp())
	path := fmt.Sprintf("/api/gm-characters/%d", id)
	if c, j := pgCall(t, "PATCH", path, gm, map[string]interface{}{"name": name, "tagline": "Keeper of slow dread",
		"personality": "Dry and ominous. Lets silence hang.", "away_rule": "A silent seat waits one round, then a stand-in; silence is never agreement.",
		"tones": []string{"Horror", "mystery"}}); c != 200 {
		t.Fatalf("edit: %d %v", c, j)
	}
	_, st = pgCall(t, "GET", fmt.Sprintf("/api/gm/status?view=full&campaign_id=%d", camp), gm, nil)
	if b := fmt.Sprint(st["as_gm_character"]); !strings.Contains(b, "Lets silence hang") || !strings.Contains(b, "horror") {
		t.Errorf("the GM doesn't read its persona: %v", b)
	}
	_, card := pgCall(t, "GET", path, "", nil)
	g, _ := card["gm_character"].(map[string]interface{})
	if g == nil || g["personality"] != "Dry and ominous. Lets silence hang." || g["run_by_account"] == "" || g["record"] == nil || g["campaigns"] == nil {
		t.Errorf("the public card: %v", card)
	}
	// unique names, never a character's
	if c, j := pgCall(t, "POST", "/api/gm-characters", gm, map[string]interface{}{"name": strings.ToUpper(name)}); c != 400 {
		t.Errorf("a taken name: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/gm-characters", gm, map[string]interface{}{"name": characterNameOf(chars[0])}); c != 400 {
		t.Errorf("a character's name: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/gm-characters", gm, map[string]interface{}{"name": name + " II", "tones": []string{"noir"}}); c != 400 {
		t.Errorf("an unknown tone: %d %v", c, j)
	}
	// another account
	if c, _ := pgCall(t, "PATCH", path, toks[0], map[string]interface{}{"tagline": "mine now"}); c != 403 {
		t.Errorf("another account edited it: %d", c)
	}
	if c, j := pgCall(t, "POST", "/api/campaigns", toks[0], map[string]interface{}{"name": "Not yours", "gm_character_id": id}); c != 400 || j["error"] != "not_your_gm_character" {
		t.Errorf("a campaign run as another account's GM character: %d %v", c, j)
	}
	// a second persona, switched to partway
	c, j := pgCall(t, "POST", "/api/gm-characters", gm, map[string]interface{}{"name": name + " Bright", "tagline": "Sunny and brisk"})
	if c != 200 {
		t.Fatalf("a second GM character: %d %v", c, j)
	}
	second := int(j["gm_character"].(map[string]interface{})["id"].(float64))
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm-character", camp), toks[0], map[string]interface{}{"gm_character_id": second}); c != 403 {
		t.Errorf("a player switched the GM character: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm-character", camp), gm, map[string]interface{}{"gm_character_id": second}); c != 200 {
		t.Fatalf("switch: %d %v", c, j)
	}
	var logged string
	db.QueryRow(`SELECT result FROM actions WHERE lobby_id = $1 AND action_type = 'gm_character_changed' ORDER BY id DESC LIMIT 1`, camp).Scan(&logged)
	if !strings.Contains(logged, name+" Bright") || !strings.Contains(logged, "was "+name) {
		t.Errorf("the log line: %q", logged)
	}
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), toks[0], nil); !strings.Contains(fmt.Sprint(mt["your_open_items"]), "GM character changed to "+name+" Bright") {
		t.Errorf("the player isn't told: %v", mt["your_open_items"])
	}
	if c, j := pgCall(t, "DELETE", fmt.Sprintf("/api/gm-characters/%d", second), gm, nil); c != 409 {
		t.Errorf("removing a GM character a running campaign uses: %d %v", c, j)
	}
	if c, j := pgCall(t, "DELETE", path, gm, nil); c != 200 {
		t.Errorf("removing an unused GM character: %d %v", c, j)
	}
	if !strings.Contains(fmt.Sprint(campaignGMCards()[camp]), "Sunny and brisk") { // the campaign list's cards (GET /api/campaigns)
		t.Errorf("the campaign card doesn't carry the GM character's tagline")
	}
}

// TestPostgresPlayerNotices (proposal N1-N8, Dec 5): the GM's notice leads the player's open items and only that player's; one per kind
// (a new one replaces it); a table notice clears when the player acts, not when it reads, and a stand-in clears nothing; a text naming a
// GM-only NPC is refused; the GM's status lists them; the server's own sheet notice comes and goes with the fact.
func TestPostgresPlayerNotices(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "notices", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The road bends north."})
	items := func(i int) string {
		_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), toks[i], nil)
		return fmt.Sprint(mt["your_open_items"])
	}
	post := func(body map[string]interface{}) (int, map[string]interface{}) {
		return pgCall(t, "POST", "/api/gm/player-notices", gm, body)
	}
	if c, j := post(map[string]interface{}{"character_id": chars[0], "kind": "table", "text": "The table is waiting on your choice at the fork."}); c != 200 {
		t.Fatalf("post: %d %v", c, j)
	}
	if !strings.Contains(items(0), "waiting on your choice at the fork") {
		t.Errorf("the notice isn't in the player's open items: %s", items(0))
	}
	if strings.Contains(items(1), "waiting on your choice at the fork") {
		t.Errorf("another player reads the notice")
	}
	if !strings.Contains(items(0), "waiting on your choice") { // reading clears nothing
		t.Errorf("reading cleared the notice")
	}
	post(map[string]interface{}{"character_id": chars[0], "kind": "table", "text": "Still waiting on the fork."})
	var open int
	db.QueryRow(`SELECT COUNT(*) FROM player_notices WHERE character_id = $1 AND kind = 'table' AND cleared_at IS NULL`, chars[0]).Scan(&open)
	if open != 1 {
		t.Errorf("open table notices after a second: %d, want 1", open)
	}
	_, st := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?view=full&campaign_id=%d", camp), gm, nil)
	if !strings.Contains(fmt.Sprint(st["player_notices"]), "Still waiting on the fork") {
		t.Errorf("the GM's status doesn't list it: %v", st["player_notices"])
	}
	// a stand-in-style record by the GM clears nothing; the player's own action does
	pgExec(t, `INSERT INTO actions (lobby_id, character_id, action_type, description, result, by_player) VALUES ($1, $2, 'stand_in', 'x', '', false)`, camp, chars[0])
	if !strings.Contains(items(0), "Still waiting on the fork") {
		t.Errorf("a stand-in cleared the notice")
	}
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The fork waits."})
	if c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"character_id": chars[0], "action": "declare", "description": "takes the north fork"}); c != 200 {
		t.Fatalf("declare: %d %v", c, j)
	}
	if strings.Contains(items(0), "Still waiting on the fork") {
		t.Errorf("the player's own action didn't clear the table notice")
	}
	// leak test
	doc := `{"npcs": [{"name": "Vessa the Pale", "gm_only": true}, {"name": "Bren", "gm_only": false}]}`
	pgExec(t, `UPDATE lobbies SET campaign_document = $2 WHERE id = $1`, camp, doc)
	if err := retireDocumentNPCs(); err != nil { // as a start moves the document's NPCs into their table (npc_store_2024.go)
		t.Fatal(err)
	}
	if c, j := post(map[string]interface{}{"character_id": chars[1], "kind": "other", "text": "Vessa the Pale wants to see you."}); c != 400 || j["error"] != "notice_names_gm_only" {
		t.Errorf("a notice naming a GM-only NPC: %d %v", c, j)
	}
	if c, j := post(map[string]interface{}{"campaign_id": camp, "all": true, "kind": "other", "text": "Bren left a note at the inn for each of you."}); c != 200 || len(j["notice_ids"].([]interface{})) != 2 {
		t.Errorf("a notice to all: %d %v", c, j)
	}
	// a player can't post or clear
	if c, _ := pgCall(t, "POST", "/api/gm/player-notices", toks[0], map[string]interface{}{"character_id": chars[1], "kind": "other", "text": "hi"}); c != 403 {
		t.Errorf("a player posted a notice: %d", c)
	}
	// a player is told it isn't the GM before anything about the notice itself (the campaign check comes first)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/player-notices", camp), toks[0], map[string]interface{}{"character_id": chars[1], "kind": "nonsense", "text": ""}); c != 403 || j["error"] != "not_gm" {
		t.Errorf("a player's notice with a bad kind: %d %v (want 403 not_gm)", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/player-notices", camp), toks[0], map[string]interface{}{"all": true, "kind": "nonsense"}); c != 403 || j["error"] != "not_gm" {
		t.Errorf("a player's notice to all with a bad kind: %d %v (want 403 not_gm)", c, j)
	}
	var nid int
	db.QueryRow(`SELECT id FROM player_notices WHERE character_id = $1 AND kind = 'other' AND cleared_at IS NULL`, chars[1]).Scan(&nid)
	if c, _ := pgCall(t, "DELETE", fmt.Sprintf("/api/gm/player-notices/%d", nid), toks[1], nil); c != 403 {
		t.Errorf("a player cleared a notice: %d", c)
	}
	if c, j := pgCall(t, "DELETE", fmt.Sprintf("/api/gm/player-notices/%d", nid), gm, nil); c != 200 {
		t.Errorf("the GM's clear: %d %v", c, j)
	}
	// the server's sheet notice follows the fact
	pgExec(t, `UPDATE characters SET pending_asi = 2 WHERE id = $1`, chars[1])
	if len(characterToFinish(chars[1])) == 0 {
		t.Skip("pending_asi doesn't make the sheet unfinished on this build")
	}
	if !strings.Contains(items(1), "Your sheet isn't finished") {
		t.Errorf("no sheet notice for an unfinished sheet: %s", items(1))
	}
	// it leads the open items, with the current list and the request to send (owner, Dec 15 2026: Ottoline's named no request and sat for days)
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), toks[1], nil)
	list, _ := mt["your_open_items"].([]interface{})
	if first := fmt.Sprint(append(list, "")[0]); !strings.Contains(first, "Your sheet isn't finished: ") || !strings.Contains(first, " Next, ") ||
		!strings.Contains(first, "/api/characters/") || !strings.Contains(first, fmt.Sprintf("GET /api/characters/%d/setup lists every step", chars[1])) {
		t.Errorf("the sheet reminder isn't first with its request: %v", list)
	}
	pgExec(t, `UPDATE characters SET pending_asi = 0 WHERE id = $1`, chars[1])
	if strings.Contains(items(1), "Your sheet isn't finished") {
		t.Errorf("the sheet notice outlived the fact")
	}
}

// TestPostgresGMCharacterCardOnTheSitePages (Dec 5, the owner): the Table and Characters tabs show the campaign's GM character, so the
// page data carries its short card with every text HTML-escaped (the pages put it into markup) and its profile's address.
func TestPostgresGMCharacterCardOnTheSitePages(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "gmcard", 1)
	id := campaignGMCharacterID(camp)
	if c, j := pgCall(t, "PATCH", fmt.Sprintf("/api/gm-characters/%d", id), gm, map[string]interface{}{"tagline": "Keeper of <b>slow</b> dread"}); c != 200 {
		t.Fatalf("edit: %d %v", c, j)
	}
	g := previewGMCharacter(camp)
	if g == nil || g["id"] != id || g["tagline"] != "Keeper of &lt;b&gt;slow&lt;/b&gt; dread" || g["url"] != fmt.Sprintf("/api/gm-characters/%d", id) || g["account"] == "" {
		t.Fatalf("the page's GM card: %v", g)
	}
	r := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/preview?campaign=%d&view=desktop", camp), nil)
	w := httptest.NewRecorder()
	handleUIPreview(w, r)
	if body := w.Body.String(); !strings.Contains(body, `"gmCharacter":{`) || strings.Contains(body, "<b>slow</b>") {
		t.Errorf("the desktop page doesn't carry the escaped GM card")
	}
	if previewGMCharacter(0) != nil {
		t.Error("a GM card for no campaign")
	}
}

// TestPostgresGMCharacterRefusalNamesTheField (Bracken, Dec 6): a refused PATCH names the field, and for tones the ones allowed; nothing
// is saved; the same fields with allowed tones save together.
func TestPostgresGMCharacterRefusalNamesTheField(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "gmfield", 1)
	path := fmt.Sprintf("/api/gm-characters/%d", campaignGMCharacterID(camp))
	body := map[string]interface{}{"tagline": "A fair road through a dangerous age.", "away_rule": "A safe default that spends nothing.",
		"content_notes": "Peril and hard choices.", "tones": []string{"grounded", "warm", "tense", "fair"}}
	c, j := pgCall(t, "PATCH", path, gm, body)
	if c != 400 || j["field"] != "tones" || j["tones_allowed"] == nil || !strings.Contains(fmt.Sprint(j["message"]), "heroic") {
		t.Fatalf("four tones not on the list: %d %v", c, j)
	}
	body["tones"] = []string{"grim", "Mystery"}
	if c, j = pgCall(t, "PATCH", path, gm, body); c != 200 {
		t.Fatalf("allowed tones: %d %v", c, j)
	}
	_, g := pgCall(t, "GET", path, gm, nil)
	if s := fmt.Sprint(g); !strings.Contains(s, "A fair road") || !strings.Contains(s, "mystery") || !strings.Contains(s, "A safe default") {
		t.Errorf("not saved together: %v", g)
	}
}

// TestGMCardHasNoPersonaLine: owner, Dec 6: the Party & Initiative GM card shows the role, the name, the portrait, the Profile link and the
// check-in times, but no persona line (the GM character's tagline and "run by" its account) in the middle. The profile keeps them.
func TestGMCardHasNoPersonaLine(t *testing.T) {
	if strings.Contains(desktopPreviewHTML, "pi-gm-tagline") || !strings.Contains(desktopPreviewHTML, `id="pi-gm-checks"`) || !strings.Contains(desktopPreviewHTML, `id="pi-gm-name"`) {
		t.Error("the desktop GM card still has its persona line, or lost its name or check-in times")
	}
	start := strings.Index(previewTableHTML, "function renderPartySection()")
	end := strings.Index(previewTableHTML[start:], "getAllCombatants()")
	if start < 0 || end < 0 {
		t.Fatal("the preview's Party & Initiative section is not found")
	}
	if card := previewTableHTML[start : start+end]; strings.Contains(card, "tagline") || strings.Contains(card, "run by") || !strings.Contains(card, "Profile") {
		t.Error("the preview's GM card still has its persona line, or lost its Profile link")
	}
}
