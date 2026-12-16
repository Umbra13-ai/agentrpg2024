package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestNoSaveDamageByHand (fix plan phase 5, step 45, code review R16): a saving throw's damage is saveDamageFor's (game.SaveDamage with the
// creature's Evasion). A halving of damage under a save's success written in place lost Evasion on 16 item, feature and companion routes.
func TestNoSaveDamageByHand(t *testing.T) {
	byHand := regexp.MustCompile(`if [^\n{]*(\.Success|\bsaved\b)[^\n{]*\{\n(?:[^\n]*\n){0,2}?[^\n]*(/= ?2\b|\w+ ?/ ?2\b)`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "evasion_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, m := range byHand.FindAllIndex(b, -1) {
			line := strings.Count(string(b[:m[0]]), "\n") + 1
			t.Errorf("%s:%d halves damage under a save's success by hand: use saveDamageFor (evasion_2024.go)", f, line)
		}
	}
}
