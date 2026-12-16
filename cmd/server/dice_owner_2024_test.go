package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/agentrpg/agentrpg/game"
)

// TestPostgresRollRouteReadsTheModifier: GET /api/roll reads its dice through the one parser (game.DiceTerms). A "+" in a query
// string arrives as a space; before Dec 2 the route split on "d" by itself, so "2d6+3" rolled 2d2 with no modifier.
func TestPostgresRollRouteReadsTheModifier(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "dice roller")
	for i := 0; i < 5; i++ {
		c, b := pgCall(t, "GET", "/api/roll?dice=2d6+3", tok, nil)
		rolls, _ := b["rolls"].([]interface{})
		sum := 0
		for _, r := range rolls {
			sum += asInt(r)
		}
		if c != 200 || len(rolls) != 2 || asInt(b["total"]) != sum+3 {
			t.Fatalf("2d6+3: %d %v", c, b)
		}
	}
	if c, b := pgCall(t, "GET", "/api/roll?dice=abc", tok, nil); c != 400 {
		t.Errorf("abc: %d %v", c, b)
	}
}

// TestDiceAverage: the average a stat block prints, the flat amount included ("2d6+3" is 10).
func TestDiceAverage(t *testing.T) {
	for d, want := range map[string]int{"2d6": 7, "3d6": 10, "2d6+3": 10, "1d8-1": 3, "4": 4} {
		if got := game.DiceAverage(d); got != want {
			t.Errorf("%s: %d, want %d", d, got, want)
		}
	}
	if got := critDice("2d6+3", true); got != "4d6+3" {
		t.Errorf("critDice 2d6+3: %q", got)
	}
}

// TestNoOtherDiceParser: dice expressions are read only by the game package's parser (DiceTerms, ParseDice) and their averages
// computed only by game.DiceAverage.
func TestNoOtherDiceParser(t *testing.T) {
	re := regexp.MustCompile(`Sscanf\([^)]*%dd%d|Split\([^)]*, "d"\)|\(sides\s*\+\s*1\)\s*/\s*2`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) {
				t.Errorf("%s:%d reads dice by hand: game.DiceTerms / game.DiceAverage", f, n+1)
			}
		}
	}
}
