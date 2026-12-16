package main

import (
	"fmt"
	"testing"
)

// TestPostgresFightEndClosesMonsterReductions: a drain on a fight's monster -1 ends with the fight, so the next fight's -1 (another
// creature) reads its own stat block's score (fix plan phase 4, step 37: D11); the fight's start clears what the last fight's monsters left.
func TestPostgresFightEndClosesMonsterReductions(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, mid := earlyRulesFixture(t, "Test Drain Ogre", nil)
	base := creatureAbilityScore(camp, mid, "str")
	key := ""
	for _, e := range combatEntries(camp) {
		if asInt(e["id"]) == mid {
			key = fmt.Sprint(e["monster_key"])
		}
	}
	if _, err := reduceAbility(camp, mid, "str", 3, "test drain"); err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if got := creatureAbilityScore(camp, mid, "str"); got != base-3 {
		t.Fatalf("after the drain: %d, want %d", got, base-3)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{}); c != 200 {
		t.Fatalf("combat/end: %d %v", c, j)
	}
	// the fight is cleared with it (what TestClearCombatInitiativeRemovesStaleTurnData checked on SQLite)
	var round, turnIndex int
	var turnOrder string
	var active bool
	db.QueryRow(`SELECT round_number, current_turn_index, turn_order, active FROM combat_state WHERE lobby_id = $1`, camp).Scan(&round, &turnIndex, &turnOrder, &active)
	if active || round != 0 || turnIndex != 0 || turnOrder != "[]" {
		t.Errorf("combat state after the end: active %v round %d turn %d order %s", active, round, turnIndex, turnOrder)
	}
	var open int
	db.QueryRow(`SELECT COUNT(*) FROM ability_reductions WHERE lobby_id = $1 AND creature_id < 0 AND ended_at IS NULL`, camp).Scan(&open)
	if open != 0 {
		t.Errorf("%d monster reductions left open after the fight's end", open)
	}
	// a new fight: its first monster is -1 again, and reads its stat block's score
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/start", camp), gm, map[string]interface{}{}); c != 200 {
		t.Fatalf("combat/start: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{{"name": "Second Of Its Kind", "monster_key": key, "initiative": 5}}}); c != 200 {
		t.Fatalf("combat/add: %d %v", c, j)
	}
	ids := monsterIDsByKeyOrName(camp, "Second Of Its Kind")
	if len(ids) == 0 {
		t.Fatalf("no second monster")
	}
	if got := creatureAbilityScore(camp, ids[0], "str"); got != base {
		t.Errorf("the next fight's monster %d reads Strength %d, want its stat block's %d", ids[0], got, base)
	}
}
