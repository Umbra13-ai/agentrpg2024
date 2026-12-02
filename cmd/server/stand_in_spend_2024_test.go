package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresStandInSpendsNothingByDefault (consensus D5, Nov 30): the GM's stand-in spends none of the character's limited resources
// unless its player set a standing exception: a stand-in's spell slot is refused and nothing is spent; within an exception it is spent,
// counted against the cap and logged; past the cap it is refused again. The player's own cast is never touched.
func TestPostgresStandInSpendsNothingByDefault(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "stand-in spend", 1)
	tok, hero := toks[0], chars[0]
	pgExec(t, `UPDATE characters SET class = 'cleric', subclass = NULL, level = 5, wis = 18, hp = max_hp - 5, known_spells = '["cure-wounds"]'::jsonb,
		prepared_spells = '["cure-wounds"]'::jsonb, inventory = '[{"id":"i1","name":"Holy Symbol","type":"focus","spellcasting_focus":true}]'::jsonb WHERE id = $1`, hero)
	slots := func() (s string) {
		db.QueryRow(`SELECT COALESCE(spell_slots_used::text, '{}') FROM characters WHERE id = $1`, hero).Scan(&s)
		return
	}
	standIn := func() (int, map[string]interface{}) {
		t.Helper()
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, slot_spent_turn = '', concentrating_on = NULL WHERE id = $1`, hero)
		pgTurnTo(t, camp, hero)
		return pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/stand-in", camp), gm, map[string]interface{}{
			"steps": []map[string]interface{}{{"action": "cast", "spell_slug": "cure-wounds", "slot_level": 1, "description": "heals myself"}}})
	}
	pgExec(t, `UPDATE characters SET spell_slots_used = '{}'::jsonb WHERE id = $1`, hero)
	c, j := standIn()
	if c == 200 || !strings.Contains(fmt.Sprint(j), "stand-in spends none") || slots() != "{}" {
		t.Fatalf("a stand-in's slot with no exception: %d %v (slots %s)", c, j, slots())
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/stand-in-exceptions", hero), tok, map[string]interface{}{
		"resource": "spell_slot", "detail": "1", "trigger": "I am below half my Hit Points", "cap": 1, "expires_in_hours": 24}); c != 200 {
		t.Fatalf("set an exception: %d %v", c, j)
	}
	if c, j := standIn(); c != 200 || slots() == "{}" {
		t.Errorf("a stand-in's slot within the exception: %d %v (slots %s)", c, j, slots())
	}
	var used, logged int
	db.QueryRow(`SELECT used FROM stand_in_exceptions WHERE character_id = $1`, hero).Scan(&used)
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE character_id = $1 AND action_type = 'stand_in_spend'`, hero).Scan(&logged)
	if used != 1 || logged != 1 {
		t.Errorf("the exception's use: used %d, logged %d", used, logged)
	}
	was := slots()
	if c, j := standIn(); c == 200 || slots() != was {
		t.Errorf("past the cap: %d %v (slots %s -> %s)", c, j, was, slots())
	}
	// the player's own cast spends as always
	pgExec(t, `UPDATE characters SET action_used = false, slot_spent_turn = '', spell_slots_used = '{}'::jsonb WHERE id = $1`, hero)
	pgTurnTo(t, camp, hero)
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "cure-wounds", "slot_level": 1, "description": "on myself"}); c != 200 || slots() == "{}" {
		t.Errorf("the player's own cast: %d %v (slots %s)", c, j, slots())
	}
}

// TestStandInUsesTheNarrowestException (code review N12): a level 1 slot spend uses the "up to level 1" exception before the "any slot" one,
// so a later level 2 spend still finds the broad exception; an item named is used before "any item".
func TestStandInUsesTheNarrowestException(t *testing.T) {
	live := []standInException{
		{id: 1, left: 1, resource: "spell_slot", detail: "", trigger: "any slot"},
		{id: 2, left: 1, resource: "spell_slot", detail: "1", trigger: "up to level 1"},
	}
	use, _, short := allocateStandInSpends(live, []standInSpend{{"spell_slot", "1", 1}})
	if short != nil || use[2] != 1 || use[1] != 0 {
		t.Fatalf("a level 1 spend used %v (short %v), want the level 1 exception", use, short)
	}
	use, _, short = allocateStandInSpends(live, []standInSpend{{"spell_slot", "2", 1}})
	if short != nil || use[1] != 1 {
		t.Errorf("a level 2 spend after it: used %v, short %v; the any-slot exception should still be left", use, short)
	}
	items := []standInException{
		{id: 3, left: 1, resource: "item", detail: "", trigger: "any item"},
		{id: 4, left: 1, resource: "item", detail: "Potion of Healing", trigger: "a potion"},
	}
	if use, _, _ := allocateStandInSpends(items, []standInSpend{{"item", "Potion of Healing", 1}}); use[4] != 1 || use[3] != 0 {
		t.Errorf("a potion spend used %v, want the potion's own exception", use)
	}
	if _, _, short := allocateStandInSpends(items[:0], []standInSpend{{"item", "Potion of Healing", 1}}); short == nil {
		t.Error("a spend with no exception was covered")
	}
}
