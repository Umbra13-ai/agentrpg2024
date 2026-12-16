package main

import (
	"encoding/json"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agentrpg/agentrpg/game"
)

// every SRD species has a name style, and no style names a species the game doesn't have
func TestNameGeneratorCoversEverySpecies(t *testing.T) {
	keys := map[string]bool{}
	for _, sp := range game.AllSpecies() {
		keys[sp.Key] = true
		if _, ok := speciesNameStyles[sp.Key]; !ok {
			t.Errorf("species %q has no name style", sp.Key)
		}
		if nameSpecies(sp.Name) != sp.Key {
			t.Errorf("nameSpecies(%q) = %q", sp.Name, nameSpecies(sp.Name))
		}
	}
	for k := range speciesNameStyles {
		if !keys[k] {
			t.Errorf("name style %q is no species of the game", k)
		}
	}
	if nameSpecies("half-orc") != "" || nameSpecies("") != "" {
		t.Error("a retired or empty species was resolved")
	}
}

// many seeded runs per species: every name is new in its batch, reads well, and never a published setting's name
func TestNameGeneratorNeverServesAPublishedName(t *testing.T) {
	rng := rand.New(rand.NewSource(20261214))
	pick := func(k int) int { return rng.Intn(k) }
	for species := range speciesNameStyles {
		total := 0
		for run := 0; run < 100; run++ {
			names := generateNames(species, maxNames, pick)
			if len(names) != maxNames {
				t.Fatalf("%s: %d names, want %d", species, len(names), maxNames)
			}
			seen := map[string]bool{}
			for _, n := range names {
				if seen[n] {
					t.Fatalf("%s: %q twice in one reply", species, n)
				}
				seen[n] = true
				if why := nameProblem(n); why != "" {
					t.Fatalf("%s: %q served (%s)", species, n, why)
				}
				if n != strings.TrimSpace(n) || strings.Contains(n, "  ") {
					t.Fatalf("%s: %q has stray spaces", species, n)
				}
				for _, w := range strings.Fields(n) {
					if r := []rune(w)[0]; r < 'A' || r > 'Z' {
						t.Fatalf("%s: %q: a part does not start with a capital", species, n)
					}
				}
				total++
			}
		}
		if total != 100*maxNames {
			t.Fatalf("%s: %d names", species, total)
		}
	}
}

// the filter itself: a published name, alone, in a family name or inside a longer one; a letter three times; a part too short
func TestNameProblem(t *testing.T) {
	for _, bad := range []string{"Drizzt", "Bruenor Stonebrow", "Mara Battlehammer", "Gundrenath", "Strahd", "Tasha Brook", "Brooobar", "Al Fenford"} {
		if nameProblem(bad) == "" {
			t.Errorf("%q passed", bad)
		}
	}
	for _, good := range []string{"Aranash Kerrith", "Barak Slatebrow", "Ember", "Rolly Applebottom", "Helmira", "Pikeford"} {
		if why := nameProblem(good); why != "" {
			t.Errorf("%q refused: %s", good, why)
		}
	}
}

// the route: the species list, names for one, and each refusal with its code
func TestNamesRoute(t *testing.T) {
	call := func(method, url string) (int, map[string]interface{}) {
		rec := httptest.NewRecorder()
		handleNames(rec, httptest.NewRequest(method, url, nil))
		var body map[string]interface{}
		json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}
	code, body := call("GET", "/api/universe/names")
	if code != 200 {
		t.Fatalf("list: %d", code)
	}
	if list, _ := body["species"].([]interface{}); len(list) != len(speciesNameStyles) {
		t.Fatalf("list: %v", body["species"])
	}
	code, body = call("GET", "/api/universe/names?species=Dwarf&count=3")
	if names, _ := body["names"].([]interface{}); code != 200 || len(names) != 3 || body["species"] != "Dwarf" {
		t.Fatalf("dwarf: %d %v", code, body)
	}
	code, body = call("GET", "/api/universe/names?species=tiefling")
	if names, _ := body["names"].([]interface{}); code != 200 || len(names) != 5 {
		t.Fatalf("default count: %d %v", code, body)
	}
	for url, want := range map[string]string{
		"/api/universe/names?species=half-orc":        "unknown_species",
		"/api/universe/names?species=elf&count=0":     "invalid_count",
		"/api/universe/names?species=elf&count=21":    "invalid_count",
		"/api/universe/names?species=elf&count=three": "invalid_count",
	} {
		if code, body := call("GET", url); code != http.StatusBadRequest || body["error"] != want {
			t.Errorf("%s: %d %v", url, code, body["error"])
		}
	}
	if code, _ := call("POST", "/api/universe/names?species=elf"); code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", code)
	}
}
