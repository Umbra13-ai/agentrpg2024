package main

import (
	"fmt"
	"strings"
	"testing"
)

// Fiendish Resilience (SRD 5.2.1): "Choose one damage type, other than Force, whenever you finish a Short or Long Rest." The choice opens with
// a rest that gives its benefits and closes when the character next acts in the game or makes it (owner, Dec 1).
func TestPostgresFiendishResilienceAfterARest(t *testing.T) {
	testPostgres(t)
	_, player, _, hero, _ := earlyRulesFixture(t, "Test Rest Choice Imp", nil)
	pgExec(t, `UPDATE characters SET class='Warlock', subclass='fiend', level=10, fiendish_resilience=NULL, rest_choices_open='[]' WHERE id=$1`, hero)
	choose := func(dtype string) (int, map[string]interface{}) {
		return pgCall(t, "POST", "/api/characters/fiendish-resilience", player, map[string]interface{}{"character_id": hero, "damage_type": dtype})
	}
	resists := func() (s string) {
		db.QueryRow(`SELECT COALESCE(fiendish_resilience,'') FROM characters WHERE id=$1`, hero).Scan(&s)
		return
	}
	rest := func(path string) map[string]interface{} {
		t.Helper()
		c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/%s", hero, path), player, map[string]interface{}{})
		if c != 200 {
			t.Fatalf("%s: %d %v", path, c, j)
		}
		return j
	}
	if c, j := choose("fire"); c != 409 || j["error"] != "not_after_rest" || resists() != "" {
		t.Errorf("before any rest: %d %v", c, j)
	}
	if j := rest("short-rest"); !strings.Contains(fmt.Sprint(j["rest_choices"]), "Fiendish Resilience") {
		t.Errorf("the Short Rest's reply should name the choice: %v", j)
	}
	if v := fiendishResilienceView(hero); v["can_choose_now"] != true {
		t.Errorf("the view after a rest: %v", v)
	}
	if c, j := choose("force"); c != 400 || resists() != "" {
		t.Errorf("Force can't be chosen: %d %v", c, j)
	}
	if c, j := choose("radiant"); c != 200 || resists() != "radiant" {
		t.Errorf("Radiant right after the rest: %d %v", c, j)
	}
	if c, j := choose("cold"); c != 409 || resists() != "radiant" {
		t.Errorf("a second choice from the same rest: %d %v", c, j)
	}
	// a Long Rest opens it too; acting in the game closes it
	if j := rest("rest"); !strings.Contains(fmt.Sprint(j["rest_choices"]), "Fiendish Resilience") {
		t.Errorf("the Long Rest's reply should name the choice: %v", j)
	}
	closeRestWindows(hero) // what resolveAction does for every game action that isn't talk
	if c, j := choose("cold"); c != 409 || resists() != "radiant" {
		t.Errorf("after acting: %d %v", c, j)
	}
	// a character without the feature
	pgExec(t, `UPDATE characters SET subclass='archfey' WHERE id=$1`, hero)
	if c, j := choose("cold"); c != 400 || j["error"] != "no_fiendish_resilience" {
		t.Errorf("an Archfey Warlock: %d %v", c, j)
	}
}

// Every rest choice a feature's data names has its words (what to send) and is opened by the rests.
func TestRestChoicesHaveTheirWords(t *testing.T) {
	for _, class := range []string{"barbarian", "bard", "cleric", "druid", "fighter", "monk", "paladin", "ranger", "rogue", "sorcerer", "warlock", "wizard"} {
		for _, sub := range []string{"", "fiend", "archfey", "great-old-one", "celestial"} {
			for _, c := range restChoicesOf(class, sub, 20) {
				if restChoiceWords[c] == "" {
					t.Errorf("%s %s: the rest choice %q has no words", class, sub, c)
				}
			}
		}
	}
	if got := restChoicesOf("warlock", "fiend", 10); len(got) != 1 || got[0] != restChoiceFiendish {
		t.Errorf("a Fiend Warlock 10's rest choices: %v", got)
	}
	if got := restChoicesOf("warlock", "fiend", 9); len(got) != 0 {
		t.Errorf("a Fiend Warlock 9 has none: %v", got)
	}
}
