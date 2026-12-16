package main

import (
	"fmt"
	"strings"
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

// TestPostgresACastThatNamesNoTargetIsRefused (consensus D2, Nov 30): a helping or lasting spell aimed at a creature of the caster's choosing
// that names no target is refused before anything is spent, on POST /api/action and when a queued turn is sent; the caster may name
// itself ("myself"). A spell of Range Self or an area is never refused for it.
func TestPostgresACastThatNamesNoTargetIsRefused(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "no target", 1)
	tok, caster := toks[0], chars[0]
	pgExec(t, `UPDATE characters SET class = 'cleric', subclass = NULL, level = 11, wis = 20, hp = max_hp, known_spells = '["bless","cure-wounds"]'::jsonb,
		prepared_spells = '["bless","cure-wounds"]'::jsonb, inventory = '[{"id":"i1","name":"Holy Symbol","type":"focus","spellcasting_focus":true}]'::jsonb WHERE id = $1`, caster)
	slots := func() (s string) {
		db.QueryRow(`SELECT COALESCE(spell_slots_used::text, '{}') FROM characters WHERE id = $1`, caster).Scan(&s)
		return
	}
	for _, slug := range []string{"bless", "cure-wounds"} {
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, slot_spent_turn = '', spell_slots_used = '{}'::jsonb, concentrating_on = NULL WHERE id = $1`, caster)
		pgTurnTo(t, camp, caster)
		before := slots()
		c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": slug, "slot_level": 1, "description": "I cast it"})
		// refused by the one target check before the cast runs (targetProblem, Dec 13: 400 target_required; it was the cast's own 409)
		if c != 400 || j["error"] != "target_required" || !strings.Contains(fmt.Sprint(j["message"]), "needs a target") || slots() != before {
			t.Errorf("%s naming no target: %d %v (slots %s -> %s)", slug, c, j, before, slots())
		}
		c, j = pgCall(t, "POST", "/api/pending-turn", tok, map[string]interface{}{"steps": []map[string]interface{}{{"action": "cast", "spell_slug": slug, "slot_level": 1}}})
		if c != 400 || !strings.Contains(fmt.Sprint(j["problems"]), "needs a target") {
			t.Errorf("a queued %s naming no target: %d %v", slug, c, j)
		}
	}
	pgExec(t, `UPDATE characters SET action_used = false, spell_slots_used = '{}'::jsonb, concentrating_on = NULL WHERE id = $1`, caster)
	pgExec(t, `DELETE FROM spell_effects WHERE lobby_id = $1`, camp)
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "bless", "slot_level": 1, "description": "I bless myself"}); c != 200 {
		t.Errorf("bless on myself: %d %v", c, j)
	} else if _, ok := buffEffect(camp, caster, "bless"); !ok {
		t.Errorf("bless on myself did not land on the caster: %v", j["result"])
	}
}

// TestSpellNeedsChosenTargetOverTheData: a spell of Range Self or an area never needs a chosen target (consensus D2).
func TestSpellNeedsChosenTargetOverTheData(t *testing.T) {
	for key, sp := range srdSpellsMemory {
		if (strings.HasPrefix(strings.ToLower(sp.Range), "self") || sp.AoEShape != "") && spellNeedsChosenTarget(sp, false) {
			t.Errorf("%s (range %q, area %q) would be refused for naming no target", key, sp.Range, sp.AoEShape)
		}
	}
}
