package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFormAttackPlan: a character's attacks in a form are read by the one Multiattack reader (readMultiattack), as a monster's are: the
// text's plan, a composition the description names with its counts (a part allowed, more refused), a choice the text leaves asked for, and
// one attack without a Multiattack (owner, Dec 1: the older reader made "two attacks, using Scratch or Longbow in any combination" two of
// the first attack and never read "It can replace one attack with a Bite attack").
func TestFormAttackPlan(t *testing.T) {
	names := func(rows []monsterActionRow) string {
		var out []string
		for _, r := range rows {
			out = append(out, strings.ToLower(stripUsage(r.Name)))
		}
		return strings.Join(out, ",")
	}
	cases := []struct {
		form, description, want, problem string
	}{
		{"brown-bear", "", "bite,claw", ""},
		{"werewolf", "", "", "leaves a choice"},
		{"werewolf", "two Scratch attacks", "scratch,scratch", ""},
		{"werewolf", "a Scratch, then it bites", "scratch,bite", ""},
		{"werewolf", "Scratch", "scratch", ""},
		{"werewolf", "three Scratch attacks", "", "Multiattack"},
		{"werewolf", "it bites and bites again", "", "replace only"},
		{"wolf", "", "bite", ""},
	}
	for _, c := range cases {
		if monsterMetaFor(c.form) == nil {
			t.Fatalf("no SRD stat block %q", c.form)
		}
		plan, problem := formAttackPlan(c.form, c.description)
		if c.problem != "" {
			if !strings.Contains(problem, c.problem) {
				t.Errorf("%s %q: want a refusal with %q, got %q (%s)", c.form, c.description, c.problem, problem, names(plan))
			}
			continue
		}
		if problem != "" || names(plan) != c.want {
			t.Errorf("%s %q: got %q %q, want %q", c.form, c.description, names(plan), problem, c.want)
		}
	}
}

// TestPostgresCharacterFormTakesItsStatBlock (owner, Dec 1: "whole stat block"): each kind of form through the readers the game asks. Every
// kind takes the stat block's Speed, senses, damage and condition immunities; Wild Shape keeps Intelligence, Wisdom, Charisma, proficiencies
// and type; Polymorph takes every score and the stat block's saves and keeps its type; a curse's creature takes its type too. Leaving the
// form gives every score back.
func TestPostgresCharacterFormTakesItsStatBlock(t *testing.T) {
	testPostgres(t)
	_, _, camp, hero, _ := earlyRulesFixture(t, "Test Form Reader", nil)
	pgExec(t, `UPDATE characters SET str = 8, dex = 12, con = 14, intl = 18, wis = 15, cha = 13, ac = 12, hp = 50, max_hp = 50, wild_shape_form = NULL, wild_shape_saved = NULL WHERE id = $1`, hero)
	own := map[string]int{"str": 8, "dex": 12, "con": 14, "int": 18, "wis": 15, "cha": 13}
	fire := map[string]int{"str": 10, "dex": 17, "con": 16, "int": 6, "wis": 10, "cha": 7}
	for _, c := range []struct {
		kind              formKind
		name, wantType    string
		mental, statSaves bool
	}{
		{formWildShape, "Wild Shape", "humanoid", false, false},
		{formPolymorph, "Polymorph", "humanoid", true, true},
		{formBecomes, "a curse's creature", "elemental", true, true},
	} {
		takeForm(hero, "fire-elemental", "equipment: merge", 0, c.kind)
		for k, v := range fire {
			want := v
			if !c.mental && (k == "int" || k == "wis" || k == "cha") {
				want = own[k]
			}
			if got := abilityScoreOf(hero, k); got != want {
				t.Errorf("%s: %s %d, want %d", c.name, k, got, want)
			}
		}
		if s, _, _ := saveModifier(camp, hero, "dex"); c.statSaves && s != 3 {
			t.Errorf("%s: the Dexterity save is the stat block's +3, got %+d", c.name, s)
		}
		if got := characterCreatureType(camp, hero); got != c.wantType {
			t.Errorf("%s: creature type %q, want %q", c.name, got, c.wantType)
		}
		if sp := characterBaseSpeed(hero, ""); sp != 50 {
			t.Errorf("%s: Speed %d, want the stat block's 50", c.name, sp)
		}
		if dv, _, _ := getCharacterVision(hero); dv != 60 {
			t.Errorf("%s: Darkvision %d, want the stat block's 60", c.name, dv)
		}
		if d, err := damageHP(hero, hpHit{Parts: []hpPart{{Amount: 9, Type: "fire"}}}); err != nil || d.Dealt != 0 {
			t.Errorf("%s: Fire damage on a form immune to it: dealt %d (%v)", c.name, d.Dealt, err)
		}
		if res := addCharacterCondition(hero, "poisoned"); res.Immune == "" {
			t.Errorf("%s: Poisoned on a form immune to it: %+v", c.name, res)
		}
		leaveWildShape(hero, "")
		for k, v := range own {
			if got := abilityScoreOf(hero, k); got != v {
				t.Errorf("%s: after the form, %s %d, want %d", c.name, k, got, v)
			}
		}
		if f, ok := characterForm(hero); ok {
			t.Errorf("%s: the form outlasted leaving it: %+v", c.name, f)
		}
	}
}

// TestNoOtherFormStatRead: a character's form is read through characterForm / characterFormStats (creature_form_2024.go), never by a join of
// the SRD table on the form's key, which misses a GM's compendium stat block.
func TestNoOtherFormStatRead(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "m.slug = c.wild_shape_form") {
			t.Errorf("%s joins the monsters table on a character's form: ask characterFormStats", f)
		}
	}
}
