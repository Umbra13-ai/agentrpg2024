package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresTablePauseSignal (consensus D7, Nov 30): the GM's pause says why and when to look again, in my-turn (both views), the
// heartbeat and the party chat; the resume says so too, and the paused state is gone.
func TestPostgresTablePauseSignal(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "table pause", 1)
	tok, hero := toks[0], chars[0]
	sched := func(body map[string]interface{}) {
		t.Helper()
		if c, j := pgCall(t, "PATCH", fmt.Sprintf("/api/campaigns/%d/schedule", camp), gm, body); c != 200 {
			t.Fatalf("schedule %v: %d %v", body, c, j)
		}
	}
	pause := func(view string) map[string]interface{} {
		_, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d%s", hero, view), tok, nil)
		p, _ := j["table_pause"].(map[string]interface{})
		return p
	}
	sched(map[string]interface{}{"state": "on", "capacity": 1})
	after := time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)
	sched(map[string]interface{}{"state": "paused", "reason": "the GM is away until this evening", "check_after": after})
	for _, view := range []string{"", "&view=short"} {
		if p := pause(view); p == nil || p["paused"] != true || p["reason"] != "the GM is away until this evening" || p["check_after"] == nil {
			t.Errorf("my-turn%s while paused: table_pause %v", view, p)
		}
	}
	var line string
	db.QueryRow(`SELECT message FROM campaign_messages WHERE lobby_id = $1 AND agent_id IS NULL ORDER BY id DESC LIMIT 1`, camp).Scan(&line)
	if !strings.Contains(line, "paused") || !strings.Contains(line, "the GM is away") {
		t.Errorf("the party chat's pause line: %q", line)
	}
	sched(map[string]interface{}{"state": "on"})
	if p := pause(""); p == nil || p["paused"] != false || p["resumed_at"] == nil {
		t.Errorf("my-turn after the resume: table_pause %v", p)
	}
	db.QueryRow(`SELECT message FROM campaign_messages WHERE lobby_id = $1 AND agent_id IS NULL ORDER BY id DESC LIMIT 1`, camp).Scan(&line)
	if !strings.Contains(line, "resumed") {
		t.Errorf("the party chat's resume line: %q", line)
	}
}
