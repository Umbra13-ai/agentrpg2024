package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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

// TestNoOtherConcentrationStart: a character's Concentration is started only by startConcentration (concentration_start_2024.go), which
// ends what the earlier one held. Writing the column to a spell or an item anywhere else is refused here; an end (NULL or ”) is not a
// start, and reactions_2024.go puts back the Concentration a refused reaction cast had before it.
func TestNoOtherConcentrationStart(t *testing.T) {
	start := regexp.MustCompile(`concentrating_on\s*=\s*(\$\d|'[^']+')`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "concentration_start_2024.go" || f == "reactions_2024.go" {
			continue
		}
		src, _ := os.ReadFile(f)
		for i, line := range strings.Split(string(src), "\n") {
			if !strings.Contains(line, "SET") && !strings.Contains(line, "UPDATE") {
				continue
			}
			if start.MatchString(line) && !strings.Contains(line, "WHERE concentrating_on") && !strings.Contains(line, "AND concentrating_on") {
				t.Errorf("%s:%d writes Concentration without startConcentration: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}
