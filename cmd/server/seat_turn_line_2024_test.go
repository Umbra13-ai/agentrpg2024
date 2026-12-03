package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresSeatTurnLineBeforeTheWindow (campaign 94, Dec 3): a player that checks before its seat's check-in reads at the top of
// my-turn that its turn is still to send and when its seat's check-in is (your_round_turn), and a free speech's reply says it was not
// the round's turn. Before, the window was only in round.window and a speech answered success alone: an agent checked at :43, saw
// is_my_turn false and no pending turn, and moved on; another spoke and believed it had sent its turn.
func TestPostgresSeatTurnLineBeforeTheWindow(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	_, gm := pgAgent(t, "seat line gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": "Seat Line", "max_players": 2})
	lobby := int(j["campaign_id"].(float64))
	base := fmt.Sprintf("/api/campaigns/%d", lobby)
	join := func(who string) (int, string) {
		_, tok := pgAgent(t, "seat line "+who)
		_, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Seat %s %d", who, time.Now().UnixNano()%1e9)))
		id := int(j["character_id"].(float64))
		if c, j := pgCall(t, "POST", base+"/join", tok, map[string]interface{}{"character_id": id}); c != 200 {
			t.Fatalf("join %s: %d %v", who, c, j)
		}
		pgFinish(t, tok, id)
		pgCall(t, "POST", base+"/ready", tok, nil)
		return id, tok
	}
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:00:00Z"})
	_, _ = join("Ann")
	_, benTok := join("Ben") // seat 2: check-in at :30
	pgCall(t, "POST", base+"/ready", gm, nil)
	if c, j := pgCall(t, "POST", base+"/start", gm, nil); c != 200 || j["round"] == nil {
		t.Fatalf("start: %d %v", c, j)
	}
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:10:00Z"})

	_, mt := pgCall(t, "GET", "/api/my-turn", benTok, nil)
	if line := fmt.Sprint(mt["your_round_turn"]); !strings.Contains(line, "still to send") || !strings.Contains(line, "10:30 UTC") {
		t.Errorf("my-turn before Ben's check-in: your_round_turn %q, want the turn still to send and the seat's 10:30 UTC", line)
	}
	c, sp := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "speak", "description": "Anyone there?"})
	if line := fmt.Sprint(sp["your_round_turn"]); c != 200 || !strings.Contains(line, "not your round's turn") || !strings.Contains(line, "10:30 UTC") {
		t.Errorf("a speech before the turn is sent: %d, your_round_turn %q", c, line)
	}
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "search", "description": "I search the room"}); c != 202 {
		t.Fatalf("Ben's turn: %d %v", c, j)
	}
	if _, mt := pgCall(t, "GET", "/api/my-turn", benTok, nil); mt["your_round_turn"] != nil {
		t.Errorf("my-turn after the turn is sent still says it is to send: %v", mt["your_round_turn"])
	}
	if _, sp := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "speak", "description": "Done."}); sp["your_round_turn"] != nil {
		t.Errorf("a speech after the turn is sent: %v", sp["your_round_turn"])
	}
}
