package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPostgresCharacterAttackingAWardedCharacterSaves: Sanctuary is the spell effect the cast makes (buffEffect "sanctuary"), and any
// attacker of the warded creature, a character too, makes the Wisdom save (sanctuaryBlocks). Before Dec 2 a character's attack read
// an old "sanctuary:DC" condition entry that no cast writes, so it never saved.
func TestPostgresCharacterAttackingAWardedCharacterSaves(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "sanctuary pvp", 2)
	warded, attacker := chars[0], chars[1]
	addSpellEffect(camp, warded, warded, "Sanctuary", "sanctuary", "40", 10, "", 0) // DC 40: the save always fails
	c := &attackCtx{lobby: camp, attacker: attacker, target: warded}
	if lost, note := c.blocked(); !lost || !strings.Contains(note, "Sanctuary") {
		t.Errorf("a character's attack on a warded character: lost %v, %q", lost, note)
	}
}

// TestNoOtherSanctuaryRecord: Sanctuary is the spell effect (sanctuaryBlocks, buff_spells_2024.go); nothing reads or writes a
// "sanctuary" condition entry.
func TestNoOtherSanctuaryRecord(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if i := strings.Index(l, "//"); i >= 0 {
				l = l[:i] // a comment may name the old entry
			}
			if strings.Contains(l, `"sanctuary:`) || strings.Contains(l, "getSanctuaryDC") || strings.Contains(l, "checkSanctuaryProtection") {
				t.Errorf("%s:%d reads Sanctuary as a condition entry: sanctuaryBlocks (the spell effect)", f, n+1)
			}
		}
	}
}
