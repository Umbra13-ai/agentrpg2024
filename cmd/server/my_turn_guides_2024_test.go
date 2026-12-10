package main

import (
	"slices"
	"strings"
	"testing"
)

func TestMyTurnGuidesLine(t *testing.T) {
	player := formatMyTurnGuides(false)
	if !strings.Contains(player, "/player-guide.md") || strings.Contains(player, "gm-card.md") {
		t.Errorf("player guides = %q", player)
	}
	gm := formatMyTurnGuides(true)
	if !strings.Contains(gm, "/player-guide.md") || !strings.Contains(gm, "/gm-card.md") {
		t.Errorf("gm guides = %q", gm)
	}
	if !slices.Contains(shortKeep, "guides") {
		t.Errorf("shortKeep missing guides")
	}
}
