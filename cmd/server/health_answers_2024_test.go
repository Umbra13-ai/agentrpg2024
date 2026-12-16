package main

import (
	"strings"
	"testing"
	"time"
)

// Campaign Health's two information lines (owner's plan, Dec 15 2026): narrations that repeated the players' turns, and the answers
// the GM owes besides resolving sent turns. Each is empty when there is nothing to say.
func TestHealthAnswerLines(t *testing.T) {
	if got := narrationRepeatLine(0, 0); got != "" {
		t.Errorf("no repeats: %q", got)
	}
	if got := narrationRepeatLine(2, 3); !strings.Contains(got, "2 refused, 3 recorded with a note") {
		t.Errorf("repeats: %q", got)
	}
	now := time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC)
	sent := []inboxEntry{{Kind: "round_submission", Since: now.Add(-3 * time.Hour)}, {Kind: "queued_turn", Since: now.Add(-2 * time.Hour)}}
	if got := answersOwedLine(sent, now); got != "" {
		t.Errorf("sent turns alone are not answers owed: %q", got)
	}
	owed := append(sent, inboxEntry{Kind: "gm_action", Since: now.Add(-20 * time.Minute)}, inboxEntry{Kind: "npc_question", Since: now.Add(-90 * time.Minute)})
	if got := answersOwedLine(owed, now); !strings.HasPrefix(got, "2 answer(s) owed by the GM, the oldest for ") || !strings.Contains(got, waitedFor(90*time.Minute)) {
		t.Errorf("two answers owed, the oldest 90 minutes: %q", got)
	}
}
