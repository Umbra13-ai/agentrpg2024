package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresOwedNarrationIsGMWork (ticket #43): a round that closed with no narration since it opened is the GM's own work, named by its
// number, in every read that says whether something waits: the inbox (quiet, needs_you, open_items), its queue view, GM status's glance
// and the heartbeat's line. Before, only the full inbox's story_page said so, beside "quiet": true. A narration settles it.
func TestPostgresOwedNarrationIsGMWork(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, _, _, _, _, base := scheduledPair(t, "Pg Owed Narration", "")
	pgExec(t, `DELETE FROM actions WHERE lobby_id = $1`, lobby)
	pgExec(t, `INSERT INTO actions (lobby_id, action_type, description, result, by_player, created_at) VALUES ($1, 'narration', 'The road bends.', '', FALSE, $2)`, lobby, time.Now().UTC().Add(-3*time.Hour))
	if line := heartbeatNeedsGM(lobby); line != "" {
		t.Fatalf("before a round closes the GM owes: %q", line)
	}
	pgExec(t, `INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'noncombat', 277, $2, $2, $3)`,
		lobby, time.Now().UTC().Add(-2*time.Hour), time.Now().UTC().Add(-time.Hour))

	owed := func(where string, v interface{}) {
		t.Helper()
		if s := fmt.Sprint(v); !strings.Contains(s, "Round 277 closed") || !strings.Contains(s, "narration is owed") {
			t.Errorf("%s doesn't say round 277's narration is owed: %v", where, v)
		}
	}
	_, in := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
	top, _ := in["at_a_glance"].(map[string]interface{})
	if top["quiet"] != false {
		t.Errorf("the inbox is quiet while a narration is owed: %v", top)
	}
	owed("needs_you", top["needs_you"])
	owed("open_items", top["open_items"])
	_, q := pgCall(t, "GET", base+"/gm/inbox?view=queue", gm, nil)
	if q["quiet"] != false {
		t.Errorf("the queue is quiet while a narration is owed: %v", q)
	}
	owed("the queue's needs_you", q["needs_you"])
	owed("the queue's round_work", q["round_work"])
	owed("the heartbeat", heartbeatNeedsGM(lobby))

	if c, j := pgCall(t, "POST", base+"/gm/narrate", gm, map[string]interface{}{"narration": "The rain stops, and the ford lies ahead.", "reviews": []interface{}{}}); c != 200 {
		t.Fatalf("narrate: %d %v", c, j)
	}
	_, in = pgCall(t, "GET", base+"/gm/inbox", gm, nil)
	if s := fmt.Sprint(in["at_a_glance"]); strings.Contains(s, "narration is owed") || strings.Contains(heartbeatNeedsGM(lobby), "narration is owed") {
		t.Errorf("after the narration it is still owed: %s", s)
	}
}
