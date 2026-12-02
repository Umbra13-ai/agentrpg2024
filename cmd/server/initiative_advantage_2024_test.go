package main

import (
	"os"
	"strings"
	"testing"
)

// TestInitiativeAdvantageNamesItsSource (I-ROOKDM-1): a Champion's Advantage on Initiative is Remarkable Athlete's, a Barbarian's is Feral
// Instinct's, and the roll's note names the one that gave it (every Advantage on Initiative was called Feral Instinct).
func TestInitiativeAdvantageNamesItsSource(t *testing.T) {
	for _, c := range []struct {
		class    string
		level    int
		subclass string
		want     string
	}{
		{"Fighter", 3, "champion", "Remarkable Athlete"},
		{"Barbarian", 7, "", "Feral Instinct"},
		{"Barbarian", 6, "", ""},
		{"Fighter", 2, "", ""},
	} {
		if got := initiativeAdvantage(0, 0, c.class, c.level, c.subclass); got != c.want {
			t.Errorf("%s %d %s: %q, want %q", c.class, c.level, c.subclass, got, c.want)
		}
	}
	src, err := os.ReadFile("combat_handlers.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "Feral Instinct grants") {
		t.Error("combat start still names Feral Instinct for every Advantage on Initiative: the note takes initiativeAdvantage's source")
	}
}
