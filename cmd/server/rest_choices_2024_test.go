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
	_, player, camp, hero, _ := earlyRulesFixture(t, "Test Rest Choice Imp", nil)
	pgExec(t, `UPDATE combat_state SET active = false WHERE lobby_id = $1`, camp) // a rest starts only outside a fight (SRD-GL-ShortRest-11)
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

// TestChangeRulesFromTheClassData (G2, owner Dec 1): when each choice may change is read from its feature's SRD 5.2.1 sentence; every choice a
// feature names has its request (changeRequests), the feature picks' own words ("again") agree with the class data, and the timing is the SRD's
// for every class that has it (a Paladin's and a Ranger's Fighting Style never change: their sentence is about the cantrips).
func TestChangeRulesFromTheClassData(t *testing.T) {
	rules := map[string]changeRule{}
	for _, class := range []string{"barbarian", "bard", "cleric", "druid", "fighter", "monk", "paladin", "ranger", "rogue", "sorcerer", "warlock", "wizard"} {
		for _, sub := range []string{"", "fiend", "hunter", "land"} {
			for _, r := range changeRulesOf(class, sub, 20) {
				if changeRequests[r.Choice] == "" {
					t.Errorf("%s %s: the choice %q has no request", class, sub, r.Choice)
				}
				rules[class+"/"+r.Choice] = r
			}
		}
	}
	want := map[string]changeWhen{
		"fighter/fighting_style": {Class: "fighter"}, "fighter/weapon_mastery": {Long: true}, "barbarian/weapon_mastery": {Long: true},
		"paladin/weapon_mastery": {Long: true}, "ranger/weapon_mastery": {Long: true}, "rogue/weapon_mastery": {Long: true},
		"sorcerer/metamagic": {Class: "sorcerer"}, "warlock/invocations": {Class: "warlock"}, "warlock/mystic_arcanum": {Class: "warlock"},
		"warlock/fiendish_resilience": {Short: true, Long: true}, "wizard/memorize_spell": {Short: true}, "wizard/spell_mastery": {Long: true},
		"druid/wild_shape_forms": {Long: true}, "druid/circle_land": {Long: true}, "ranger/hunters_prey": {Short: true, Long: true},
		"ranger/defensive_tactics": {Short: true, Long: true},
	}
	for k, w := range want {
		if got, ok := rules[k]; !ok || got.When != w {
			t.Errorf("%s: %+v, want %+v", k, got.When, w)
		}
	}
	for _, k := range []string{"paladin/fighting_style", "ranger/fighting_style"} {
		if r, ok := rules[k]; ok {
			t.Errorf("%s can't be replaced (its sentence is about cantrips): %+v", k, r)
		}
	}
	for _, p := range featurePicks {
		r, ok := rules[p.class+"/"+p.key]
		switch {
		case p.again == "" && ok:
			t.Errorf("the pick %s says chosen once, the class data lets it change: %+v", p.key, r.When)
		case p.again == "long rest" && (!ok || !r.When.Long || r.When.Short):
			t.Errorf("the pick %s says a Long Rest, the class data: %+v", p.key, r.When)
		case p.again == "short rest" && (!ok || !r.When.Short):
			t.Errorf("the pick %s says a Short Rest, the class data: %+v", p.key, r.When)
		}
	}
}
