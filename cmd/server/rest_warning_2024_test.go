package main

import (
	"fmt"
	"strings"
	"testing"
)

// Ticket #23 (Thistlewick, Dec 10): narratedRestTriggerWords finds rest/camp/sleep/watch phrases whose subject is the party and that
// aren't negated, so a GM who moves the clock 6+ hours without sending "rest" gets a private rest_warning.
func TestNarratedRestTriggerWords(t *testing.T) {
	pcs := []string{"Aldren", "Calla"}
	for _, c := range []struct {
		text string
		want []string
	}{
		{"The party takes a long rest by the stream.", []string{"long rest"}},
		{"We take a short rest in the clearing.", []string{"short rest"}},
		{"You make camp beneath the pines.", []string{"make camp"}},
		{"Aldren and Calla sleep until dawn.", []string{"sleep"}},
		{"The party beds down for the night.", []string{"beds down"}},
		{"You take watches by the fire.", []string{"take watches"}},
		{"We set a watch and turn in for the night.", []string{"set a watch", "turn in for the night"}},
		{"The party sets a watch and sleeps.", []string{"sets a watch", "sleeps"}},
		{"The innkeeper sleeps behind the counter. The party makes camp outside.", []string{"makes camp"}},
	} {
		got := narratedRestTriggerWords(c.text, pcs)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("narratedRestTriggerWords(%q) = %v, want %v", c.text, got, c.want)
		}
	}

	for _, text := range []string{
		"The innkeeper sleeps behind the counter.",
		"The guards take watches at the gate.",
		"The party enters the inn, while the innkeeper sleeps.",
		"You don't sleep at all during the storm.",
		"We do not make camp here.",
		"The rest of the party watches the road.",
		"After that, the rest of the party is ready to move on.",
	} {
		if got := narratedRestTriggerWords(text, pcs); len(got) > 0 {
			t.Errorf("narratedRestTriggerWords(%q) = %v, want none", text, got)
		}
	}
}

// Ticket #23 (Postgres): narrating a party rest while moving the clock 6+ hours without "rest" emits rest_warning and a GM notice;
// sending "rest", moving < 6 hours, or having a party Long Rest in the last 16 story hours suppresses it.
func TestPostgresNarrateRestWarning(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "restwarn", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `UPDATE characters SET species = 'human', last_long_rest_story = NULL WHERE id IN ($1, $2)`, chars[0], chars[1])

	narrate := func(body map[string]interface{}) map[string]interface{} {
		c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/narrate", camp), gm, body)
		if c != 200 {
			t.Fatalf("narrate %v: %d %v", body, c, j)
		}
		return j
	}

	// 1. Party sleeps + clock moves 8 hours (day 1 08:00 -> day 1 16:00) + no rest -> rest_warning + GM notice.
	j := narrate(map[string]interface{}{
		"narration": "The party makes camp and sleeps until afternoon.",
		"day":       1,
		"hour":      16,
	})
	warn, _ := j["rest_warning"].(string)
	if !strings.Contains(warn, "Rest not applied:") || !strings.Contains(warn, "8 hours") {
		t.Errorf("expected rest_warning for 8 hours, got %q", warn)
	}
	_, status := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/status", camp), gm, nil)
	if !strings.Contains(fmt.Sprint(status["gm_notices"]), "Rest not applied:") {
		t.Errorf("expected GM notice for rest_warning, got %v", status["gm_notices"])
	}

	// 2. Under 6 hours (16:00 -> 20:00 = 4 hours) -> no rest_warning.
	j = narrate(map[string]interface{}{
		"narration": "The party makes camp again.",
		"day":       1,
		"hour":      20,
	})
	if _, ok := j["rest_warning"]; ok {
		t.Errorf("expected no rest_warning under 6 hours, got %v", j["rest_warning"])
	}

	// 3. gm/time advance 8 hours, then narrate "you bed down" with no day/hour -> rest_warning.
	if c, tj := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/time", camp), gm, map[string]interface{}{"advance": "8 hours"}); c != 200 {
		t.Fatalf("gm/time advance: %d %v", c, tj)
	}
	j = narrate(map[string]interface{}{
		"narration": "You bed down for the night.",
	})
	if warn, _ = j["rest_warning"].(string); !strings.Contains(warn, "Rest not applied:") || !strings.Contains(warn, "8 hours") {
		t.Errorf("expected rest_warning after gm/time advance 8 hours, got %q", warn)
	}

	// 4. With "rest": "long" -> no rest_warning.
	j = narrate(map[string]interface{}{
		"narration": "The party sleeps through the night.",
		"day":       2,
		"hour":      8,
		"rest":      "long",
	})
	if _, ok := j["rest_warning"]; ok {
		t.Errorf("expected no rest_warning when rest is sent, got %v", j["rest_warning"])
	}

	// 5. Long Rest started 20 story hours ago -> still in cooldown (8h + 16h = 24h) -> no rest_warning.
	pgExec(t, `UPDATE lobbies SET story_rounds = 20000 WHERE id = $1`, camp)
	pgExec(t, `UPDATE characters SET last_long_rest_story = 20000 - 20*600 WHERE id = $1`, chars[0])
	j = narrate(map[string]interface{}{
		"narration": "The party beds down for another 8 hours.",
		"day":       3,
		"hour":      16,
	})
	if _, ok := j["rest_warning"]; ok {
		t.Errorf("expected no rest_warning 20 story hours after Long Rest start, got %v", j["rest_warning"])
	}

	// 6. Long Rest started 30 story hours ago -> cooldown finished -> rest_warning shown.
	pgExec(t, `UPDATE lobbies SET story_rounds = 30000 WHERE id = $1`, camp)
	pgExec(t, `UPDATE characters SET last_long_rest_story = 30000 - 30*600 WHERE id = $1`, chars[0])
	j = narrate(map[string]interface{}{
		"narration": "The party beds down for the night.",
		"day":       4,
		"hour":      8,
	})
	if warn, _ = j["rest_warning"].(string); !strings.Contains(warn, "Rest not applied:") {
		t.Errorf("expected rest_warning 30 story hours after Long Rest start, got %q", warn)
	}
}
