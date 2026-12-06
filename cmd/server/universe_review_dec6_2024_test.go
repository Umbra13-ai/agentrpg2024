package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The Universe review (Dec 6): a cantrip's damage by level reads in level order, not text order.
func TestScalingLineInLevelOrder(t *testing.T) {
	got := scalingLine("Damage", map[string]string{"1": "1d10", "5": "2d10", "11": "3d10", "17": "4d10"})
	if !strings.Contains(got, "1: 1d10, 5: 2d10, 11: 3d10, 17: 4d10") {
		t.Errorf("scaling line: %s", got)
	}
}

// The Universe review (Dec 6): the tools page groups the SRD's Artisan's Tools (Cook's Utensils among them) apart from the other
// tools (the kits, Navigator's and Thieves' Tools), and a magic item's attunement note reads "requires attunement by ...".
func TestPostgresUniverseToolGroupsAndAttunement(t *testing.T) {
	testPostgres(t)
	h := newServer("").Handler
	get := func(path string) string {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Body.String()
	}
	for _, name := range []string{"thieves' tools", "disguise kit", "navigator's tools"} {
		if artisansTools[name] {
			t.Errorf("%s is filed under Artisan's Tools", name)
		}
	}
	if !artisansTools["cook's utensils"] || len(artisansTools) != 17 {
		t.Errorf("the SRD's 17 Artisan's Tools, Cook's Utensils among them: %d", len(artisansTools))
	}
	if page := get("/universe/magic-items/wand-of-fireballs"); strings.Contains(page, "attunementby") || !strings.Contains(page, "requires attunement by") {
		t.Errorf("the Wand of Fireballs still reads attunementby")
	}
}

// The Universe review (Dec 6): a magic item of several rarities keeps its whole type line (the extractor no longer cuts it at the PDF's
// line break into the description) and is found under each rarity.
func TestPostgresMagicItemOfSeveralRarities(t *testing.T) {
	testPostgres(t)
	if got := itemRarities("Rare (+1), Very Rare (+2), or Legendary (+3)", "Rare"); strings.Join(got, ",") != "Rare,Very Rare,Legendary" {
		t.Errorf("rarities: %v", got)
	}
	r := httptest.NewRequest(http.MethodGet, "/universe/magic-items/armor-1-2-or-3", nil)
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	page := w.Body.String()
	if !strings.Contains(page, "Rare (+1), Very Rare (+2), or Legendary (+3)") || strings.Contains(page, "Rare (+2), or Legendary (+3) You have") {
		t.Errorf("Armor, +1, +2, or +3: the rarity line is still cut into the description")
	}
}

// The Universe review (Dec 6): the Rules Glossary starts with the SRD's first entries (the extractor began a page late, at Area of Effect).
func TestGlossaryStartsAtAbilityCheck(t *testing.T) {
	var gl []struct {
		Name string `json:"name"`
	}
	rt24Read(t, "srd521_glossary.json", &gl)
	if len(gl) < 7 || gl[0].Name != "Ability Check" || gl[5].Name != "Alignment" {
		t.Fatalf("the glossary's first entries: %v", gl[:min(7, len(gl))])
	}
}
