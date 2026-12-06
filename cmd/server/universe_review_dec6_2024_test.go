package main

import (
	"encoding/json"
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

// The Universe review (Dec 6): a boxed note's title is its heading, not words spliced into the text beside it ("You Expanding and
// Replacing a Spellbook needn't..."), and a section's italic opening line (an invocation's prerequisite, a Metamagic cost, a subclass's
// tagline) is its own line, not run into the text after it.
func TestClassBoxTitlesAndLeadLines(t *testing.T) {
	sec := func(class, heading string) classSection {
		c, ok := classTextByName(class)
		if !ok {
			t.Fatalf("no class %s", class)
		}
		for _, s := range c.Sections {
			if s.Heading == heading {
				return s
			}
		}
		t.Fatalf("%s: no section %q", class, heading)
		return classSection{}
	}
	ritual := renderClassBlocks(sec("Wizard", "Level 1: Ritual Adept").Blocks)
	if strings.Contains(ritual, "Expanding") || !strings.Contains(ritual, "You needn") {
		t.Errorf("Ritual Adept: %s", ritual)
	}
	if got := renderClassBlocks(sec("Wizard", "Level 3: Wizard Subclass").Blocks); !strings.Contains(got, "<h4>Expanding and Replacing a Spellbook</h4>") {
		t.Errorf("the spellbook box has no title: %s", got)
	}
	if got := renderClassBlocks(sec("Paladin", "Level 1: Weapon Mastery").Blocks); strings.Contains(got, "Breaking Your Oath") {
		t.Errorf("Weapon Mastery holds the box title: %s", got)
	}
	for _, c := range []struct{ class, heading, lead string }{
		{"Warlock", "Agonizing Blast", "Prerequisite: Level 2+ Warlock, a Warlock Cantrip That Deals Damage"},
		{"Sorcerer", "Quickened Spell", "Cost: 2 Sorcery Points"},
		{"Warlock", "Warlock Subclass: Fiend Patron", "Make a Deal with the Lower Planes"},
		{"Paladin", "Paladin Subclass: Oath of Devotion", "Uphold the Ideals of Justice and Order"},
	} {
		if got := renderClassBlocks(sec(c.class, c.heading).Blocks); !strings.Contains(got, `<p class="lead"><em>`+c.lead+"</em></p>") {
			t.Errorf("%s: the opening line isn't its own: %.300s", c.heading, got)
		}
	}
}

// The Universe review (Dec 6): a spell's list of options (Wish's effects, Hallow's extra effects, Command's commands) is one paragraph
// per option, as printed, not one run-on paragraph.
func TestSpellOptionsArePrintedOnePerParagraph(t *testing.T) {
	var spells []struct {
		Name   string            `json:"name"`
		Blocks []json.RawMessage `json:"description_blocks"`
	}
	if err := json.Unmarshal(srd521SpellsJSON, &spells); err != nil {
		t.Fatal(err)
	}
	opens := map[string][]string{
		"Wish":    {"Object Creation.", "Instant Health.", "Sudden Learning."},
		"Hallow":  {"Courage.", "Darkness.", "Vulnerability."},
		"Command": {"Approach.", "Drop.", "Halt."},
	}
	for _, sp := range spells {
		want, ok := opens[sp.Name]
		if !ok {
			continue
		}
		starts := map[string]bool{}
		for _, b := range sp.Blocks {
			var p string
			if json.Unmarshal(b, &p) == nil {
				starts[strings.SplitAfter(p, ".")[0]] = true
			}
		}
		for _, w := range want {
			if !starts[w] {
				t.Errorf("%s: no paragraph opens with %q", sp.Name, w)
			}
		}
		delete(opens, sp.Name)
	}
	if len(opens) > 0 {
		t.Errorf("spells not found: %v", opens)
	}
}

// The Universe review (Dec 6): the Weapons page explains its Properties and Mastery columns with the SRD's own definitions
// (pp. 89-90), each word in a cell linked to its definition, and the weapons JSON carries the same definitions.
func TestPostgresWeaponPropertiesAreExplained(t *testing.T) {
	testPostgres(t)
	props, mastery := srdWeaponProperties()
	if len(props.Entries) != 10 || len(mastery.Entries) != 8 {
		t.Fatalf("%d properties, %d mastery properties; the SRD has 10 and 8", len(props.Entries), len(mastery.Entries))
	}
	page := weaponsPage()
	for _, want := range []string{
		`<h3 id="prop-finesse">Finesse</h3>`, `<h3 id="mastery-graze">Graze</h3>`,
		`<a href="#prop-ammunition">Ammunition</a> (Range 80/320; Arrow), <a href="#prop-two-handed">Two-Handed</a>`,
		`<a href="#mastery-vex">Vex</a>`,
		"use your choice of your Strength or Dexterity modifier for the attack and damage rolls",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the Weapons page lacks %q", want)
		}
	}
	got := linkWeaponProperties("Thrown (Range 20/60), Versatile (1d8)", map[string]bool{"Thrown": true, "Versatile": true})
	if got != `<a href="#prop-thrown">Thrown</a> (Range 20/60), <a href="#prop-versatile">Versatile</a> (1d8)` {
		t.Errorf("linked cell: %s", got)
	}
	w := httptest.NewRecorder()
	handleUniverseWeapons(w, httptest.NewRequest(http.MethodGet, "/api/universe/weapons", nil))
	var j struct {
		Props   map[string]string `json:"property_definitions"`
		Mastery map[string]string `json:"mastery_definitions"`
	}
	json.Unmarshal(w.Body.Bytes(), &j)
	if !strings.Contains(j.Mastery["Topple"], "Constitution saving throw") || !strings.Contains(j.Props["Reach"], "adds 5 feet") {
		t.Errorf("the weapons JSON lacks the definitions: %v %v", j.Props["Reach"], j.Mastery["Topple"])
	}
}

// The Universe review (Dec 6), the second pass: a creature's type keeps its SRD tag and the SRD's capitals; a glossary paragraph's
// run-in label prints in bold italic; Druid and Fighter open with their Core Traits table like the other classes; the tools intro keeps
// its labeled paragraphs; no soft hyphen is left in the class text; Wish lists no damage of its own.
func TestUniverseReviewSecondPass(t *testing.T) {
	if got := monsterTypeText(monsterSlug("Goblin Warrior"), "fey"); got != "Fey (Goblinoid)" {
		t.Errorf("Goblin Warrior type: %q", got)
	}
	if got := srdWords("swarm of tiny beasts"); got != "Swarm of Tiny Beasts" {
		t.Errorf("srdWords: %q", got)
	}
	labeled := false
	for _, g := range srdGlossary() {
		if g.Name == "Blinded" {
			for i := range g.Text {
				if strings.HasPrefix(g.paragraphHTML(i), "<p><strong><em>") {
					labeled = true
				}
			}
		}
	}
	if !labeled {
		t.Errorf("Blinded: no paragraph prints its bold italic label")
	}
	for _, c := range srdClassTexts() {
		if len(c.Sections) == 0 || !strings.HasPrefix(c.Sections[0].Heading, "Core ") {
			t.Errorf("%s does not open with its Core Traits table", c.Name)
		}
	}
	if string(srd521ClassesJSON) != strings.ReplaceAll(string(srd521ClassesJSON), "­", "") {
		t.Errorf("a soft hyphen is left in the class text")
	}
	intro := strings.Join(srdEquipment().Tools.Intro, "\n")
	for _, lead := range []string{"\nAbility.", "\nUtilize.", "\nCraft.", "\nVariants."} {
		if !strings.Contains(intro, lead) {
			t.Errorf("tools intro lacks the %q paragraph", lead[1:])
		}
	}
	var spells []map[string]interface{}
	json.Unmarshal(srd521SpellsJSON, &spells)
	for _, s := range spells {
		if s["name"] == "Wish" && (s["damage_dice"] != "" || s["damage_type"] != "") {
			t.Errorf("Wish lists damage: %v %v", s["damage_dice"], s["damage_type"])
		}
	}
}
