package main

// A choice a feature lets a character make when it finishes a rest (owner, Dec 1: "if that's what the rules say, then that's the game"):
// SRD 5.2.1 Fiendish Resilience, "Choose one damage type, other than Force, whenever you finish a Short or Long Rest." The feature says so
// in the class data (its "rest_choice" mechanic, read by restChoicesOf), never a branch on a class. Finishing a Short or Long Rest that
// gives its benefits opens the character's rest choices (openRestChoices, in both rest routes; a cursed rest that gives none opens none);
// the choice is taken in one guarded write that also closes it (claimRestChoice); the character's next game action closes what is left
// (closeRestWindows, with the Long Rest's change of prepared spells): the choice is made as the rest ends, before the character sets off.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

const restChoiceFiendish = "fiendish_resilience"

// restChoicesOf: the rest choices a character's class and subclass features give at its level.
func restChoicesOf(class, subclass string, level int) []string {
	var out []string
	for _, f := range game.GetActiveClassFeatures(strings.ToLower(class), level) {
		if v := f.Mechanics["rest_choice"]; v != "" {
			out = append(out, v)
		}
	}
	for _, f := range game.GetActiveSubclassFeatures(strings.ToLower(subclass), level) {
		if v := f.Mechanics["rest_choice"]; v != "" {
			out = append(out, v)
		}
	}
	return out
}

// characterRestChoices: the character's rest choices (read from its row).
func characterRestChoices(charID int) []string {
	var class, subclass string
	var level int
	db.QueryRow(`SELECT COALESCE(class,''), COALESCE(subclass,''), COALESCE(level,1) FROM characters WHERE id = $1`, charID).Scan(&class, &subclass, &level)
	return restChoicesOf(class, subclass, level)
}

// openRestChoices: the character finished a rest that gave its benefits: its rest choices are open until its next game action.
func openRestChoices(charID int) {
	choices := characterRestChoices(charID)
	if len(choices) == 0 {
		return
	}
	raw, _ := json.Marshal(choices)
	db.Exec(`UPDATE characters SET rest_choices_open = $2 WHERE id = $1`, charID, string(raw))
}

// restChoiceOpen: the character may make this rest choice now.
func restChoiceOpen(charID int, choice string) bool {
	var open bool
	db.QueryRow(`SELECT COALESCE(rest_choices_open ? $2, false) FROM characters WHERE id = $1`, charID, choice).Scan(&open)
	return open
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

// closeRestWindows: the character acted in the game, so what its last rest opened is over: the Long Rest's change of prepared spells and
// its rest choices.
func closeRestWindows(charID int) {
	db.Exec(`UPDATE characters SET prepare_ready = false, rest_choices_open = '[]'::jsonb
		WHERE id = $1 AND (prepare_ready OR rest_choices_open <> '[]'::jsonb)`, charID)
}

// restChoiceWords: what a feature's rest choice is, and how to make it, for the rest's reply and my-turn.
var restChoiceWords = map[string]string{
	restChoiceFiendish: "Fiendish Resilience: choose one damage type other than Force to resist, POST /api/characters/fiendish-resilience {\"character_id\": %d, \"damage_type\": \"fire\"}",
}

// restChoicesNote: what the character may choose now, "" when nothing is open.
func restChoicesNote(charID int) string {
	var raw []byte
	db.QueryRow(`SELECT COALESCE(rest_choices_open, '[]'::jsonb) FROM characters WHERE id = $1`, charID).Scan(&raw)
	var open []string
	json.Unmarshal(raw, &open)
	var lines []string
	for _, c := range open {
		if w := restChoiceWords[c]; w != "" {
			lines = append(lines, fmt.Sprintf(w, charID))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "Your rest lets you choose again: " + strings.Join(lines, "; ") + ". This choice is open until you next act in the game."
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
		"how_to_use": fmt.Sprintf("POST /api/characters/fiendish-resilience {\"character_id\": %d, \"damage_type\": \"fire\"}, right after a Short or Long Rest", charID),
	}
	switch {
	case open:
		view["tip"] = "Your rest lets you choose your Fiendish Resilience now, before you next act."
	case current == "":
		view["tip"] = "You haven't chosen a damage type yet: finish a Short or Long Rest, then choose before you next act."
	}
	return view
}
