package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var entryCoverRe = regexp.MustCompile(`\be\["cover"\]`) // a fight entry's cover field

// A creature's declared cover has one owner (cover_2024.go): setCover writes it, declaredCover and coverBonusOf read it. Any other
// file that reads or writes the columns is a second copy of the rule. The schema step creates them; the full sheet's one SELECT
// reads the column with the rest of the row (its AC line) and is allowed.
func TestNoOtherCoverOwner(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "cover_2024.go" || f == "database_init.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if f == "character_handlers.go" && strings.Contains(l, "COALESCE(cover_bonus, 0), COALESCE(total_cover, false), COALESCE(xp, 0)") {
				continue
			}
			if strings.Contains(l, "COALESCE(cover_bonus") || strings.Contains(l, "COALESCE(total_cover") || strings.Contains(l, "cover_bonus =") ||
				strings.Contains(l, "total_cover =") || entryCoverRe.MatchString(l) {
				t.Errorf("%s:%d reads or writes a creature's cover outside its owner (cover_2024.go): %s", f, n+1, strings.TrimSpace(l))
			}
		}
	}
}
