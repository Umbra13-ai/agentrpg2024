package main

import (
	"fmt"
	"testing"
)

// TestPostgresNarrateAdvanceRefusedRecordsNothing (owner, Dec 13): with the turn schedule, a narration with advance_turn on a player's
// turn the schedule won't end yet is refused before anything is recorded. The schedule's check ran only after the narration was saved,
// so its refusal ("Nothing was changed.") left the narration in the story, and a retry saved it again.
func TestPostgresNarrateAdvanceRefusedRecordsNothing(t *testing.T) {
	testPostgres(t)
	gm, _, camp, hero, _ := earlyRulesFixture(t, "Test Stinger", []srdMonsterEntry{{Name: "Sting", Text: "Melee Attack Roll: +4, reach 5 ft. Hit: 2 (1d4) Piercing damage."}})
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	pgExec(t, `UPDATE combat_state SET current_turn_index = (SELECT i - 1 FROM jsonb_array_elements(turn_order) WITH ORDINALITY AS e(v, i) WHERE (v->>'id')::int = $2) WHERE lobby_id = $1`, camp, hero)
	if !yourTurn(camp, hero) {
		t.Fatal("the hero's turn was not set")
	}
	pgCall(t, "PATCH", cp+"/schedule", gm, map[string]interface{}{"state": "on"})
	narrations := func() int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'narration'`, camp).Scan(&n)
		return n
	}
	before := narrations()
	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The stinger circles, waiting.", "advance_turn": true})
	if c != 409 || j["error"] != "stand_in_too_early" || j["narration_recorded"] != false {
		t.Fatalf("advance_turn on a turn the schedule won't end: %d %v, want 409 stand_in_too_early, narration_recorded false", c, j)
	}
	if narrations() != before {
		t.Errorf("the refused narration was recorded")
	}
	if !yourTurn(camp, hero) {
		t.Errorf("the turn moved on")
	}
}
