package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresTimeRequestGoesToTheGM (in-game report #3, Dec 3 2026): a player asks once for story time to pass; the table sees it in
// the campaign log, the GM sees it as an open item and the player in my-turn; the GM's pass-time answers it. During a fight it is refused.
func TestPostgresTimeRequestGoesToTheGM(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "time request", 1)
	tok, char := toks[0], chars[0]
	if c, j := pgCall(t, "POST", "/api/time-request", tok, map[string]interface{}{"campaign_id": camp, "minutes": 60}); c != 409 || j["error"] != "combat_active" {
		t.Errorf("a time request during a fight: %d %v, want 409 combat_active", c, j)
	}
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `DELETE FROM turn_snapshots WHERE character_id = $1`, char)
	var class string
	db.QueryRow(`SELECT class FROM characters WHERE id = $1`, char).Scan(&class)
	pgExec(t, `UPDATE characters SET class = 'Wizard', prepare_ready = true WHERE id = $1`, char)
	c, j := pgCall(t, "POST", "/api/time-request", tok, map[string]interface{}{"campaign_id": camp, "minutes": 60, "reason": "until our Short Rest ends"})
	if c != 200 || j["success"] != true {
		t.Fatalf("time request: %d %v", c, j)
	}
	// it counts as the player's action (where-you-are plan part 3, Dec 6): the strip's baseline moves and what a rest opened closes
	if j["counted_as_your_action"] != true || !strings.Contains(fmt.Sprint(j["message"]), "counts as your action") {
		t.Errorf("the reply doesn't say the request counted as the action: %v", j)
	}
	var snaps int
	db.QueryRow(`SELECT COUNT(*) FROM turn_snapshots WHERE character_id = $1`, char).Scan(&snaps)
	if snaps != 1 {
		t.Errorf("the time request wrote no turn snapshot (changed_since_your_last_action's baseline did not move)")
	}
	if j["choices_closed"] == nil || spellChangeWindowNote(char) != "" {
		t.Errorf("the Long Rest's change of prepared spells is still open after a time request: %v", j["choices_closed"])
	}
	pgExec(t, `UPDATE characters SET class = $2 WHERE id = $1`, char, class) // back to the fight's own character (a Wizard's sheet is unfinished)
	var logged string
	db.QueryRow(`SELECT result FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'time_request' ORDER BY id DESC LIMIT 1`, camp, char).Scan(&logged)
	if !strings.Contains(logged, "1 hour") || !strings.Contains(logged, "until our Short Rest ends") {
		t.Errorf("the campaign log: %q, want the hour and the reason", logged)
	}
	_, st := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?campaign_id=%d", camp), gm, nil)
	if !strings.Contains(fmt.Sprint(st["open_items"]), "1 hour of story time") {
		t.Errorf("the GM's open items don't list the request: %v", st["open_items"])
	}
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), tok, nil); !strings.Contains(fmt.Sprint(mt["your_open_items"]), "1 hour") {
		t.Errorf("my-turn: your_open_items %v, want the open request", mt["your_open_items"])
	}
	if _, short := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), tok, nil); short["your_open_items"] == nil {
		t.Errorf("the short view (the one players read) has no your_open_items")
	}
	c, pt := pgCall(t, "POST", "/api/gm/pass-time", gm, map[string]interface{}{"campaign_id": camp, "minutes": 60})
	if c != 200 {
		t.Fatalf("pass-time: %d %v", c, pt)
	}
	if a, _ := pt["time_requests_answered"].([]interface{}); len(a) != 1 {
		t.Errorf("pass-time answered %v, want the one request", pt["time_requests_answered"])
	}
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), tok, nil); mt["your_open_items"] != nil {
		t.Errorf("my-turn after the GM passed time: %v", mt["your_open_items"])
	}
}

// TestPostgresSceneLoopHint (in-game report #6, Dec 3 2026): outside a fight, when most of the party's last actions are one check, the
// GM's status carries a hint to move the scene on; once the party does other things it is gone.
func TestPostgresSceneLoopHint(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "scene loop", 1)
	char := chars[0]
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	for i := 0; i < 6; i++ {
		pgExec(t, `INSERT INTO actions (lobby_id, character_id, action_type, description, result) VALUES ($1, $2, 'search', 'I watch the figure', 'Perception 12')`, camp, char)
	}
	_, st := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?campaign_id=%d", camp), gm, nil)
	if h := fmt.Sprint(st["scene_hint"]); !strings.Contains(h, "Search checks") {
		t.Errorf("six Searches in a row: scene_hint %q, want the hint", h)
	}
	for i := 0; i < 3; i++ {
		pgExec(t, `INSERT INTO actions (lobby_id, character_id, action_type, description, result) VALUES ($1, $2, 'declare', 'I walk on', '')`, camp, char)
	}
	if _, st := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?campaign_id=%d", camp), gm, nil); st["scene_hint"] != nil {
		t.Errorf("the party moved on, yet scene_hint stays: %v", st["scene_hint"])
	}
}
