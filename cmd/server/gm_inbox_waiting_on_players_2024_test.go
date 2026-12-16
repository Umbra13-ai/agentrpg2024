package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresProposalsWaitingOnPlayersAreNotGMWork (I-COR-23, Dec 12 2026; the owner's decision of Dec 15 2026): a party proposal is
// listed in the GM inbox (waiting_on: players) but is never the GM's work: not in the inbox count, the oldest-item line, GM status's task,
// the queue's GM groups, quiet, the heartbeat's needs-GM line, the stall clock or Campaign Health. That holds after its round of seats
// has passed too: the party's vote settles it, and then it leaves the inbox.
func TestPostgresProposalsWaitingOnPlayersAreNotGMWork(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "proposals not gm work", 3)
	ann, ben, cal := toks[0], toks[1], toks[2]
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	_, j := pgCall(t, "POST", base+"/proposals", ann, map[string]interface{}{"text": "We take the river road"})
	if j["proposal_id"] == nil && j["id"] == nil {
		t.Fatalf("the proposal: %v", j)
	}
	pid := asInt(j["proposal_id"])
	if pid == 0 {
		pid = asInt(j["id"])
	}

	c, in := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
	if c != 200 {
		t.Fatalf("the inbox: %d %v", c, in)
	}
	var listed map[string]interface{}
	for _, e := range in["inbox"].([]interface{}) {
		if m := e.(map[string]interface{}); m["kind"] == "party_proposal" {
			listed = m
		}
	}
	if listed == nil || listed["waiting_on"] != "players" {
		t.Fatalf("the proposal isn't listed as waiting on the players: %v", in["inbox"])
	}
	if asInt(in["count"]) != 0 || asInt(in["waiting_on_players"]) != 1 {
		t.Errorf("count %v, waiting_on_players %v: want 0 and 1", in["count"], in["waiting_on_players"])
	}
	glance := in["at_a_glance"].(map[string]interface{})
	if strings.Contains(fmt.Sprint(glance["needs_you"]), "wait on you") || glance["oldest_waiting"] != nil {
		t.Errorf("the glance counts a proposal still with the players: needs_you %q, oldest %v", glance["needs_you"], glance["oldest_waiting"])
	}

	_, q := pgCall(t, "GET", base+"/gm/inbox?view=queue", gm, nil)
	if q["questions_and_requests"] != nil || q["waiting_on_players"] == nil {
		t.Errorf("the queue: questions %v, waiting_on_players %v", q["questions_and_requests"], q["waiting_on_players"])
	}
	if strings.Contains(fmt.Sprint(q["needs_you"]), "wait on you") {
		t.Errorf("the queue's needs_you counts it: %v", q["needs_you"])
	}

	_, st := pgCall(t, "GET", "/api/gm/status?campaign_id="+fmt.Sprint(camp)+"&view=full", gm, nil)
	if st["inbox"] != nil || strings.Contains(fmt.Sprint(st["gm_tasks"]), "player action(s) wait on you") {
		t.Errorf("GM status counts it: inbox %v, tasks %v", st["inbox"], st["gm_tasks"])
	}
	if task := heartbeatNeedsGM(camp); strings.Contains(task, "wait on you") {
		t.Errorf("the heartbeat pages the GM for it: %q", task)
	}
	// its round of seats passes with seats unanswered: still the players', and the stall clock and Campaign Health never count it
	pgExec(t, `UPDATE party_proposals SET created_at = created_at - interval '2 hours' WHERE id = $1`, pid)
	_, in = pgCall(t, "GET", base+"/gm/inbox", gm, nil)
	if asInt(in["count"]) != 0 || asInt(in["waiting_on_players"]) != 1 {
		t.Errorf("after the round of seats: count %v, waiting_on_players %v; want 0 and 1", in["count"], in["waiting_on_players"])
	}
	for _, e := range in["inbox"].([]interface{}) {
		if m := e.(map[string]interface{}); m["kind"] == "party_proposal" && (m["waiting_on"] != "players" || m["group"] != "waiting_on_players" || strings.Contains(fmt.Sprint(m["status"]), "yours to settle")) {
			t.Errorf("the inbox entry after the round of seats: %v", m)
		}
	}
	if task := heartbeatNeedsGM(camp); task != "" {
		t.Errorf("the heartbeat pages the GM for a vote: %q", task)
	}
	if at, ok := gmOwedSince(camp); ok {
		t.Errorf("the stall clock starts from the proposal (%v)", at)
	}
	was := healthListOnly
	healthListOnly = camp
	defer func() { healthListOnly = was }()
	list, err := campaignHealthList()
	if err != nil || len(list) != 1 {
		t.Fatalf("the health list: %v %d", err, len(list))
	}
	h := list[0]["health"].(map[string]interface{})
	if strings.Contains(fmt.Sprint(h["reasons"]), "proposal") || strings.Contains(fmt.Sprint(list[0]["waiting_list"]), "proposal") || strings.Contains(fmt.Sprint(h["info"]), "proposal") {
		t.Errorf("Campaign Health counts the proposal: %v / %v / %v", h["reasons"], list[0]["waiting_list"], h["info"])
	}

	// the party's vote settles it (Ben voted for, Cal never answered), and it leaves the inbox
	pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/answer", pid), ben, map[string]interface{}{"answer": "agree"})
	settleDueProposals(camp)
	_, in = pgCall(t, "GET", base+"/gm/inbox", gm, nil)
	if asInt(in["count"]) != 0 || asInt(in["waiting_on_players"]) != 0 || len(in["inbox"].([]interface{})) != 0 {
		t.Errorf("after the vote: count %v, waiting_on_players %v, inbox %v; want an empty inbox", in["count"], in["waiting_on_players"], in["inbox"])
	}
	var outcome string
	db.QueryRow(`SELECT outcome FROM party_proposals WHERE id = $1`, pid).Scan(&outcome)
	if outcome != "carried" {
		t.Errorf("one vote for, one seat silent, after the round of seats: outcome %q, want carried", outcome)
	}
	_ = cal
}
