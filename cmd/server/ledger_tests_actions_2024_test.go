package main

import (
	"strings"
	"testing"
)

// SRD-GL-LongJump-2, -3, -4 and SRD-GL-HighJump-2, -3: a Long Jump covers the Strength score in feet (half standing), a High Jump 3 +
// the Strength modifier (half standing); in a fight the feet come out of the movement left; landing in Difficult Terrain asks for a
// DC 10 Dexterity (Acrobatics) check.
func TestPostgresJumping(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "jumping", 1)
	hero := chars[0]
	pgTurnTo(t, camp, hero)
	set := func() {
		pgExec(t, `UPDATE characters SET str = 16, dex = 10, movement_remaining = 30 WHERE id = $1`, hero)
	}
	left := func() int {
		n := -1
		db.QueryRow(`SELECT movement_remaining FROM characters WHERE id = $1`, hero).Scan(&n)
		return n
	}
	for _, c := range []struct {
		desc, says string
		left       int
	}{
		{"long jump", "up to 16 feet", 14},
		{"standing long jump", "up to 8 feet", 22},
		{"high jump", "up to 6 feet", 24},
		{"standing high jump", "up to 3 feet", 27},
	} {
		set()
		out := jumpAction(hero, c.desc)
		if !strings.Contains(out.text, c.says) || left() != c.left {
			t.Errorf("%q (Str 16): %q, %d feet of movement left (want %d)", c.desc, out.text, left(), c.left)
		}
	}
	set()
	pgExec(t, `UPDATE characters SET movement_remaining = 10 WHERE id = $1`, hero)
	if out := jumpAction(hero, "long jump"); left() != 0 || !strings.Contains(out.text, "You jump 10 feet") {
		t.Errorf("a 16-foot jump with 10 feet of movement left: %q, %d left", out.text, left())
	}
	set()
	if out := jumpAction(hero, "long jump into difficult rubble"); !strings.Contains(out.text, "Dexterity (Acrobatics)") || !strings.Contains(out.text, "vs DC 10") {
		t.Errorf("a Long Jump into Difficult Terrain rolled no DC 10 Acrobatics check: %q", out.text)
	}
}

// SRD-GL-Burning-2: a burning creature can take an action to drop Prone and put the fire out.
func TestPostgresExtinguishBurning(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "extinguish", 1)
	hero := chars[0]
	pgTurnTo(t, camp, hero)
	startBurning(camp, hero, "test")
	if !isBurning(camp, hero) {
		t.Fatal("the hero isn't burning: the scenario cannot run")
	}
	out := extinguishSelf(hero)
	prone := false
	for _, r := range loadConditionRecords(camp, hero) {
		prone = prone || r.Condition == "prone"
	}
	if out.refused || isBurning(camp, hero) || !prone {
		t.Errorf("putting the fire out: %q, still burning %v, Prone %v", out.text, isBurning(camp, hero), prone)
	}
}

// SRD-GL-Exhaustion-7, SRD-GL-LongRest-10: finishing a Long Rest lowers the Exhaustion level by 1.
// SRD-GL-Dehydration-2: drinking less than half the water needed for a day gives 1 Exhaustion level.
func TestPostgresExhaustionRestAndThirst(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "exhrest", 1)
	hero := chars[0]
	setExhaustionLevel(hero, 2)
	if err := longRestConditions(hero); err != nil || exhaustionLevelOf(hero) != 1 {
		t.Errorf("a Long Rest at Exhaustion 2: level %d (err %v), want 1", exhaustionLevelOf(hero), err)
	}
	hungerThirstHazard(camp, hero, "dehydration", "enough", 0)
	if exhaustionLevelOf(hero) != 1 {
		t.Errorf("enough water: Exhaustion %d, want 1 unchanged", exhaustionLevelOf(hero))
	}
	hungerThirstHazard(camp, hero, "dehydration", "less than half", 0)
	if exhaustionLevelOf(hero) != 2 {
		t.Errorf("less than half the water: Exhaustion %d, want 2", exhaustionLevelOf(hero))
	}
}

// SRD-GL-Help-3, -4, -7: Assist an Ability Check gives the ally Advantage on its next check with the skill, used up by that check, and
// the benefit ends at the start of the helper's next turn.
func TestPostgresHelpedCheck(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "helpcheck", 2)
	helper, ally := chars[0], chars[1]
	check := func() checkRoll { return checkCtx{lobby: camp, who: ally, ability: "dex", skill: "stealth"}.roll() }
	addCombatEffect(camp, ally, helper, "assisted_check:stealth")
	if r := check(); r.Kind != "advantage" {
		t.Errorf("a helped Stealth check rolled %s", r.Kind)
	}
	if r := check(); r.Kind == "advantage" {
		t.Errorf("the Help wasn't used up: the next Stealth check rolled with Advantage too")
	}
	addCombatEffect(camp, ally, helper, "assisted_check:stealth")
	expireCombatEffectsOf(camp, helper) // the helper's next turn starts
	if r := check(); r.Kind == "advantage" {
		t.Errorf("the Help outlived the start of the helper's next turn")
	}
}

// SRD-GL-Attunement-2: a creature can be attuned to at most three magic items at a time (a level 13 Thief: four, Use Magic Device).
func TestPostgresAttunementLimit(t *testing.T) {
	testPostgres(t)
	_, _, _, chars, _ := pgFightWith(t, "attunemax", 1)
	hero := chars[0]
	pgExec(t, `UPDATE characters SET class = 'fighter', subclass = NULL, level = 13, attuned_items = '[]'::jsonb,
		inventory = '[{"name":"Ring A"},{"name":"Ring B"},{"name":"Ring C"},{"name":"Ring D"}]'::jsonb WHERE id = $1`, hero)
	for _, n := range []string{"Ring A", "Ring B", "Ring C"} {
		if _, _, err := attuneItem(hero, n, attunementMax(hero)); err != nil {
			t.Fatalf("attuning %s: %v", n, err)
		}
	}
	if _, _, err := attuneItem(hero, "Ring D", attunementMax(hero)); err == nil {
		t.Errorf("a fourth attunement was allowed")
	}
	pgExec(t, `UPDATE characters SET class = 'rogue', subclass = 'thief' WHERE id = $1`, hero)
	if attunementMax(hero) != 4 {
		t.Fatalf("a level 13 Thief's attunement limit: %d, want 4", attunementMax(hero))
	}
	if _, _, err := attuneItem(hero, "Ring D", attunementMax(hero)); err != nil {
		t.Errorf("a level 13 Thief's fourth attunement: %v", err)
	}
}
