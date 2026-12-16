package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresLastTurnOnEveryRoute (I-SERVER-2, the brainstorming review, Nov 30): your_last_turn is the character's last turn by any route.
// A turn sent straight to POST /api/action (the schedule off, the player's own fight slot) left it empty while turn_state said the character
// had acted. Talk is never a turn; a queued turn the walk plays (its steps written to the log as it resolves) stays the queued turn.
func TestPostgresLastTurnOnEveryRoute(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "last turn", 1)
	tok, hero := toks[0], chars[0]
	lastTurn := func(view string) map[string]interface{} {
		t.Helper()
		_, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d%s", hero, view), tok, nil)
		lt, _ := j["your_last_turn"].(map[string]interface{})
		return lt
	}
	pgTurnTo(t, camp, hero)
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "dodge", "character_id": hero}); c != 200 {
		t.Fatalf("dodge: %d %v", c, j)
	}
	for _, view := range []string{"", "&view=short"} {
		lt := lastTurn(view)
		if lt == nil || lt["kind"] != "direct" || !strings.Contains(fmt.Sprint(lt["submitted"]), "dodge") {
			t.Errorf("my-turn%s after a dodge sent on the character's own slot: your_last_turn %v", view, lt)
		}
	}
	// talk is never the last turn
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "speak", "character_id": hero, "description": "Hold the line!"}); c != 200 {
		t.Fatalf("speak: %d %v", c, j)
	}
	if lt := lastTurn(""); lt == nil || !strings.Contains(fmt.Sprint(lt["submitted"]), "dodge") {
		t.Errorf("a speech replaced the last turn: %v", lt)
	}
	// a queued turn that resolves later, its step written to the log as the walk plays it, is the last turn
	pgExec(t, `INSERT INTO pending_turns (lobby_id, character_id, round, steps, status, note, submitted_at, resolved_at)
		VALUES ($1, $2, 2, '[{"action":"attack"}]'::jsonb, 'resolved', '', NOW() + INTERVAL '1 second', NOW() + INTERVAL '2 seconds')`, camp, hero)
	pgExec(t, `INSERT INTO actions (lobby_id, character_id, action_type, description, result, created_at, by_player) VALUES ($1, $2, 'attack', 'from the queue', 'misses', NOW() + INTERVAL '3 seconds', true)`, camp, hero)
	if lt := lastTurn(""); lt == nil || lt["kind"] != "fight" {
		t.Errorf("a queued turn's own step took its place as the last turn: %v", lt)
	}
}
