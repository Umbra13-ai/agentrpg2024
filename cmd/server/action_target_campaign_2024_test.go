package main

import (
	"fmt"
	"testing"
)

// TestPostgresActionTargetsStayInTheCampaign (code review, Nov 29): every field of POST /api/action that names a character, the
// "target" name-or-id included, is checked against the actor's campaign before anything runs: another campaign's character is
// 404 character_not_found and nothing changes on it. "target" was turned into an id after the campaign check, so a numeric
// "target" healed, damaged or aimed at a character of any campaign.
func TestPostgresActionTargetsStayInTheCampaign(t *testing.T) {
	testPostgres(t)
	_, toksA, _, charsA, _ := pgFightWith(t, "xcamp a", 1)
	_, _, _, charsB, _ := pgFightWith(t, "xcamp b", 1)
	tok, actor, foreign := toksA[0], charsA[0], charsB[0]
	pgExec(t, `UPDATE characters SET class = 'cleric', level = 5, wis = 16, known_spells = '["cure-wounds","guiding-bolt"]',
		prepared_spells = '["cure-wounds","guiding-bolt"]', inventory = COALESCE(inventory,'[]'::jsonb) || '[{"name":"Holy Symbol","quantity":1}]'::jsonb,
		equipped_main_hand = NULL, equipped_off_hand = NULL WHERE id = $1`, actor)
	pgExec(t, `UPDATE characters SET hp = 5 WHERE id = $1`, foreign)
	hpOf := func(id int) int {
		var hp int
		db.QueryRow(`SELECT hp FROM characters WHERE id = $1`, id).Scan(&hp)
		return hp
	}
	actions := []map[string]interface{}{
		{"action": "cast", "spell_slug": "cure-wounds", "description": "I heal them"},
		{"action": "cast", "spell_slug": "guiding-bolt", "description": "I strike them"},
		{"action": "attack", "description": "I attack them"},
		{"action": "help", "description": "I help them"},
	}
	selectors := []map[string]interface{}{
		{"target": fmt.Sprint(foreign)},
		{"target_id": foreign},
		{"target_ids": []int{foreign}},
		{"target_character_id": foreign},
	}
	for _, a := range actions {
		for _, sel := range selectors {
			pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL WHERE id = $1`, actor)
			body := map[string]interface{}{"character_id": actor}
			for k, v := range a {
				body[k] = v
			}
			for k, v := range sel {
				body[k] = v
			}
			c, j := pgCall(t, "POST", "/api/action", tok, body)
			// an id field is checked against the campaign (404); a "target" is read by campaignCreature, which knows no creature of
			// another campaign (400 target_not_found): either way nothing runs
			if _, byName := sel["target"]; (byName && (c != 400 || j["error"] != "target_not_found")) || (!byName && (c != 404 || j["error"] != "character_not_found")) {
				t.Errorf("%v %v at another campaign's character: %d %v", a["action"], sel, c, j)
			}
			if hp := hpOf(foreign); hp != 5 {
				t.Fatalf("%v %v changed the other campaign's character: hp %d", a["action"], sel, hp)
			}
		}
	}
	// the same "target" naming the actor's own campaign still works
	pgExec(t, `UPDATE characters SET action_used = false, hp = 1 WHERE id = $1`, actor)
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"character_id": actor, "action": "cast", "spell_slug": "cure-wounds",
		"target": fmt.Sprint(actor), "description": "I heal myself"}); c != 200 || hpOf(actor) <= 1 {
		t.Errorf("cure wounds at a character of its own campaign by \"target\": %d %v (hp %d)", c, j, hpOf(actor))
	}
}
