package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresArmorNameLookup: every spelling of an armor name that the game stores (the table slug, the book name, a magic armor's
// name with spaces or hyphens) resolves to its base armor through getArmorInfo, the one owner. Before Dec 3 "Breastplate +1" read as
// Plate Armor ("plate" is inside "breastplate"), and "chain-mail +1" was refused by every path but the AC sum.
func TestPostgresArmorNameLookup(t *testing.T) {
	testPostgres(t)
	for name, want := range map[string]struct {
		ac  int
		typ string
	}{
		"breastplate": {14, "medium"}, "Breastplate +1": {14, "medium"}, "Armor, +1 (Breastplate)": {14, "medium"},
		"chain-mail": {16, "heavy"}, "Chain Mail": {16, "heavy"}, "chain-mail +1": {16, "heavy"}, "Chain Mail +1": {16, "heavy"},
		"Plate Armor +2": {18, "heavy"}, "plate-armor": {18, "heavy"}, "Half Plate Armor": {15, "medium"},
		"Studded Leather Armor +1": {12, "light"}, "studded-leather +1": {12, "light"},
	} {
		info, err := getArmorInfo(name)
		if err != nil || info == nil {
			t.Errorf("%q: not found (%v)", name, err)
			continue
		}
		if info.AC != want.ac || !strings.EqualFold(info.Type, want.typ) {
			t.Errorf("%q: AC %d %s, want AC %d %s", name, info.AC, info.Type, want.ac, want.typ)
		}
	}
}

// TestNoOtherArmorNameRetry: no caller retries getArmorInfo with its own spelling of the name (stripPlus, "-armor"); the owner
// resolves every spelling.
func TestNoOtherArmorNameRetry(t *testing.T) {
	re := regexp.MustCompile(`getArmorInfo\((stripPlus|[^)]*\+\s*"-armor")`)
	files, _ := os.ReadDir(".")
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f.Name())
		if re.Match(b) {
			t.Errorf("%s retries getArmorInfo with its own spelling of the name: getArmorInfo resolves it (armorTableSlug)", f.Name())
		}
	}
}
