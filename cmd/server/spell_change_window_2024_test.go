package main

import (
	"fmt"
	"testing"
)

// R12: the Long Rest's change of a prepared list is used by the first change that replaces a spell (the window closes; the next change
// waits for the next Long Rest), and a Wizard's cantrips go through the same owner (one replaced cantrip after a Long Rest, not at will).
func TestPostgresSpellListChangeIsUsedOnce(t *testing.T) {
	testPostgres(t)
	_, toks, _, chars, _ := pgFightWith(t, "spell window", 1)
	tok, id := toks[0], chars[0]
	prepare := func(spells ...string) int {
		c, _ := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/prepare", id), tok, map[string]interface{}{"spells": spells})
		return c
	}
	pgExec(t, `UPDATE characters SET class = 'cleric', subclass = NULL, level = 3, wis = 16, spell_swaps = 0, cantrip_swaps = 0, prepare_ready = false,
		known_spells = '[]'::jsonb, prepared_spells = '["guiding-bolt","cure-wounds"]'::jsonb WHERE id = $1`, id)
	if c := prepare("guiding-bolt", "healing-word"); c != 409 {
		t.Errorf("a Cleric's change before any Long Rest: %d", c)
	}
	grantSpellChangesOnLongRest(id, "cleric")
	if c := prepare("guiding-bolt", "healing-word"); c != 200 {
		t.Errorf("the first change after a Long Rest: %d", c)
	}
	if c := prepare("guiding-bolt", "bless"); c != 409 {
		t.Errorf("a second change after the same Long Rest: %d", c)
	}
	grantSpellChangesOnLongRest(id, "cleric")
	if c := prepare("guiding-bolt", "bless"); c != 200 {
		t.Errorf("a change after the next Long Rest: %d", c)
	}

	// a Wizard's cantrip: replaced once after a Long Rest, never at will
	pgExec(t, `UPDATE characters SET class = 'wizard', level = 5, intl = 16, spell_swaps = 0, cantrip_swaps = 0, prepare_ready = false,
		known_spells = '["fire-bolt","light","mage-hand","magic-missile"]'::jsonb, prepared_spells = '["magic-missile"]'::jsonb WHERE id = $1`, id)
	swap := func(out, in string) int {
		c, _ := pgCall(t, "PUT", fmt.Sprintf("/api/characters/%d/spells", id), tok, map[string]interface{}{"remove": []string{out}, "add": []string{in}})
		return c
	}
	if c := swap("fire-bolt", "ray-of-frost"); c != 409 {
		t.Errorf("a Wizard's cantrip swap in play, no Long Rest: %d", c)
	}
	grantSpellChangesOnLongRest(id, "wizard")
	if c := swap("fire-bolt", "ray-of-frost"); c != 200 {
		t.Errorf("a Wizard's cantrip swap after a Long Rest: %d", c)
	}
	if c := swap("light", "shocking-grasp"); c != 409 {
		t.Errorf("a second cantrip swap after the same Long Rest: %d", c)
	}
}
