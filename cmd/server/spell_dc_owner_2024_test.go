package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPostgresSpellDCHasTheRobeEverywhere: a character's spell save DC is one number wherever it is used (spell_dc_owner_2024.go).
// Before Dec 2 the DC of repeated saves (Dominate), the GM's Counterspell and Hurl Through Hell (spellSaveDCOf), the GM's spell
// route and my-turn's reminder left out the Robe of the Archmagi's +2 that the cast and the character sheet added.
func TestPostgresSpellDCHasTheRobeEverywhere(t *testing.T) {
	testPostgres(t)
	_, toks, _, chars, _ := pgFightWith(t, "spelldc", 1)
	wiz := chars[0]
	pgExec(t, `UPDATE characters SET class = 'Wizard', level = 5, intl = 16, attuned_items = '["Robe of the Archmagi"]' WHERE id = $1`, wiz)
	if dc := spellSaveDCOf(wiz); dc != 16 {
		t.Errorf("spellSaveDCOf with the Robe: %d, want 16 (8 + 3 + 3 + 2)", dc)
	}
	if a := characterSpellAttack(wiz); a != 8 {
		t.Errorf("spell attack with the Robe: %d, want +8", a)
	}
	_, b := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d", wiz), toks[0], nil)
	if s := fmt.Sprint(b); !strings.Contains(s, "Spell save DC: 16") {
		t.Errorf("my-turn's reminder does not say DC 16")
	}
}

// TestNoOtherSpellDCFormula: the spell save DC formula and the items that add to it are applied only by the owner
// (spell_dc_owner_2024.go). The scroll scribed in downtime keeps the scribe's own numbers without worn items.
func TestNoOtherSpellDCFormula(t *testing.T) {
	allowed := map[string]bool{"spell_dc_owner_2024.go": true, "character_downtime.go": true}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || allowed[f] {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "//") {
				continue
			}
			for _, w := range []string{"game.SpellSaveDC(", "magicSpellDCBonus(", "magicSpellAttackBonus("} {
				if strings.Contains(l, w) && !strings.Contains(l, "func ") {
					t.Errorf("%s:%d uses %s: ask the spell DC owner (spellDCWith / spellAttackWith, spell_dc_owner_2024.go)", f, n+1, w)
				}
			}
		}
	}
}

// The modifier a cast of one spell uses has one owner, spellModFor: an origin spell's own ability is read only there (and by the
// character view, which shows when the class ability is used instead), and Agonizing Blast's bonus only by agonizingBlastBonus.
func TestNoOtherSpellModFor(t *testing.T) {
	owners := map[string]map[string]bool{
		"originSpellMod(":                        {"spell_dc_owner_2024.go": true, "origin_spells_2024.go": true, "character_view_2024.go": true},
		`invocationOn(charID, "agonizing-blast"`: {"invocation_repeats_2024.go": true},
	}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "//") {
				continue
			}
			for w, ok := range owners {
				if strings.Contains(l, w) && !ok[f] {
					t.Errorf("%s:%d uses %s: ask the owner (spellModFor, spell_dc_owner_2024.go; agonizingBlastBonus, invocation_repeats_2024.go)", f, n+1, w)
				}
			}
		}
	}
}
