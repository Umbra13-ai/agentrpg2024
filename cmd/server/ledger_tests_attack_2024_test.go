package main

import (
	"strings"
	"testing"

	"github.com/agentrpg/agentrpg/game"
)

// The attack table's condition rows (SRD 5.2.1 Rules Glossary): Advantage against a Petrified (Petrified-6), Restrained (Restrained-3),
// Stunned (Stunned-4) or Unconscious (Unconscious-5) target and a Prone target within 5 feet; Disadvantage against a Prone target more
// than 5 feet away (Prone-6), and for a Prone (Prone-4) or Restrained (Restrained-3) attacker.
func TestPostgresAttackTableConditionRows(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, mons := pgFightWith(t, "condrows", 1)
	hero, m := chars[0], mons[0]
	clear := func() {
		removeConditionsWhere(camp, m, func(conditionRecord) bool { return true })
		removeConditionsWhere(camp, hero, func(conditionRecord) bool { return true })
	}
	roll := func(near bool) game.AttackRoll {
		n := near
		return (&attackCtx{lobby: camp, attacker: hero, target: m, bonus: 5, melee: near, weapon: true, within5: &n}).gather()
	}
	joined := func(xs []string) string { return strings.Join(xs, "; ") }
	for _, c := range []struct {
		cond     string
		onTarget bool
		near     bool
		adv, dis string // a line the Advantage or Disadvantage list must hold ("" none)
	}{
		{"petrified", true, true, "the target is Petrified", ""},
		{"restrained", true, true, "the target is Restrained", ""},
		{"stunned", true, true, "the target is Stunned", ""},
		{"unconscious", true, true, "the target is Unconscious", ""},
		{"prone", true, true, "the target is Prone", ""},
		{"prone", true, false, "", "the target is Prone and more than 5 feet away"},
		{"prone", false, true, "", "the attacker is Prone"},
		{"restrained", false, true, "", "the attacker is Restrained"},
	} {
		clear()
		who := hero
		if c.onTarget {
			who = m
		}
		addCondition(camp, who, condAdd{Condition: c.cond, Source: "test", Force: true})
		a := roll(c.near)
		if c.adv != "" && !strings.Contains(joined(a.Advantage), c.adv) {
			t.Errorf("%s (target %v, within 5 ft %v): Advantage %q lacks %q", c.cond, c.onTarget, c.near, joined(a.Advantage), c.adv)
		}
		if c.dis != "" && !strings.Contains(joined(a.Disadvantage), c.dis) {
			t.Errorf("%s (target %v, within 5 ft %v): Disadvantage %q lacks %q", c.cond, c.onTarget, c.near, joined(a.Disadvantage), c.dis)
		}
		if c.cond == "prone" && c.onTarget && !c.near && strings.Contains(joined(a.Advantage), "Prone") {
			t.Errorf("a Prone target more than 5 feet away gave Advantage: %q", joined(a.Advantage))
		}
	}
	clear()
}

// SRD-GL-Petrified-5: a Petrified creature's Speed is 0, so it can't move.
func TestPostgresPetrifiedCantMove(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "petmove", 1)
	hero := chars[0]
	if !canMove(hero) {
		t.Fatal("the hero can't move before being Petrified: the scenario cannot run")
	}
	addCondition(camp, hero, condAdd{Condition: "petrified", Source: "test", Force: true})
	if canMove(hero) {
		t.Errorf("a Petrified character can move")
	}
}

// SRD-GL-Cover-3: only the most protective cover counts; a Half Cover effect and declared Three-Quarters Cover give +5, not +7.
func TestPostgresCoverDoesNotAdd(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "coverstack", 1)
	hero := chars[0]
	addCombatEffect(camp, hero, hero, "half_cover")
	if got := coverBonusOf(camp, hero); got != 2 {
		t.Fatalf("a Half Cover effect alone: +%d, want +2", got)
	}
	if err := setCover(camp, hero, "three_quarters"); err != nil {
		t.Fatal(err)
	}
	if got := coverBonusOf(camp, hero); got != 5 {
		t.Errorf("Three-Quarters Cover with a Half Cover effect: +%d, want +5", got)
	}
	setCover(camp, hero, "half")
	if got := coverBonusOf(camp, hero); got != 2 {
		t.Errorf("Half Cover twice: +%d, want +2", got)
	}
}

// SRD-GL-Size-2 (the Size and Space table): a creature controls 1 square (Tiny, Small, Medium), 2x2 (Large), 3x3 (Huge), 4x4 (Gargantuan).
func TestSizeSquares(t *testing.T) {
	for size, want := range map[string]int{"tiny": 1, "small": 1, "medium": 1, "large": 2, "huge": 3, "gargantuan": 4, "Large": 2} {
		if got := sizeSquares(size); got != want {
			t.Errorf("%s: %d squares, want %d", size, got, want)
		}
	}
}

// SRD-GL-DifficultTerrain-3: a space that is Difficult Terrain twice over (rubble and a creature's space) still costs 1 extra foot per foot.
func TestDifficultTerrainDoesNotStack(t *testing.T) {
	m := encounterMap{Grid: []string{"..~.", "...."}, Tokens: []mapToken{{ID: 1, Position: mapSquare{0, 0}, Size: 1}, {ID: -2, Position: mapSquare{2, 0}, Size: 1}}}
	actor := m.Tokens[0]
	actor.Passable = map[int]bool{-2: true}
	if c, ok := m.stepCost(actor, mapSquare{1, 0}, mapSquare{2, 0}, false); !ok || c != 2*battleMapStepFeet {
		t.Errorf("into rubble with a creature in it: %d feet (ok %v), want %d", c, ok, 2*battleMapStepFeet)
	}
	if c, _ := m.stepCost(actor, mapSquare{0, 1}, mapSquare{1, 1}, false); c != battleMapStepFeet {
		t.Errorf("open ground: %d feet, want %d", c, battleMapStepFeet)
	}
}

// SRD-GL-ArmorClass-4: a creature with two ways to set its base AC uses the better one, never both (a Barbarian with Draconic
// Resilience: 10 + Constitution 3 against 10 + Charisma 2 is 13, not 15).
func TestPostgresOneBaseArmorClass(t *testing.T) {
	testPostgres(t)
	_, _, _, chars, _ := pgFightWith(t, "acbase", 1)
	hero := chars[0]
	pgExec(t, `UPDATE characters SET class = 'barbarian', con = 16, wis = 10, cha = 14, equipped_shield = false WHERE id = $1`, hero)
	if got := naturalACBaseFor(hero, "draconic", 3); got != 13 {
		t.Errorf("Barbarian Con 16 with Draconic Resilience Cha 14: base %d, want 13", got)
	}
	pgExec(t, `UPDATE characters SET cha = 20 WHERE id = $1`, hero)
	if got := naturalACBaseFor(hero, "draconic", 3); got != 15 {
		t.Errorf("Barbarian Con 16 with Draconic Resilience Cha 20: base %d, want 15", got)
	}
}

// SRD-GL-ImprovisedWeapons-4, -5, -6: an improvised weapon deals 1d4 (Bludgeoning unless its shape says otherwise), a thrown one has a
// normal range of 20 feet and a long range of 60, and no Proficiency Bonus is added to its attack roll.
func TestImprovisedWeapons(t *testing.T) {
	for _, c := range []struct{ desc, dtype string }{
		{"I smash him with a chair", "bludgeoning"},
		{"I slash with a broken bottle shard", "slashing"},
		{"I jab with a pitchfork", "piercing"},
	} {
		w, ok := improvisedWeapon(c.desc, "", SRDWeapon{}, false)
		if !ok || w.Damage != "1d4" || w.DamageType != c.dtype {
			t.Errorf("%q: %+v (ok %v), want 1d4 %s", c.desc, w, ok, c.dtype)
		}
	}
	w, ok := improvisedWeapon("I throw a chair at it", "", SRDWeapon{}, false)
	if !ok {
		t.Fatal("a thrown chair isn't improvised")
	}
	if _, normal, long := weaponReach(w, true, true); normal != 20 || long != 60 {
		t.Errorf("a thrown improvised weapon: range %d/%d, want 20/60", normal, long)
	}
	mods := weaponAttackMods(weaponUse{class: "fighter", level: 5, str: 16, dex: 10, profs: "simple, martial", weapon: w, hasWeapon: true, improvised: true, key: "improvised"})
	if mods.Proficient || mods.Attack != 3 {
		t.Errorf("an improvised weapon's attack: +%d, proficient %v; want +3 (Strength only)", mods.Attack, mods.Proficient)
	}
}

// SRD-GL-UnarmedStrike-5: an Unarmed Strike's attack adds the Strength modifier and the Proficiency Bonus (everyone is proficient).
// -12: a grapple or shove target can be at most one size larger than the attacker.
func TestUnarmedStrikeBonusAndGrabSize(t *testing.T) {
	mods := weaponAttackMods(weaponUse{class: "fighter", level: 5, str: 16, dex: 14})
	if !mods.Proficient || mods.Attack != 6 {
		t.Errorf("a level 5 Fighter's Unarmed Strike (Str 16): +%d, proficient %v; want +6", mods.Attack, mods.Proficient)
	}
	for _, c := range []struct {
		a, t string
		big  bool
	}{{"medium", "large", false}, {"medium", "huge", true}, {"small", "medium", false}, {"small", "large", true}, {"small", "huge", true}, {"large", "huge", false}, {"tiny", "medium", true}} {
		if got := tooBigToGrab(c.a, c.t); got != c.big {
			t.Errorf("a %s creature grabbing a %s one: too big %v, want %v", c.a, c.t, got, c.big)
		}
	}
}
