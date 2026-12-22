package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lib/pq"
)

// TestDecisionRecordWords: the table's constraints hold exactly the axes' words, and Campaign Health's held key is one of them.
func TestDecisionRecordWords(t *testing.T) {
	table := ""
	for _, s := range schemaSteps {
		if strings.Contains(s.sql, "CREATE TABLE IF NOT EXISTS decision_records") {
			table = s.sql
		}
	}
	for want, words := range map[string][]string{"CHECK (decision IN (": decisionAxis, "CHECK (progress IN (": progressAxis, "CHECK (pending = (decision IN (": pendingAxis} {
		_, rest, ok := strings.Cut(table, want)
		list, _, _ := strings.Cut(rest, ")")
		if got := "'" + strings.Join(words, "', '") + "'"; !ok || list != got {
			t.Errorf("%s holds %s, want %s", want, list, got)
		}
	}
	if !slices.Contains(pendingAxis, heldKey) {
		t.Errorf("Campaign Health's held key %q is no waiting decision", heldKey)
	}
}

// TestSettledRecord: a settled proposal's two axes, from its votes alone.
func TestSettledRecord(t *testing.T) {
	const ann, ben, cid = 1, 2, 3
	names := map[int]string{ben: "Ben", cid: "Cid"}
	votes := decisionRule{Rule: ruleVotesCast}
	every := decisionRule{Rule: ruleEveryPlayer, AtDeadline: atDeadlineFallBack}
	for _, x := range []struct {
		what       string
		answers    map[int]string
		byPref     []int
		rule       decisionRule
		reserved   bool
		decision   string
		progress   string
		applied    string
		followed   string
		openChoice bool
	}{
		{"a vote carried, one silent", map[int]string{ben: "agree"}, nil, votes, false, decisionGroup, progressMoved, ruleVotesCast, "Cid", false},
		{"a vote carried by a standing preference", map[int]string{ben: "agree"}, []int{ben}, votes, false, decisionPreference, progressMoved, ruleVotesCast, "Cid", false},
		{"a vote carried over a preference's no", map[int]string{ben: "agree", cid: "object"}, []int{cid}, votes, false, decisionGroup, progressMoved, ruleVotesCast, "Cid", false},
		{"voted down", map[int]string{ben: "object", cid: "object"}, nil, votes, false, decisionGroup, progressUnrelated, ruleVotesCast, "", false},
		{"voted down with a standing preference's no", map[int]string{ben: "object", cid: "object"}, []int{cid}, votes, false, decisionPreference, progressUnrelated, ruleVotesCast, "", false},
		{"nobody voted", map[int]string{}, nil, votes, false, decisionLapsed, progressUnrelated, ruleVotesCast, "", true},
		{"every player said yes", map[int]string{ben: "agree", cid: "agree"}, nil, every, false, decisionGroup, progressMoved, ruleEveryPlayer, "", false},
		{"fell back to the votes cast", map[int]string{ben: "agree"}, nil, every, false, decisionGroup, progressMoved, ruleFellBack, "Cid", false},
		{"one player's no, one silent", map[int]string{ben: "object"}, nil, every, false, decisionGroup, progressUnrelated, ruleEveryPlayer, "", false},
		{"reserved, one yes short", map[int]string{ben: "agree"}, nil, every, true, decisionLapsed, progressUnrelated, ruleEveryPlayer, "", true},
	} {
		ty := proposalTally{names: names, answers: x.answers, preferred: map[int]int{}, others: 2}
		for _, id := range []int{ben, cid} {
			switch x.answers[id] {
			case "agree":
				ty.Agree = append(ty.Agree, names[id])
			case "object":
				ty.Object = append(ty.Object, names[id])
			default:
				ty.NoAnswer = append(ty.NoAnswer, names[id])
			}
		}
		for _, id := range x.byPref {
			ty.preferred[id] = 9
		}
		terms := proposalTerms{Rule: x.rule, Reserved: x.reserved, Proposer: ann}
		outcome, _ := ty.decide(terms)
		r := ty.settledRecord(7, "the choice", terms, outcome)
		if r.Decision != x.decision || r.Progress != x.progress || r.Rule != x.applied || strings.Join(r.Followed, ", ") != x.followed || (r.OpenChoice != "") != x.openChoice || r.pending() {
			t.Errorf("%s (%s): %+v", x.what, outcome, r)
		}
	}
}

// TestNoOtherDecisionRecordWriter: recordDecision is the one writer of the records, and endPlansTx the one that ends a standing plan (so
// no plan ends without its record).
func TestNoOtherDecisionRecordWriter(t *testing.T) {
	rules := []struct {
		what string
		sql  *regexp.Regexp
		in   string
	}{
		{"writes a decision record", regexp.MustCompile(`(?i)(INSERT INTO|UPDATE|DELETE FROM)\s+decision_records\b`), "decision_records_2024.go:recordDecision"},
		{"ends a standing plan", regexp.MustCompile(`planStopSQL\(|UPDATE standing_plans SET status`), "standing_plans_2024.go:endPlansTx"},
	}
	found := make([]int, len(rules))
	files, _ := filepath.Glob("*.go")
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
			if strings.HasPrefix(line, "func planStopSQL") || strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			for k, r := range rules {
				if r.sql.MatchString(line) {
					found[k]++
					if f+":"+fn != r.in {
						t.Errorf("%s:%d (%s) %s itself: %s; that is %s's", f, i+1, fn, r.what, strings.TrimSpace(line), r.in)
					}
				}
			}
		}
	}
	for k, n := range found {
		if n == 0 {
			t.Errorf("found nothing that %s: the guard reads the wrong thing", rules[k].what)
		}
	}
}

// decisionRecordsOf: a proposal's or a plan's records, "decision + progress | rule | followed | waiting on | cost | trigger", oldest first.
func decisionRecordsOf(t *testing.T, column string, id int) []string {
	t.Helper()
	rows, err := db.Query(`SELECT decision, progress, rule_applied, followed, waiting_on, cost, trigger FROM decision_records WHERE `+column+` = $1 ORDER BY id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var decision, progress, rule, cost, trigger string
		var followed, waiting []string
		if err := rows.Scan(&decision, &progress, &rule, pq.Array(&followed), pq.Array(&waiting), &cost, &trigger); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s + %s | %s | %s | %s | %s | %s", decision, progress, rule, strings.Join(followed, ", "), strings.Join(waiting, ", "), cost, trigger))
	}
	return out
}

// TestPostgresDecisionRecordsOfProposals (spec section 4; tests 8, 9 and 17): each proposal's records and feed line, by the vote, by a
// standing preference, with one refused, held under every player, lapsed, and settled by the GM; a second sweep writes nothing more; the
// scene brief lists them.
func TestPostgresDecisionRecordsOfProposals(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "decision records", 3)
	annTok, benTok, cidTok := toks[0], toks[1], toks[2]
	benName, cidName := characterNameOf(chars[1]), characterNameOf(chars[2])
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	clock := func(at string) {
		pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": at})
		settleDueProposals(camp)
	}
	clock("2026-11-16T10:00:00Z")
	propose := func(tok string, body map[string]interface{}) int {
		t.Helper()
		c, j := pgCall(t, "POST", base+"/proposals", tok, body)
		if c != 200 {
			t.Fatalf("propose %v: %d %v", body, c, j)
		}
		return asInt(j["proposal_id"])
	}
	answer := func(tok string, pid int, a string) {
		t.Helper()
		if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/answer", pid), tok, map[string]interface{}{"answer": a}); c != 200 {
			t.Fatalf("answer: %d %v", c, j)
		}
	}
	want := func(what string, pid int, records ...string) {
		t.Helper()
		if got := decisionRecordsOf(t, "proposal_id", pid); !slices.Equal(got, records) {
			t.Errorf("%s:\n got %q\nwant %q", what, got, records)
		}
	}
	lastLine := func() string {
		var s string
		db.QueryRow(`SELECT result FROM actions WHERE lobby_id = $1 AND action_type = 'proposal_settled' ORDER BY id DESC LIMIT 1`, camp).Scan(&s)
		return s
	}
	if c, j := pgCall(t, "POST", ordersPath(chars[1]), benTok, map[string]interface{}{"preferences": []map[string]interface{}{
		{"covers": "camp", "answer": "yes", "scope": "within a mile of the road", "ends": "2026-11-20"}}}); c != 200 {
		t.Fatalf("preferences: %d %v", c, j)
	}

	// votes cast, a silent seat: the group decided, the silent player follows; nothing waited, and a second sweep writes nothing more
	p1 := propose(annTok, map[string]interface{}{"text": "We take the river road", "kind": "route"})
	want("an open vote waits on no one", p1)
	answer(benTok, p1, "agree")
	clock("2026-11-16T11:30:00Z")
	settleDueProposals(camp)
	want("a carried vote", p1, "group_decided + moved | votes cast | "+cidName+" |  |  | ")
	if l := lastLine(); !strings.Contains(l, "By votes cast. Following the party's choice: "+cidName+".") {
		t.Errorf("the carried vote's line: %q", l)
	}
	// the same with a standing preference as the vote
	p2 := propose(annTok, map[string]interface{}{"text": "We camp by the ford", "kind": "camp"})
	clock("2026-11-16T13:00:00Z")
	want("a preference carried it", p2, "preference_applied + moved | votes cast | "+cidName+" |  |  | ")
	if l := lastLine(); !strings.Contains(l, "Voted by standing preference: "+benName+".") {
		t.Errorf("the preference's line: %q", l)
	}
	// a preference refused on a proposal that then carried: the group decided, the refusal in the line
	p3 := propose(annTok, map[string]interface{}{"text": "We camp in the hills", "kind": "camp"})
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/challenge", p3), cidTok, map[string]interface{}{"character_id": chars[1], "scope_limit": "a mile of the road", "reason": "the hills are far"}); c != 200 {
		t.Fatalf("challenge: %d %v", c, j)
	}
	answer(cidTok, p3, "agree")
	clock("2026-11-16T14:30:00Z")
	want("a refused preference", p3, "group_decided + moved | votes cast | "+benName+" |  |  | ")
	if l := lastLine(); !strings.Contains(l, benName+"'s standing preference didn't count (under review: a mile of the road).") || strings.Contains(l, "Voted by standing preference") {
		t.Errorf("the refused preference's line: %q", l)
	}
	// a bargain is each player's own to answer: it waits; nobody votes, so it lapses
	p4 := propose(cidTok, map[string]interface{}{"text": "We buy fifty feet of rope", "kind": "bargain"})
	pending := "personal_choice_pending + unrelated_progress_continues | votes cast |  | " + characterNameOf(chars[0]) + ", " + benName + " |  | "
	want("a bargain waits", p4, pending)
	clock("2026-11-16T16:00:00Z")
	want("a bargain nobody answered", p4, pending, "lapsed_at_deadline + unrelated_progress_continues | votes cast |  |  |  | ")

	// test 17: every player, a reserved decision one yes short: held, then lapsed, while another choice is made meanwhile
	if c, j := pgCall(t, "POST", base+"/party-card", gm, map[string]interface{}{"field": "decision_rule",
		"value": map[string]interface{}{"rule": "every player", "at_deadline": "fall back to votes cast"}}); c != 200 {
		t.Fatalf("every player: %d %v", c, j)
	}
	p5 := propose(annTok, map[string]interface{}{"text": "We split the party", "reserved": true})
	held := "reserved_consent_wait + unrelated_progress_continues | every player |  | " + benName + ", " + cidName + " |  | "
	want("held", p5, held)
	answer(benTok, p5, "agree")
	p6 := propose(benTok, map[string]interface{}{"text": "We eat before dusk"})
	answer(annTok, p6, "agree")
	answer(cidTok, p6, "agree")
	want("another choice, meanwhile", p6, "reserved_consent_wait + unrelated_progress_continues | every player |  | "+characterNameOf(chars[0])+", "+cidName+" |  | ",
		"group_decided + moved | every player |  |  |  | ")
	brief := func() string {
		_, b := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), gm, nil)
		return fmt.Sprint(b["decision_records"])
	}
	if b := brief(); !strings.Contains(b, "decision:reserved_consent_wait") || !strings.Contains(b, "We split the party") || strings.Count(b, "We eat before dusk") != 1 {
		t.Errorf("the scene brief lists the held choice and each settled one once: %s", b)
	}
	if b := brief(); !strings.Contains(b, "waiting_on:["+cidName+"]") {
		t.Errorf("the scene brief says whom the held choice waits on now: %s", b)
	}
	clock("2026-11-16T20:00:00Z")
	settleDueProposals(camp)
	want("reserved, one yes short", p5, held, "lapsed_at_deadline + unrelated_progress_continues | every player |  |  |  | ")
	if l := lastLine(); !strings.Contains(l, "no answer from "+cidName) || !strings.Contains(l, "Nothing else was held.") {
		t.Errorf("the lapsed decision's line: %q", l)
	}
	if b := brief(); strings.Contains(b, "decision:reserved_consent_wait") || !strings.Contains(b, "open_choice:We split the party") {
		t.Errorf("the scene brief after the lapse: %s", b)
	}
	// a standing preference answers for one seat, until a new fact puts it aside: then the choice waits on that player too
	p7 := propose(annTok, map[string]interface{}{"text": "We camp at the mill", "kind": "camp"})
	want("only the silent player is waited on", p7, "reserved_consent_wait + unrelated_progress_continues | every player |  | "+cidName+" |  | ")
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/new-fact", p7), gm, map[string]interface{}{"fact": "the mill burned down"}); c != 200 {
		t.Fatalf("a new fact: %d %v", c, j)
	}
	if b := brief(); !strings.Contains(b, "waiting_on:["+benName+" "+cidName+"]") {
		t.Errorf("after a new fact the choice waits on the preference's player too: %s", b)
	}
	// a no drops it at once
	answer(cidTok, p7, "object")
	want("one player's no", p7, "reserved_consent_wait + unrelated_progress_continues | every player |  | "+cidName+" |  | ",
		"group_decided + unrelated_progress_continues | every player |  |  |  | ")
	if l := lastLine(); !strings.Contains(l, "No standing preference counted after a new fact (the mill burned down).") {
		t.Errorf("the line after a new fact: %q", l)
	}
	// the GM's early word
	p8 := propose(annTok, map[string]interface{}{"text": "We hire the guide"})
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/settle", p8), gm, map[string]interface{}{"outcome": "carried"}); c != 200 {
		t.Fatalf("the GM settles: %d %v", c, j)
	}
	pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/settle", p8), gm, map[string]interface{}{"outcome": "dropped"})
	if got := decisionRecordsOf(t, "proposal_id", p8); len(got) != 2 || got[1] != "group_decided + moved | the GM settled it | "+benName+", "+cidName+" |  |  | " {
		t.Errorf("the GM settled it: %q", got)
	}
}

// TestPostgresDecisionRecordsOfPlans (spec section 4; tests 1, 5 and 24): a standing plan's end: interrupted (with its trigger), stopped
// where the place has no record, at its limit, done, and at its agreed endpoint with the story time it cost; a retry writes nothing more;
// the feed gets one line, which never holds a member's state or a private standing order's words.
func TestPostgresDecisionRecordsOfPlans(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, _, annTok, _, base := scheduledPair(t, "Pg Plan Records", "")
	write := func(goal string, limit int, more map[string]interface{}) int {
		t.Helper()
		body := map[string]interface{}{"goal": goal, "limit_rounds": limit, "expires_in_hours": 24,
			"steps": []map[string]interface{}{{"kind": "travel", "text": "follow the road"}, {"kind": "watch", "text": "keep watch"}}}
		for k, v := range more {
			body[k] = v
		}
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/plan", ann), annTok, body); c != 200 {
			t.Fatalf("write %s: %d %v", goal, c, j)
		}
		p, _ := planOf(ann)
		return p.ID
	}
	run := func(body map[string]interface{}) map[string]interface{} {
		t.Helper()
		c, j := pgCall(t, "POST", base+"/plan", gm, body)
		if c != 200 {
			t.Fatalf("run %v: %d %v", body, c, j)
		}
		return j
	}
	want := func(what string, plan int, record string) {
		t.Helper()
		if got := decisionRecordsOf(t, "plan_id", plan); len(got) != 1 || got[0] != record {
			t.Errorf("%s:\n got %q\nwant %q", what, got, record)
		}
	}
	lines := func(goal string) int { return strings.Count(feedOf(t, lobby), "plan ("+goal+")") }
	interrupted := "plan_interrupted + stopped_at_boundary | the party's plan |  |  |  | "

	pgCall(t, "POST", "/api/gm/scene", gm, map[string]interface{}{"campaign_id": lobby, "place": "the old bridge", "members": []string{}})
	p := write("reach the bridge", 4, nil)
	run(map[string]interface{}{"plan_id": p})
	run(map[string]interface{}{"plan_id": p}) // a retry: already stopped
	want("a place with no record", p, interrupted+`the place "the old bridge" has no record in the campaign's history: a plan never runs on an unrecorded place`)
	if n := lines("reach the bridge"); n != 1 {
		t.Errorf("the feed says it %d times, want once", n)
	}
	pgCall(t, "POST", base+"/campaign/history", gm, map[string]interface{}{"about_kind": "location", "about": "The Old Bridge", "scope": "exit:north", "fact": "to the ford"})

	// a surprise: the trigger is recorded, and the feed says after how many steps it stopped
	p = write("reach the ford", 4, nil)
	run(map[string]interface{}{"surprise": "a rider blocks the way"})
	run(map[string]interface{}{"surprise": "a rider blocks the way"})
	want("a surprise", p, interrupted+"surprise: a rider blocks the way")
	if f := feedOf(t, lobby); !strings.Contains(f, "The party's plan (reach the ford) stopped after 0 of its 2 steps: a surprise.") || strings.Contains(f, "rider") {
		t.Errorf("the feed of a surprise: %s", f)
	}
	// a member's change: which one, never its state
	p = write("reach the inn", 4, nil)
	pgExec(t, `UPDATE characters SET hp = hp - 1 WHERE id = $1`, ann)
	run(map[string]interface{}{"plan_id": p})
	if got := decisionRecordsOf(t, "plan_id", p); len(got) != 1 || !strings.HasPrefix(got[0], interrupted+characterNameOf(ann)+" changed since joining (") {
		t.Errorf("a member changed: %q", got)
	}
	if f := feedOf(t, lobby); strings.Contains(f, `"hp"`) || strings.Contains(f, "changed since joining (") {
		t.Errorf("the feed holds the member's state: %s", f)
	}
	// its limit, and every step run
	p = write("reach the pass", 1, nil)
	pgExec(t, `UPDATE standing_plans SET step_index = 1, rounds_run = 1 WHERE id = $1`, p)
	run(map[string]interface{}{"plan_id": p})
	want("its limit", p, "lapsed_at_deadline + stopped_at_boundary | the party's plan |  |  |  | it reached its limit of 1 rounds")
	p = write("reach the farm", 4, nil)
	pgExec(t, `UPDATE standing_plans SET step_index = 2, rounds_run = 2 WHERE id = $1`, p)
	run(map[string]interface{}{"plan_id": p})
	want("every step run", p, "group_decided + moved | the party's plan |  |  |  | ")
	if f := feedOf(t, lobby); !strings.Contains(f, "The party's plan (reach the farm) is done: every step has run.") {
		t.Errorf("the feed of a plan that is done: %s", f)
	}
	// its agreed endpoint: done, at the cost of the story time that passed
	p = write("watch until midnight", 4, map[string]interface{}{"for_minutes": 60})
	run(map[string]interface{}{"plan_id": p, "reach_endpoint": true})
	want("its endpoint", p, "group_decided + moved | the party's plan |  |  | 1 hour of story time | ")
	// interrupted after its last step but before its agreed endpoint
	p = write("watch until noon", 4, map[string]interface{}{"for_minutes": 60})
	pgExec(t, `UPDATE standing_plans SET step_index = 2, rounds_run = 2 WHERE id = $1`, p)
	run(map[string]interface{}{"plan_id": p, "stop": "smoke on the hill"})
	want("before its endpoint", p, interrupted+"smoke on the hill")

	// private standing orders: the GM's own reason stays out of the feed whatever it repeats, and a fired stop list names itself only, in one line (test 24)
	if c, j := pgCall(t, "POST", ordersPath(ann), annTok, map[string]interface{}{"stop_list": []string{"anyone asks after my brother"},
		"conditional": []map[string]interface{}{{"trigger": "hoofbeats behind us", "intent": "hide the silver box", "wake_camp": true}},
		"never_line":  map[string]interface{}{"entries": []map[string]interface{}{{"kind": "words", "name": "never enter a temple"}}}}); c != 200 {
		t.Fatalf("orders: %d %v", c, j)
	}
	for _, private := range []string{"anyone asks after my brother", "hoofbeats behind us", "they hide the silver box now", "a temple"} {
		p = write("reach the mill", 4, nil)
		run(map[string]interface{}{"plan_id": p, "stop": private})
		want(private, p, interrupted+private) // the GM's record keeps it
	}
	if f := feedOf(t, lobby); !strings.Contains(f, "The party's plan (reach the mill) stopped after 0 of its 2 steps: the GM stopped it.") {
		t.Errorf("the feed of a plan the GM stopped: %s", f)
	}
	p = write("reach the camp", 4, nil)
	if c, j := pgCall(t, "POST", base+"/round/standing-order", gm, map[string]interface{}{"character_id": ann, "fire": "conditional", "index": 1, "observable": "riders on the road"}); c != 200 || asInt(j["plans_stopped"]) != 1 {
		t.Fatalf("wake the camp: %d %v", c, j)
	}
	want("the camp woke", p, interrupted+characterNameOf(ann)+" woke the camp")
	p = write("reach the well", 4, nil)
	if c, j := pgCall(t, "POST", base+"/round/standing-order", gm, map[string]interface{}{"character_id": ann, "fire": "stop_list", "index": 1}); c != 200 {
		t.Fatalf("the stop list: %d %v", c, j)
	}
	want("the stop list", p, interrupted+characterNameOf(ann)+"'s stop list fired")
	if a, b := lines("reach the camp"), lines("reach the well"); a != 1 || b != 1 {
		t.Errorf("the feed says a standing order's stop once: %d, %d", a, b)
	}
	_, brief := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", lobby), gm, nil)
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", lobby), annTok, nil)
	mine := fmt.Sprint(mt["your_plan"])
	for what, s := range map[string]string{"the feed": feedOf(t, lobby), "my-turn's plan": mine} {
		for _, w := range []string{"brother", "hoofbeats", "silver box", "temple"} {
			if strings.Contains(s, w) {
				t.Errorf("%s holds a private order's words (%q): %s", what, w, s)
			}
		}
	}
	if s := fmt.Sprint(brief["decision_records"]); !strings.Contains(s, "decision:plan_interrupted") || !strings.Contains(s, "stop list fired") {
		t.Errorf("the scene brief's records: %s", s)
	}
}
