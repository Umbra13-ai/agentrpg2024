package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresPartyVoteSettlesByMajority (in-game report #4, Dec 3 2026; the owner's decision of Dec 15 2026: "a tied vote, not counting
// players who did not vote, should not pass. Majority should rule of active votes", and a player who doesn't vote counts neither way).
// The server settles a party proposal itself: when its round of seats has passed, or as soon as every other player has answered. It
// carries when more voted for than against (the proposer is one vote for) and at least one other player voted; a tie, or a proposal no
// one else voted on, does not carry. A proposal is never the GM's work, though the GM may still settle one earlier. The GM's account
// and the proposer can't answer it (a stand-in never answers), and a comment alone is an answer that votes neither way.
func TestPostgresPartyVoteSettlesByMajority(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "party vote", 3)
	ann, ben, cid := toks[0], toks[1], toks[2]
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	clock := func(at string) { pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": at}) }
	propose := func(tok, text string) int {
		t.Helper()
		c, j := pgCall(t, "POST", base+"/proposals", tok, map[string]interface{}{"text": text})
		if c != 200 || asInt(j["proposal_id"]) == 0 {
			t.Fatalf("propose %q: %d %v", text, c, j)
		}
		return asInt(j["proposal_id"])
	}
	answer := func(pid int, tok string, body map[string]interface{}) (int, map[string]interface{}) {
		return pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/answer", pid), tok, body)
	}
	settled := func(pid int) (status, outcome, note string) {
		t.Helper()
		if err := db.QueryRow(`SELECT status, outcome, note FROM party_proposals WHERE id = $1`, pid).Scan(&status, &outcome, &note); err != nil {
			t.Fatal(err)
		}
		return
	}
	logged := func() string {
		var s string
		db.QueryRow(`SELECT result FROM actions WHERE lobby_id = $1 AND action_type = 'proposal_settled' ORDER BY id DESC LIMIT 1`, camp).Scan(&s)
		return s
	}
	gmSees := func(when string) {
		t.Helper()
		_, st := pgCall(t, "GET", "/api/gm/status?campaign_id="+fmt.Sprint(camp), gm, nil)
		if tasks := fmt.Sprint(st["gm_tasks"]); strings.Contains(tasks, "settle") {
			t.Errorf("%s: the GM's tasks ask the GM to settle a proposal (the party's vote settles it): %v", when, st["gm_tasks"])
		}
		_, in := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
		if asInt(in["count"]) != 0 {
			t.Errorf("%s: the GM's inbox counts %v item(s) as the GM's work: %v", when, in["count"], in["inbox"])
		}
		for _, x := range asList(in["inbox"]) {
			if e := x.(map[string]interface{}); e["kind"] == "party_proposal" && e["waiting_on"] != "players" {
				t.Errorf("%s: a proposal in the GM's inbox isn't waiting on the players: %v", when, e)
			}
		}
	}

	// 1. One vote for, one seat silent: it stays open until its round of seats has passed, then carries on the votes cast.
	clock("2026-11-16T10:00:00Z")
	p1 := propose(ann, "We camp under the canvas tonight and set a two-person watch")
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), ben, nil)
	if items := fmt.Sprint(mt["your_open_items"]); !strings.Contains(items, "You haven't answered a party proposal") || !strings.Contains(items, fmt.Sprintf("/proposals/%d/answer", p1)) || strings.Count(items, "We camp under the canvas") != 1 {
		t.Errorf("Ben's my-turn lists the proposal once in your_open_items, with the request that answers it: %v", mt["your_open_items"])
	}
	if mt["open_proposals"] != nil {
		t.Errorf("my-turn lists the proposal a second time (open_proposals): %v", mt["open_proposals"])
	}
	if c, j := answer(p1, gm, map[string]interface{}{"answer": "agree"}); c != 403 || j["error"] != "not_your_answer" {
		t.Errorf("the GM's account answering (a stand-in never answers): %d %v", c, j)
	}
	if c, j := answer(p1, ann, map[string]interface{}{"answer": "agree"}); c != 409 || j["error"] != "own_proposal" {
		t.Errorf("the proposer answering: %d %v", c, j)
	}
	if c, j := answer(p1, ben, map[string]interface{}{"answer": "agree", "comment": "Good plan"}); c != 200 || j["settled"] != nil {
		t.Fatalf("Ben agrees while Cid hasn't answered (the vote stays open): %d %v", c, j)
	}
	settleDueProposals(camp)
	if status, _, _ := settled(p1); status != "open" {
		t.Fatalf("the vote closed before its round of seats passed with a seat unanswered: %s", status)
	}
	gmSees("an open vote")
	clock("2026-11-16T11:05:00Z")
	gmSees("a vote whose round of seats has passed")
	settleDueProposals(camp)
	if status, outcome, note := settled(p1); status != "settled" || outcome != "carried" || !strings.Contains(note, "2 for, 0 against") {
		t.Errorf("one vote for and a silent seat, after the round of seats: %s %s %q, want settled carried, 2 for and 0 against", status, outcome, note)
	}
	if l := logged(); !strings.Contains(l, "carried") || !strings.Contains(l, "out of character") || !strings.Contains(l, "did not vote") {
		t.Errorf("the log for the carried vote names the result and who did not vote: %q", l)
	}

	// 2. A tie does not carry.
	p2 := propose(ben, "We take the river road")
	answer(p2, ann, map[string]interface{}{"answer": "object", "comment": "The ford is watched"})
	clock("2026-11-16T12:10:00Z")
	settleDueProposals(camp)
	if status, outcome, note := settled(p2); status != "settled" || outcome != "dropped" || !strings.Contains(note, "tie") {
		t.Errorf("one for (the proposer) and one against: %s %s %q, want settled dropped, a tie", status, outcome, note)
	}
	if l := logged(); !strings.Contains(l, "did not carry") {
		t.Errorf("the log for the tied vote: %q", l)
	}

	// 3. A comment alone votes neither way: with no vote from anyone else, it does not carry.
	p3 := propose(cid, "We rest an hour first")
	if c, j := answer(p3, ann, map[string]interface{}{"comment": "Either is fine with me"}); c != 200 {
		t.Fatalf("a comment alone: %d %v", c, j)
	}
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), ann, nil); strings.Contains(fmt.Sprint(mt["your_open_items"]), "You haven't answered") {
		t.Errorf("Ann answered with a comment, yet my-turn says she hasn't: %v", mt["your_open_items"])
	}
	clock("2026-11-16T13:15:00Z")
	settleDueProposals(camp)
	if status, outcome, note := settled(p3); status != "settled" || outcome != "dropped" || !strings.Contains(note, "no other player voted") {
		t.Errorf("only a comment, no vote: %s %s %q, want settled dropped, no other player voted", status, outcome, note)
	}

	// 4. Every other player has answered: it settles at once, on the last answer. Two for, one against carries.
	p4 := propose(ann, "We send Cid ahead to scout the mill")
	answer(p4, ben, map[string]interface{}{"answer": "agree"})
	c, j := answer(p4, cid, map[string]interface{}{"answer": "object"})
	if c != 200 || j["settled"] != "carried" {
		t.Errorf("the last answer closes the vote (2 for, 1 against): %d %v, want settled: carried", c, j)
	}
	if status, outcome, _ := settled(p4); status != "settled" || outcome != "carried" {
		t.Errorf("2 for, 1 against with every seat answered: %s %s", status, outcome)
	}
	if c, j := answer(p4, cid, map[string]interface{}{"answer": "agree"}); c != 409 || j["error"] != "proposal_settled" {
		t.Errorf("an answer after the vote closed: %d %v", c, j)
	}

	// 5. More against than for does not carry.
	p5 := propose(ben, "We sell the cart")
	answer(p5, ann, map[string]interface{}{"answer": "object"})
	if c, j := answer(p5, cid, map[string]interface{}{"answer": "object"}); c != 200 || j["settled"] != "dropped" {
		t.Errorf("1 for, 2 against: %d %v, want settled: dropped", c, j)
	}

	// 6. The GM has the final word and may settle a vote before it closes; the reply says who had not answered.
	p6 := propose(cid, "We wait for the ferry")
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/settle", p6), gm, map[string]interface{}{"outcome": "dropped", "note": "The ferry sank last spring"}); c != 200 || j["early"] == nil {
		t.Errorf("the GM settles an open vote (the GM's final word, noted as early): %d %v", c, j)
	}
	p7 := propose(ben, "We sleep in the loft")
	if c, _ := pgCall(t, "DELETE", base+fmt.Sprintf("/proposals/%d", p7), ben, nil); c != 200 {
		t.Errorf("Ben withdraws his proposal: %d", c)
	}
}

// TestProposalVoteRule: the one reading of a vote (proposalTally.carries, .closed), case by case.
func TestProposalVoteRule(t *testing.T) {
	names := func(n int) []string { return make([]string, n) }
	for _, c := range []struct {
		agree, object, silent int
		carried               bool
	}{
		{0, 0, 3, false}, // nobody else voted
		{1, 0, 2, true},  // 2 for, 0 against
		{0, 1, 2, false}, // a tie, 1 and 1
		{1, 1, 1, true},  // 2 for, 1 against
		{1, 2, 0, false}, // a tie, 2 and 2
		{2, 2, 0, true},  // 3 for, 2 against
		{1, 3, 0, false}, // 2 for, 3 against
	} {
		tally := proposalTally{Agree: names(c.agree), Object: names(c.object), NoAnswer: names(c.silent), others: c.agree + c.object + c.silent}
		if got, why := tally.carries(); got != c.carried || why == "" {
			t.Errorf("%d agree, %d object, %d silent: carried %v (%s), want %v", c.agree, c.object, c.silent, got, why, c.carried)
		}
	}
}
