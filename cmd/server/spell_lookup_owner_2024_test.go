package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresCastReadsTheSpellLikePreparing: the cast's spell_slug is read by the one spell lookup (lookupSpell / spellNamed), so a name
// preparing accepts is one the cast accepts. Before Dec 2 the cast folded the slug itself: "Tasha's Hideous Laughter" was
// prepared and then refused as unknown_spell_slug.
func TestPostgresCastReadsTheSpellLikePreparing(t *testing.T) {
	testPostgres(t)
	if len(srdSpellsMemory) == 0 {
		t.Skip("no SRD spells loaded")
	}
	want, ok := lookupSpell("Tasha's Hideous Laughter")
	if !ok {
		t.Fatalf("lookupSpell does not know Tasha's Hideous Laughter: %q", want)
	}
	if slug, _, code := resolveCastSpellSlug("Tasha's Hideous Laughter", ""); slug != want || code != "" {
		t.Errorf("the cast reads Tasha's Hideous Laughter as %q %q, want %q", slug, code, want)
	}
	if _, _, code := resolveCastSpellSlug("not a spell at all", ""); code != "unknown_spell_slug" {
		t.Errorf("an unknown spell: %q", code)
	}
}

// TestNoOtherSpellLookup: a spell is read from a name or slug through spellNamed / spellOf / lookupSpell (actions.go); nothing folds
// the name itself to index the spell list.
func TestNoOtherSpellLookup(t *testing.T) {
	re := regexp.MustCompile(`srdSpellsMemory\[(normalizeSpellSlug|game\.Slug|strings\.ToLower)\(`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) {
				t.Errorf("%s:%d folds a spell's name by hand: spellNamed / spellOf (actions.go)", f, n+1)
			}
		}
	}
}
