package main

import (
	"encoding/json"
	"fmt"
	"testing"
)

// R4: the Action's state is turnUse's. An Attack action begun with Extra Attack counts as the turn's action from its first attack (the
// check-in reads the turn as taken, another action is refused until the attacks are done), and Action Surge gives a whole new Attack
// action (attacksPerAction attacks), at Fighter 5, 11 and 20.
func TestPostgresAttackActionStateHasOneOwner(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "actionstate", 1)
	tok, char, monster := toks[0], chars[0], mons[0]
	// the fighter's turn now
	var order []map[string]interface{}
	for _, e := range combatEntries(camp) {
		if asInt(e["id"]) == char {
			order = append([]map[string]interface{}{e}, order...)
		} else {
			order = append(order, e)
		}
	}
	raw, _ := json.Marshal(order)
	pgExec(t, `UPDATE combat_state SET turn_order = $1, current_turn_index = 0 WHERE lobby_id = $2 AND active = true`, raw, camp)
	act := func(body map[string]interface{}) (int, map[string]interface{}) {
		t.Helper()
		return pgCall(t, "POST", "/api/action", tok, body)
	}
	attack := map[string]interface{}{"action": "attack", "target_id": monster}
	for _, level := range []int{5, 11, 20} {
		per := map[int]int{5: 2, 11: 3, 20: 4}[level]
		pgExec(t, `UPDATE characters SET class = 'fighter', subclass = NULL, level = $2, class_levels = jsonb_build_object('fighter', $2::int), class_resources_used = '{}'::jsonb WHERE id = $1`, char, level)
		resetTurnFlags(char, 30)
		if got := attacksPerAction(char, "fighter", level); got != per {
			t.Fatalf("Fighter %d: %d attacks per Attack action, want %d", level, got, per)
		}
		// one attack: the turn is taken, and another action (Dodge) is refused while the Attack action's attacks are left
		if c, j := act(attack); c != 200 {
			t.Fatalf("Fighter %d first attack: %d %v", level, c, j)
		}
		if use, _ := turnSpent(db, char); !use.acted() {
			t.Errorf("Fighter %d after one attack: the turn reads as not taken (%+v)", level, use)
		}
		if c, j := act(map[string]interface{}{"action": "dodge"}); c != 409 {
			t.Errorf("Fighter %d: Dodge in the middle of the Attack action: %d %v", level, c, j)
		}
		for i := 2; i <= per; i++ {
			if c, j := act(attack); c != 200 {
				t.Fatalf("Fighter %d attack %d: %d %v", level, i, c, j)
			}
		}
		if c, _ := act(attack); c != 409 {
			t.Errorf("Fighter %d: an attack past the Attack action's %d", level, per)
		}
		// Action Surge: a whole new Attack action
		if c, j := act(map[string]interface{}{"action": "action_surge"}); c != 200 {
			t.Fatalf("Fighter %d Action Surge: %d %v", level, c, j)
		}
		for i := 1; i <= per; i++ {
			c, j := act(attack)
			if c != 200 {
				t.Fatalf("Fighter %d surged attack %d of %d: %d %v", level, i, per, c, j)
			}
			if res, _ := j["resources_remaining"].(map[string]interface{}); i < per && fmt.Sprint(res["attacks_remaining"]) != fmt.Sprint(per-i) {
				t.Errorf("Fighter %d surged attack %d: the reply says %v attacks left, want %d", level, i, res["attacks_remaining"], per-i)
			}
		}
		if c, _ := act(attack); c != 409 {
			t.Errorf("Fighter %d: an attack past the surged Attack action", level)
		}
	}
}
