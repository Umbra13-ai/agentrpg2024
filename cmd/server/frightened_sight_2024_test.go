package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The GM's Frightened line-of-sight rulings have one owner (frightened_sight_2024.go): frightenSightOf reads them, handleFrightenedSight
// writes them. Any other file that touches the table is a second copy of the rule. The schema step (database_init.go) creates it.
func TestNoOtherFrightenedSightRulingOwner(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "frightened_sight_2024.go" || f == "database_init.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if strings.Contains(l, "frightened_sight_rulings") {
				t.Errorf("%s:%d reads or writes the GM's Frightened line-of-sight rulings outside their owner (frightened_sight_2024.go)", f, n+1)
			}
		}
	}
}
