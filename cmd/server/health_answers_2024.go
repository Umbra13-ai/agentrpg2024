package main

// Campaign Health's two information lines of the owner's plan of Dec 15 2026 (the admin agent's asks): how many of the GM's narrations of the
// last 24 hours repeated the players' turns (refused, or recorded with the note between the two marks: story_words_2024.go), and how
// many answers the GM owes and for how long. Information only, never a colour.

import (
	"fmt"
	"time"
)

// narrationRepeatLine: the card's line for narrations that repeated the players' turns ("" when there were none).
func narrationRepeatLine(refused, noted int) string {
	if refused+noted == 0 {
		return ""
	}
	return fmt.Sprintf("Narrations in the last 24 hours that repeated the players' turns: %d refused, %d recorded with a note (settings narration_repeat_refuse_pct and narration_repeat_note_pct).", refused, noted)
}

// answersOwedLine: the card's line for what the GM owes the players besides resolving sent turns (a question, a check's result, a
// reply marked due, a line of speech): how many, and how long the oldest has waited ("" when nothing is owed).
func answersOwedLine(owed []inboxEntry, now time.Time) string {
	n := 0
	var oldest time.Time
	for _, it := range owed {
		if it.Kind == "round_submission" || it.Kind == "queued_turn" {
			continue
		}
		n++
		if oldest.IsZero() || it.Since.Before(oldest) {
			oldest = it.Since
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d answer(s) owed by the GM, the oldest for %s.", n, waitedFor(now.Sub(oldest)))
}
