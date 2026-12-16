package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestMonsterSaveRoundsTheModifierDown: a monster with no listed save uses its ability modifier, rounded down (game.Modifier): Dex 9
// is -1. Before Dec 2 the hand formula (score-10)/2 truncated toward zero and gave +0.
func TestMonsterSaveRoundsTheModifierDown(t *testing.T) {
	for score, want := range map[int]int{9: -1, 8: -1, 7: -2, 1: -5, 10: 0, 11: 0, 12: 1} {
		if got := monsterSaveBonus("", "dex", score); got != want {
			t.Errorf("score %d: save bonus %d, want %d", score, got, want)
		}
	}
}

// TestNoOtherModifierFormula: an ability modifier is game.Modifier and a level's Proficiency Bonus game.ProficiencyBonus; nothing
// computes them by hand ((score-10)/2 rounds the wrong way below 10). A monster's Proficiency Bonus by CR is crProficiencyBonus (past
// CR 20 it goes beyond a character's +6).
func TestNoOtherModifierFormula(t *testing.T) {
	re := regexp.MustCompile(`\(\w+ ?- ?10\) ?/ ?2|\(\w+ ?- ?1\) ?/ ?4 ?\+ ?2|2 ?\+ ?\(\w+ ?- ?1\) ?/ ?4`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if t2 := strings.TrimSpace(l); strings.HasPrefix(t2, "//") {
				continue
			}
			if re.MatchString(l) {
				t.Errorf("%s:%d computes a modifier or Proficiency Bonus by hand: game.Modifier / game.ProficiencyBonus", f, n+1)
			}
		}
	}
}
