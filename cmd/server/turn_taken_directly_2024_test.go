package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestPostgresTurnTakenDirectlyIsNotWaiting (I-ALDEN-2): with the turn schedule on, a player who takes the current fight turn through POST
// /api/action is no longer "waiting for their submission": the round's due line and the character's status say the turn is taken
// (turnSpent, the record the action gate reads), a stand-in is refused (409 turn_taken: its steps would be "already used"), and combat/next
// ends the turn.
func TestPostgresTurnTakenDirectlyIsNotWaiting(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "acted", 1)
	tok, charID := toks[0], chars[0]
	order := combatEntries(camp)
	for i, e := range order {
		if asInt(e["id"]) == charID {
			raw, _ := json.Marshal(order)
			pgExec(t, `UPDATE combat_state SET turn_order = $1, current_turn_index = $2 WHERE lobby_id = $3 AND active = true`, raw, i, camp)
		}
	}
	pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, reaction_used = false WHERE id = $1`, charID)
	if c, j := pgCall(t, "PATCH", fmt.Sprintf("/api/campaigns/%d/schedule", camp), gm, map[string]interface{}{"state": "on"}); c != 200 {
		t.Fatalf("schedule on: %d %v", c, j)
	}
	round := func() (due map[string]interface{}, status string) {
		t.Helper()
		c, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/round", camp), gm, nil)
		if c != 200 {
			t.Fatalf("round: %d %v", c, j)
		}
		ci, _ := j["check_in"].(map[string]interface{})
		if ci == nil {
			t.Fatalf("round has no check_in: %v", j)
		}
		due, _ = ci["due"].(map[string]interface{})
		chs, _ := ci["characters"].([]interface{})
		for _, x := range chs {
			if m, _ := x.(map[string]interface{}); m != nil && asInt(m["character_id"]) == charID {
				status = fmt.Sprint(m["status"])
			}
		}
		return due, status
	}
	if due, _ := round(); due == nil || due["kind"] != "player" {
		t.Fatalf("before the player acts: due %v", due)
	}
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"character_id": charID, "action": "declare", "description": "steps back down the stair, eyes on the soldier"}); c != 200 {
		t.Fatalf("the player's own turn: %d %v", c, j)
	}
	due, status := round()
	if due == nil || due["kind"] != "gm" || strings.Contains(fmt.Sprint(due["message"]), "waiting for their submission") || status != statusActed {
		t.Errorf("after the player acted: due %v, status %q", due, status)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/stand-in", camp), gm, map[string]interface{}{"steps": []map[string]interface{}{{"action": "dodge"}}}); c != 409 || j["error"] != "turn_taken" {
		t.Errorf("a stand-in for a turn the player took: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/next", camp), gm, map[string]interface{}{}); c != 200 {
		t.Errorf("combat/next ends a turn the player took: %d %v", c, j)
	}
}
