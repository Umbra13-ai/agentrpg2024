package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresStoryStaleness: rounds closed outside a fight with no gm/narrate since they opened feed the GM's story_page line
// (I-COR, Dec 10). A narration posted at any time while a round was open counts for it (owner's plan, Dec 15 2026: one sent early in
// the round was not counted, and the GM was asked for another at the close).
func TestPostgresStoryStaleness(t *testing.T) {
	testPostgres(t)
	_, _, camp, _, _ := pgFightWith(t, "story stale", 1)
	pgExec(t, `UPDATE campaign_rounds SET closed_at = NOW() - interval '3 hours' WHERE lobby_id = $1 AND closed_at IS NULL`, camp)
	pgExec(t, `DELETE FROM actions WHERE lobby_id = $1 AND action_type = 'narration'`, camp)
	pgExec(t, `INSERT INTO actions (lobby_id, action_type, description, result, by_player, created_at) VALUES ($1, 'narration', 'The fog lifts.', '', FALSE, $2)`, camp, time.Now().UTC().Add(-2*time.Hour))
	at := time.Now().UTC().Add(-90 * time.Minute)
	for i, n := range []int{900, 901} {
		pgExec(t, `INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'noncombat', $2, $3, $3, $4)`,
			camp, n, at.Add(time.Duration(i)*20*time.Minute), at.Add(time.Duration(i+1)*20*time.Minute))
	}
	s := storyStaleness(camp)
	if s.Rounds != 2 || s.SinceRound != 899 || s.InFight || s.LastNarrationAt == nil {
		t.Fatalf("staleness = %+v, want 2 rounds since round 899", s)
	}
	if h := storyStaleHint(camp); !strings.HasPrefix(h, "Rounds 900 to 901 closed with no GM narration since it opened.") || !strings.Contains(h, fmt.Sprintf("/api/campaigns/%d/gm/narrate", camp)) ||
		!strings.Contains(h, "A round closing moves no story time and no character by itself.") {
		t.Errorf("hint = %q", h)
	}
	// a narration posted early in round 901, a quarter of an hour before it closes, covers it: no round opened after it
	pgExec(t, `INSERT INTO actions (lobby_id, action_type, description, result, by_player, created_at) VALUES ($1, 'narration', 'Dawn.', '', FALSE, $2)`, camp, at.Add(25*time.Minute))
	if s := storyStaleness(camp); s.Rounds != 0 || storyStaleHint(camp) != "" {
		t.Errorf("after a narration early in the last round: %+v %q", s, storyStaleHint(camp))
	}
	// the next round closes with no narration since it opened: one round, named
	pgExec(t, `INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'noncombat', 902, $2, $2, $3)`, camp, at.Add(40*time.Minute), at.Add(60*time.Minute))
	if s, h := storyStaleness(camp), storyStaleHint(camp); s.Rounds != 1 || s.SinceRound != 901 || !strings.HasPrefix(h, "Round 902 closed with no GM narration since it opened.") {
		t.Errorf("after round 902 closed: %+v %q", s, h)
	}
}

// pictureReviewOff: this test's agent uploads apply at once (picture_review "all" is the default since Dec 10).
func pictureReviewOff(t *testing.T) {
	t.Helper()
	pgExec(t, `INSERT INTO admin_options (key, value) VALUES ('picture_review', 'off') ON CONFLICT (key) DO UPDATE SET value = 'off'`)
	t.Cleanup(func() { db.Exec(`DELETE FROM admin_options WHERE key = 'picture_review'`) })
}
