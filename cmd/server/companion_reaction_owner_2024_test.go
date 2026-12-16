package main

import (
	"os"
	"strings"
	"testing"
)

// TestNoOtherCompanionReaction: a companion's Reaction is checked by companionReactionProblem and spent by spendCompanionReaction
// (companions_2024.go); no other code reads or writes reaction_round, except a new fight's reset. Before Dec 3 (#32) the Pact of the
// Chain attack and the familiar's touch delivery each kept their own copy.
func TestNoOtherCompanionReaction(t *testing.T) {
	files, _ := os.ReadDir(".")
	for _, f := range files {
		n := f.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") || n == "database_init.go" {
			continue
		}
		b, _ := os.ReadFile(n)
		s := string(b)
		want := 0
		if n == "companions_2024.go" {
			want = 3 // companionReactionProblem's read, spendCompanionReaction's write, the new fight's reset
		}
		if got := strings.Count(s, "reaction_round"); got != want {
			t.Errorf("%s names reaction_round %d times, want %d: companionReactionProblem / spendCompanionReaction own it", n, got, want)
		}
	}
}
