package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresDeflectRedirectUsesTheFocusDC: "Some features that use Focus Points require your target to make a saving throw. The
// save DC equals 8 plus your Wisdom modifier and Proficiency Bonus" (PHB 2024 Monk's Focus). Deflect Attacks' redirect spends a
// Focus Point; before Dec 2 its DC used the Dexterity modifier.
func TestPostgresDeflectRedirectUsesTheFocusDC(t *testing.T) {
	testPostgres(t)
	gm, _, _, chars, mons := pgFightWith(t, "deflectdc", 1)
	monk := chars[0]
	pgExec(t, `UPDATE characters SET class = 'Monk', level = 5, dex = 18, wis = 10, reaction_used = false, class_resources_used = '{}' WHERE id = $1`, monk)
	c, b := pgCall(t, "POST", "/api/gm/deflect-attacks", gm, map[string]interface{}{"character_id": monk, "damage": 1, "damage_type": "bludgeoning", "redirect_target_id": mons[0]})
	if c != 200 {
		t.Fatalf("deflect: %d %v", c, b)
	}
	if r := fmt.Sprint(b["result"]); !strings.Contains(r, "against DC 11") {
		t.Errorf("the redirect's save, want DC 11 (8 + Wis 0 + PB 3): %s", r)
	}
	if dc := focusSaveDC(monk); dc != 11 {
		t.Errorf("focusSaveDC %d, want 11", dc)
	}
}

// TestNoOtherFeatureDCFormula: a class feature's save DC (8 + an ability modifier + Proficiency Bonus) is computed only by the owner
// (featureSaveDC / focusSaveDC, spell_dc_owner_2024.go); a feature that uses the spell save DC asks spellSaveDCOf. The Unarmed Strike
// options of any creature (items_c6_2024.go) keep their own.
func TestNoOtherFeatureDCFormula(t *testing.T) {
	allowed := map[string]bool{"spell_dc_owner_2024.go": true, "items_c6_2024.go": true}
	re := regexp.MustCompile(`\b8\s*\+\s*(game\.(Modifier|ProficiencyBonus)\(|a(Str|PB)\b)`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || allowed[f] {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) && !strings.HasPrefix(strings.TrimSpace(l), "//") {
				t.Errorf("%s:%d computes a save DC by hand: featureSaveDC / focusSaveDC / spellSaveDCOf (spell_dc_owner_2024.go)", f, n+1)
			}
		}
	}
}
