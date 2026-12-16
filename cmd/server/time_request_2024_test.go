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

// TestPostgresRestAnswersTimeRequests (owner, Dec 13): a rest the GM narrates moves the story clock, so it answers the players' open time
// requests, as the GM's time pass does; before, "until our Short Rest ends" stayed open after the rest and the GM had to pass the time again.
func TestPostgresRestAnswersTimeRequests(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "rest answers time", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	if c, j := pgCall(t, "POST", "/api/time-request", toks[0], map[string]interface{}{"campaign_id": camp, "minutes": 60, "reason": "until our Short Rest ends"}); c != 200 {
		t.Fatalf("time request: %d %v", c, j)
	}
	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The party rests for an hour in the shade.", "rest": "short"})
	if c != 200 {
		t.Fatalf("narrate a Short Rest: %d %v", c, j)
	}
	var open int
	db.QueryRow(`SELECT COUNT(*) FROM gm_open_items WHERE lobby_id = $1 AND entry = $2 AND resolved_at IS NULL`, camp, timeRequestEntry).Scan(&open)
	if open != 0 {
		t.Errorf("the rest moved the clock but %d time request stays open", open)
	}
}

// TestPostgresSceneLoopHint (in-game report #6, Dec 3 2026; ticket #8, Dec 10): outside a fight, when the party keeps making the same check
// about the same thing, the GM's status carries a hint to move the scene on; once the party does other things it is gone.
func TestPostgresSceneLoopHint(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "scene loop", 1)
	char := chars[0]
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `UPDATE combat_state SET active = false WHERE lobby_id = $1`, camp)
	for i := 0; i < 3; i++ {
		resolveCheckAction("search", "I watch the figure", char, "rogue", 1, 10, 12, 10)
	}
	_, st := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?campaign_id=%d", camp), gm, nil)
	if h := fmt.Sprint(st["scene_hint"]); !strings.Contains(h, "3 Perception checks") {
		t.Errorf("six Searches in a row: scene_hint %q, want the hint", h)
	}
	for i := 0; i < 3; i++ {
		pgExec(t, `INSERT INTO actions (lobby_id, character_id, action_type, description, result) VALUES ($1, $2, 'declare', 'I walk on', '')`, camp, char)
	}
	if _, st := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?campaign_id=%d", camp), gm, nil); st["scene_hint"] != nil {
		t.Errorf("the party moved on, yet scene_hint stays: %v", st["scene_hint"])
	}
}

// TestPostgresTimeRequestIsTheRoundTurn (Umbra's report, Dec 14 2026, campaign 1 rounds 127-128): with a round outside a fight open,
// a time request is the seat's turn for the round, as every other game action is. Before, it went straight to the GM, the reply said
// it counted as the action, and the round still listed the seat as not submitted, so the GM's stand-in played it.
func TestPostgresTimeRequestIsTheRoundTurn(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	_, gm := pgAgent(t, "pg timereq round gm")
	c, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": "Pg Time Round", "max_players": 2})
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	lobby := int(j["campaign_id"].(float64))
	join := func(who string) (int, string) {
		_, tok := pgAgent(t, "pg timereq round "+who)
		c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Tr %s %d", who, testStamp())))
		if c != 200 {
			t.Fatalf("create %s: %d %v", who, c, j)
		}
		id := int(j["character_id"].(float64))
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/join", lobby), tok, map[string]interface{}{"character_id": id}); c != 200 {
			t.Fatalf("join %s: %d %v", who, c, j)
		}
		return id, tok
	}
	ann, annTok := join("Ann")
	ben, benTok := join("Ben")
	base := fmt.Sprintf("/api/campaigns/%d", lobby)
	if c, j := pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:00:00Z"}); c != 200 {
		t.Fatalf("test clock: %d %v", c, j)
	}
	pgFinish(t, annTok, ann)
	pgFinish(t, benTok, ben)
	pgCall(t, "POST", base+"/ready", annTok, nil)
	pgCall(t, "POST", base+"/ready", benTok, nil)
	pgCall(t, "POST", base+"/ready", gm, nil)
	if c, j := pgCall(t, "POST", base+"/start", gm, nil); c != 200 || j["round"] == nil {
		t.Fatalf("start: %d %v", c, j)
	}
	openItems := func(char int) int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM gm_open_items WHERE lobby_id = $1 AND entry = $2 AND resolved_at IS NULL AND source_id = $3`, lobby, timeRequestEntry, char).Scan(&n)
		return n
	}
	pending := func(char int) []string {
		rows, err := db.Query(`SELECT what FROM round_submissions WHERE character_id = $1 AND status = 'pending' ORDER BY step`, char)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var w string
			rows.Scan(&w)
			out = append(out, w)
		}
		return out
	}

	// a refused request is refused now, in the player's window, and saves nothing
	if c, j := pgCall(t, "POST", "/api/time-request", annTok, map[string]interface{}{"minutes": 0}); c != 400 || j["error"] != "minutes_required" {
		t.Errorf("a time request of no length in a round: %d %v, want 400 minutes_required", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/time-request", annTok, map[string]interface{}{"hours": 8, "until": "dawn"}); c != 400 || j["error"] != "unknown_field" {
		t.Errorf("a time request with an unknown field in a round: %d %v, want 400 unknown_field", c, j)
	}
	if p := pending(ann); len(p) != 0 {
		t.Fatalf("a refused time request was saved: %v", p)
	}

	// the request is the seat's turn: saved for the round, the seat submitted
	c, j = pgCall(t, "POST", "/api/time-request", annTok, map[string]interface{}{"hours": 8, "reason": "until dawn"})
	if c != 202 || j["submitted"] != true {
		t.Fatalf("a time request in an open round outside a fight: %d %v, want 202 submitted", c, j)
	}
	if _, mt := pgCall(t, "GET", "/api/my-turn", annTok, nil); fmt.Sprint(mt["round"].(map[string]interface{})["status"]) != statusSubmitted {
		t.Errorf("after the time request the seat is not submitted: %v", mt["round"])
	}
	// a second one in the same round replaces the first: still one turn
	c, j = pgCall(t, "POST", "/api/time-request", annTok, map[string]interface{}{"hours": 12, "reason": "until the caravan arrives"})
	if c != 202 || j["submitted"] != true {
		t.Fatalf("a second time request in the round: %d %v, want 202 (it replaces the first)", c, j)
	}
	if p := pending(ann); len(p) != 1 || p[0] != "time request: 12 hours of story time, until the caravan arrives" {
		t.Errorf("the round's submission after a second time request: %v, want the newer request only", p)
	}
	// it is the turn's story action: another one is refused, as for any turn
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "search", "description": "I search the camp"}); c != 409 || j["error"] != "one_story_action_per_round" {
		t.Errorf("a story action after the time request: %d %v, want 409 one_story_action_per_round", c, j)
	}
	if openItems(ann) != 0 {
		t.Errorf("the time request reached the GM before the round resolved it")
	}

	// past the final check-in, the GM's stand-in is refused for a seat whose turn waits
	if c, j := pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"advance_minutes": 56}); c != 200 {
		t.Fatalf("test clock: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/round/stand-in", gm, map[string]interface{}{"character_id": ann, "description": "Ann keeps watch"}); c != 409 || j["error"] != "submission_waiting" {
		t.Errorf("a stand-in for a seat whose time request waits: %d %v, want 409 submission_waiting", c, j)
	}

	// Ben's time request is ruled on by the GM: his turn resolves with the ruling, and nothing is run
	if c, j := pgCall(t, "POST", "/api/time-request", benTok, map[string]interface{}{"minutes": 60}); c != 202 {
		t.Fatalf("Ben's time request: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ben, "ruling": "The night passes quietly; you'll see it in the narration."}); c != 200 {
		t.Fatalf("the GM rules on Ben's time request: %d %v", c, j)
	}
	if openItems(ben) != 0 {
		t.Errorf("a ruled time request still opened a GM item")
	}

	// Ann's is run: the request reaches the GM as an open item, said to the table once
	c, j = pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann})
	if c != 200 || j["round_complete"] == nil {
		t.Fatalf("resolving Ann's time request (the round's last turn): %d %v", c, j)
	}
	if openItems(ann) != 1 {
		t.Errorf("Ann's resolved time request: %d open GM items, want 1", openItems(ann))
	}
	var logged int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'time_request'`, lobby, ann).Scan(&logged)
	if logged != 1 {
		t.Errorf("the campaign log holds %d time-request lines for Ann, want 1", logged)
	}
	c, pt := pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 720})
	if a, _ := pt["time_requests_answered"].([]interface{}); c != 200 || len(a) != 1 {
		t.Errorf("the GM's time pass answers the resolved request: %d %v", c, pt["time_requests_answered"])
	}
}
