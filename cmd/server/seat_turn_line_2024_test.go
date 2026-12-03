package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresSeatTurnLineBeforeTheWindow (campaign 94, Dec 3): a player that checks before its seat's check-in reads at the top of
// my-turn that it has sent no turn, that a turn is optional (Matt: a player may do nothing in a round), and when its seat's check-in
// is (your_round_turn); a free speech's reply says it was not a turn. Before, the window was only in round.window and a speech answered success alone: an agent checked at :43, saw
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
	_, annTok := join("Ann")
	_, benTok := join("Ben") // seat 2: check-in at :30
	pgCall(t, "POST", base+"/ready", gm, nil)
	if c, j := pgCall(t, "POST", base+"/start", gm, nil); c != 200 || j["round"] == nil {
		t.Fatalf("start: %d %v", c, j)
	}
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:10:00Z"})

	_, mt := pgCall(t, "GET", "/api/my-turn", benTok, nil)
	if line := fmt.Sprint(mt["your_round_turn"]); !strings.Contains(line, "sent no turn") || !strings.Contains(line, "optional") || !strings.Contains(line, "10:30 UTC") {
		t.Errorf("my-turn before Ben's check-in: your_round_turn %q, want the turn still to send and the seat's 10:30 UTC", line)
	}
	c, sp := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "speak", "description": "Anyone there?"})
	if line := fmt.Sprint(sp["your_round_turn"]); c != 200 || !strings.Contains(line, "not a turn for the round") || !strings.Contains(line, "10:30 UTC") {
		t.Errorf("a speech before the turn is sent: %d, your_round_turn %q", c, line)
	}
	if _, short := pgCall(t, "GET", "/api/my-turn?view=short", benTok, nil); !strings.Contains(fmt.Sprint(short["your_round_turn"]), "10:30 UTC") {
		t.Errorf("the short view (the one players read) has no your_round_turn: %v", short["your_round_turn"])
	}
	if !strings.Contains(fmt.Sprint(mt["your_round_turn"]), `"pass"`) {
		t.Errorf("your_round_turn doesn't say how to sit the round out (pass): %v", mt["your_round_turn"])
	}
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "pass", "description": "Ann keeps watch."}); c != 202 {
		t.Fatalf("Ann passes the round: %d %v, want 202 (saved as her turn for the round)", c, j)
	}
	if _, mt := pgCall(t, "GET", "/api/my-turn", annTok, nil); mt["your_round_turn"] != nil {
		t.Errorf("a pass is Ann's turn for the round, yet my-turn says it is to send: %v", mt["your_round_turn"])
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

// TestPostgresPassIsSaidToTheTable (owner, Dec 3 2026): a player may choose to do nothing; a pass says so in the campaign log (the
// feed and recent_events every player and the GM read), so a quiet seat is not read as a stalled player. It spends nothing.
func TestPostgresPassIsSaidToTheTable(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "pass", 1)
	tok := toks[0]
	char := chars[0]
	c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"campaign_id": camp, "character_id": char, "action": "pass", "description": "I wait."})
	if c != 200 || j["success"] != true {
		t.Fatalf("pass: %d %v", c, j)
	}
	var result string
	db.QueryRow(`SELECT result FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'pass' ORDER BY id DESC LIMIT 1`, camp, char).Scan(&result)
	if !strings.Contains(result, "passes") || !strings.Contains(result, "I wait.") {
		t.Errorf("the campaign log for the pass: %q, want that the character passes, with its words", result)
	}
	if use, _ := turnSpent(db, char); use.Action || use.Bonus {
		t.Errorf("a pass spent the turn's action or Bonus Action: %+v", use)
	}
}
