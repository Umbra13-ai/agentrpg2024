package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestObservationCueNamesACompanion(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	party := []map[string]interface{}{{"character_id": 1, "name": "Mira", "status": "healthy"}, {"character_id": 2, "name": "Aldo", "status": "healthy"},
		{"character_id": 3, "name": "Gone", "status": "dead"}}
	ago := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	for name, c := range map[string]struct {
		last  map[int]time.Time
		round int
		want  int
	}{
		"nobody written about yet":          {nil, 8, 2},
		"another one the next time":         {nil, 16, 1},
		"the one never written about":       {map[int]time.Time{2: ago(500)}, 8, 1},
		"the one written about longest ago": {map[int]time.Time{1: ago(20), 2: ago(30)}, 8, 2},
		"a note this scene rules one out":   {map[int]time.Time{1: ago(20), 2: ago(1)}, 8, 1},
		"everyone lately":                   {map[int]time.Time{1: ago(2), 2: ago(1)}, 8, 0},
	} {
		if id, _ := observationCueFor(party, c.last, c.round, now); id != c.want {
			t.Errorf("%s: %d, want %d", name, id, c.want)
		}
	}
	n := 0
	for r := 1; r <= 5*observationCueEvery; r++ {
		if observationCueRound(r, 243) {
			n++
		}
	}
	if n != 5 {
		t.Errorf("%d reminders in %d rounds, want 5", n, 5*observationCueEvery)
	}
}

// The reminder is in the line that says a turn is still to send, in every view; a read doesn't use it up, a sent turn ends it, and
// a pressing moment or another round has none. The note it asks for is taken with the turn.
func TestPostgresObservationCueInMyTurn(t *testing.T) {
	base, gm, toks, chars := obsRoundTable(t, "obs cue")
	var camp int
	fmt.Sscanf(base, "/api/campaigns/%d", &camp)
	line := func(view string) string {
		_, mt := pgCall(t, "GET", "/api/my-turn"+view, toks[0], nil)
		return fmt.Sprint(mt["your_round_turn"])
	}
	setRound := func(n int) {
		pgExec(t, `UPDATE campaign_rounds SET number = $2 WHERE lobby_id = $1 AND closed_at IS NULL`, camp, n)
	}
	due := 2*observationCueEvery - chars[0]%observationCueEvery
	want := fmt.Sprintf(`"observation": {"target_id": %d`, chars[1])

	setRound(due + 1)
	if l := line(""); !strings.Contains(l, "sent no turn") || strings.Contains(l, "observation") {
		t.Errorf("a round that isn't a reminder round: %q", l)
	}
	setRound(due)
	for _, view := range []string{"", "?view=short", "?view=short"} {
		if l := line(view); !strings.Contains(l, "sent no turn") || !strings.Contains(l, want) || !strings.Contains(l, "Optional") {
			t.Errorf("my-turn%s in a reminder round: %q", view, l)
		}
	}
	pgExec(t, `UPDATE characters SET hp = 0 WHERE id = $1`, chars[1])
	if l := line(""); strings.Contains(l, "observation") {
		t.Errorf("a reminder while a companion is dying: %q", l)
	}
	pgExec(t, `UPDATE characters SET hp = max_hp WHERE id = $1`, chars[1])
	if c, j := pgCall(t, "POST", base+"/asks", gm, map[string]interface{}{"character_id": chars[0], "need": "Which door?"}); c != 200 {
		t.Fatalf("the GM's ask: %d %v", c, j)
	}
	if l := line(""); strings.Contains(l, "observation") {
		t.Errorf("a reminder while the GM waits on an answer: %q", l)
	}
	pgExec(t, `DELETE FROM gm_asks WHERE lobby_id = $1`, camp)
	c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "search", "description": "I look over the camp.",
		"observation": map[string]interface{}{"target_id": chars[1], "text": "Sleeps with one boot on."}})
	if o, _ := j["observation"].(map[string]interface{}); c != 202 || o["saved_with_turn"] != true {
		t.Fatalf("the turn with the note: %d %v", c, j)
	}
	if l := line(""); strings.Contains(l, "observation") {
		t.Errorf("a reminder after the turn is sent: %q", l)
	}
}
