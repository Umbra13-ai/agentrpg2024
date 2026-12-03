package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresArmorLeavingTheInventoryLowersTheAC: armor (and a Shield) that leaves the inventory by any path (dropped, given, taken,
// destroyed) stops counting toward the Armor Class monsters attack, in the same inventory change (changeInventory refreshes the
// stored AC). Before Dec 2 the armor slot was emptied but the stored AC was refreshed only when an attunement ended, so plain armor
// kept its AC.
func TestPostgresArmorLeavingTheInventoryLowersTheAC(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "acdrop", 1)
	ch := chars[0]
	pgExec(t, `UPDATE characters SET class = 'Fighter', subclass = NULL, level = 1, dex = 14, fighting_styles = '[]',
		armor_proficiencies = 'light, medium, heavy, shields', equipped_armor = 'chain-mail', equipped_shield = true,
		inventory = '[{"name":"Chain Mail","quantity":1},{"name":"Shield","quantity":1}]' WHERE id = $1`, ch)
	refreshStoredAC(ch)
	if ac := storedAC(ch); ac != 18 {
		t.Fatalf("in Chain Mail with a Shield: AC %d, want 18", ac)
	}
	editInventory(ch, func(inv []invItem) []invItem {
		var out []invItem
		for _, it := range inv {
			if !strings.EqualFold(itemStr(it, "name"), "Chain Mail") {
				out = append(out, it)
			}
		}
		return out
	})
	var armor sql.NullString
	db.QueryRow(`SELECT equipped_armor FROM characters WHERE id = $1`, ch).Scan(&armor)
	if armor.Valid && armor.String != "" {
		t.Errorf("the armor slot still holds %q", armor.String)
	}
	if ac := storedAC(ch); ac != 14 {
		t.Errorf("the Chain Mail taken away: stored AC %d, want 14 (10 + Dex 2 + Shield 2)", ac)
	}
	if ac := characterACFor(camp, ch); ac != 14 {
		t.Errorf("the AC a monster attacks: %d, want 14", ac)
	}
	editInventory(ch, func(inv []invItem) []invItem { return []invItem{} })
	if ac := storedAC(ch); ac != 12 {
		t.Errorf("the Shield taken away too: stored AC %d, want 12", ac)
	}
}

// TestPostgresMonsterAttackSeesTheGMsCover: the Armor Class a monster's attack meets is armorClassOf's, cover the GM set included.
func TestPostgresMonsterAttackSeesTheGMsCover(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "accover", 1)
	ch := chars[0]
	pgExec(t, `UPDATE characters SET cover_bonus = 5 WHERE id = $1`, ch)
	if a, b := characterACFor(camp, ch), armorClassOf(camp, ch); a != b || a != storedAC(ch)+5 {
		t.Errorf("a monster's attack meets AC %d, the attack rule's is %d (stored %d + cover 5)", a, b, storedAC(ch))
	}
}

// TestNoOtherACWriter: the stored Armor Class is written by refreshStoredAC (class_levels_2024.go) from computeCharacterAC; Wild Shape
// writes the beast's and puts it back (wild_shape_2024.go). The equip and sheet routes still write the AC they computed (frozen).
func TestNoOtherACWriter(t *testing.T) {
	allowed := map[string]int{"class_levels_2024.go": 1, "wild_shape_2024.go": 2, "character_gear.go": 2, "character_handlers.go": 1}
	re := regexp.MustCompile(`(?i)UPDATE\s+characters\s+SET\s+(?:[a-z_]+\s*=\s*[^,]+,\s*)*ac\s*=`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		if n := len(re.FindAllIndex(b, -1)); n > allowed[f] {
			t.Errorf("%s writes the stored AC %d times (allowed %d): refreshStoredAC (class_levels_2024.go)", f, n, allowed[f])
		}
	}
}
