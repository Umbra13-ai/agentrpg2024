package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestOneEntryMatcher: a name means the same stat-block entry on every route (entryNamed, stat_block_entry_2024.go). Before Dec 2
// "Wing" was a Legendary Action to the Legendary Action route (a prefix) and nothing to narrate (a whole name only).
func TestOneEntryMatcher(t *testing.T) {
	meta := &monsterMeta{
		Actions:   []srdMonsterEntry{{Name: "Bite"}, {Name: "Rend (Bear or Hybrid Form Only)"}, {Name: "Fire Breath (Recharge 5-6)"}, {Name: "Fire Ray"}},
		Legendary: []srdMonsterEntry{{Name: "Wing Attack (Costs 2 Actions)"}, {Name: "Tail"}},
	}
	if e, kind, ok := findMonsterEntry(meta, "Wing"); !ok || kind != "legendary action" || e.Name != "Wing Attack (Costs 2 Actions)" {
		t.Errorf("narrate's matcher: Wing is %q %q %v", e.Name, kind, ok)
	}
	if e, ok := findLegendary(meta, "wing"); !ok || e.Name != "Wing Attack (Costs 2 Actions)" {
		t.Errorf("the Legendary Action route: wing is %q %v", e.Name, ok)
	}
	if e, kind, ok := findMonsterEntry(meta, "rend"); !ok || kind != "action" || !strings.HasPrefix(e.Name, "Rend") {
		t.Errorf("an entry by its name without the usage note: %q %v", e.Name, ok)
	}
	if e, _, ok := findMonsterEntry(meta, "Fire"); ok {
		t.Errorf("two entries begin with Fire: the server picked %q", e.Name)
	}
	if _, _, ok := findMonsterEntry(meta, "Bit"); ok {
		t.Error("a part of a word is not a name")
	}
	if _, ok := metaEntry(meta, "Tail"); !ok {
		t.Error("metaEntry does not find the Legendary Action Tail")
	}
}

// TestNoOtherEntryMatcher: whether a name names a stat-block entry is entryNameIs / entryNamed (stat_block_entry_2024.go); no other
// code compares an entry's name to a name it was asked for ("Multiattack" and other fixed names may still be compared).
func TestNoOtherEntryMatcher(t *testing.T) {
	re := regexp.MustCompile(`EqualFold\(stripUsage\(\w+\.Name\), [^"]|ToLower\(stripUsage\(\w+\.Name\)\) ==|Key\(stripUsage\(\w+\.Name\)\) ==`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "stat_block_entry_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) {
				t.Errorf("%s:%d matches a stat-block entry by name by hand: entryNameIs / entryNamed (stat_block_entry_2024.go)", f, n+1)
			}
		}
	}
}
