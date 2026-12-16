package main

// When a choice a character has made can change (owner, Dec 1, G2: "build it"; SRD 5.2.1): each feature that lets its choice change says when
// in its own sentence, read once by changeTimingOf: "Whenever you finish a Long Rest" (Weapon Mastery, Spell Mastery, Wild Shape's forms, the
// land type), "a Short Rest" (Memorize Spell), "a Short or Long Rest" (Hunter's Prey, Defensive Tactics, Fiendish Resilience), "Whenever you
// gain a Fighter level" (Fighting Style; Metamagic, Eldritch Invocations, Mystic Arcanum in their classes). The feature names its choice in the
// class data (its "change_choice" mechanic), never a branch on a class. A rest that gives its benefits, or a level gain, opens the windows its
// features' sentences name (openChangeWindows, from both rest routes and applyLevelGain); a change is taken in one guarded write that closes its
// window (takeChangeWindow, claimChangeWindow); the character's next game action closes what is left (closeRestWindows, with the Long Rest's
// change of prepared spells). Before the campaign starts the character is still being made: every choice can be corrected freely
// (changeAllowed). The windows are one store (characters.rest_choices_open); every choice route asks changeAllowed before it changes a pick.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

const restChoiceFiendish = "fiendish_resilience"

// changeSentenceRe: the sentence a feature says its choice changes with.
var changeSentenceRe = regexp.MustCompile(`(?i)whenever you (?:finish an? (short or long|long|short) rest|gain an? ([a-z]+) level)`)

// changeWhen: when a choice may change: after a Short Rest, after a Long Rest, on gaining a level in a class.
type changeWhen struct {
	Short, Long bool
	Class       string
}

// changeTimingOf reads the feature's sentence.
func changeTimingOf(description string) (changeWhen, bool) {
	m := changeSentenceRe.FindStringSubmatch(description)
	if m == nil {
		return changeWhen{}, false
	}
	switch strings.ToLower(m[1]) {
	case "short or long":
		return changeWhen{Short: true, Long: true}, true
	case "long":
		return changeWhen{Long: true}, true
	case "short":
		return changeWhen{Short: true}, true
	}
	return changeWhen{Class: strings.ToLower(m[2])}, true
}

// words: when, as a player reads it.
func (c changeWhen) words() string {
	switch {
	case c.Class != "":
		return "when you gain a " + titleCase(c.Class) + " level"
	case c.Short && c.Long:
		return "when you finish a Short or Long Rest"
	case c.Long:
		return "when you finish a Long Rest"
	}
	return "when you finish a Short Rest"
}

// changeRule: one choice a feature lets its character change, and when.
type changeRule struct {
	Choice, Feature string
	When            changeWhen
}

// changeRulesOf: the choices a character's class and subclass features let it change at its level.
func changeRulesOf(class, subclass string, level int) []changeRule {
	var out []changeRule
	add := func(name, description string, mechanics map[string]string) {
		if key := mechanics["change_choice"]; key != "" {
			if when, ok := changeTimingOf(description); ok {
				out = append(out, changeRule{Choice: key, Feature: name, When: when})
			}
		}
	}
	for _, f := range game.GetActiveClassFeatures(strings.ToLower(class), level) {
		add(f.Name, f.Description, f.Mechanics)
	}
	for _, f := range game.GetActiveSubclassFeatures(strings.ToLower(subclass), level) {
		add(f.Name, f.Description, f.Mechanics)
	}
	return out
}

// characterChangeRules: the character's change rules (read from its row).
func characterChangeRules(charID int) []changeRule {
	var class, subclass string
	var level int
	db.QueryRow(`SELECT COALESCE(class,''), COALESCE(subclass,''), COALESCE(level,1) FROM characters WHERE id = $1`, charID).Scan(&class, &subclass, &level)
	return changeRulesOf(class, subclass, level)
}

// changeRuleOf: the character's rule for one choice (ok false: it can't change it once made).
func changeRuleOf(charID int, choice string) (changeRule, bool) {
	for _, r := range characterChangeRules(charID) {
		if r.Choice == choice {
			return r, true
		}
	}
	return changeRule{}, false
}

// openChangeWindows opens the windows an event gives: a rest (short or long) or a level gained in a class. The windows already open stay.
func openChangeWindows(charID int, short, long bool, levelClass string) {
	var open []string
	for _, r := range characterChangeRules(charID) {
		if (short && r.When.Short) || (long && r.When.Long) || (levelClass != "" && strings.EqualFold(levelClass, r.When.Class)) {
			open = append(open, r.Choice)
		}
	}
	if len(open) == 0 {
		return
	}
	raw, _ := json.Marshal(open)
	db.Exec(`UPDATE characters SET rest_choices_open = (SELECT COALESCE(jsonb_agg(DISTINCT x), '[]'::jsonb)
		FROM jsonb_array_elements_text(COALESCE(rest_choices_open, '[]'::jsonb) || $2::jsonb) x) WHERE id = $1`, charID, string(raw))
}

// openRestChoices: the character finished a rest that gave its benefits.
func openRestChoices(charID int, long bool) {
	openChangeWindows(charID, !long, long, "")
}

// restChoiceOpen: the window to change this choice is open now.
func restChoiceOpen(charID int, choice string) bool {
	var open bool
	db.QueryRow(`SELECT COALESCE(rest_choices_open ? $2, false) FROM characters WHERE id = $1`, charID, choice).Scan(&open)
	return open
}

// inCharacterSetup: the character's campaign hasn't started (it is still being made: its choices can be corrected freely).
func inCharacterSetup(charID int) bool {
	open, _ := shopOpen(charID)
	return open
}

// changeAllowed: whether the character may change a choice it has made now, and why not. The one check every choice route asks before it
// replaces a pick (it changes nothing).
func changeAllowed(charID int, choice, feature string) (bool, string) {
	if inCharacterSetup(charID) || restChoiceOpen(charID, choice) {
		return true, ""
	}
	r, ok := changeRuleOf(charID, choice)
	if !ok {
		return false, fmt.Sprintf("Your %s is chosen once: it doesn't change after your campaign starts.", feature)
	}
	return false, fmt.Sprintf("You can change your %s %s (%s). That moment isn't open now: it opens then and stays open until you next act in the game.", r.Feature, r.When.words(), "SRD 5.2.1")
}

// takeChangeWindow closes the window as the change is made (true in setup, where nothing is counted); false when it wasn't open.
func takeChangeWindow(charID int, choice string) (bool, error) {
	if inCharacterSetup(charID) {
		return true, nil
	}
	res, err := db.Exec(`UPDATE characters SET rest_choices_open = rest_choices_open - $2 WHERE id = $1 AND rest_choices_open ? $2`, charID, choice)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// takeChangeWindowIn is takeChangeWindow inside a caller's transaction (the change and the window's close are one write).
func takeChangeWindowIn(tx *sql.Tx, charID int, choice string) (bool, error) {
	var status string // in setup: the campaign hasn't started (shopOpen's rule), read in tx (code review Dec 10, finding 5)
	if err := tx.QueryRow(`SELECT COALESCE(l.status,'') FROM characters c LEFT JOIN lobbies l ON l.id = c.lobby_id WHERE c.id = $1`, charID).Scan(&status); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if status != "active" && status != "completed" {
		return true, nil
	}
	res, err := tx.Exec(`UPDATE characters SET rest_choices_open = rest_choices_open - $2 WHERE id = $1 AND rest_choices_open ? $2`, charID, choice)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// claimRestChoice takes the choice and writes what it sets (set: "column = $3", with its args) in one guarded statement; false when the
// choice wasn't open (no rest since the character last acted, or it was already made).
func claimRestChoice(charID int, choice, set string, args ...interface{}) (bool, error) {
	res, err := db.Exec(`UPDATE characters SET `+set+`, rest_choices_open = rest_choices_open - $2 WHERE id = $1 AND rest_choices_open ? $2`,
		append([]interface{}{charID, choice}, args...)...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// closeRestWindows: the character acted in the game, so what its last rest or level gain opened is over: the Long Rest's change of prepared
// spells and its change windows. It answers what it closed, by name, for the action's reply (owner, Dec 1: the players know the chance ends).
func closeRestWindows(charID int) []string {
	open := openChoiceNames(charID)
	if len(open) == 0 {
		return nil
	}
	db.Exec(`UPDATE characters SET prepare_ready = false, rest_choices_open = '[]'::jsonb
		WHERE id = $1 AND (prepare_ready OR rest_choices_open <> '[]'::jsonb)`, charID)
	return open
}

// openChoiceNames: the changes open to the character now, by name (a feature, or the prepared spells a Long Rest lets it change).
func openChoiceNames(charID int) []string {
	var raw []byte
	var prepare bool
	db.QueryRow(`SELECT COALESCE(rest_choices_open, '[]'::jsonb), COALESCE(prepare_ready, false) FROM characters WHERE id = $1`, charID).Scan(&raw, &prepare)
	var open []string
	json.Unmarshal(raw, &open)
	feature := map[string]string{}
	for _, r := range characterChangeRules(charID) {
		feature[r.Choice] = r.Feature
	}
	var names []string
	if prepare && spellChangeWindowNote(charID) != "" {
		names = append(names, "your prepared spells")
	}
	sort.Strings(open)
	for _, c := range open {
		if f := feature[c]; f != "" {
			names = append(names, f)
		}
	}
	return names
}

// closesChoicesNote: what a game action sent now will close (the round submission's reply), "" when nothing is open.
func closesChoicesNote(charID int) string {
	names := openChoiceNames(charID)
	if len(names) == 0 {
		return ""
	}
	return "You can still change " + strings.Join(names, ", ") + " (GET /api/my-turn's choices_open says how). This turn closes that chance when it is played: make the change first."
}

// closedChoicesNote: the reply of the action that closed the chances.
func closedChoicesNote(closed []string) string {
	if len(closed) == 0 {
		return ""
	}
	return "This action closed your chance to change " + strings.Join(closed, ", ") + ": it opens again only at the moment its feature names (a rest or a level, as before)."
}

// changeRequests: the request that changes each choice (%d: the character), for the rest's and the level-up's reply and my-turn.
var changeRequests = map[string]string{
	restChoiceFiendish:  "POST /api/characters/%d/fiendish-resilience {\"damage_type\": \"fire\"}",
	"fighting_style":    "POST /api/characters/%d/fighting-style {\"style\": \"<new>\", \"replace\": \"<old>\"}",
	"weapon_mastery":    "POST /api/characters/%d/weapon-masteries {\"weapon_masteries\": [...]} (one changed)",
	"metamagic":         "POST /api/characters/%d/metamagic {\"metamagic\": \"<new>\", \"replace\": \"<old>\"}",
	"invocations":       "POST /api/characters/%d/invocations {\"invocation\": \"<new>\", \"replace\": \"<old>\"}",
	"mystic_arcanum":    "POST /api/characters/%d/mystic-arcanum {\"spell_level\": 6, \"spell_slug\": \"<new>\"}",
	"memorize_spell":    "POST /api/characters/%d/memorize {\"replace\": \"<prepared>\", \"with\": \"<from your spellbook>\"}",
	"spell_mastery":     "POST /api/characters/%d/spell-mastery {\"spells\": [\"<level 1>\", \"<level 2>\"]}",
	"wild_shape_forms":  "POST /api/characters/%d/class-options {\"wild_shape_forms\": [...]} (one form replaced)",
	"hunters_prey":      "POST /api/characters/%d/class-options {\"hunters_prey\": \"<the other option>\"}",
	"defensive_tactics": "POST /api/characters/%d/class-options {\"defensive_tactics\": \"<the other option>\"}",
	"circle_land":       "POST /api/characters/%d/class-options {\"land_type\": \"<arid, polar, temperate or tropical>\"}",
}

// restChoicesNote: what the character may change now, "" when nothing is open.
func restChoicesNote(charID int) string {
	var raw []byte
	db.QueryRow(`SELECT COALESCE(rest_choices_open, '[]'::jsonb) FROM characters WHERE id = $1`, charID).Scan(&raw)
	var open []string
	json.Unmarshal(raw, &open)
	sort.Strings(open)
	feature := map[string]string{}
	for _, r := range characterChangeRules(charID) {
		feature[r.Choice] = r.Feature
	}
	var lines []string
	for _, c := range open {
		if w := changeRequests[c]; w != "" {
			lines = append(lines, feature[c]+": "+fmt.Sprintf(w, charID))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "You can change these choices now: " + strings.Join(lines, "; ") + ". The chance closes when you next act in the game (any game action: an attack, a spell, a move, a search, a rest): make the change first."
}

// resilienceDamageTypes: the damage types Fiendish Resilience may name (every damage type but Force).
func resilienceDamageTypes() []string {
	var out []string
	for t := range attackDamageTypes {
		if t != "force" {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}

// fiendishResilienceView: the feature as every view says it (the sheet, my-turn, the feature's own GET): what it resists, whether it may be
// chosen now, the types it may name.
func fiendishResilienceView(charID int) map[string]interface{} {
	var current string
	db.QueryRow(`SELECT COALESCE(fiendish_resilience,'') FROM characters WHERE id = $1`, charID).Scan(&current)
	open := restChoiceOpen(charID, restChoiceFiendish)
	view := map[string]interface{}{
		"current_resistance": current, "has_resistance": current != "", "can_choose_now": open,
		"valid_damage_types": resilienceDamageTypes(), "excluded_types": []string{"force"},
		"can_change": "whenever you finish a Short or Long Rest: the choice is open until you next act in the game",
		"how_to_use": fmt.Sprintf("POST /api/characters/%d/fiendish-resilience {\"damage_type\": \"fire\"}, right after a Short or Long Rest", charID),
	}
	switch {
	case open:
		view["tip"] = "Your rest lets you choose your Fiendish Resilience now, before you next act."
	case current == "":
		view["tip"] = "You haven't chosen a damage type yet: finish a Short or Long Rest, then choose before you next act."
	}
	return view
}
