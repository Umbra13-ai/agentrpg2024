package main

import (
	"fmt"
	"testing"
)

// TestPostgresEverySpellReadsEveryTargetField (I-SERVER-1, the brainstorming review of the player guide, Nov 30): a cast aimed at an ally
// lands on that ally whichever of the request's character fields names it (target_id, target_ids, target_character_id), for every spell
// family: a heal (spellAllyAim) and a lasting spell (lastingSpellTargets). A Bless sent with target_character_id landed on its caster.
func TestPostgresEverySpellReadsEveryTargetField(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "castfields", 2)
	tok, caster, ally := toks[0], chars[0], chars[1]
	spells := `["bless","shield-of-faith","cure-wounds"]`
	pgExec(t, `UPDATE characters SET class = 'cleric', subclass = NULL, level = 11, wis = 20, hp = max_hp, known_spells = $2::jsonb, prepared_spells = $2::jsonb,
		inventory = '[{"id":"i1","name":"Holy Symbol","type":"focus","spellcasting_focus":true}]'::jsonb WHERE id = $1`, caster, spells)
	fields := map[string]func() interface{}{
		"target_id":           func() interface{} { return ally },
		"target_ids":          func() interface{} { return []int{ally} },
		"target_character_id": func() interface{} { return ally },
	}
	hp := func(id int) (n int) {
		db.QueryRow(`SELECT hp FROM characters WHERE id = $1`, id).Scan(&n)
		return
	}
	for field, value := range fields {
		for _, sp := range []struct{ slug, kind string }{{"bless", "bless"}, {"shield-of-faith", "shield_of_faith"}, {"cure-wounds", ""}} {
			pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL, slot_spent_turn = '', spell_slots_used = '{}'::jsonb,
				concentrating_on = NULL WHERE id = $1`, caster)
			pgExec(t, `UPDATE characters SET hp = GREATEST(1, max_hp - 20) WHERE id = $1`, ally)
			pgExec(t, `DELETE FROM spell_effects WHERE lobby_id = $1`, camp)
			pgTurnTo(t, camp, caster)
			before := hp(ally)
			body := map[string]interface{}{"action": "cast", "spell_slug": sp.slug, "slot_level": 1, "description": "I cast it", field: value()}
			c, j := pgCall(t, "POST", "/api/action", tok, body)
			if c != 200 {
				t.Errorf("%s with %s: %d %v", sp.slug, field, c, j)
				continue
			}
			res := fmt.Sprint(j["result"])
			if sp.kind == "" {
				if hp(ally) <= before {
					t.Errorf("%s with %s did not heal the ally (%d -> %d): %s", sp.slug, field, before, hp(ally), res)
				}
				continue
			}
			if _, ok := buffEffect(camp, ally, sp.kind); !ok {
				t.Errorf("%s with %s did not land on the ally: %s", sp.slug, field, res)
			}
			if _, ok := buffEffect(camp, caster, sp.kind); ok {
				t.Errorf("%s with %s landed on the caster: %s", sp.slug, field, res)
			}
		}
	}
}
