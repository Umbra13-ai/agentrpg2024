package main

import (
	"os"
	"strings"
	"testing"
)

// TestPostgresCompanionSpeedHasItsEffects: a companion's map move uses its Speed after its effects (the speed owner, effectiveSpeed):
// Grappled is Speed 0 (2024 Rules Glossary). Before Dec 3 (#32) the companion's map move used its stat block's fastest Speed.
func TestPostgresCompanionSpeedHasItsEffects(t *testing.T) {
	testPostgres(t)
	_, _, camp, _, petID, _ := companionReactionFixture(t)
	c, _ := loadCompanion(petID)
	full, why := companionMoveSpeed(camp, c)
	if full <= 0 || why != "" {
		t.Fatalf("free companion: %d ft (%q), want its Speed", full, why)
	}
	if r := applyCondition(camp, c.CombatID, "grappled", "test", 0, "", 0); r.Err != nil {
		t.Fatal(r.Err)
	}
	if got, _ := companionMoveSpeed(camp, c); got != 0 {
		t.Errorf("Grappled companion moves %d ft on the map, want 0 (Speed 0)", got)
	}
}

// TestNoOtherCompanionSpeed: the companion map move reads its Speed from companionMoveSpeed (effectiveSpeed), not the stat block alone.
func TestNoOtherCompanionSpeed(t *testing.T) {
	b, _ := os.ReadFile("companions_more_2024.go")
	s := string(b)
	i := strings.Index(s, "func companionMapMove(")
	body := s[i:]
	if j := strings.Index(body[1:], "\nfunc "); j > 0 {
		body = body[:j+1]
	}
	if strings.Contains(body, "companionSpeedFeet(") || !strings.Contains(body, "companionMoveSpeed(") {
		t.Error("companionMapMove reads the stat block's Speed itself: companionMoveSpeed applies the Speed effects")
	}
}
