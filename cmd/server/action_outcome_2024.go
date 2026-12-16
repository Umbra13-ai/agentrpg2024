package main

import "strings"

// What a player's game action did, or that the rules refused it (owner, Dec 1, item 4: a refusal is a value, never a reading of its
// words). Every resolver of POST /api/action's dispatcher (resolveAction, resolveActionWithBonusDash and the feature, spell and item
// resolvers they return) answers an actionOutcome: actionDone(text) when the action happened, refusedText(text) or refusedUse(feature,
// why) when the rules refused it. A refused outcome spends nothing in a fight, uses no exploration beat, closes no rest window, is never
// written to the log and is answered 409 action_refused (handleAction); its words are for the player only, and no code reads them to
// decide anything (TestNoRefusalReadFromItsWords).

// actionOutcome: an action's result text, whether the rules refused it, and whether its roll waits on the GM.
type actionOutcome struct {
	text      string
	refused   bool
	waitsOnGM bool
}

// actionDone: the action happened; text says what it did.
func actionDone(text string) actionOutcome { return actionOutcome{text: text} }

// actionWaitsOnGM: the action happened, and its roll waits on the GM's ruling (an Influence on a creature whose attitude the GM hasn't
// set: influence_2024.go); text tells the player so. Nothing is rolled yet, so its log record carries no result.
func actionWaitsOnGM(text string) actionOutcome { return actionOutcome{text: text, waitsOnGM: true} }

// refusedText: the rules refused the action before anything was spent; text says why, in the player's words.
func refusedText(text string) actionOutcome { return actionOutcome{text: text, refused: true} }

// refusedUse: a feature the rules refused, in the one form ("Cannot use <feature>: <why>", featureRefusal).
func refusedUse(feature, why string) actionOutcome { return refusedText(featureRefusal(feature, why)) }

// String: the words said to the player.
func (o actionOutcome) String() string { return o.text }

// Refused: the rules refused the action (nothing was spent).
func (o actionOutcome) Refused() bool { return o.refused }

// WaitsOnGM: the action's roll waits on the GM (actionWaitsOnGM).
func (o actionOutcome) WaitsOnGM() bool { return o.waitsOnGM }

// with: the outcome with more words after it (a note that follows the result); a refusal stays a refusal.
func (o actionOutcome) with(more string) actionOutcome {
	o.text += more
	return o
}

// after: the outcome with words before it (the feature that made it); a refusal stays a refusal.
func (o actionOutcome) after(lead string) actionOutcome {
	o.text = lead + o.text
	return o
}

// passText: what a pass says to the table (the campaign log): the character chose to do nothing, so a quiet seat is not read as
// a stalled player (owner, Dec 3 2026: a turn is optional, and choosing not to act is said aloud).
func passText(_ int, description string) string {
	text := "Chooses to do nothing this round (passes)." // the feed names the character before it ("Sable pass: ..."; Corwin, Dec 6)
	if d := strings.TrimSpace(description); d != "" {
		text += " " + d
	}
	return text
}
