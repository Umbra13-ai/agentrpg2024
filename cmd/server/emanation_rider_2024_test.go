package main

import (
	"fmt"
	"strings"
	"testing"
)

// A spell whose Emanation adds damage to its caster's hits (Conjure Minor Elementals; emanation_rider_2024.go): the cast records the slot's
// dice and the type it named; a hit on a creature within the Emanation on the battle map adds it, of the type the attack's words name, else the
// cast's; a creature outside it gets none.
func TestPostgresEmanationRiderOnHits(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "emanation", 1)
	tok, char, near, far := toks[0], chars[0], mons[0], mons[1]
	pgExec(t, `UPDATE characters SET class = 'druid', subclass = NULL, level = 7, wis = 16,
		known_spells = '[]'::jsonb, prepared_spells = '["conjure-minor-elementals"]'::jsonb, spell_slots_used = '{}'::jsonb,
		inventory = COALESCE(inventory,'[]'::jsonb) || '[{"name":"Druidic Focus","quantity":1},{"name":"Sling","quantity":1},{"name":"Sling Bullets","quantity":40}]'::jsonb,
		equipped_main_hand = 'Sling', equipped_off_hand = NULL WHERE id = $1`, char)
	path := fmt.Sprintf("/api/campaigns/%d/battle-map", camp)
	_, state := pgCall(t, "GET", path, gm, nil)
	tokens := []mapToken{{ID: char, Name: "Caster", Position: mapSquare{0, 0}, Size: 1},
		{ID: near, Name: creatureName(camp, near), Position: mapSquare{2, 0}, Size: 1},
		{ID: far, Name: creatureName(camp, far), Position: mapSquare{8, 0}, Size: 1}}
	body := map[string]interface{}{"map": encounterMap{Grid: []string{strings.Repeat(".", 30)}, Tokens: tokens}, "forced_movement": true}
	if rev, ok := state["revision"].(string); ok {
		body["confirmation"] = rev
	}
	if c, j := pgCall(t, "PUT", path, gm, body); c != 200 {
		t.Fatalf("put map: %d %v", c, j)
	}
	newTurn := func() {
		pgExec(t, `UPDATE combat_state SET round_number = round_number + 1 WHERE lobby_id = $1 AND active = true`, camp)
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL, slot_spent_turn = '' WHERE id = $1`, char)
		pgTurnTo(t, camp, char)
	}

	newTurn()
	c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "conjure-minor-elementals", "slot_level": 4, "description": "spirits of fire"})
	if res := fmt.Sprint(j["result"]); c != 200 || !strings.Contains(res, "within 15 feet") || !strings.Contains(res, "2d8") || !strings.Contains(res, "else fire") {
		t.Fatalf("the cast: %d %v", c, j)
	}

	hit := func(target int, words string) string {
		t.Helper()
		last := ""
		for try := 0; try < 8; try++ {
			newTurn()
			c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "target_id": target, "description": words})
			if c >= 500 {
				t.Fatalf("attack: %d %v", c, j)
			}
			if res := fmt.Sprint(j["result"]); strings.Contains(res, "HIT") {
				return res
			}
			last = fmt.Sprint(c, j)
		}
		t.Fatalf("no hit in 8 attacks on %d %q: %s", target, words, last)
		return ""
	}
	has := func(res, dtype string) bool {
		return strings.Contains(res, "spell's Emanation, 2d8 "+dtype) || strings.Contains(res, "spell's Emanation, 4d8 "+dtype)
	}
	if res := hit(near, "I punch it"); !has(res, "fire") {
		t.Errorf("a hit within the Emanation, no type named: the cast's fire: %q", res)
	}
	if res := hit(near, "a cold punch"); !has(res, "cold") {
		t.Errorf("a hit within the Emanation naming cold: %q", res)
	}
	if res := hit(far, "a cold punch"); strings.Contains(res, "Emanation") {
		t.Errorf("a hit 40 feet away got the Emanation's damage: %q", res)
	}
}
