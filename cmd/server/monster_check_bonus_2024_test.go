package main

import (
	"os"
	"strings"
	"testing"
)

// TestPostgresMonsterStealthAfterADexReduction: a monster's skill bonus is its stat block's less what a reduction of the ability took
// (monsterCheckBonus), for Hide as for escaping a grapple. A Goblin Warrior (Stealth +6, Dexterity 14, SRD 5.2.1) whose Dexterity
// is reduced by 4 hides at +4. Before Dec 3 (#32) Hide read the stat block's +6.
func TestPostgresMonsterStealthAfterADexReduction(t *testing.T) {
	testPostgres(t)
	_, _, camp, _, _ := pgFightWith(t, "stealth shift", 1)
	ids := monsterIDsByKeyOrName(camp, "goblin-warrior")
	if len(ids) == 0 {
		t.Fatal("no goblin in the fight")
	}
	gob := ids[0]
	if got := monsterCheckBonus(camp, gob, "stealth", "dex"); got != 6 {
		t.Fatalf("Goblin Warrior Stealth: %+d, want +6", got)
	}
	if _, err := reduceAbility(camp, gob, "dex", 4, "test"); err != nil {
		t.Fatal(err)
	}
	if got := monsterCheckBonus(camp, gob, "stealth", "dex"); got != 4 {
		t.Errorf("Goblin Warrior Stealth with Dexterity 10: %+d, want +4", got)
	}
}

// TestNoOtherMonsterSkillReading: a stat block's skills are read by monsterSkillBonus, a monster's check bonus by monsterCheckBonus
// (gm_2024.go); Hide and a Wild Shape form use them.
func TestNoOtherMonsterSkillReading(t *testing.T) {
	files, _ := os.ReadDir(".")
	for _, f := range files {
		n := f.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") || n == "gm_2024.go" {
			continue
		}
		b, _ := os.ReadFile(n)
		s := string(b)
		if strings.Contains(s, "monsterSkillBonus(") && n != "wild_shape_2024.go" {
			t.Errorf("%s reads a stat block's skill bonus itself: monsterCheckBonus adds what a reduction took", n)
		}
		if strings.Contains(s, "COALESCE(skills,'')") || strings.Contains(s, "COALESCE(skills::text") {
			t.Errorf("%s parses a stat block's skills itself: monsterSkillBonus (gm_2024.go)", n)
		}
	}
}
