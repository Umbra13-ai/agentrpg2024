package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// SRD-GL-Ready-8 (book check Dec 5): a spell stored as "Action or Ritual" (Silence, Detect Magic) has a casting time of an action.
func TestCastsInAnAction(t *testing.T) {
	for ct, want := range map[string]bool{"Action": true, "1 action": true, "Action or Ritual": true, "Bonus Action": false, "Reaction": false,
		"1 minute": false, "10 minutes or Ritual": false, "1 bonus action": false} {
		if got := castsInAnAction(SRDSpell{CastingTime: ct}); got != want {
			t.Errorf("%q: %v, want %v", ct, got, want)
		}
	}
}

// The casting-time-of-an-action rule has one owner (spell_casting_time_2024.go): before Dec 5 four files read it four ways, and Ready
// refused the 16 "Action or Ritual" spells.
func TestNoOtherActionCastingTimeReading(t *testing.T) {
	re := regexp.MustCompile(`CastingTime[^\n]*"(1 )?action"|"(1 )?action"[^\n]*CastingTime`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "spell_casting_time_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) {
				t.Errorf("%s:%d reads whether a casting time is an action itself: use castsInAnAction (spell_casting_time_2024.go)", f, n+1)
			}
		}
	}
}
