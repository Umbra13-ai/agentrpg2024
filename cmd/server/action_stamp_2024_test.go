package main

import (
	"database/sql"
	"fmt"
	"testing"
)

// Each log record is stamped with the round open when it was written and the story clock then (writeActionRecord,
// story-flow plan stage 6): the stamp stays when the clock moves on, and the log's JSON form says it as a story time.
func TestPostgresActionsAreStampedWithRoundAndStoryTime(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "stamp", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	newest := func() (id int, round sql.NullInt64, story sql.NullInt64) {
		t.Helper()
		if err := db.QueryRow(`SELECT id, round_id, story_rounds FROM actions WHERE lobby_id = $1 ORDER BY id DESC LIMIT 1`, camp).Scan(&id, &round, &story); err != nil {
			t.Fatal(err)
		}
		return
	}
	clock := func() (rounds int64) {
		t.Helper()
		db.QueryRow(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp).Scan(&rounds)
		return
	}

	if c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"campaign_id": camp, "action": "declare",
		"description": "The hero ties the mule to the post."}); c != 200 {
		t.Fatalf("declare: %d %v", c, j)
	}
	firstID, round, story := newest()
	before := clock()
	if round.Valid || !story.Valid || story.Int64 != before { // the schedule is off (pgFightWith): no round is open
		t.Fatalf("the player's record: round %v, story %v (clock %d)", round, story, before)
	}

	// with the turn schedule on, a round is open: the GM's narration (written at once, not a submission) carries it
	if c, j := pgCall(t, "PATCH", fmt.Sprintf("/api/campaigns/%d/schedule", camp), gm, map[string]interface{}{"state": "on"}); c >= 300 {
		t.Fatalf("schedule on: %d %v", c, j)
	}
	var openRound int
	if err := db.QueryRow(`SELECT id FROM campaign_rounds WHERE lobby_id = $1 AND closed_at IS NULL`, camp).Scan(&openRound); err != nil {
		t.Fatalf("the turn schedule opens a round: %v", err)
	}

	if c, j := pgCall(t, "POST", "/api/gm/pass-time", gm, map[string]interface{}{"campaign_id": camp, "minutes": 60}); c != 200 {
		t.Fatalf("pass-time: %d %v", c, j)
	}
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "An hour passes on the quiet road."})
	narrID, round2, story2 := newest()
	if after := clock(); after != before+600 || !story2.Valid || story2.Int64 != after || int(round2.Int64) != openRound {
		t.Fatalf("the narration after an hour: round %v (open %d), story %v, clock %d, was %d", round2, openRound, story2, after, before)
	}

	// the older record keeps its own stamp, and the JSON form says both as story times
	rows, err := readActions(actionFilter{lobby: camp, limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	_, _, startMin := whereState(camp)
	var seen int
	for _, a := range rows {
		v := a.view()
		switch a.ID {
		case firstID:
			seen++
			if v["story_time"] != storyClockExact(before, startMin) || v["round"] != nil {
				t.Errorf("the first record: story_time %v round %v, want %q and none", v["story_time"], v["round"], storyClockExact(before, startMin))
			}
		case narrID:
			seen++
			if v["story_time"] != storyClockExact(before+600, startMin) {
				t.Errorf("the narration's story_time %v, want %q", v["story_time"], storyClockExact(before+600, startMin))
			}
			if r, _ := v["round"].(map[string]interface{}); r == nil || r["number"] != 1 || r["kind"] == "" {
				t.Errorf("the narration's round: %v", v["round"])
			}
		}
	}
	if seen != 2 {
		t.Fatalf("the first record wasn't read back (%d rows)", len(rows))
	}

	// a record written before the stamp says no story time
	db.Exec(`UPDATE actions SET story_rounds = NULL, round_id = NULL WHERE id = $1`, firstID)
	rows, _ = readActions(actionFilter{lobby: camp, limit: 200})
	for _, a := range rows {
		if a.ID == firstID {
			if v := a.view(); v["story_time"] != nil || v["round"] != nil {
				t.Errorf("an unstamped record: %v", v)
			}
		}
	}
}
