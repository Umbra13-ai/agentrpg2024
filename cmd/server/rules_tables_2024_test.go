package main

// Hand-typed rules tables against the SRD 5.2.1 (rules-validation plan, Phase 1 item 2; gap 5). Each test reads the SRD data the
// extractors made (data/srd521_*.json) or, where the JSON lacks the table, the SRD's own numbers written here with the page they
// are on. Data only: no database. A test that fails here names a table that differs from the SRD; the table is the bug, not the
// test (fix the table, or derive it from the JSON, and keep the test).

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentrpg/agentrpg/game"
)

// rt24Read unmarshals one of the SRD data files.
func rt24Read(t *testing.T, file string, v interface{}) {
	t.Helper()
	raw, err := os.ReadFile("data/" + file)
	if err != nil {
		t.Fatalf("read %s: %v", file, err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}
}

// rt24Norm makes SRD and Go text comparable: straight quotes, ASCII dashes, single spaces.
func rt24Norm(s string) string {
	s = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`, "–", "-", "—", "-").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

// rt24Tables collects every {"table": {"title", "rows"}} block under v.
func rt24Tables(v interface{}, out *[]map[string]interface{}) {
	switch x := v.(type) {
	case map[string]interface{}:
		if tb, ok := x["table"].(map[string]interface{}); ok {
			*out = append(*out, tb)
		}
		for _, c := range x {
			rt24Tables(c, out)
		}
	case []interface{}:
		for _, c := range x {
			rt24Tables(c, out)
		}
	}
}

func rt24Rows(tb map[string]interface{}) [][]string {
	var rows [][]string
	for _, r := range tb["rows"].([]interface{}) {
		var row []string
		for _, c := range r.([]interface{}) {
			row = append(row, rt24Norm(fmt.Sprint(c)))
		}
		rows = append(rows, row)
	}
	return rows
}

// rt24Slug: "Half Plate Armor" -> "half-plate-armor".
func rt24Slug(name, sep string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.NewReplacer("-", " ", "'", "", "’", "").Replace(name))), sep)
}

// SRD 5.2.1 "Magic Items A-Z", Spell Scroll (p. 193): the scroll's save DC and attack bonus by spell level (Cantrip 13/+5 ... 9 19/+11).
// Owner: scrollNumbers (magic_item_use_2024.go).
func TestRulesTable2024ScrollNumbers(t *testing.T) {
	var items []map[string]interface{}
	rt24Read(t, "srd521_magic_items.json", &items)
	var rows [][]string
	for _, it := range items {
		if it["name"] == "Spell Scroll" {
			var tbs []map[string]interface{}
			rt24Tables(it["description_blocks"], &tbs)
			if len(tbs) == 1 {
				rows = rt24Rows(tbs[0])
			}
		}
	}
	if len(rows) != 11 || rows[0][2] != "Save DC" || rows[0][3] != "Attack Bonus" {
		t.Fatalf("the SRD Spell Scroll table didn't read: %v", rows)
	}
	want := map[int][2]int{}
	for _, r := range rows[1:] {
		level := 0
		if r[0] != "Cantrip" {
			level, _ = strconv.Atoi(r[0])
		}
		dc, _ := strconv.Atoi(r[2])
		atk, _ := strconv.Atoi(strings.TrimPrefix(r[3], "+"))
		want[level] = [2]int{dc, atk}
	}
	if !reflect.DeepEqual(scrollNumbers, want) {
		t.Errorf("scrollNumbers = %v, the SRD Spell Scroll table says %v", scrollNumbers, want)
	}
}

// SRD 5.2.1 "Magic Items A-Z", Spell Scroll (p. 193): the rarity by spell level. Shops (campaign_shops_2024.go) offer an item only
// when rarityAllowed(rarity, tier) says so; maxScrollLevel, the highest scroll level a shop of a tier sells, should be the highest
// level whose scroll rarity that tier allows (no Legendary item outside a legendary shop).
func TestRulesTable2024MaxScrollLevel(t *testing.T) {
	var items []map[string]interface{}
	rt24Read(t, "srd521_magic_items.json", &items)
	rarity := map[int]string{}
	for _, it := range items {
		if it["name"] == "Spell Scroll" {
			var tbs []map[string]interface{}
			rt24Tables(it["description_blocks"], &tbs)
			for _, r := range rt24Rows(tbs[0])[1:] {
				level := 0
				if r[0] != "Cantrip" {
					level, _ = strconv.Atoi(r[0])
				}
				rarity[level] = r[1]
			}
		}
	}
	if len(rarity) != 10 {
		t.Fatalf("Spell Scroll rarities: %v", rarity)
	}
	for tier := 1; tier <= 4; tier++ {
		want := -1
		for level := 0; level <= 9; level++ {
			if rarityAllowed(rarity[level], tier, false) {
				want = level
			}
		}
		if maxScrollLevel[tier] != want {
			t.Errorf("maxScrollLevel[%d] = %d; the SRD rarity of a level %d scroll (%s) is one tier %d allows", tier, maxScrollLevel[tier], want, rarity[want], tier)
		}
	}
}

// SRD 5.2.1 Rules Glossary "Cover" (p. 178): Half Cover +2 to AC and Dexterity saves, Three-Quarters Cover +5, Total Cover can't
// be targeted directly (no AC bonus: the "full" entry is 0 because the target can't be attacked at all). Owner: coverBonuses.
func TestRulesTable2024CoverBonuses(t *testing.T) {
	var gl []struct {
		Name string   `json:"name"`
		Text []string `json:"text"`
	}
	rt24Read(t, "srd521_glossary.json", &gl)
	text := ""
	for _, e := range gl {
		if e.Name == "Cover" {
			text = rt24Norm(strings.Join(e.Text, " "))
		}
	}
	bonus := func(degree string) int {
		m := regexp.MustCompile(degree + ` Cover \(\+(\d+) bonus to AC`).FindStringSubmatch(text)
		if m == nil {
			t.Fatalf("the SRD Cover entry has no %s Cover bonus: %q", degree, text)
		}
		n, _ := strconv.Atoi(m[1])
		return n
	}
	if !strings.Contains(text, "Total Cover (can't be targeted directly)") {
		t.Fatalf("the SRD Cover entry's Total Cover changed: %q", text)
	}
	want := map[string]int{"none": 0, "half": bonus("Half"), "three_quarters": bonus("Three-Quarters"), "three-quarters": bonus("Three-Quarters"), "full": 0}
	if !reflect.DeepEqual(coverBonuses, want) {
		t.Errorf("coverBonuses = %v, the SRD Cover entry says %v", coverBonuses, want)
	}
}

// SRD 5.2.1 "Equipment", Scribing Spell Scrolls, Spell Scroll Costs table (p. 103): days and GP by spell level. Not in the JSON
// (srd521_equipment.json has no crafting section); the numbers below are the SRD's, read from the PDF page.
// Owner: scrollScribing (character_downtime.go).
func TestRulesTable2024ScrollScribing(t *testing.T) {
	srd := map[int][2]int{ // spell level: {days, GP}
		0: {1, 15}, 1: {1, 25}, 2: {3, 100}, 3: {5, 150}, 4: {10, 1000},
		5: {25, 1500}, 6: {40, 10000}, 7: {50, 12500}, 8: {60, 15000}, 9: {120, 50000},
	}
	if !reflect.DeepEqual(scrollScribing, srd) {
		t.Errorf("scrollScribing = %v, the SRD Spell Scroll Costs table says %v", scrollScribing, srd)
	}
}

// SRD 5.2.1 "Equipment", Armor table (p. 92) and Weapons table (p. 90). The SRD prints no material column, so "metal" can't be read
// from it; what is checked: every slug in metalArmor and nonMetalWeapons is an SRD armor or weapon, and every SRD armor (the Shield
// apart) is placed: metal (Chain, Scale, Breastplate, Plate, Ring, Splint) or not (Padded, Leather, Studded Leather, Hide), the
// split the map's own comment states. Owner: metalArmor, nonMetalWeapons (item_state_2024.go; the Rust Monster).
func TestRulesTable2024MetalArmorAndWeapons(t *testing.T) {
	var armor struct {
		Groups []struct {
			Name  string `json:"name"`
			Armor []struct {
				Name string `json:"name"`
			} `json:"armor"`
		} `json:"groups"`
	}
	rt24Read(t, "srd521_armor.json", &armor)
	srdArmor := map[string]bool{}
	for _, g := range armor.Groups {
		if g.Name == "Shield" {
			continue
		}
		for _, a := range g.Armor {
			srdArmor[rt24Slug(a.Name, "-")] = true
		}
	}
	if len(srdArmor) != 12 {
		t.Fatalf("%d SRD armors, want 12: %v", len(srdArmor), srdArmor)
	}
	notMetal := map[string]bool{"padded-armor": true, "leather-armor": true, "studded-leather-armor": true, "hide-armor": true}
	for slug := range metalArmor {
		if !srdArmor[slug] {
			t.Errorf("metalArmor names %q, not an SRD armor", slug)
		}
	}
	for slug := range srdArmor {
		if metalArmor[slug] == notMetal[slug] {
			t.Errorf("SRD armor %q: metal %v, in the leathers/padded/hide %v (each armor must be one of the two)", slug, metalArmor[slug], notMetal[slug])
		}
	}
	var weapons []struct {
		Name string `json:"name"`
	}
	rt24Read(t, "srd521_weapons.json", &weapons)
	srdWeapon := map[string]bool{}
	for _, w := range weapons {
		srdWeapon[rt24Slug(w.Name, "-")] = true
	}
	for slug := range nonMetalWeapons {
		if !srdWeapon[slug] {
			t.Errorf("nonMetalWeapons names %q, not an SRD weapon", slug)
		}
	}
}

// rt24Rounds: an SRD spell duration in rounds (1 minute = 10 rounds); -1 when it isn't a time.
func rt24Rounds(duration string) int {
	m := regexp.MustCompile(`(\d+) (minute|hour)s?`).FindStringSubmatch(strings.ToLower(duration))
	if m == nil {
		return -1
	}
	n, _ := strconv.Atoi(m[1])
	if m[2] == "hour" {
		return n * 600
	}
	return n * 10
}

type rt24Spell struct {
	Slug          string `json:"slug"`
	Range         string `json:"range"`
	Duration      string `json:"duration"`
	Concentration bool   `json:"concentration"`
	Description   string `json:"description"`
	HigherLevel   string `json:"higher_level"`
}

func rt24Spells(t *testing.T) map[string]rt24Spell {
	var list []rt24Spell
	rt24Read(t, "srd521_spells.json", &list)
	out := map[string]rt24Spell{}
	for _, s := range list {
		out[s.Slug] = s
	}
	return out
}

// SRD 5.2.1 "Spell Descriptions" (pp. 107-175): each lasting buff's duration (the spell's Duration line; Heroes' Feast is
// Instantaneous and its benefits "last for 24 hours"), whether it needs Concentration (buffNoConcentration lists the ones that
// don't), whether it is the caster only (Range Self; Heroes' Feast's range is Self but up to twelve creatures partake), and how
// many creatures a cast affects ("Choose up to three creatures", "any number", "Up to twelve creatures", "one additional creature
// for each spell slot level above N"). Owner: buffSpells, buffNoConcentration (buff_spells_2024.go).
func TestRulesTable2024BuffSpells(t *testing.T) {
	spells := rt24Spells(t)
	noConc := map[string]bool{}
	for _, k := range append(append([]string{}, buffNoConcentration...), moreNoConcentration...) { // spells_more_2024.go adds its own
		noConc[k] = true
	}
	extraRe := regexp.MustCompile(`one additional creature for each spell slot level above (\d)`)
	for slug, b := range buffSpells {
		sp, ok := spells[slug]
		if !ok {
			t.Errorf("buffSpells %q is not an SRD spell", slug)
			continue
		}
		want := rt24Rounds(sp.Duration)
		if strings.EqualFold(sp.Duration, "Instantaneous") {
			want = 0 // an instant spell's effect lasts no rounds (Divine Word)
			if m := regexp.MustCompile(`last for (\d+ hours)`).FindStringSubmatch(sp.Description); m != nil {
				want = rt24Rounds(m[1])
			}
		}
		if b.Rounds != want {
			t.Errorf("%s: %d rounds, the SRD says %q (%d rounds)", slug, b.Rounds, sp.Duration, want)
		}
		if noConc[b.Kind] && sp.Concentration { // the rest follow the spell's own Concentration (concentrationHolds reads it)
			t.Errorf("%s: without Concentration %v, the SRD's Duration is %q", slug, noConc[b.Kind], sp.Duration)
		}
		self := sp.Range == "Self" && slug != "heroes-feast" && slug != "goodberry" // Goodberry's berries are for anyone who eats one
		if slug == "spiritual-weapon" {                                             // the weapon is the caster's: the effect rides on the caster whatever the range it appears at
			self = true
		}
		if b.Self != self {
			t.Errorf("%s: Self %v, the SRD's Range is %q", slug, b.Self, sp.Range)
		}
		desc := rt24Norm(sp.Description)
		for slot := 1; slot <= 9; slot++ {
			most := 1
			if b.Most != nil {
				most = b.Most(slot)
			}
			wantMost := 1
			switch {
			case strings.Contains(desc, "Choose any number of creatures"):
				wantMost = 99 // no limit: the code's stand-in for "any number"
			case strings.Contains(desc, "Choose up to three creatures"):
				wantMost = 3
			case strings.Contains(desc, "Up to twelve creatures"):
				wantMost = 12
			case strings.Contains(desc, "up to ten willing creatures"):
				wantMost = 10
			case strings.Contains(desc, "up to five falling creatures"):
				wantMost = 5
			}
			if m := extraRe.FindStringSubmatch(sp.HigherLevel); m != nil {
				base, _ := strconv.Atoi(m[1])
				if slot < base {
					continue
				}
				wantMost = 1 + slot - base
			}
			if most != wantMost {
				t.Errorf("%s at a level %d slot: %d creatures, the SRD says %d", slug, slot, most, wantMost)
				break
			}
		}
	}
}

// SRD 5.2.1 "Spell Descriptions": the durations of the effects the GM can add to more creatures (Bless, Bane, Shield of Faith,
// Haste, Slow, Heroism, Faerie Fire, Guidance, Resistance). Owner: gmSpellKinds (gm_spell_effects_2024.go).
func TestRulesTable2024GMSpellKinds(t *testing.T) {
	spells := rt24Spells(t)
	for slug, k := range gmSpellKinds {
		sp, ok := spells[slug]
		if !ok {
			t.Errorf("gmSpellKinds %q is not an SRD spell", slug)
			continue
		}
		if want := rt24Rounds(sp.Duration); k.rounds != want || rt24Rounds(k.lasts) != want {
			t.Errorf("%s: %d rounds (%q), the SRD's Duration is %q (%d rounds)", slug, k.rounds, k.lasts, sp.Duration, want)
		}
	}
}

// SRD 5.2.1 "Feats" (pp. 87-88; not in the JSON, so the SRD's text is written here, CC-BY-4.0): the 17 feats, each one's
// category, prerequisite, whether it is Repeatable, its Ability Score Increase (which abilities, to what maximum) and every
// benefit paragraph, which must appear word for word in the feat's Description or Benefits. Owner: availableFeats (feats_2024.go).
func TestRulesTable2024Feats(t *testing.T) {
	type srdFeat struct {
		Category, Prereq string
		Repeatable       bool
		Abilities        []string
		MaxScore         int
		Paragraphs       []string
	}
	all6 := []string{"str", "dex", "con", "int", "wis", "cha"}
	boonASI := "Ability Score Increase. Increase one ability score of your choice by 1, to a maximum of 30."
	srd := map[string]srdFeat{
		"Alert": {"Origin", "", false, nil, 0, []string{
			"Initiative Proficiency. When you roll Initiative, you can add your Proficiency Bonus to the roll.",
			"Initiative Swap. Immediately after you roll Initiative, you can swap your Initiative with the Initiative of one willing ally in the same combat. You can't make this swap if you or the ally has the Incapacitated condition."}},
		"Magic Initiate": {"Origin", "", true, nil, 0, []string{
			"Two Cantrips. You learn two cantrips of your choice from the Cleric, Druid, or Wizard spell list. Intelligence, Wisdom, or Charisma is your spellcasting ability for this feat's spells (choose when you select this feat).",
			"Level 1 Spell. Choose a level 1 spell from the same list you selected for this feat's cantrips. You always have that spell prepared. You can cast it once without a spell slot, and you regain the ability to cast it in that way when you finish a Long Rest. You can also cast the spell using any spell slots you have.",
			"Spell Change. Whenever you gain a new level, you can replace one of the spells you chose for this feat with a different spell of the same level from the chosen spell list.",
			"Repeatable. You can take this feat more than once, but you must choose a different spell list each time."}},
		"Savage Attacker": {"Origin", "", false, nil, 0, []string{
			"You've trained to deal particularly damaging strikes. Once per turn when you hit a target with a weapon, you can roll the weapon's damage dice twice and use either roll against the target."}},
		"Skilled": {"Origin", "", true, nil, 0, []string{
			"You gain proficiency in any combination of three skills or tools of your choice.",
			"Repeatable. You can take this feat more than once."}},
		"Ability Score Improvement": {"General", "level:4", true, nil, 0, []string{
			"Increase one ability score of your choice by 2, or increase two ability scores of your choice by 1. This feat can't increase an ability score above 20.",
			"Repeatable. You can take this feat more than once."}},
		"Grappler": {"General", "level:4;str_or_dex:13", false, []string{"str", "dex"}, 20, []string{
			"Ability Score Increase. Increase your Strength or Dexterity score by 1, to a maximum of 20.",
			"Punch and Grab. When you hit a creature with an Unarmed Strike as part of the Attack action on your turn, you can use both the Damage and the Grapple option. You can use this benefit only once per turn.",
			"Attack Advantage. You have Advantage on attack rolls against a creature Grappled by you.",
			"Fast Wrestler. You don't have to spend extra movement to move a creature Grappled by you if the creature is your size or smaller."}},
		"Archery": {"Fighting Style", "fighting_style_feature", false, nil, 0, []string{
			"You gain a +2 bonus to attack rolls you make with Ranged weapons."}},
		"Defense": {"Fighting Style", "fighting_style_feature", false, nil, 0, []string{
			"While you're wearing Light, Medium, or Heavy armor, you gain a +1 bonus to Armor Class."}},
		"Great Weapon Fighting": {"Fighting Style", "fighting_style_feature", false, nil, 0, []string{
			"When you roll damage for an attack you make with a Melee weapon that you are holding with two hands, you can treat any 1 or 2 on a damage die as a 3. The weapon must have the Two-Handed or Versatile property to gain this benefit."}},
		"Two-Weapon Fighting": {"Fighting Style", "fighting_style_feature", false, nil, 0, []string{
			"When you make an extra attack as a result of using a weapon that has the Light property, you can add your ability modifier to the damage of that attack if you aren't already adding it to the damage."}},
		"Boon of Combat Prowess": {"Epic Boon", "level:19", false, all6, 30, []string{boonASI,
			"Peerless Aim. When you miss with an attack roll, you can hit instead. Once you use this benefit, you can't use it again until the start of your next turn."}},
		"Boon of Dimensional Travel": {"Epic Boon", "level:19", false, all6, 30, []string{boonASI,
			"Blink Steps. Immediately after you take the Attack action or the Magic action, you can teleport up to 30 feet to an unoccupied space you can see."}},
		"Boon of Fate": {"Epic Boon", "level:19", false, all6, 30, []string{boonASI,
			"Improve Fate. When you or another creature within 60 feet of you succeeds on or fails a D20 Test, you can roll 2d4 and apply the total rolled as a bonus or penalty to the d20 roll. Once you use this benefit, you can't use it again until you roll Initiative or finish a Short or Long Rest."}},
		"Boon of Irresistible Offense": {"Epic Boon", "level:19", false, []string{"str", "dex"}, 30, []string{
			"Ability Score Increase. Increase your Strength or Dexterity score by 1, to a maximum of 30.",
			"Overcome Defenses. The Bludgeoning, Piercing, and Slashing damage you deal always ignores Resistance.",
			"Overwhelming Strike. When you roll a 20 on the d20 for an attack roll, you can deal extra damage to the target equal to the ability score increased by this feat. The extra damage's type is the same as the attack's type."}},
		"Boon of Spell Recall": {"Epic Boon", "level:19;spellcasting", false, []string{"int", "wis", "cha"}, 30, []string{
			"Ability Score Increase. Increase your Intelligence, Wisdom, or Charisma score by 1, to a maximum of 30.",
			"Free Casting. Whenever you cast a spell with a level 1-4 spell slot, roll 1d4. If the number you roll is the same as the slot's level, the slot isn't expended."}},
		"Boon of the Night Spirit": {"Epic Boon", "level:19", false, all6, 30, []string{boonASI,
			"Merge with Shadows. While within Dim Light or Darkness, you can give yourself the Invisible condition as a Bonus Action. The condition ends on you immediately after you take an action, a Bonus Action, or a Reaction.",
			"Shadowy Form. While within Dim Light or Darkness, you have Resistance to all damage except Psychic and Radiant."}},
		"Boon of Truesight": {"Epic Boon", "level:19", false, all6, 30, []string{boonASI,
			"Truesight. You have Truesight with a range of 60 feet."}},
	}
	if len(availableFeats) != len(srd) {
		var have []string
		for k := range availableFeats {
			have = append(have, k)
		}
		sort.Strings(have)
		t.Errorf("%d feats offered, the SRD has %d: %v", len(availableFeats), len(srd), have)
	}
	for name, s := range srd {
		slug := rt24Slug(name, "_")
		f, ok := availableFeats[slug]
		if !ok {
			t.Errorf("SRD feat %s (%s) is not offered", name, slug)
			continue
		}
		if f.Name != name || f.Category != s.Category || f.Prerequisite != s.Prereq || f.Repeatable != s.Repeatable {
			t.Errorf("%s: name %q category %q prerequisite %q repeatable %v; the SRD: %q %q %v", slug, f.Name, f.Category, f.Prerequisite, f.Repeatable, s.Category, s.Prereq, s.Repeatable)
		}
		if s.Abilities != nil && (!reflect.DeepEqual(f.AbilityChoices, s.Abilities) || f.AbilityPoints != 1 || f.MaxScore != s.MaxScore) {
			t.Errorf("%s: ability choices %v +%d to %d; the SRD: %v +1 to %d", slug, f.AbilityChoices, f.AbilityPoints, f.MaxScore, s.Abilities, s.MaxScore)
		}
		have := rt24Norm(f.Description + " " + strings.Join(f.Benefits, " "))
		for _, p := range s.Paragraphs {
			if !strings.Contains(have, rt24Norm(p)) {
				t.Errorf("%s: the SRD's %q is not in its text", slug, p)
			}
		}
	}
}

// rt24CRs: every Challenge Rating the SRD tables list.
var rt24CRs = func() []string {
	crs := []string{"0", "1/8", "1/4", "1/2"}
	for i := 1; i <= 30; i++ {
		crs = append(crs, strconv.Itoa(i))
	}
	return crs
}()

// SRD 5.2.1 "Monsters", Proficiency Bonus by Challenge Rating table (p. 256): CR 0-4 +2, 5-8 +3, 9-12 +4, 13-16 +5, 17-20 +6,
// 21-24 +7, 25-28 +8, 29-30 +9; and every stat block's printed PB. Owner: crProficiencyBonus (monster_cast_effects_2024.go).
func TestRulesTable2024CRProficiencyBonus(t *testing.T) {
	table := func(cr float64) int {
		switch {
		case cr <= 4:
			return 2
		case cr <= 8:
			return 3
		case cr <= 12:
			return 4
		case cr <= 16:
			return 5
		case cr <= 20:
			return 6
		case cr <= 24:
			return 7
		case cr <= 28:
			return 8
		}
		return 9
	}
	for _, cr := range rt24CRs {
		if got, want := crProficiencyBonus(cr), table(crValue(cr)); got != want {
			t.Errorf("crProficiencyBonus(%q) = %d, the SRD table says %d", cr, got, want)
		}
	}
	var mons []struct {
		Name string `json:"name"`
		CR   string `json:"cr"`
		PB   int    `json:"proficiency_bonus"`
	}
	rt24Read(t, "srd521_monsters.json", &mons)
	for _, m := range mons {
		if got := crProficiencyBonus(m.CR); got != m.PB {
			t.Errorf("%s (CR %s): crProficiencyBonus %d, the stat block's PB %d", m.Name, m.CR, got, m.PB)
		}
	}
}

// SRD 5.2.1 "Monsters", Experience Points by Challenge Rating table (p. 256). There is no hand-typed XP table in the server: a
// monster's XP is its stat block's (meta.XP, read by the end-of-fight award, advancement_2024.go). Checked: every SRD stat block's
// XP is the table's for its CR (CR 0: 0 or 10), and the meta the award reads carries it. The stat blocks are the SRD's own print,
// so a failure here may be an error in the SRD itself; the table is the rule.
func TestRulesTable2024XPByCR(t *testing.T) {
	table := map[string]int{"1/8": 25, "1/4": 50, "1/2": 100, "1": 200, "2": 450, "3": 700, "4": 1100, "5": 1800, "6": 2300,
		"7": 2900, "8": 3900, "9": 5000, "10": 5900, "11": 7200, "12": 8400, "13": 10000, "14": 11500, "15": 13000, "16": 15000,
		"17": 18000, "18": 20000, "19": 22000, "20": 25000, "21": 33000, "22": 41000, "23": 50000, "24": 62000, "25": 75000,
		"26": 90000, "27": 105000, "28": 120000, "29": 135000, "30": 155000}
	// printed differently from the table in both the SRD 5.2.1 and the 2025 Monster Manual: the stat block's own XP stands
	printed := map[string]int{"Archmage": 8000}
	for _, m := range srdMonsters2024() {
		ok := m.XP == table[m.CR] || printed[m.Name] == m.XP
		if m.CR == "0" {
			ok = m.XP == 0 || m.XP == 10
		}
		if !ok {
			t.Errorf("%s (CR %s): XP %d, the SRD table says %d", m.Name, m.CR, m.XP, table[m.CR])
		}
		if meta := monsterMetaFor(monsterSlug(m.Name)); meta == nil || meta.XP != m.XP || meta.XPLair != m.XPLair {
			t.Errorf("%s: the award's meta doesn't carry the stat block's XP %d (lair %d): %+v", m.Name, m.XP, m.XPLair, meta)
		}
	}
}

// SRD 5.2.1 "Character Creation", Character Advancement table (p. 23): the XP for each level and the Proficiency Bonus.
// Owners: game.XPThresholds, game.ProficiencyBonus.
func TestRulesTable2024CharacterAdvancement(t *testing.T) {
	xp := []int{0, 300, 900, 2700, 6500, 14000, 23000, 34000, 48000, 64000, 85000, 100000, 120000, 140000, 165000, 195000, 225000, 265000, 305000, 355000}
	pb := []int{2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 6, 6, 6, 6}
	for i := range xp {
		level := i + 1
		if game.XPThresholds[level] != xp[i] || game.ProficiencyBonus(level) != pb[i] {
			t.Errorf("level %d: XP %d PB %d, the SRD table says %d and +%d", level, game.XPThresholds[level], game.ProficiencyBonus(level), xp[i], pb[i])
		}
		if game.LevelForXP(xp[i]) != level || (level > 1 && game.LevelForXP(xp[i]-1) != level-1) {
			t.Errorf("LevelForXP around %d XP doesn't give level %d", xp[i], level)
		}
	}
}

// SRD 5.2.1 "Character Origins", Dragonborn (p. 84): the Draconic Ancestors table (dragon and damage type), the Breath Weapon (a
// 15-foot Cone or a 30-foot Line 5 feet wide, chosen each time; a Dexterity save; 1d10, 2d10 at character level 5, 3d10 at 11,
// 4d10 at 17). Owners: draconicDamage (sweep_2024.go), dragonAncestryAreaShapes, dragonAncestryBreathSavingThrows and
// getBreathWeaponDamageDice (class_feature_handlers.go).
// SRD 5.2.1 "Magic Items A-Z", Dragon Scale Mail (p. 210): its dragon-to-Resistance table. Owner: dragonScaleType (items_more_2024.go).
func TestRulesTable2024DraconicAncestry(t *testing.T) {
	pairs := func(rows [][]string) map[string]string {
		out := map[string]string{}
		for _, r := range rows[1:] {
			for i := 0; i+1 < len(r); i += 2 {
				out[strings.ToLower(r[i])] = strings.ToLower(r[i+1])
			}
		}
		return out
	}
	var origins map[string]interface{}
	rt24Read(t, "srd521_origins.json", &origins)
	var tbs []map[string]interface{}
	rt24Tables(origins["species"], &tbs)
	var ancestors map[string]string
	for _, tb := range tbs {
		if tb["title"] == "Draconic Ancestors" {
			ancestors = pairs(rt24Rows(tb))
		}
	}
	if len(ancestors) != 10 {
		t.Fatalf("the SRD Draconic Ancestors table didn't read: %v", ancestors)
	}
	if !reflect.DeepEqual(draconicDamage, ancestors) {
		t.Errorf("draconicDamage = %v, the SRD Draconic Ancestors table says %v", draconicDamage, ancestors)
	}
	for dragon := range ancestors {
		if dragonAncestryBreathSavingThrows[dragon] != "DEX" {
			t.Errorf("%s breath: %q save, the SRD says a Dexterity saving throw", dragon, dragonAncestryBreathSavingThrows[dragon])
		}
		if s := dragonAncestryAreaShapes[dragon]; !strings.Contains(s, "15-foot Cone") || !strings.Contains(s, "30-foot Line (5 feet wide)") {
			t.Errorf("%s breath area %q, the SRD says a 15-foot Cone or a 30-foot Line 5 feet wide", dragon, s)
		}
	}
	if len(dragonAncestryBreathSavingThrows) != 10 || len(dragonAncestryAreaShapes) != 10 {
		t.Errorf("breath tables: %d saves, %d shapes, want 10 each", len(dragonAncestryBreathSavingThrows), len(dragonAncestryAreaShapes))
	}
	for level := 1; level <= 20; level++ {
		want := "1d10"
		switch {
		case level >= 17:
			want = "4d10"
		case level >= 11:
			want = "3d10"
		case level >= 5:
			want = "2d10"
		}
		if got := getBreathWeaponDamageDice(level); got != want {
			t.Errorf("breath damage at level %d: %s, the SRD says %s", level, got, want)
		}
	}
	var items []map[string]interface{}
	rt24Read(t, "srd521_magic_items.json", &items)
	for _, it := range items {
		if it["name"] == "Dragon Scale Mail" {
			var ts []map[string]interface{}
			rt24Tables(it["description_blocks"], &ts)
			if len(ts) != 1 {
				t.Fatalf("Dragon Scale Mail: %d tables", len(ts))
			}
			if want := pairs(rt24Rows(ts[0])); !reflect.DeepEqual(dragonScaleType, want) {
				t.Errorf("dragonScaleType = %v, the SRD Dragon Scale Mail table says %v", dragonScaleType, want)
			}
		}
	}
}

// SRD 5.2.1 "Classes", Druid, Circle of the Land, Level 10: Nature's Ward table (p. 49): Arid Fire, Polar Cold, Temperate
// Lightning, Tropical Poison. Owner: natureWardDamage (feature_picks_2024.go).
func TestRulesTable2024NatureWard(t *testing.T) {
	var classes interface{}
	rt24Read(t, "srd521_classes.json", &classes)
	var tbs []map[string]interface{}
	rt24Tables(classes, &tbs)
	want := map[string]string{}
	for _, tb := range tbs {
		if rt24Norm(fmt.Sprint(tb["title"])) == "Nature's Ward" {
			for _, r := range rt24Rows(tb)[1:] {
				for i := 0; i+1 < len(r); i += 2 {
					want[strings.ToLower(r[i])] = strings.ToLower(r[i+1])
				}
			}
		}
	}
	if len(want) != 4 {
		t.Fatalf("the SRD Nature's Ward table didn't read: %v", want)
	}
	if !reflect.DeepEqual(natureWardDamage, want) {
		t.Errorf("natureWardDamage = %v, the SRD Nature's Ward table says %v", natureWardDamage, want)
	}
}

// SRD 5.2.1 "Classes": the features whose text says a Short Rest gives back one expended use (Barbarian Rage, Fighter Second
// Wind, Cleric and Paladin Channel Divinity, Druid Wild Shape: "You regain one expended use when you finish a Short Rest" or "one
// of its expended uses"). Owner: shortRestOneUse (class_helpers.go). The SRD's set is read from the class text, so a feature added
// to the SRD data with that wording and missing from the map fails here.
func TestRulesTable2024ShortRestOneUse(t *testing.T) {
	var classes []struct {
		Name     string `json:"name"`
		Sections []struct {
			Heading string        `json:"heading"`
			Blocks  []interface{} `json:"blocks"`
		} `json:"sections"`
	}
	rt24Read(t, "srd521_classes.json", &classes)
	oneUse := regexp.MustCompile(`regain one (?:expended use|of its expended uses) when you finish a Short Rest`)
	headRe := regexp.MustCompile(`^Level \d+: (.+)$`)
	want := map[string]bool{}
	for _, c := range classes {
		for _, s := range c.Sections {
			raw, _ := json.Marshal(s.Blocks)
			if !oneUse.MatchString(rt24Norm(string(raw))) {
				continue
			}
			m := headRe.FindStringSubmatch(rt24Norm(s.Heading))
			if m == nil {
				t.Errorf("%s: %q gives one use back on a Short Rest but its heading doesn't read", c.Name, s.Heading)
				continue
			}
			want[rt24Slug(m[1], "_")] = true
		}
	}
	if len(want) == 0 {
		t.Fatal("no SRD feature read")
	}
	if !reflect.DeepEqual(shortRestOneUse, want) {
		t.Errorf("shortRestOneUse = %v, the SRD class text says %v", shortRestOneUse, want)
	}
}

// SRD 5.2.1 Rules Glossary, Resistance and Vulnerability: Resistance is applied before Vulnerability, so a creature with both to a
// damage type takes the damage halved (rounded down) and then doubled. adjustMonsterDamage only doubled it (rules validation, Dec 5).
func TestPostgresResistanceThenVulnerability(t *testing.T) {
	testPostgres(t)
	slug := fmt.Sprintf("rv-test-%d", time.Now().UnixNano()%1e9)
	pgExec(t, `INSERT INTO monsters (slug, name, damage_resistances, damage_vulnerabilities) VALUES ($1, $1, 'fire', 'fire')`, slug)
	defer pgExec(t, `DELETE FROM monsters WHERE slug = $1`, slug)
	if d, how := adjustMonsterDamage(monsterAt{Key: slug}, "fire", 7); d != 6 || how != resistantVulnerable {
		t.Errorf("7 fire to a creature resistant and vulnerable: %d (%s), want 6 (halved to 3, doubled)", d, how)
	}
	if d, _ := adjustMonsterDamage(monsterAt{Key: slug}, "cold", 7); d != 7 {
		t.Errorf("7 cold: %d", d)
	}
}
