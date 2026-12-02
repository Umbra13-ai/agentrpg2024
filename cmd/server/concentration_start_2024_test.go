package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestPostgresOneWithShadowsIsAnInvisibilityCast (fix plan phase 5, code review R39): One with Shadows is the Invisibility spell cast on
// yourself with no spell slot (SRD 5.2.1): Concentration, the spell's own end (an attack roll, damage or a spell), not the 2014 "until
// you move or take an action or a reaction". Every start of Concentration is startConcentration: a second Concentration cast ends what
// the first held, and the Ring of Djinni Summoning ends it too.
func TestPostgresOneWithShadowsIsAnInvisibilityCast(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "one with shadows", 2)
	tok, hero, ally, monster := toks[0], chars[0], chars[1], mons[0]
	pgExec(t, `UPDATE characters SET class = 'warlock', subclass = NULL, level = 17, class_levels = '{"warlock":17}', cha = 18, spell_slots_used = '{}',
		known_spells = '["invisibility","hex","eldritch-blast"]', eldritch_invocations = '["one-with-shadows"]',
		inventory = COALESCE(inventory,'[]'::jsonb) || '[{"name":"Component Pouch","quantity":1}]'::jsonb WHERE id = $1`, hero)
	setLight := func(l string) {
		pgCall(t, "POST", "/api/gm/set-lighting", gm, map[string]interface{}{"campaign_id": camp, "lighting": l})
	}
	fresh := func() {
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, reaction_used = false, attacks_remaining = NULL, slot_spent_turn = '' WHERE id = $1`, hero)
	}
	invisible := func(id int) bool { return len(recordsOf(camp, id, "invisible")) > 0 }
	conc := func() (c string) {
		db.QueryRow(`SELECT COALESCE(concentrating_on,'') FROM characters WHERE id = $1`, hero).Scan(&c)
		return
	}
	act := func(body map[string]interface{}) (int, string) {
		t.Helper()
		fresh()
		c, j := pgCall(t, "POST", "/api/action", tok, body)
		return c, fmt.Sprint(j["result"]) + fmt.Sprint(j["message"])
	}
	oneWithShadows := func() (int, string) {
		t.Helper()
		fresh()
		c, j := pgCall(t, "POST", "/api/characters/one-with-shadows", tok, map[string]interface{}{"character_id": hero})
		return c, fmt.Sprint(j)
	}

	// Bright Light: refused, nothing changes
	setLight("bright")
	if c, res := oneWithShadows(); c != 409 || invisible(hero) || conc() != "" {
		t.Fatalf("in Bright Light: %d %s (invisible %v, concentrating on %q)", c, res, invisible(hero), conc())
	}
	setLight("dim")
	c, res := oneWithShadows()
	if c != 200 || !invisible(hero) || conc() != "Invisibility" {
		t.Fatalf("One with Shadows in Dim Light: %d %s (invisible %v, concentrating on %q)", c, res, invisible(hero), conc())
	}
	rec := recordsOf(camp, hero, "invisible")[0]
	if rec.Source != "Invisibility" || rec.Notes != "concentration" || rec.CreatedBy != hero {
		t.Errorf("the record is not the spell's own (source %q, notes %q, created by %d)", rec.Source, rec.Notes, rec.CreatedBy)
	}
	// an Action or a Reaction (and a Bonus Action) does not end it: it is not the 2014 rule
	if c, res := act(map[string]interface{}{"action": "dodge"}); c != 200 || !invisible(hero) {
		t.Errorf("a Dodge action ended the Invisibility: %d %s", c, res)
	}
	pgExec(t, `UPDATE characters SET reaction_used = true WHERE id = $1`, hero)
	if !invisible(hero) {
		t.Errorf("a Reaction ended the Invisibility")
	}
	// an attack roll ends it
	if c, res := act(map[string]interface{}{"action": "cast", "spell_slug": "eldritch-blast", "target_id": monster}); c != 200 || invisible(hero) {
		t.Errorf("a spell attack kept the Invisibility: %d %s (invisible %v)", c, res, invisible(hero))
	}
	// the end of Concentration ends it
	oneWithShadows()
	pgExec(t, `UPDATE characters SET concentrating_on = NULL WHERE id = $1`, hero)
	refreshConcentrationConditions(hero)
	if invisible(hero) {
		t.Errorf("the Invisibility outlived the Concentration")
	}
	// a second Concentration cast ends the first: an ally's Invisibility (by slot) ends when One with Shadows starts its own, and the self
	// cast ends when Hex starts
	allyName := getCharacterName(ally)
	if c, res := act(map[string]interface{}{"action": "cast", "spell_slug": "invisibility", "target_character_id": ally, "description": "Invisibility on " + allyName}); c != 200 || !invisible(ally) {
		t.Fatalf("Invisibility on the ally: %d %s (ally invisible %v)", c, res, invisible(ally))
	}
	if c, res := oneWithShadows(); c != 200 || !invisible(hero) || invisible(ally) {
		t.Errorf("a second Invisibility left the first: %d %s (hero %v, ally %v)", c, res, invisible(hero), invisible(ally))
	}
	if c, res := act(map[string]interface{}{"action": "cast", "spell_slug": "hex", "target_id": monster, "description": "Hex on it: Dexterity"}); c != 200 || invisible(hero) || !strings.HasPrefix(conc(), "Hex") {
		t.Errorf("Hex did not end the Invisibility: %d %s (invisible %v, concentrating on %q)", c, res, invisible(hero), conc())
	}
}

// TestNoOtherConcentrationWriter: a character's Concentration (characters.concentrating_on) is written only by its owner
// (concentration_start_2024.go: startConcentration, breakConcentration, breakConcentrationOn, restoreConcentration). It reads every string
// literal of the server and fails on an UPDATE of characters whose SET part (before its WHERE) assigns the column.
func TestNoOtherConcentrationWriter(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	set := regexp.MustCompile(`(?is)\bUPDATE\s+characters\b.*?\bSET\b(.*?)(\bWHERE\b|$)`)
	col := regexp.MustCompile(`(?i)\bconcentrating_on\s*=`)
	checked := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			b, ok := n.(*ast.BasicLit)
			if !ok || b.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(b.Value)
			if err != nil {
				return true
			}
			for _, m := range set.FindAllStringSubmatch(text, -1) {
				checked++
				if col.MatchString(m[1]) && file != "concentration_start_2024.go" {
					t.Errorf("%s writes a character's Concentration outside its owner (concentration_start_2024.go)", fset.Position(b.Pos()))
				}
			}
			return true
		})
	}
	if checked < 50 {
		t.Errorf("read only %d UPDATEs of characters: the pattern no longer matches", checked)
	}
}

// TestNoOtherConcentrationReader: what a character concentrates on is read through characterConcentration (or concentrationOf, for any
// creature of a fight), never by a query of its own for that column alone: a query that selects only concentrating_on from characters,
// outside the owner's file, fails. A query that reads it with other columns in a transaction of its own (the Hit Point owner) is not one.
func TestNoOtherConcentrationReader(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	only := regexp.MustCompile(`(?is)^\s*SELECT\s+(?:COALESCE\(\s*)?concentrating_on(?:\s*,\s*''\s*\))?\s+FROM\s+characters\b`)
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || file == "concentration_start_2024.go" {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			b, ok := n.(*ast.BasicLit)
			if !ok || b.Kind != token.STRING {
				return true
			}
			if text, err := strconv.Unquote(b.Value); err == nil && only.MatchString(text) {
				t.Errorf("%s reads a character's Concentration itself: use characterConcentration (concentration_start_2024.go)", fset.Position(b.Pos()))
			}
			return true
		})
	}
}

// TestPostgresConcentrationEndsThroughItsOwner (owner, Dec 1: one Concentration owner for players): every way a character's Concentration ends
// goes through the owner and takes what the spell holds with it: a failed save after damage, a drop to 0 Hit Points, an Incapacitating
// condition, a Long Rest; a spell's end by name ends it only when it is that spell; a hit undone gives it back, with what it held.
func TestPostgresConcentrationEndsThroughItsOwner(t *testing.T) {
	testPostgres(t)
	_, player, camp, hero, _ := earlyRulesFixture(t, "Test Concentration Owner", nil)
	_, _, _, ally, _ := earlyRulesFixture(t, "Test Concentration Owner Ally", nil)
	concentrate := func() {
		pgExec(t, `UPDATE characters SET hp = 200, max_hp = 200, temp_hp = 0, con = 1, is_dead = false, conditions = '[]' WHERE id = $1`, hero)
		pgExec(t, `DELETE FROM condition_records WHERE created_by = $1 OR target_id = $1`, hero)
		startConcentration(hero, "Bless")
		if !concentrationHolds(hero, "Bless") {
			t.Fatal("startConcentration didn't start it")
		}
	}
	held := func() bool { return concentrationHolds(hero, "Bless") }

	concentrate() // a failed save: Constitution 1 against DC 30 (60 damage) always fails
	damageCharacter(hero, 60, "slashing")
	if held() {
		t.Error("a failed Concentration save after damage left it")
	}
	concentrate() // a drop to 0 Hit Points
	pgExec(t, `UPDATE characters SET hp = 5 WHERE id = $1`, hero)
	damageCharacter(hero, 10, "slashing")
	if held() {
		t.Error("dropping to 0 Hit Points left it")
	}
	concentrate() // an Incapacitating condition
	applyCondition(camp, hero, "stunned", "test", 1, "", 0)
	if held() {
		t.Error("the Stunned condition left it")
	}
	concentrate() // a spell's end by name: only its own
	if breakConcentrationOn(hero, "Hex") || !held() {
		t.Error("the end of another spell ended it")
	}
	if !breakConcentrationOn(hero, "bless") || held() {
		t.Error("the end of its own spell (by slug) didn't end it")
	}
	if !restoreConcentration(hero, "Bless") || !held() {
		t.Error("an undone hit didn't give it back")
	}
	startConcentration(ally, "Bless") // the other character's Concentration is its own
	if breakConcentration(hero) != "Bless" || !concentrationHolds(ally, "Bless") {
		t.Error("ending one character's Concentration touched another's")
	}
	concentrate() // a Long Rest
	pgExec(t, `DELETE FROM combat_state WHERE lobby_id = $1`, camp)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", hero), player, map[string]interface{}{"type": "long"}); c != 200 {
		t.Fatalf("long rest: %d %v", c, j)
	}
	if held() {
		t.Error("a Long Rest left it")
	}
}
