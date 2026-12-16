package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresAreaOutlivesItsMakersTurnStart: an obscured area (Fog Cloud, Ink Cloud) and Magical Darkness last their duration or their
// Concentration; the start of their maker's next turn does not end them (the turn-start expiry deleted every kind not on a hand-kept list,
// and these two weren't on it).
func TestPostgresAreaOutlivesItsMakersTurnStart(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, mons := pgFightWith(t, "areaturn", 1)
	caster, monster := chars[0], mons[0]
	if _, err := startObscuredArea(camp, caster, obscuredArea{Label: "Test Fog", Heavy: true, Shape: "sphere", Radius: 20, Rounds: 600}); err != nil {
		t.Fatal(err)
	}
	if err := startMagicalDarkness(camp, monster, 15, nil); err != nil {
		t.Fatal(err)
	}
	if len(obscuredAreas(camp)) != 1 || len(magicalDarknessRows(camp)) != 1 {
		t.Fatalf("control: areas %d, darkness %d", len(obscuredAreas(camp)), len(magicalDarknessRows(camp)))
	}
	expireCombatEffectsOf(camp, caster)
	expireCombatEffectsOf(camp, monster)
	if n := len(obscuredAreas(camp)); n != 1 {
		t.Errorf("the Fog Cloud ended at its caster's turn start (%d left)", n)
	}
	if n := len(magicalDarknessRows(camp)); n != 1 {
		t.Errorf("the Magical Darkness ended at its monster's turn start (%d left)", n)
	}
}

// TestNoOtherCombatEffectWriter: a combat effect row is created only by insertCombatEffect (combat_effects.go), and every kind it is given is
// declared in combatEffectLives, so each kind's lifetime is decided once and the turn-start expiry reads it from there.
func TestNoOtherCombatEffectWriter(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	kindRe := regexp.MustCompile(`insertCombatEffect\([^)]*?Kind:\s*"([a-z_]+)"|addCombatEffect(?:Until|From)?\([^,()"]+,[^,()"]+,[^,()"]+,\s*"([a-z_]+)"`) // the kind is the fourth argument
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		src := string(b)
		if f != "combat_effects.go" && strings.Contains(src, "INSERT INTO combat_effects") {
			t.Errorf("%s inserts a combat effect itself: use insertCombatEffect", f)
		}
		for _, m := range kindRe.FindAllStringSubmatch(src, -1) {
			kind := m[1] + m[2]
			if _, ok := combatEffectLives[kind]; !ok {
				t.Errorf("%s: combat effect kind %q has no lifetime in combatEffectLives", f, kind)
			}
		}
	}
	for kind := range effectText { // the turn-marker kinds addCombatEffect writes
		if _, ok := combatEffectLives[kind]; !ok {
			t.Errorf("addCombatEffect kind %q has no lifetime in combatEffectLives", kind)
		}
	}
}
