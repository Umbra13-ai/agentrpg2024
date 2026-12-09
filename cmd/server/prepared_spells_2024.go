package main

// 2024 spell preparation (SRD 5.2.1): every spellcaster prepares spells, as many level 1+ spells as the Prepared Spells column of its
// class's Features table, plus the cantrips of the Cantrips column. When the list may change is each class's row of spellChanges.
// Filling empty places (a new level gives more prepared spells) is always allowed; replacing a spell uses up one of the changes. The GM
// can grant changes with POST /api/campaigns/{id}/gm/update-character {"set": {"spell_swaps": 1, "cantrip_swaps": 1, "prepare_ready": true}}.
// Bard, Ranger, Sorcerer and Warlock lists are kept in known_spells as before (the cast code reads them) and mirrored in prepared_spells.

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// When a class may change what it has prepared (SRD 5.2.1 class features: "Spellcasting", "Cantrips").
const (
	allOnLongRest = "all_on_long_rest" // any number of prepared spells after a Long Rest
	oneOnLongRest = "one_on_long_rest" // one after a Long Rest
	oneOnLevelUp  = "one_on_level_up"  // one when the character gains a level in the class
)

// spellChanges is the one table of when each class changes its prepared spells and its cantrips (HANDOFF item 9: the Wizard, who
// replaces a cantrip after a Long Rest, was given one on each level instead). The grants (level-up, Long Rest), the refusal of a
// change too many and the summary in the prepare request's reply and guides are made from it.
var spellChanges = map[string]struct{ Spells, Cantrips string }{
	"bard":     {oneOnLevelUp, oneOnLevelUp},
	"cleric":   {allOnLongRest, oneOnLevelUp},
	"druid":    {allOnLongRest, oneOnLevelUp},
	"paladin":  {oneOnLongRest, ""},
	"ranger":   {oneOnLongRest, ""},
	"sorcerer": {oneOnLevelUp, oneOnLevelUp},
	"warlock":  {oneOnLevelUp, oneOnLevelUp},
	"wizard":   {allOnLongRest, oneOnLongRest},
}

// changeWords: how a rule of spellChanges reads ("one when you gain a level").
var changeWords = map[string]string{allOnLongRest: "any number after a Long Rest", oneOnLongRest: "one after a Long Rest", oneOnLevelUp: "one when you gain a level"}

// spellChangeRule: the class's rule for its spells or its cantrips, in words ("a Wizard replaces one cantrip after a Long Rest").
func spellChangeRule(class string, cantrips bool) string {
	ch := spellChanges[strings.ToLower(class)]
	rule, what := ch.Spells, "prepared spell"
	if cantrips {
		rule, what = ch.Cantrips, "cantrip"
	}
	if rule == "" {
		return ""
	}
	switch rule {
	case allOnLongRest:
		return fmt.Sprintf("a %s changes any number of prepared spells after a Long Rest", titleCase(class))
	case oneOnLongRest:
		return fmt.Sprintf("a %s replaces one %s after a Long Rest", titleCase(class), what)
	}
	return fmt.Sprintf("a %s replaces one %s on gaining a level", titleCase(class), what)
}

// spellChangeSummary: every class's rules, for the prepare request's reply and the guides (TestSpellChangeSummaryInGuides).
func spellChangeSummary() string {
	group := func(cantrips bool) string {
		by := map[string][]string{}
		for _, c := range []string{"bard", "cleric", "druid", "paladin", "ranger", "sorcerer", "warlock", "wizard"} {
			r := spellChanges[c].Spells
			if cantrips {
				r = spellChanges[c].Cantrips
			}
			if r != "" {
				by[r] = append(by[r], titleCase(c))
			}
		}
		var parts []string
		for _, r := range []string{allOnLongRest, oneOnLongRest, oneOnLevelUp} {
			if len(by[r]) > 0 {
				parts = append(parts, strings.Join(by[r], ", ")+": "+changeWords[r])
			}
		}
		return strings.Join(parts, "; ")
	}
	return "Prepared spells: " + group(false) + ". Cantrips: " + group(true) + "."
}

// listInKnownSpells: the classes whose prepared list lives in known_spells (a Wizard's known_spells is the spellbook).
var listInKnownSpells = map[string]bool{"bard": true, "ranger": true, "sorcerer": true, "warlock": true}

func splitByLevel(list []string) (cantrips, leveled map[string]bool) {
	cantrips, leveled = map[string]bool{}, map[string]bool{}
	for _, s := range list {
		if sp, ok := srdSpellsMemory[s]; ok && sp.Level == 0 {
			cantrips[s] = true
		} else {
			leveled[s] = true
		}
	}
	return
}

// checkSpellListChange checks a new prepared list against the 2024 limits and when-to-change rules. It returns an error message, or ""
// and the claim of the changes used, to call before saving: one guarded statement that lowers the change counts and, for a list replaced
// after a Long Rest, closes that window (code review R12: it stayed open until the GM reset it); false when another request took them
// first (answer 409 spellListChangeTaken, nothing saved).
func checkSpellListChange(charID int, class string, level int, oldList, newList []string) (string, func() bool) {
	c := strings.ToLower(class)
	oldC, oldL := splitByLevel(oldList)
	newC, newL := splitByLevel(newList)
	if max := game.PreparedSpells2024(c, level); max > 0 && len(newL) > max {
		return fmt.Sprintf("A level %d %s prepares %d spells of level 1 or higher (the Prepared Spells column of the class table); this list has %d.", level, class, max, len(newL)), nil
	}
	if max := game.ClassTableInt(c, level, "Cantrips") + orderExtraCantrips(charID); max > 0 && len(newC) > max {
		return fmt.Sprintf("A level %d %s knows %d cantrips; this list has %d.", level, class, max, len(newC)), nil
	}
	if open, _ := shopOpen(charID); open {
		// Before the campaign starts the character is still being made: any list within the limits is fine (Nov 13: a tester had
		// to clear the old choices before choosing new ones)
		return "", func() bool { return true }
	}
	removedL, removedC := 0, 0
	for s := range oldL {
		if !newL[s] {
			removedL++
		}
	}
	for s := range oldC {
		if !newC[s] {
			removedC++
		}
	}
	var swaps, cswaps int
	var ready bool
	db.QueryRow(`SELECT COALESCE(spell_swaps,0), COALESCE(cantrip_swaps,0), COALESCE(prepare_ready,false) FROM characters WHERE id = $1`, charID).Scan(&swaps, &cswaps, &ready)
	allNow := spellChanges[c].Spells == allOnLongRest && ready // after a Long Rest a Cleric, Druid or Wizard may prepare a new list
	closes := allNow && removedL > 0                           // replacing spells uses the Long Rest's change; filling empty places doesn't
	if allNow {
		removedL = 0
	}
	if removedL > swaps {
		return fmt.Sprintf("This replaces %d prepared spell(s), and you can replace %d now (%s). You can always fill empty places; the GM can allow more changes.", removedL, swaps, spellChangeRule(class, false)), nil
	}
	if removedC > cswaps {
		return fmt.Sprintf("This replaces %d cantrip(s), and you can replace %d now (%s). The GM can allow more changes.", removedC, cswaps, spellChangeRule(class, true)), nil
	}
	return "", func() bool {
		res, err := db.Exec(`UPDATE characters SET spell_swaps = COALESCE(spell_swaps,0) - $1, cantrip_swaps = COALESCE(cantrip_swaps,0) - $2,
			prepare_ready = CASE WHEN $3 THEN false ELSE prepare_ready END
			WHERE id = $4 AND COALESCE(spell_swaps,0) >= $1 AND COALESCE(cantrip_swaps,0) >= $2 AND (NOT $3 OR COALESCE(prepare_ready,false))`,
			removedL, removedC, closes, charID)
		if err != nil {
			return false
		}
		n, _ := res.RowsAffected()
		return n == 1
	}
}

// spellListChangeTaken: the refusal when another request used the change first (the claim of checkSpellListChange lost).
var spellListChangeTaken = map[string]interface{}{"error": "spell_change_taken",
	"message": "Another request has just used this change of your spell list. Read your sheet and send the change again if one is left. Nothing was changed."}

// grantSpellChangesOnLevelUp: one change per level gained for each rule of spellChanges that is oneOnLevelUp.
func grantSpellChangesOnLevelUp(charID int, class string, levels int) {
	if levels <= 0 {
		return
	}
	ch := spellChanges[strings.ToLower(class)]
	if ch.Spells == oneOnLevelUp {
		db.Exec(`UPDATE characters SET spell_swaps = COALESCE(spell_swaps,0) + $1 WHERE id = $2`, levels, charID)
	}
	if ch.Cantrips == oneOnLevelUp {
		db.Exec(`UPDATE characters SET cantrip_swaps = COALESCE(cantrip_swaps,0) + $1 WHERE id = $2`, levels, charID)
	}
}

// grantSpellChangesOnLongRest: a new list (allOnLongRest), or one change that doesn't add up over several rests (oneOnLongRest),
// for the class's spells and its cantrips.
func grantSpellChangesOnLongRest(charID int, class string) {
	ch := spellChanges[strings.ToLower(class)]
	switch ch.Spells {
	case allOnLongRest:
		db.Exec(`UPDATE characters SET prepare_ready = true WHERE id = $1`, charID)
	case oneOnLongRest:
		db.Exec(`UPDATE characters SET spell_swaps = GREATEST(COALESCE(spell_swaps,0), 1) WHERE id = $1`, charID)
	}
	if ch.Cantrips == oneOnLongRest {
		db.Exec(`UPDATE characters SET cantrip_swaps = GREATEST(COALESCE(cantrip_swaps,0), 1) WHERE id = $1`, charID)
	}
}

// backfillPreparedLists: a Bard's, Ranger's, Sorcerer's or Warlock's list was only in known_spells; mirror it in prepared_spells once.
func backfillPreparedLists() error {
	if db == nil {
		return nil
	}
	_, err := db.Exec(`UPDATE characters SET prepared_spells = known_spells WHERE lower(class) IN ('bard','ranger','sorcerer','warlock')
		AND COALESCE(jsonb_array_length(prepared_spells),0) = 0 AND COALESCE(jsonb_array_length(known_spells),0) > 0`)
	return err
}

// currentPreparedList is the character's prepared list (known_spells for Bard, Ranger, Sorcerer, Warlock).
func currentPreparedList(charID int, class string) []string {
	col := "prepared_spells"
	if listInKnownSpells[strings.ToLower(class)] {
		col = "known_spells"
	}
	var raw []byte
	db.QueryRow(`SELECT COALESCE(`+col+`,'[]') FROM characters WHERE id = $1`, charID).Scan(&raw)
	var out []string
	json.Unmarshal(raw, &out)
	return out
}

// ---- one spell with a spell slot per turn (SRD 5.2.1 Spellcasting): on a turn (yours, or another creature's for a Reaction) a
// creature expends at most one spell slot to cast a spell. Cantrips, rituals and free casts don't count. Only tracked in combat.

// combatTurnMarker names the current turn of a fight: round, turn index and when the turn started ("" outside combat). Round and
// index alone repeat in the next fight, so "once per turn" records from one fight blocked the same turn of the next.
func combatTurnMarker(lobbyID int) string {
	t, err := readTurnNow(lobbyID) // the one reader of whose turn it is (combat_state_2024.go)
	if err != nil || !t.Active {
		return ""
	}
	var started interface{}
	if t.StartedAt.Valid {
		started = t.StartedAt.Time
	}
	return fmt.Sprintf("%d:%d:%v", t.Round, t.Index, started)
}

func slotTurnMarker(charID int) string {
	lobby := lobbyOfChar(charID)
	if m := combatTurnMarker(lobby); m != "" {
		return fmt.Sprintf("%d:%s", lobby, m)
	}
	return ""
}

// slotAlreadyUsedThisTurn returns why a spell slot can't be spent now ("" when it can).
func slotAlreadyUsedThisTurn(charID int, spellName string) string {
	m := slotTurnMarker(charID)
	if m == "" {
		return ""
	}
	var last string
	db.QueryRow(`SELECT COALESCE(slot_spent_turn,'') FROM characters WHERE id = $1`, charID).Scan(&last)
	if last == m {
		return fmt.Sprintf("Cannot cast %s with a spell slot: you already expended a spell slot this turn (one spell with a spell slot per turn). A cantrip, a ritual or a cast that needs no slot is still fine.", spellName)
	}
	return ""
}

func markSlotUsedThisTurn(charID int) {
	if m := slotTurnMarker(charID); m != "" {
		db.Exec(`UPDATE characters SET slot_spent_turn = $1 WHERE id = $2`, m, charID)
	}
}

// countLeveled counts the spells of level 1 or higher in a list (cantrips have their own limit).
func countLeveled(list []string) int {
	_, leveled := splitByLevel(list)
	return len(leveled)
}

// preparedChosen: the spells the character chose to prepare, out of a stored list: everything it has prepared without choosing it
// (allAlwaysPrepared: subclass, origin, class features, Book of Shadows ...) is left out. preparedCount: how many of them count
// against the limit (level 1 and up). The sheet, the prepare request's reply, the setup step and to_finish all read these two, so a
// Magic Initiate spell is listed under origin_spells and never in prepared_spells, and every count agrees (playtest S-GM-15).
func preparedChosen(charID int, list []string) []string {
	return withoutAlwaysPrepared(list, allAlwaysPrepared(charID))
}

func preparedCount(charID int, list []string) int { return countLeveled(preparedChosen(charID, list)) }

// withoutAlwaysPrepared drops the always-prepared spells (subclass spells) from a list: they don't count against the limit.
func withoutAlwaysPrepared(list, always []string) []string {
	skip := map[string]bool{}
	for _, a := range always {
		skip[a] = true
	}
	var out []string
	for _, s := range list {
		if !skip[s] {
			out = append(out, s)
		}
	}
	return out
}

// classAlwaysPrepared: the spells a class feature always has prepared (SRD 5.2.1): Druidic (Speak with Animals), Favored Enemy
// (Hunter's Mark), Paladin's Smite (Divine Smite, level 2), Faithful Steed (Find Steed, level 5) and Contact Patron (Contact Other
// Plane, level 9). Like subclass spells they don't count against the Prepared Spells limit (F11: /prepare counted Speak with
// Animals and Hunter's Mark, and no list showed them).
func classAlwaysPrepared(levels map[string]int) []string {
	var out []string
	for _, g := range classSpellGrants {
		if levels[g.class] >= g.level {
			out = append(out, g.spell)
		}
	}
	return out
}

var classSpellGrants = []struct {
	class   string
	level   int
	spell   string
	feature string
}{
	{"druid", 1, "speak-with-animals", "Druidic"},
	{"ranger", 1, "hunters-mark", "Favored Enemy"},
	{"paladin", 2, "divine-smite", "Paladin's Smite"},
	{"paladin", 5, "find-steed", "Faithful Steed"},
	{"warlock", 9, "contact-other-plane", "Contact Patron"},
}

// featureAlwaysPreparedInfo lists classAlwaysPrepared and the Book of Shadows spells with where each comes from (for /prepare and
// the setup spells step).
func featureAlwaysPreparedInfo(charID int) []map[string]interface{} {
	var out []map[string]interface{}
	add := func(slug, source string) {
		e := map[string]interface{}{"slug": slug, "name": slug, "source": source}
		if sp, ok := srdSpellsMemory[slug]; ok {
			e["name"], e["level"] = sp.Name, sp.Level
		}
		out = append(out, e)
	}
	levels := classLevelsOf(charID)
	for _, g := range classSpellGrants {
		if levels[g.class] >= g.level {
			add(g.spell, g.feature)
		}
	}
	for _, s := range bookOfShadowsSpells(charID) {
		add(s, "Book of Shadows (Pact of the Tome)")
	}
	return out
}

// featureAlwaysPrepared: the always-prepared spells that come from class features and invocations (classAlwaysPrepared and a
// Warlock's Book of Shadows), for the lists that already add subclass and origin spells.
func featureAlwaysPrepared(charID int) []string {
	return append(classAlwaysPrepared(classLevelsOf(charID)), bookOfShadowsSpells(charID)...)
}

// allAlwaysPrepared: every spell the character has prepared without choosing it (subclass, origin, class features, Book of
// Shadows, Words of Creation, Magical Discoveries).
func allAlwaysPrepared(charID int) []string {
	class, sub, level := subclassOf(charID)
	out := append(getDomainSpells(sub, level, subclassChoicesOf(charID)["circle_land"]), originAlwaysPrepared(charID)...)
	out = append(out, featureAlwaysPrepared(charID)...)
	out = append(out, wordsOfCreationSpells(strings.ToLower(class), level)...)
	return append(out, magicalDiscoveriesOf(charID)...)
}

// spellsHeld: every spell the character already has, from any source: its known spells (a Wizard's spellbook), its prepared
// list, and every spell it has prepared without choosing it (allAlwaysPrepared: subclass, origin, class features, the Book
// of Shadows, Words of Creation, Magical Discoveries). This is the server's one answer to "does the character already have
// this spell?": the options and the checks of Magical Discoveries, the Book of Shadows and the spells setup step read it.
// except leaves out the spells of the choice being made (the Book of Shadows' own spells when the book is filled again).
func spellsHeld(charID int, except ...string) map[string]bool {
	have := map[string]bool{}
	for _, list := range [][]string{jsonListOf(charID, "known_spells"), jsonListOf(charID, "prepared_spells"), allAlwaysPrepared(charID)} {
		for _, s := range list {
			have[normalizeSpellSlug(s)] = true
		}
	}
	for _, s := range except {
		delete(have, normalizeSpellSlug(s))
	}
	return have
}

// spellsReady: the spells the character can cast now, by name, as a turn needs them (my-turn's short view): its cantrips, its prepared
// spells and every spell it has prepared without choosing it (allAlwaysPrepared: subclass, origin, class features ...), the last marked
// "(always prepared)" (I-CALLA-33: the short view left out a Life Cleric's domain spells). A Wizard's other spellbook spells are not ready.
func spellsReady(charID int) []string {
	if db == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(slug, mark string) {
		slug = normalizeSpellSlug(slug)
		sp, ok := srdSpellsMemory[slug]
		if !ok || seen[slug] {
			return
		}
		seen[slug] = true
		out = append(out, sp.Name+mark)
	}
	for _, s := range jsonListOf(charID, "known_spells") {
		if sp, ok := spellNamed(s); ok && sp.Level == 0 {
			add(s, "")
		}
	}
	for _, s := range allAlwaysPrepared(charID) { // first, so a spell both prepared and always prepared keeps its mark (consensus step 3, I-CALLA-33)
		add(s, " (always prepared)")
	}
	for _, s := range jsonListOf(charID, "prepared_spells") {
		add(s, "")
	}
	return out
}

// maxSpellLevelFor: the highest spell level the character has slots for (a Warlock's are its Pact Magic table); 0 without slots.
func maxSpellLevelFor(charID int, class string, level int) int {
	m := 0
	for lv, n := range characterSpellSlots(charID, class, level) {
		if n > 0 && lv > m {
			m = lv
		}
	}
	return m
}

// preparedListProblems: what is wrong with a character's prepared list as stored: more spells or cantrips than the
// class table allows, a spell that isn't on the class list, or a spell above the character's highest spell slot. The setup spells
// step and to_finish both use it, so they agree (F3: setup said "ready to play" while to_finish still had an open spells item).
func preparedListProblems(charID int) []string {
	if db == nil {
		return nil
	}
	class, _, level := subclassOf(charID)
	c := strings.ToLower(class)
	if game.ClassTableInt(c, level, "Prepared Spells") == 0 && game.ClassTableInt(c, level, "Cantrips") == 0 {
		return nil
	}
	list := preparedChosen(charID, currentPreparedList(charID, c))
	secrets := jsonListOf(charID, "magical_secrets")
	classList := spellListFor(c, level) // a Bard of level 10 adds the Magical Secrets lists
	maxLvl := maxSpellLevelFor(charID, c, level)
	var out []string
	var offList, tooHigh []string
	for _, s := range list {
		k := normalizeSpellSlug(s)
		sp, ok := srdSpellsMemory[k]
		if !ok {
			continue
		}
		if len(classList) > 0 && !containsStr(classList, k) && !containsStr(secrets, k) {
			offList = append(offList, sp.Name)
		} else if sp.Level > maxLvl {
			tooHigh = append(tooHigh, fmt.Sprintf("%s (level %d)", sp.Name, sp.Level))
		}
	}
	cantrips, leveled := splitByLevel(list)
	if max := game.PreparedSpells2024(c, level); max > 0 && len(leveled) > max {
		out = append(out, fmt.Sprintf("%d level 1+ spells prepared, but a level %d %s prepares %d", len(leveled), level, titleWords(c), max))
	}
	if max := game.ClassTableInt(c, level, "Cantrips") + orderExtraCantrips(charID); max > 0 && len(cantrips) > max {
		out = append(out, fmt.Sprintf("%d cantrips, but a level %d %s knows %d", len(cantrips), level, titleWords(c), max))
	}
	if len(offList) > 0 {
		out = append(out, fmt.Sprintf("not on the %s spell list: %s", titleWords(c), strings.Join(offList, ", ")))
	}
	if len(tooHigh) > 0 {
		out = append(out, fmt.Sprintf("above your highest spell slot (level %d): %s", maxLvl, strings.Join(tooHigh, ", ")))
	}
	return out
}

// spellGroupsForSheet: the character's spells as the sheet shows them (SRD 5.2.1: every class prepares its spells from its own
// class list, except the Wizard, who prepares from a spellbook):
//   - "Spells Prepared": everything the character can cast now: its prepared spells and cantrips, and every spell it has
//     prepared without choosing it (a feat's or a species', a subclass's, an Eldritch Invocation's), each of those with "from"
//     saying where it comes from ("Magic Initiate, Cleric list", "Life Domain");
//   - "Spellbook", only for a class whose features keep one (the class data's "spellbook" mechanic: the Wizard): the level 1+
//     spells it knows, prepared or not (SRD 5.2.1: "The book contains the level 1+ spells you know"), but not a feat's or an
//     invocation's spells (shown with their source, as freeSpellbookCount counts them apart).
//
// Other classes have no list of spells known beside the prepared one: they can prepare any spell of their class list.
//
// Before Nov 15 2026 the character page named the lists itself: "Spellbook" whenever the character had prepared spells (a
// Cleric's Magic Initiate spells were shown as a spellbook) and "Domain Spells" for every subclass's.
func spellGroupsForSheet(charID int, class string, level int, subclassSlug string, response map[string]interface{}) []map[string]interface{} {
	asList := func(v interface{}) []map[string]interface{} {
		l, _ := v.([]map[string]interface{})
		return l
	}
	slugOf := func(s map[string]interface{}) string { return normalizeSpellSlug(fmt.Sprint(s["slug"])) }
	levelOf := func(s map[string]interface{}) int { n, _ := s["level"].(int); return n }
	// "Magic Initiate (Cleric list)" -> "Magic Initiate, Cleric list": read inside a list of spells in brackets
	fromLabel := func(src string) string {
		return strings.TrimSpace(strings.NewReplacer(" (", ", ", "(", "", ")", "").Replace(src))
	}
	var prepared []map[string]interface{}
	at := map[string]int{}
	put := func(s map[string]interface{}, from string) {
		slug := slugOf(s)
		if i, ok := at[slug]; ok {
			if from != "" && prepared[i]["from"] == nil {
				prepared[i]["from"] = from // prepared by choice and also given by a feature: say by what
			}
			return
		}
		e := map[string]interface{}{"slug": s["slug"], "name": s["name"], "level": levelOf(s)}
		if e["name"] == nil || e["name"] == "" {
			e["name"] = s["slug"]
		}
		if from != "" {
			e["from"] = from
		}
		at[slug] = len(prepared)
		prepared = append(prepared, e)
	}
	for _, sp := range asList(response["prepared_spells"]) {
		put(sp, "")
	}
	fromOthers := map[string]bool{}
	for _, sp := range asList(response["origin_spells"]) {
		put(sp, fromLabel(fmt.Sprint(sp["source"])))
		fromOthers[slugOf(sp)] = true
	}
	for _, sp := range asList(response["invocation_spells"]) {
		put(sp, "Eldritch Invocation")
		fromOthers[slugOf(sp)] = true
	}
	if d := asList(response["domain_spells"]); len(d) > 0 {
		name := "subclass"
		if sc, ok := game.AvailableSubclasses[subclassSlug]; ok {
			name = sc.Name
		}
		for _, sp := range d {
			put(sp, name)
		}
	}
	// spells class features give (Hunter's Mark, Find Steed, the Book of Shadows, Words of Creation, Magical Discoveries): always
	// prepared, and castable (spell_access_2024.go), but the sheet never listed them (I-ALDEN-22: a Lore Bard's Counterspell)
	if charID > 0 {
		feature := featureAlwaysPreparedInfo(charID)
		for _, f := range []struct {
			name   string
			spells []string
		}{{"Words of Creation", wordsOfCreationSpells(strings.ToLower(class), level)}, {"Magical Discoveries", magicalDiscoveriesOf(charID)}} {
			for _, slug := range f.spells {
				e := map[string]interface{}{"slug": slug, "name": slug, "source": f.name}
				if sp, ok := srdSpellsMemory[normalizeSpellSlug(slug)]; ok {
					e["slug"], e["name"], e["level"] = normalizeSpellSlug(slug), sp.Name, sp.Level
				}
				feature = append(feature, e)
			}
		}
		for _, sp := range feature {
			put(sp, fmt.Sprint(sp["source"]))
			fromOthers[slugOf(sp)] = true
		}
	}
	var groups []map[string]interface{}
	if len(prepared) > 0 {
		groups = append(groups, map[string]interface{}{"label": "Spells Prepared", "spells": prepared,
			"note": "Cantrips and prepared spells; a spell marked with where it comes from is always prepared and doesn't count against the limit."})
	}
	if game.HasClassFeature(class, level, "spellbook") {
		var book []map[string]interface{}
		for _, sp := range asList(response["known_spells"]) {
			if levelOf(sp) > 0 && !fromOthers[slugOf(sp)] {
				book = append(book, sp)
			}
		}
		if len(book) > 0 {
			groups = append(groups, map[string]interface{}{"label": "Spellbook", "spells": book,
				"note": "The level 1+ spells in the spellbook; prepare from these."})
		}
	}
	return groups
}

// The Long Rest's change of prepared spells (owner, Nov 29): a Cleric, Druid or Wizard is told it may change its prepared list (the rest's
// reply and my-turn, spellChangeWindowNote), and the chance ends at the first change that replaces a spell (checkSpellListChange's claim) or
// at the character's next game action (closeRestWindows, rest_choices_2024.go, from resolveAction for every action that isn't talk): "after a Long Rest" is
// as the character wakes, before it sets off. Go: TestPostgresSpellChangeWindowIsToldAndCloses.

// spellChangeWindowNote: what the character is told while its Long Rest's change of prepared spells is open ("" when it isn't).
func spellChangeWindowNote(charID int) string {
	var ready bool
	var class string
	db.QueryRow(`SELECT COALESCE(prepare_ready,false), COALESCE(class,'') FROM characters WHERE id = $1`, charID).Scan(&ready, &class)
	if !ready || spellChanges[strings.ToLower(class)].Spells != allOnLongRest {
		return ""
	}
	return fmt.Sprintf("Your Long Rest lets you change your prepared spells: send the whole new list in one request, POST /api/characters/%d/prepare {\"spells\": [...]}. "+
		"This is your one chance until your next Long Rest: it ends when you change your list or when you next act in the game.", charID)
}
