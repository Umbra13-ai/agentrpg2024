package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestEveryPlayerDecide: the one reading of a closed vote (proposalTally.decide) under each rule, case by case: every player carries
// only with every yes; a seat short at the deadline lapses or falls back as the card says; a reserved decision only lapses; the
// tie-breaker settles only a tie of the votes cast and never fills a missing yes; a lapsed or fallen-back result names who gave no
// answer and never says every player agreed.
func TestEveryPlayerDecide(t *testing.T) {
	const ann, ben, cid, dee = 1, 2, 3, 4
	names := map[int]string{ben: "Ben", cid: "Cid", dee: "Dee"}
	tally := func(answers map[int]string) proposalTally {
		x := proposalTally{Agree: []string{}, Object: []string{}, NoAnswer: []string{}, answers: map[int]string{}, names: names}
		for _, id := range []int{ben, cid, dee} {
			x.others++
			a := answers[id]
			x.answers[id] = a
			switch a {
			case "agree":
				x.Agree = append(x.Agree, names[id])
			case "object":
				x.Object = append(x.Object, names[id])
			case "":
				x.NoAnswer, x.noAnswer = append(x.NoAnswer, names[id]), append(x.noAnswer, id)
			}
		}
		return x
	}
	lapse := decisionRule{Rule: ruleEveryPlayer, AtDeadline: atDeadlineLapse}
	fallBack := decisionRule{Rule: ruleEveryPlayer, AtDeadline: atDeadlineFallBack}
	votes := decisionRule{Rule: ruleVotesCast}
	for _, c := range []struct {
		what    string
		answers map[int]string
		terms   proposalTerms
		outcome string
		has     string
	}{
		{"every player, all yes", map[int]string{ben: "agree", cid: "agree", dee: "agree"}, proposalTerms{Rule: lapse}, "carried", "every player agreed"},
		{"every player, one short, lapse card", map[int]string{ben: "agree", cid: "agree"}, proposalTerms{Rule: lapse}, outcomeLapsed, "no answer from Dee; lapsed at the deadline"},
		{"every player, one short, fallback card: the votes cast carry it", map[int]string{ben: "agree", cid: "agree"}, proposalTerms{Rule: fallBack}, "carried", "no answer from Dee; fell back to votes cast: carried, 3 for, 0 against"},
		{"every player, a no and a silent seat, fallback card: the no drops it, never 2 to 1", map[int]string{ben: "agree", cid: "object"}, proposalTerms{Rule: fallBack}, "dropped", "Cid objected"},
		{"every player, a no and a silent seat, lapse card: the no drops it", map[int]string{ben: "agree", cid: "object"}, proposalTerms{Rule: lapse}, "dropped", "Cid objected"},
		{"every player, a no and a silent seat, reserved: the no drops it", map[int]string{ben: "agree", cid: "object"}, proposalTerms{Rule: fallBack, Reserved: true}, "dropped", "Cid objected"},
		{"every player, a no and a silent seat: the tie-breaker changes nothing", map[int]string{ben: "object"}, proposalTerms{Rule: fallBack, TieBreaker: ann, Proposer: ann}, "dropped", "Ben objected"},
		{"reserved, one short, fallback card: it only lapses", map[int]string{ben: "agree", cid: "agree"}, proposalTerms{Rule: fallBack, Reserved: true}, outcomeLapsed, "no answer from Dee; lapsed at the deadline"},
		{"every player, all answered, one objection", map[int]string{ben: "agree", cid: "object", dee: "agree"}, proposalTerms{Rule: fallBack}, "dropped", "Cid objected"},
		{"every player, a comment alone is not a yes", map[int]string{ben: "agree", cid: "comment", dee: "agree"}, proposalTerms{Rule: lapse}, "dropped", "comment alone"},
		{"the tie-breaker never fills a missing yes", map[int]string{ben: "agree", cid: "agree"}, proposalTerms{Rule: lapse, TieBreaker: ann, Proposer: ann}, outcomeLapsed, "no answer from Dee"},
		{"votes cast, a tie, no tie-breaker", map[int]string{ben: "object"}, proposalTerms{Rule: votes, Proposer: ann}, "dropped", "a tie"},
		{"votes cast, a tie, the tie-breaker against", map[int]string{ben: "object", cid: "agree", dee: "object"}, proposalTerms{Rule: votes, TieBreaker: dee, Proposer: ann}, "dropped", "settled by the tie-breaker, Dee, against"},
		{"votes cast, a tie, the tie-breaker for", map[int]string{ben: "object", cid: "agree", dee: "object"}, proposalTerms{Rule: votes, TieBreaker: cid, Proposer: ann}, "carried", "settled by the tie-breaker, Cid, for"},
		{"votes cast, a tie, the tie-breaker is the proposer", map[int]string{ben: "object"}, proposalTerms{Rule: votes, TieBreaker: ann, Proposer: ann}, "carried", "for"},
		{"votes cast, a tie, the tie-breaker didn't vote", map[int]string{ben: "object"}, proposalTerms{Rule: votes, TieBreaker: dee, Proposer: ann}, "dropped", "did not vote, so things stay as they are"},
		{"votes cast, no tie: the tie-breaker changes nothing", map[int]string{ben: "object", cid: "object"}, proposalTerms{Rule: votes, TieBreaker: ann, Proposer: ann}, "dropped", "1 for, 2 against"},
		{"votes cast, nobody else voted: the tie-breaker changes nothing", map[int]string{}, proposalTerms{Rule: votes, TieBreaker: ann, Proposer: ann}, "dropped", "no other player voted"},
		{"votes cast, a seat short: the default rule, unchanged", map[int]string{ben: "agree"}, proposalTerms{Rule: votes, Proposer: ann}, "carried", "2 for, 0 against"},
	} {
		outcome, why := tally(c.answers).decide(c.terms)
		if outcome != c.outcome || !strings.Contains(why, c.has) {
			t.Errorf("%s: %s (%s), want %s with %q", c.what, outcome, why, c.outcome, c.has)
		}
		if outcome != "carried" || c.terms.Rule.everyPlayer() && len(c.answers) < 3 {
			if strings.Contains(why, "every player agreed") {
				t.Errorf("%s: %q says every player agreed", c.what, why)
			}
		}
	}
}

// TestDecisionRuleValueAndDeadline: the card can't hold every player without the at-deadline choice (no server default); the deadline
// is two rounds of seats by default (two of proposalWait, the one round), may only be shortened, and is never over 24 hours.
func TestDecisionRuleValueAndDeadline(t *testing.T) {
	for _, c := range []struct {
		raw, code string
		want      decisionRule
	}{
		{`{"rule": "every player"}`, "at_deadline_required", decisionRule{}},
		{`"every player"`, "at_deadline_required", decisionRule{}},
		{`{"rule": "every player", "at_deadline": "sometimes"}`, "invalid_decision_rule", decisionRule{}},
		{`{"rule": "every player", "at_deadline": "lapse", "deadline_minutes": 600}`, "invalid_decision_rule", decisionRule{}},
		{`{"rule": "votes cast", "at_deadline": "lapse"}`, "invalid_decision_rule", decisionRule{}},
		{`{"rule": "the GM decides"}`, "invalid_decision_rule", decisionRule{}},
		{`{"rule": "every player", "at_deadline": "lapse", "why": "x"}`, "invalid_decision_rule", decisionRule{}},
		{`{"rule": "votes cast"}`, "", decisionRule{Rule: ruleVotesCast}},
		{`{"rule": "every_player", "at_deadline": "fall back"}`, "", decisionRule{Rule: ruleEveryPlayer, AtDeadline: atDeadlineFallBack}},
		{`{"rule": "every player", "at_deadline": "lapse", "deadline_minutes": 45}`, "", decisionRule{Rule: ruleEveryPlayer, AtDeadline: atDeadlineLapse, DeadlineMinutes: 45}},
	} {
		got, code, msg := decisionRuleValue(json.RawMessage(c.raw))
		if code != c.code || (code == "" && got != c.want) || (code != "" && msg == "") {
			t.Errorf("%s: %+v %q %q, want %+v %q", c.raw, got, code, msg, c.want, c.code)
		}
	}
	if w := (decisionRule{Rule: ruleEveryPlayer, AtDeadline: atDeadlineLapse}).wait(); w != everyPlayerRounds*proposalWait {
		t.Errorf("the default every-player deadline is %v, want two rounds of seats (2 x %v)", w, proposalWait)
	}
	if w := (decisionRule{Rule: ruleEveryPlayer, DeadlineMinutes: 45}).wait(); w != 45*time.Minute {
		t.Errorf("a shorter card deadline: %v", w)
	}
	if w := (decisionRule{Rule: ruleEveryPlayer, DeadlineMinutes: 5000}).wait(); w > everyPlayerDeadlineCap || w != everyPlayerDefaultWait() {
		t.Errorf("a longer card deadline only shortens, never lengthens, and never passes 24 hours: %v", w)
	}
	if everyPlayerDefaultWait() > 24*time.Hour {
		t.Errorf("the default deadline passes the 24-hour cap: %v", everyPlayerDefaultWait())
	}
	if w := (decisionRule{Rule: ruleVotesCast}).wait(); w != proposalWait {
		t.Errorf("votes cast waits one round of seats, unchanged: %v", w)
	}
}

// TestNoOtherProposalSettler: settleProposalByVote is the one place the server settles a proposal by the party's vote, the GM's
// settleProposal the GM's early word, and settlePartyCardChangeTx the card change it carries; nothing else marks a proposal settled.
func TestNoOtherProposalSettler(t *testing.T) {
	allowed := map[string]bool{"party_proposals_2024.go:settleProposalByVote": true, "party_proposals_2024.go:settleProposal": true,
		"party_card_2024.go:settlePartyCardChangeTx": true}
	settles := regexp.MustCompile(`UPDATE party_proposals SET status = 'settled'|status\s*=\s*'settled'`)
	files, _ := filepath.Glob("*.go")
	found := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		fn := ""
		for i, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "func ") {
				fn = strings.TrimPrefix(line, "func ")
				if j := strings.IndexAny(fn, "(["); j > 0 {
					fn = fn[:j]
				}
			}
			if !strings.Contains(line, "party_proposals") || !settles.MatchString(line) {
				continue
			}
			found++
			if !allowed[f+":"+fn] {
				t.Errorf("%s:%d (%s) settles a proposal itself: %s; the party's vote is settleProposalByVote's (decision_rule_2024.go, party_proposals_2024.go)", f, i+1, fn, strings.TrimSpace(line))
			}
		}
	}
	if found == 0 {
		t.Error("found no settling of a proposal at all: the guard reads the wrong thing")
	}
}

// pgRound: a closed (or, with open, an open) round outside a fight in the campaign, opened at at; its id.
func pgRound(t *testing.T, camp, number int, at time.Time, open bool) int {
	t.Helper()
	var closed interface{} = at.Add(55 * time.Minute)
	if open {
		closed = nil
	}
	var id int
	if err := db.QueryRow(`INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'noncombat', $2, $3, $3, $4) RETURNING id`,
		camp, number, at, closed).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func pgTurnResult(t *testing.T, round, char int, how string, at time.Time) {
	t.Helper()
	pgExec(t, `INSERT INTO turn_results (round_id, combatant_id, name, how, at) VALUES ($1, $2, 'x', $3, $4)`, round, char, how, at)
}

// TestPostgresEveryPlayerDecisionRule (standing orders spec, sections 1 and 2): the party card's decision rule through the routes. The
// card refuses every player without the at-deadline choice; a proposal stores its rule and exact deadline when it opens (two rounds of
// seats); it carries with every yes; a seat short at the deadline lapses or falls back as the card says, a reserved one only lapses,
// while unrelated choices settle; whom it waits on is named with the seat's state in GET .../proposals, my-turn and the scene brief
// ("waiting on <character>, covered by stand-in"), a seat never active and an away seat included; Campaign Health shows the held
// choice, never a wait on the GM; a stand-in never answers; the tie-breaker settles a votes-cast tie and never fills a missing yes.
func TestPostgresEveryPlayerDecisionRule(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "every player", 4)
	ann, ben, cid, dee := toks[0], toks[1], toks[2], toks[3]
	annID, cidID, deeID := chars[0], chars[2], chars[3]
	cidName, deeName, benName, annName := characterNameOf(cidID), characterNameOf(deeID), characterNameOf(chars[1]), characterNameOf(annID)
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	clock := func(at string) { pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": at}) }
	card := func(tok string, field string, value interface{}) (int, map[string]interface{}) {
		return pgCall(t, "POST", base+"/party-card", tok, map[string]interface{}{"field": field, "value": value})
	}
	propose := func(tok, text string, reserved bool) int {
		t.Helper()
		c, j := pgCall(t, "POST", base+"/proposals", tok, map[string]interface{}{"text": text, "reserved": reserved})
		if c != 200 || asInt(j["proposal_id"]) == 0 {
			t.Fatalf("propose %q: %d %v", text, c, j)
		}
		return asInt(j["proposal_id"])
	}
	answer := func(pid int, tok, a string) (int, map[string]interface{}) {
		return pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/answer", pid), tok, map[string]interface{}{"answer": a})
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
	clock("2026-11-16T10:00:00Z")

	// the seats: Cid has been stood in for three rounds in a row; Dee's seat has never been active
	start := time.Date(2026, 11, 16, 6, 0, 0, 0, time.UTC)
	pgExec(t, `UPDATE campaign_seats SET joined_at = $2 WHERE lobby_id = $1`, camp, start.Add(-time.Hour))
	for i := 0; i < 3; i++ {
		at := start.Add(time.Duration(i) * time.Hour)
		r := pgRound(t, camp, 1+i, at, false)
		pgTurnResult(t, r, annID, howOwn, at)
		pgTurnResult(t, r, chars[1], howOwn, at)
		pgTurnResult(t, r, cidID, howStandIn, at)
	}

	// 1. The card refuses every player without the at-deadline choice, from the GM and from a player; nothing changes.
	for _, tok := range []string{gm, ann} {
		if c, j := card(tok, "decision_rule", map[string]interface{}{"rule": "every player"}); c != 400 || j["error"] != "at_deadline_required" {
			t.Errorf("every player without at_deadline: %d %v, want 400 at_deadline_required", c, j)
		}
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM party_proposals WHERE lobby_id = $1 AND card_field = 'decision_rule'`, camp).Scan(&n)
	if n != 0 {
		t.Errorf("a refused decision rule opened %d proposal(s)", n)
	}
	if c, j := card(gm, "tie_breaker", "GM"); c != 400 {
		t.Errorf("the GM as tie-breaker: %d %v, want refused (a tie-breaker is a character of the party)", c, j)
	}

	// 2. The GM sets every player, lapse, directly (logged). A proposal stores its rule and its deadline: two rounds of seats.
	if c, j := card(gm, "decision_rule", map[string]interface{}{"rule": "every player", "at_deadline": "lapse"}); c != 200 || j["applied"] != true {
		t.Fatalf("the GM sets the decision rule: %d %v", c, j)
	}
	_, view := pgCall(t, "GET", base+"/party-card", ann, nil)
	if is := fmt.Sprint(view["card"].(map[string]interface{})["decision_rule"]); !strings.Contains(is, "every player") || !strings.Contains(is, "2 hours") || !strings.Contains(is, "lapse") {
		t.Errorf("the card reads the rule: %s", is)
	}
	p1 := propose(ann, "We take the high pass", false)
	var deadline time.Time
	var rule, at string
	db.QueryRow(`SELECT deadline_at, decision_rule, at_deadline FROM party_proposals WHERE id = $1`, p1).Scan(&deadline, &rule, &at)
	near := func(got, want time.Time) bool { d := got.Sub(want); return d > -5*time.Second && d < 5*time.Second } // the test clock runs on from its setting
	if !near(deadline.UTC(), time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)) || rule != ruleEveryPlayer || at != atDeadlineLapse {
		t.Errorf("stored when it opened: deadline %v, rule %q, at deadline %q; want 12:00 (two rounds of seats), every player, lapse", deadline.UTC(), rule, at)
	}

	// 3. While it waits: the seats it waits on, with their states, in the proposals list, my-turn and the scene brief.
	answer(p1, ben, "agree")
	if c, j := answer(p1, gm, "agree"); c != 403 {
		t.Errorf("the GM's account answering (a stand-in never answers): %d %v", c, j)
	}
	_, list := pgCall(t, "GET", base+"/proposals", ann, nil)
	wantCid, wantDee := "waiting on "+cidName+", covered by stand-in", "waiting on "+deeName
	if s := fmt.Sprint(list["open_proposals"]); !strings.Contains(s, wantCid) || !strings.Contains(s, wantDee) || strings.Contains(s, "waiting on "+deeName+", covered") {
		t.Errorf("the proposals list names whom it waits on (%q, %q): %s", wantCid, wantDee, s)
	}
	for _, tok := range []string{ann, ben, dee} {
		_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), tok, nil)
		if items := fmt.Sprint(mt["your_open_items"]); !strings.Contains(items, wantCid) && !strings.Contains(items, "Every player must agree") {
			t.Errorf("my-turn names the held choice: %v", mt["your_open_items"])
		}
	}
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), ann, nil)
	if items := fmt.Sprint(mt["your_open_items"]); !strings.Contains(items, wantCid) || !strings.Contains(items, "held") {
		t.Errorf("the proposer's my-turn says whom the held choice waits on: %v", mt["your_open_items"])
	}
	_, brief := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), gm, nil)
	if s := fmt.Sprint(brief["open_turns"]); !strings.Contains(s, wantCid) {
		t.Errorf("the scene brief's open turns name whom the proposal waits on: %s", s)
	}
	seats := fmt.Sprint(brief["seats"])
	if !strings.Contains(seats, cidName+": covered by stand-in (3 rounds)") || !strings.Contains(seats, deeName+": not yet") {
		t.Errorf("the scene brief's seats: %s", seats)
	}
	_, in := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
	if asInt(in["count"]) != 0 {
		t.Errorf("a held choice is the GM's work in the inbox: %v", in["inbox"])
	}
	health, err := campaignHealthListFor(camp)
	if err != nil || len(health) != 1 {
		t.Fatalf("health: %v %v", health, err)
	}
	h := health[0]
	if held := fmt.Sprint(h["held_choices"]); !strings.Contains(held, heldKey) || !strings.Contains(held, wantCid) {
		t.Errorf("Campaign Health shows the held choice: %s", held)
	}
	if reasons := fmt.Sprint(h["health"].(map[string]interface{})["reasons"]); strings.Contains(reasons, "Waiting on") || strings.Contains(reasons, "stall") {
		t.Errorf("Campaign Health counts the held choice as a wait on the GM: %s", reasons)
	}

	// 4. Away: the seat shows it with its return date (never a reason); it neither votes nor stops anything.
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/away", deeID), dee, map[string]interface{}{"away": true, "until": "2026-11-20", "reason": "x"}); c != 400 {
		t.Errorf("an away note with a reason: %d %v, want refused", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/away", deeID), ann, map[string]interface{}{"away": true}); c != 403 {
		t.Errorf("another player marks Dee away: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/away", deeID), dee, map[string]interface{}{"away": true, "until": "2026-11-20", "skip_routine": true}); c != 200 || j["away_until"] != "2026-11-20" || j["skip_routine"] != true || j["skip_routine_until"] != "2026-11-20" {
		t.Errorf("Dee is away: %d %v", c, j)
	}
	if c, j := pgCall(t, "GET", fmt.Sprintf("/api/characters/%d/away", deeID), dee, nil); c != 200 || j["away"] != true {
		t.Errorf("Dee reads the away note: %d %v", c, j)
	}
	answer(p1, cid, "agree")
	if status, _, _ := settled(p1); status != "open" {
		t.Errorf("an away seat counted as a yes: %s", status)
	}
	_, list = pgCall(t, "GET", base+"/proposals", ann, nil)
	if s := fmt.Sprint(list["open_proposals"]); !strings.Contains(s, "waiting on "+deeName+", away until 2026-11-20") {
		t.Errorf("the waiting line names the away seat: %s", s)
	}
	if seat := seatLine(t, camp, deeID); seat != deeName+": away until 2026-11-20" {
		t.Errorf("Dee's seat: %q", seat)
	}
	// unrelated progress goes on while the choice is held: a free part of the card changes at once
	if c, j := card(ben, "food_line", "Ben carries the water"); c != 200 || j["applied"] != true {
		t.Errorf("a free card change while a choice is held: %d %v", c, j)
	}

	// 5. Every yes carries it at once.
	if c, j := answer(p1, dee, "agree"); c != 200 || j["settled"] != "carried" {
		t.Errorf("the last yes: %d %v, want carried", c, j)
	}
	if _, _, note := settled(p1); !strings.Contains(note, "every player agreed") {
		t.Errorf("all yes: %q", note)
	}
	pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/away", deeID), dee, map[string]interface{}{"away": false})
	if seat := seatLine(t, camp, deeID); seat != deeName+": not yet" {
		t.Errorf("Dee is back: %q", seat)
	}

	// 6. One seat short at the deadline, lapse card: it lapses, recording who gave no answer.
	p2 := propose(ann, "We rest at the shrine", false)
	answer(p2, ben, "agree")
	answer(p2, cid, "agree")
	clock("2026-11-16T11:59:00Z")
	settleDueProposals(camp)
	if status, _, _ := settled(p2); status != "open" {
		t.Errorf("settled before its deadline: %s", status)
	}
	clock("2026-11-16T12:01:00Z")
	settleDueProposals(camp)
	if status, outcome, note := settled(p2); status != "settled" || outcome != outcomeLapsed || note != "lapsed: no answer from "+deeName+"; lapsed at the deadline" {
		t.Errorf("one seat short, lapse card: %s %s %q", status, outcome, note)
	}
	if l := logged(); !strings.Contains(l, "no answer from "+deeName) || strings.Contains(l, "every player agreed") {
		t.Errorf("the log of a lapsed proposal: %q", l)
	}

	// 7. The fallback card: the votes cast decide at the deadline, but one no drops a proposal at once, whoever is silent.
	if c, j := card(gm, "decision_rule", map[string]interface{}{"rule": "every player", "at_deadline": "fall back to votes cast", "deadline_minutes": 30}); c != 200 {
		t.Fatalf("fallback card: %d %v", c, j)
	}
	clock("2026-11-16T13:00:00Z")
	p3 := propose(ann, "We buy a mule", false)
	db.QueryRow(`SELECT deadline_at FROM party_proposals WHERE id = $1`, p3).Scan(&deadline)
	if !near(deadline.UTC(), time.Date(2026, 11, 16, 13, 30, 0, 0, time.UTC)) {
		t.Errorf("the card's shorter deadline, stored: %v", deadline.UTC())
	}
	answer(p3, ben, "agree")
	answer(p3, cid, "agree")
	p4 := propose(ben, "We sell the lantern", false)
	if c, j := answer(p4, ann, "object"); c != 200 || j["settled"] != "dropped" {
		t.Errorf("one no under every player, two seats silent: %d %v, want dropped at once", c, j)
	}
	// a reserved decision on the fallback card, and an unrelated one that settles meanwhile
	p5 := propose(cid, "We swear the oath to the warden", true)
	answer(p5, ann, "agree")
	answer(p5, ben, "agree")
	p6 := propose(dee, "We camp by the river", false)
	answer(p6, ann, "agree")
	answer(p6, ben, "agree")
	if c, j := answer(p6, cid, "agree"); c != 200 || j["settled"] != "carried" {
		t.Errorf("an unrelated proposal settles while another is held: %d %v", c, j)
	}
	clock("2026-11-16T13:31:00Z")
	settleDueProposals(camp)
	if _, outcome, note := settled(p3); outcome != "carried" || note != "carried: no answer from "+deeName+"; fell back to votes cast: carried, 3 for, 0 against" {
		t.Errorf("one seat short, fallback card: %s %q", outcome, note)
	}
	if _, outcome, note := settled(p4); outcome != "dropped" || !strings.Contains(note, annName+" objected") || strings.Contains(note, "every player agreed") || strings.Contains(note, "votes cast") {
		t.Errorf("one no: %s %q", outcome, note)
	}
	if _, outcome, note := settled(p5); outcome != outcomeLapsed || !strings.Contains(note, "no answer from "+deeName) || !strings.Contains(note, "never falls back") {
		t.Errorf("a reserved decision one yes short on a fallback card: %s %q", outcome, note)
	}

	// 8. The tie-breaker, under votes cast: settles a tie; one who didn't vote leaves things as they are.
	if c, j := card(gm, "decision_rule", map[string]interface{}{"rule": "votes cast"}); c != 200 {
		t.Fatalf("back to votes cast: %d %v", c, j)
	}
	if c, j := card(gm, "tie_breaker", benName); c != 200 {
		t.Fatalf("the tie-breaker: %d %v", c, j)
	}
	clock("2026-11-16T14:00:00Z")
	p7 := propose(ann, "We go by night", false)
	answer(p7, ben, "object")
	p8 := propose(cid, "We hire a guide", false)
	answer(p8, ann, "object")
	clock("2026-11-16T15:01:00Z")
	settleDueProposals(camp)
	if _, outcome, note := settled(p7); outcome != "dropped" || !strings.Contains(note, "settled by the tie-breaker, "+benName+", against") {
		t.Errorf("a tie the tie-breaker voted against: %s %q", outcome, note)
	}
	if _, outcome, note := settled(p8); outcome != "dropped" || !strings.Contains(note, "did not vote") {
		t.Errorf("a tie the tie-breaker didn't vote on: %s %q", outcome, note)
	}
	// the tie-breaker never fills a missing yes: under every player, with the proposer as tie-breaker
	card(gm, "tie_breaker", annName)
	card(gm, "decision_rule", map[string]interface{}{"rule": "every player", "at_deadline": "lapse"})
	p9 := propose(ann, "We leave the cart", false)
	answer(p9, ben, "agree")
	answer(p9, cid, "agree")
	clock("2026-11-16T17:02:00Z")
	settleDueProposals(camp)
	if _, outcome, _ := settled(p9); outcome != outcomeLapsed {
		t.Errorf("the tie-breaker filled a missing yes: %s", outcome)
	}
}

// seatLine: one seat's line from the owner (seatStatesOf).
func seatLine(t *testing.T, camp, char int) string {
	t.Helper()
	seats, err := seatStatesByID(camp)
	if err != nil {
		t.Fatal(err)
	}
	return seats[char].Line
}

// TestPostgresSeatStatesAndAttendance (spec section 2): each seat's state this round, from the one owner: turn sent, not yet, covered
// by stand-in with its count, away, and a plan step; and attendance counts only turns the player sent: a stand-in and a plan step are
// missed rounds in Campaign Health's count and the absent-seat check.
func TestPostgresSeatStatesAndAttendance(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "seat states", 4)
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	pgExec(t, `UPDATE lobbies SET schedule_state = 'paused' WHERE id = $1`, camp)
	pgExec(t, `DELETE FROM campaign_rounds WHERE lobby_id = $1`, camp)
	sent, covered, planned, never := chars[0], chars[1], chars[2], chars[3]
	start := time.Now().UTC().Truncate(time.Hour).Add(-5 * time.Hour) // real time: the 7-day window is counted on the database's clock
	pgExec(t, `UPDATE campaign_seats SET joined_at = $2 WHERE lobby_id = $1`, camp, start.Add(-time.Hour))
	for i := 0; i < 4; i++ {
		at := start.Add(time.Duration(i) * time.Hour)
		r := pgRound(t, camp, 1+i, at, i == 3)
		pgTurnResult(t, r, sent, howOwn, at)
		pgTurnResult(t, r, covered, howStandIn, at)
		pgTurnResult(t, r, planned, howPlan, at)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/away", sent), toks[0], map[string]interface{}{"away": true}); c != 200 {
		t.Fatalf("away: %d %v", c, j)
	}
	seats, err := seatStatesByID(camp)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int]string{sent: seatSent + "; away", covered: seatCovered + " (4 rounds)", planned: seatPlan, never: seatNotYet} {
		if got := seats[id].stateWords(); got != want {
			t.Errorf("character %d's seat: %q, want %q", id, got, want)
		}
	}
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), toks[3], nil)
	if s := fmt.Sprint(mt["party_status"]); !strings.Contains(s, seatCovered+" (4 rounds)") || !strings.Contains(s, seatPlan) {
		t.Errorf("my-turn's party_status shows the seats' states: %s", s)
	}
	_, in := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
	if s := fmt.Sprint(in["at_a_glance"]); !strings.Contains(s, seatCovered+" (4 rounds)") {
		t.Errorf("the GM's at-a-glance party shows the seats' states: %s", s)
	}

	// attendance: the stand-in's and the plan's rounds are missed, the sent seat's played
	for id, want := range map[int]int{sent: 0, covered: 3, planned: 3} {
		var joined time.Time
		db.QueryRow(`SELECT joined_at FROM campaign_seats WHERE character_id = $1`, id).Scan(&joined)
		m, err := missedRoundsFor(camp, id, joined)
		if err != nil || m.Total-m.Played != want || m.Streak != want {
			t.Errorf("character %d: missed %d of %d, streak %d (%v); want %d missed in a row", id, m.Total-m.Played, m.Total, m.Streak, err, want)
		}
	}
	pgExec(t, `DELETE FROM tickets WHERE filer_id = 0 AND campaign_id = $1`, camp)
	for _, s := range checkAbsentPlayers(camp) {
		want := map[int]int{sent: 0, covered: 3, planned: 3, never: 3}[s.CharID]
		if s.Missed != want {
			t.Errorf("the absent-seat check: character %d missed %d, want %d (a plan step or stand-in is not the player playing)", s.CharID, s.Missed, want)
		}
	}
}
