package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPostgresGMRemovingAidLowersTheMaximum: the GM's removal of a spell effect ends it as any other end does (endSpellEffects): Aid's raised
// Hit Point maximum falls back. Before Dec 2 the GM's DELETE removed only the row, and the character kept the higher maximum.
func TestPostgresGMRemovingAidLowersTheMaximum(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "aidend", 1)
	char := chars[0]
	maxHP := func() (n int) {
		db.QueryRow(`SELECT max_hp FROM characters WHERE id = $1`, char).Scan(&n)
		return
	}
	before := maxHP()
	if _, err := changeMaxHP(char, 5, true); err != nil {
		t.Fatal(err)
	}
	addSpellEffect(camp, char, char, "Aid", "aid", "5", 4800, "", 0)
	if maxHP() != before+5 {
		t.Fatalf("control: Aid's maximum %d, want %d", maxHP(), before+5)
	}
	c, j := pgCall(t, "DELETE", "/api/gm/spell-effect", gm, map[string]interface{}{"campaign_id": camp, "spell": "Aid", "target_id": char})
	if c != 200 || fmt.Sprint(j["removed_from"]) == "[]" {
		t.Fatalf("the GM's removal: %d %v", c, j)
	}
	if maxHP() != before {
		t.Errorf("after the GM ended Aid the maximum is %d, want %d", maxHP(), before)
	}
}

// TestNoOtherSpellEffectEnd: the end of a spell effect is endSpellEffects (spell_effects_2024.go), which runs every end step. The other
// deletes of spell_effects rows (a buff used up, a step of an end that deletes its own row, a recast replacing the old row) are frozen at
// their count per file: a new one fails here, and one moved onto the owner lowers the count below.
func TestNoOtherSpellEffectEnd(t *testing.T) {
	allowed := map[string]int{ // Dec 2, 2026: to be moved onto endSpellEffects over time
		"barbarian_fixes_2024.go": 1, "buff_spells_2024.go": 11, "fighter_fixes_2024.go": 1, "gm_spell_effects_2024.go": 1,
		"hit_points_2024.go": 3, "items_c4_2024.go": 1, "items_c5_2024.go": 2, "legendary_more_2024.go": 1, "mage_armor_2024.go": 1,
		"monk_fixes_2024.go": 1, "monster_cast_effects_2024.go": 1, "monster_concentration_2024.go": 1, "rogue_fixes_2024.go": 1,
		"species_abilities.go": 1, "spells_more_2024.go": 9, "spirit_guardians_2024.go": 1, "warlock_fixes_2024.go": 1,
	}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		n := strings.Count(string(b), "DELETE FROM spell_effects")
		if f == "spell_effects_2024.go" {
			continue // checked below by name
		}
		if want, ok := allowed[f]; n > want || (!ok && n > 0) {
			t.Errorf("%s deletes spell effects %d times (allowed %d): end a spell effect with endSpellEffects, which runs its end steps", f, n, want)
		}
	}
	b, _ := os.ReadFile("spell_effects_2024.go")
	if n := strings.Count(string(b), "DELETE FROM spell_effects"); n > 9 {
		t.Errorf("spell_effects_2024.go deletes spell effects %d times (allowed 9: the owner and its markers and replacements)", n)
	}
}
