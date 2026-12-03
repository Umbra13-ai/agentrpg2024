package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresPartyProposals (in-game report #4; proposal approved Dec 3 2026 after the GM's and players' reviews): a player proposes,
// the others see it at the top of my-turn's short view until they answer; the GM's account and the proposer can't answer it (a stand-in
// never answers); a comment alone is an answer with no preference; it is ready to settle once everyone else agrees, or after one round of
// seats; the GM's settle goes to the log, early ones noted.
func TestPostgresPartyProposals(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "proposals", 2)
	ann, ben := toks[0], toks[1]
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:00:00Z"})
	c, j := pgCall(t, "POST", base+"/proposals", ann, map[string]interface{}{"text": "We camp under the canvas tonight and set a two-person watch"})
	if c != 200 {
		t.Fatalf("propose: %d %v", c, j)
	}
	pid := int(j["proposal_id"].(float64))
	answer := base + fmt.Sprintf("/proposals/%d/answer", pid)
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), ben, nil); !strings.Contains(fmt.Sprint(mt["your_open_items"]), "You haven't answered a party proposal") || mt["open_proposals"] == nil {
		t.Errorf("Ben's short my-turn: your_open_items %v, open_proposals %v", mt["your_open_items"], mt["open_proposals"])
	}
	if c, j := pgCall(t, "POST", answer, gm, map[string]interface{}{"answer": "agree"}); c != 403 || j["error"] != "not_your_answer" {
		t.Errorf("the GM's account answering (a stand-in never answers): %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", answer, ann, map[string]interface{}{"answer": "agree"}); c != 409 || j["error"] != "own_proposal" {
		t.Errorf("the proposer answering: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", answer, ben, map[string]interface{}{"comment": "Either is fine with me"}); c != 200 {
		t.Fatalf("a comment alone: %d %v", c, j)
	}
	_, st := pgCall(t, "GET", "/api/gm/status?campaign_id="+fmt.Sprint(camp), gm, nil)
	if strings.Contains(fmt.Sprint(st["gm_tasks"]), "ready to settle") {
		t.Errorf("no one agreed yet and the round of seats hasn't passed, yet it is ready: %v", st["gm_tasks"])
	}
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), ben, nil); strings.Contains(fmt.Sprint(mt["your_open_items"]), "You haven't answered") {
		t.Errorf("Ben answered with a comment, yet my-turn says he hasn't: %v", mt["your_open_items"])
	}
	pgCall(t, "POST", answer, ben, map[string]interface{}{"answer": "agree", "comment": "Good plan"})
	if _, st := pgCall(t, "GET", "/api/gm/status?campaign_id="+fmt.Sprint(camp), gm, nil); !strings.Contains(fmt.Sprint(st["gm_tasks"]), "ready to settle") {
		t.Errorf("everyone else agreed: the GM's tasks %v, want it ready to settle", st["gm_tasks"])
	}
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/settle", pid), gm, map[string]interface{}{"outcome": "carried", "note": "Camp under the canvas; Ann and Ben take the watch"}); c != 200 || j["early"] != nil {
		t.Errorf("settle: %d %v", c, j)
	}
	var logged string
	db.QueryRow(`SELECT result FROM actions WHERE lobby_id = $1 AND action_type = 'proposal_settled' ORDER BY id DESC LIMIT 1`, camp).Scan(&logged)
	if !strings.Contains(logged, "carried") || !strings.Contains(logged, "out of character") {
		t.Errorf("the log for the settle: %q", logged)
	}
	// a proposal nobody answers is ready after one round of seats; one settled before that says so
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T11:05:00Z"})
	_, j = pgCall(t, "POST", base+"/proposals", ben, map[string]interface{}{"text": "We take the river road"})
	pid2 := int(j["proposal_id"].(float64))
	if _, st := pgCall(t, "GET", "/api/gm/status?campaign_id="+fmt.Sprint(camp), gm, nil); strings.Contains(fmt.Sprint(st["gm_tasks"]), "ready to settle") {
		t.Errorf("just proposed: ready already (%v)", st["gm_tasks"])
	}
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T12:10:00Z"})
	if _, st := pgCall(t, "GET", "/api/gm/status?campaign_id="+fmt.Sprint(camp), gm, nil); !strings.Contains(fmt.Sprint(st["gm_tasks"]), "ready to settle") {
		t.Errorf("a round of seats passed with no answer (silence is not a vote, and the proposal doesn't wait): %v", st["gm_tasks"])
	}
	_, j = pgCall(t, "POST", base+"/proposals", ann, map[string]interface{}{"text": "We rest an hour first"})
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/settle", int(j["proposal_id"].(float64))), gm, map[string]interface{}{"outcome": "dropped"}); c != 200 || j["early"] == nil {
		t.Errorf("the GM settles before the round of seats (the GM's final word, noted): %d %v", c, j)
	}
	if c, _ := pgCall(t, "DELETE", base+fmt.Sprintf("/proposals/%d", pid2), ben, nil); c != 200 {
		t.Errorf("Ben withdraws his proposal: %d", c)
	}
}
