package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresRitualStepNeedsNoSlot (I-THISTLE-18): a turn sent with a Ritual spell cast as a Ritual (the word "ritual", or the feature word)
// is not refused for a slot when it is sent: a Ritual takes none, as the cast itself rules. The same spell cast the ordinary way still is.
func TestPostgresRitualStepNeedsNoSlot(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "pg ritual step player")
	_, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Ritual %d", time.Now().UnixNano()%1e9)))
	char := int(j["character_id"].(float64)) // a Rogue: no spell slots at all
	sp, ok := srdSpellsMemory["detect-magic"]
	if !ok || !sp.IsRitual {
		t.Fatalf("Detect Magic is not a Ritual spell here: %v %v", ok, sp.IsRitual)
	}
	step := func(desc string, features ...string) ptStep {
		var s ptStep
		s.Action, s.Description, s.Features = "cast", desc, features
		return s
	}
	if why := ptSlotProblem(char, sp, "detect-magic", step("I perform the ritual of Detect Magic")); why != "" {
		t.Errorf("a Ritual cast by the word was refused: %s", why)
	}
	if why := ptSlotProblem(char, sp, "detect-magic", step("", "ritual")); why != "" {
		t.Errorf("a Ritual cast by the feature word was refused: %s", why)
	}
	if why := ptSlotProblem(char, sp, "detect-magic", step("I cast Detect Magic")); !strings.Contains(why, "needs a spell slot") {
		t.Errorf("an ordinary cast without a slot was not refused: %q", why)
	}
	if sh, ok := srdSpellsMemory["shield"]; ok && !sh.IsRitual {
		if why := ptSlotProblem(char, sh, "shield", step("ritual shield")); why == "" {
			t.Error("a spell that isn't a Ritual was let through by the word ritual")
		}
	}
}
