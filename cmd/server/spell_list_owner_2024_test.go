package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPostgresMagicalSecretsLists: a Bard of level 10 or more prepares from the Bard, Cleric, Druid and Wizard lists (Magical
// Secrets, PHB 2024); a Bard of level 9 from the Bard list only (spellListFor).
func TestPostgresMagicalSecretsLists(t *testing.T) {
	testPostgres(t)
	if len(getClassSpellList("wizard")) == 0 {
		t.Skip("no class spell lists in this database")
	}
	if onSpellListFor("fireball", "bard", 9) {
		t.Error("a level 9 Bard prepares Fireball (a Wizard spell) before Magical Secrets")
	}
	if !onSpellListFor("fireball", "bard", 10) {
		t.Error("a level 10 Bard can't prepare Fireball: Magical Secrets adds the Wizard list")
	}
	if onSpellListFor("fireball", "cleric", 20) {
		t.Error("a Cleric prepares Fireball: only a Bard has Magical Secrets")
	}
	seen := map[string]bool{}
	for _, s := range spellListFor("bard", 10) {
		if seen[s] {
			t.Fatalf("%s twice in a level 10 Bard's list", s)
		}
		seen[s] = true
	}
}

// TestNoOtherMagicalSecretsList: the Magical Secrets lists are added by spellListFor (class_helpers.go) only, and the Cleric, Druid
// and Wizard lists of a feature are its named list (magicalSecretsLists, magicInitiateLists, magicalDiscoveriesLists).
func TestNoOtherMagicalSecretsList(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if strings.Contains(l, `"cleric", "druid", "wizard"`) && !strings.HasPrefix(l, "var ") {
				t.Errorf("%s:%d names the Cleric, Druid and Wizard lists itself: magicalSecretsLists (spellListFor), magicInitiateLists or magicalDiscoveriesLists (class_helpers.go)", f, n+1)
			}
		}
	}
}
