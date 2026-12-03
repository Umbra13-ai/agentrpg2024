package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFlyingAllyIsNotAdjacent: "within 5 feet" on the battle map is the one measure, tokenDistanceFeet (map_rules.go), whose height
// counts for a flier. Before Dec 2 tokensAdjacent (Sneak Attack's ally, Weapon Mastery) compared squares only, so an ally flying 30
// feet above the target still enabled Sneak Attack.
func TestFlyingAllyIsNotAdjacent(t *testing.T) {
	target := mapToken{ID: -1, Position: mapSquare{X: 5, Y: 5}, Size: 1}
	beside := mapToken{ID: 2, Position: mapSquare{X: 6, Y: 5}, Size: 1}
	if !tokensAdjacent(beside, target) {
		t.Error("an ally in the next square is not adjacent")
	}
	beside.Altitude = 30
	if tokensAdjacent(beside, target) {
		t.Error("an ally flying 30 feet up is adjacent")
	}
	beside.Altitude = 5
	if !tokensAdjacent(beside, target) {
		t.Error("an ally 5 feet up in the next square is not within 5 feet")
	}
}

// TestNoOtherSquareMeasure: distance between tokens is tokenDistanceFeet (map_rules.go); nothing compares footprint squares itself.
func TestNoOtherSquareMeasure(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "map_rules.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if strings.Contains(strings.ReplaceAll(l, " ", ""), "mapAbs(p.X-q.X)") {
				t.Errorf("%s:%d measures between tokens by hand: tokenDistanceFeet (map_rules.go)", f, n+1)
			}
		}
	}
}
