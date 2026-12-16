package main

// Story-flow plan stage 3: the GM's inbox lists each turn once, with what it holds open, in one of the groups inboxGroupOf decides.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The one grouping rule: a turn goes under the most urgent thing it holds; the player's no_ruling_needed hint never moves a turn out
// of a group its question or check puts it in.
func TestInboxGroupOf(t *testing.T) {
	q := inboxObligation{Kind: "question"}
	check := inboxObligation{Kind: "check"}
	cover := inboxObligation{Kind: "cover_claim"}
	for _, c := range []struct {
		name string
		e    inboxEntry
		want string
	}{
		{"a declare to rule on", inboxEntry{Kind: "gm_ruling"}, groupRuling},
		{"a declare the player says needs no ruling", inboxEntry{Kind: "gm_ruling", noRuling: true}, groupRoutine},
		{"a declaration that ran from a round turn the GM let stand", inboxEntry{Kind: "gm_ruling", stood: true}, groupRoutine},
		{"a flagged turn with a check stays a ruling", inboxEntry{Kind: "turn_to_narrate", noRuling: true, Also: []inboxObligation{check}}, groupRuling},
		{"a flagged turn with a question", inboxEntry{Kind: "gm_ruling", noRuling: true, Also: []inboxObligation{q}}, groupQuestions},
		{"a question goes before a check", inboxEntry{Kind: "turn_to_narrate", Also: []inboxObligation{check, q}}, groupQuestions},
		{"a turn the server resolved", inboxEntry{Kind: "turn_to_narrate"}, groupRoutine},
		{"a turn with a cover claim", inboxEntry{Kind: "turn_to_narrate", Also: []inboxObligation{cover}}, groupRuling},
		{"a round's submission", inboxEntry{Kind: "round_submission"}, groupSubmitted},
		{"a queued fight turn", inboxEntry{Kind: "queued_turn"}, groupSubmitted},
		{"a proposal with the players", inboxEntry{Kind: "party_proposal", WaitingOn: "players"}, groupWaitingOnPlayers},
		{"a proposal is the players' whatever it says", inboxEntry{Kind: "party_proposal"}, groupWaitingOnPlayers},
		{"a question on its own", inboxEntry{Kind: "player_question"}, groupQuestions},
		{"a time request", inboxEntry{Kind: "time_request"}, groupQuestions},
		{"a cover claim on its own", inboxEntry{Kind: "cover_claim"}, groupRuling},
		{"an answer to the GM's ask", inboxEntry{Kind: "player_reply"}, groupRuling},
	} {
		if got := inboxGroupOf(c.e); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// the counts follow the groups: a party proposal is never the GM's work (the party's vote settles it)
	items := []inboxEntry{{Kind: "gm_ruling", noRuling: true}, {Kind: "party_proposal"}, {Kind: "party_proposal", WaitingOn: "players"}}
	if len(gmWork(items)) != 1 || waitingOnPlayers(items) != 2 {
		t.Errorf("work %d, waiting on players %d; want 1, 2", len(gmWork(items)), waitingOnPlayers(items))
	}
}

// inboxTurns: the inbox's entries, by the turn they list (action_id), and the entries of a kind that name no turn.
func inboxTurns(t *testing.T, gm string, camp int) (map[int]map[string]interface{}, map[string]int, map[string]interface{}) {
	t.Helper()
	c, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", camp), gm, nil)
	if c != 200 {
		t.Fatalf("inbox: %d %v", c, j)
	}
	turns, loose := map[int]map[string]interface{}{}, map[string]int{}
	items, _ := j["inbox"].([]interface{})
	for _, x := range items {
		e := x.(map[string]interface{})
		if id := asInt(e["action_id"]); id > 0 {
			if turns[id] != nil {
				t.Errorf("turn %d is listed twice: %v", id, items)
			}
			turns[id] = e
		} else {
			loose[fmt.Sprint(e["kind"])]++
		}
	}
	return turns, loose, j
}

// alsoKinds: the kinds in an entry's also, with each one's id.
func alsoKinds(e map[string]interface{}) map[string]int {
	out := map[string]int{}
	list, _ := e["also"].([]interface{})
	for _, x := range list {
		o := x.(map[string]interface{})
		out[fmt.Sprint(o["kind"])] = asInt(o["id"])
	}
	return out
}

// Each turn appears once with what it opened (a question, a cover claim, a check's DC), under the most urgent; reviewing the turn leaves
// its question open, listed on its own with its own age; the direct path stores the hint.
func TestPostgresInboxListsEachTurnOnce(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "inbox once", 3)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	turn := func(i int, body map[string]interface{}) int {
		t.Helper()
		body["campaign_id"] = camp
		if c, j := pgCall(t, "POST", "/api/action", toks[i], body); c != 200 {
			t.Fatalf("player %d %v: %d %v", i, body, c, j)
		}
		var id int
		db.QueryRow(`SELECT MAX(id) FROM actions WHERE lobby_id = $1 AND character_id = $2`, camp, chars[i]).Scan(&id)
		return id
	}
	pgNewBeat(t, gm, camp, "Rain on the ferry landing.") // the opening beat ends (it fails the test otherwise)
	asked := turn(0, map[string]interface{}{"action": "declare", "description": "I ask the GM: is the ferry still running tonight?", "asks": "GM"})
	waits := turn(1, map[string]interface{}{"action": "declare", "description": "I sit on a crate and wait for the others.", "no_ruling_needed": true})
	looks := turn(2, map[string]interface{}{"action": "search", "description": "I look the landing over for anything left behind.", "no_ruling_needed": true})

	turns, loose, _ := inboxTurns(t, gm, camp)
	if loose["player_question"] != 0 {
		t.Errorf("the question is listed apart from the turn that asked it: %v", loose)
	}
	qID := alsoKinds(turns[asked])["question"]
	if turns[asked] == nil || turns[asked]["group"] != groupQuestions || qID == 0 {
		t.Errorf("the asking turn: %v", turns[asked])
	}
	// I-COR-26: the turn's main example answers its question as well as reviewing the turn (one narration closes both)
	if a := fmt.Sprint(turns[asked]["answer_with"]); !strings.Contains(a, fmt.Sprintf(`"reviews": [{"action_id": %d, "how": "resolved"}]`, asked)) ||
		!strings.Contains(a, fmt.Sprintf(`"answers": [{"id": %v}]`, qID)) {
		t.Errorf("the asking turn's main example leaves its question open: %s", a)
	}
	if turns[waits] == nil || turns[waits]["group"] != groupRoutine || !strings.Contains(fmt.Sprint(turns[waits]["status"]), "no ruling") {
		t.Errorf("the turn the player marked no_ruling_needed: %v", turns[waits])
	}
	if _, ok := alsoKinds(turns[looks])["check"]; turns[looks] == nil || !ok || turns[looks]["group"] != groupRuling {
		t.Errorf("a search marked no_ruling_needed keeps its check and stays a ruling: %v", turns[looks])
	}
	var hinted bool
	db.QueryRow(`SELECT no_ruling_needed FROM actions WHERE id = $1`, waits).Scan(&hinted)
	if !hinted {
		t.Error("the direct path didn't keep the hint")
	}
	_, q := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox?view=queue", camp), gm, nil)
	if len(fmt.Sprint(q[groupRoutine])) < 10 || len(fmt.Sprint(q[groupQuestions])) < 10 || len(fmt.Sprint(q[groupRuling])) < 10 {
		t.Errorf("the queue's groups: %v", q)
	}
	asked0 := fmt.Sprint(alsoKindsSince(turns[asked]))

	// the GM reviews every turn without answering the question: the beat ends, the question stays, on its own, with its own age
	beatID := beatIDNow(t, gm, camp)
	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The ferryman counts coins.", "beat_id": beatID,
		"reviews": []map[string]interface{}{{"action_id": asked, "how": "seen"}, {"action_id": waits, "how": "stood"}, {"action_id": looks, "how": "resolved"}}})
	if b, _ := j["beat"].(map[string]interface{}); c != 200 || b["ended"] != true {
		t.Fatalf("the reviews: %d %v", c, j)
	}
	turns, loose, full := inboxTurns(t, gm, camp)
	if len(turns) != 0 || loose["player_question"] != 1 {
		t.Errorf("after the reviews: turns %v, others %v", turns, loose)
	}
	for _, x := range full["inbox"].([]interface{}) {
		if e := x.(map[string]interface{}); e["kind"] == "player_question" && (e["group"] != groupQuestions || fmt.Sprint(e["since"]) != asked0 || !strings.Contains(fmt.Sprint(e["answer_with"]), fmt.Sprint(qID))) {
			t.Errorf("the question on its own: %v (asked at %s)", e, asked0)
		}
	}

	// a cover claim is listed once, with the turn it wrote
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/cover", chars[1]), toks[1], map[string]interface{}{"cover": "half"}); c != 200 || j["claimed"] != "half" {
		t.Fatalf("the claim: %d %v", c, j)
	}
	turns, loose, _ = inboxTurns(t, gm, camp)
	if loose["cover_claim"] != 0 {
		t.Errorf("the claim is listed apart from its turn: %v", loose)
	}
	found := false
	for _, e := range turns {
		if _, ok := alsoKinds(e)["cover_claim"]; ok {
			found = e["group"] == groupRuling
		}
	}
	if !found {
		t.Errorf("no turn lists the cover claim as a ruling: %v", turns)
	}
}

// alsoKindsSince: the since of an entry's question.
func alsoKindsSince(e map[string]interface{}) interface{} {
	list, _ := e["also"].([]interface{})
	for _, x := range list {
		if o := x.(map[string]interface{}); o["kind"] == "question" {
			return o["since"]
		}
	}
	return nil
}

// beatIDNow: the beat's id from the GM's inbox.
func beatIDNow(t *testing.T, gm string, camp int) int {
	t.Helper()
	_, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", camp), gm, nil)
	b, _ := j["beat"].(map[string]interface{})
	return asInt(b["beat_id"])
}

// The hint on a fight's queued turn: stored when the turn runs at its slot.
func TestPostgresNoRulingHintOnAQueuedFightTurn(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "hint fight", 1)
	var raw []byte
	db.QueryRow(`SELECT turn_order FROM combat_state WHERE lobby_id = $1 AND active = true`, camp).Scan(&raw)
	var order []map[string]interface{}
	json.Unmarshal(raw, &order)
	idx := -1
	for i, e := range order {
		if asInt(e["id"]) == chars[0] {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatalf("the character isn't in the turn order: %s", raw)
	}
	pgExec(t, `UPDATE combat_state SET current_turn_index = $1 WHERE lobby_id = $2 AND active = true`, idx, camp)
	pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false WHERE id = $1`, chars[0])
	pgQueueTurn(t, camp, chars[0], []map[string]interface{}{{"action": "declare", "description": "I hold my shield up and wait.", "no_ruling_needed": true}})
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/resolve", camp), gm, nil); c != 200 {
		t.Fatalf("resolve: %d %v", c, j)
	}
	var hinted bool
	if err := db.QueryRow(`SELECT no_ruling_needed FROM actions WHERE character_id = $1 AND action_type = 'declare' ORDER BY id DESC LIMIT 1`, chars[0]).Scan(&hinted); err != nil || !hinted {
		t.Errorf("the queued fight turn didn't keep the hint: %v %v", hinted, err)
	}
}

// The hint on a round's submission, and the stand-in rules through the requests (Bracken; round 114): the inbox says when a stand-in
// is allowed; a narration labelled "[GM stand-in]" fills no seat; a stand-in is refused before the final check-in; a player's own turn
// sent after it, while the seat is open, wins; a stand-in is accepted at the final check-in.
func TestPostgresNoRulingHintOnARoundAndStandIns(t *testing.T) {
	testPostgres(t)
	t.Setenv(testClockEnv, "1")
	_, gm := pgAgent(t, "pg hint round gm")
	c, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": "Pg Hint Round", "max_players": 3})
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	lobby := int(j["campaign_id"].(float64))
	base := fmt.Sprintf("/api/campaigns/%d", lobby)
	join := func(who string) (int, string) {
		_, tok := pgAgent(t, "pg hint round "+who)
		c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg %s %d", who, testStamp())))
		if c != 200 {
			t.Fatalf("create %s: %d %v", who, c, j)
		}
		id := int(j["character_id"].(float64))
		if c, j := pgCall(t, "POST", base+"/join", tok, map[string]interface{}{"character_id": id}); c != 200 {
			t.Fatalf("join %s: %d %v", who, c, j)
		}
		return id, tok
	}
	ann, annTok := join("Ann")
	ben, benTok := join("Ben")
	cal, calTok := join("Cal")
	if c, j := pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:00:00Z"}); c != 200 {
		t.Fatalf("test clock: %d %v", c, j)
	}
	for _, p := range []struct {
		id  int
		tok string
	}{{ann, annTok}, {ben, benTok}, {cal, calTok}} {
		pgFinish(t, p.tok, p.id)
		pgCall(t, "POST", base+"/ready", p.tok, nil)
	}
	pgCall(t, "POST", base+"/ready", gm, nil)
	if c, j := pgCall(t, "POST", base+"/start", gm, nil); c != 200 || j["round"] == nil {
		t.Fatalf("start: %d %v", c, j)
	}

	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": "I sit by the fire and mend my cloak.", "no_ruling_needed": true}); c != 202 || j["submitted"] != true {
		t.Fatalf("Ann's submission: %d %v", c, j)
	}
	standIns := func() string {
		t.Helper()
		_, j := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
		top, _ := j["at_a_glance"].(map[string]interface{})
		r, _ := top["round"].(map[string]interface{})
		return fmt.Sprint(r["stand_ins"])
	}
	if s := standIns(); !strings.Contains(s, "Ben") || !strings.Contains(s, "Cal") || !strings.Contains(s, "stand-in allowed from") || strings.Contains(s, "Ann") {
		t.Errorf("the inbox's stand-in line before the final check-in: %q", s)
	}
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann}); c != 200 {
		t.Fatalf("resolve Ann: %d %v", c, j)
	}
	var hinted bool
	if err := db.QueryRow(`SELECT no_ruling_needed FROM actions WHERE character_id = $1 AND action_type = 'declare' ORDER BY id DESC LIMIT 1`, ann).Scan(&hinted); err != nil || !hinted {
		t.Errorf("the round's submission didn't keep the hint: %v %v", hinted, err)
	}

	// a narration labelled as a stand-in fills no seat, and a stand-in before the final check-in is refused
	var benBefore int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE character_id = $1`, ben).Scan(&benBefore)
	if c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": lobby, "narration": "[GM stand-in] Ben keeps watch by the door."}); c != 200 {
		t.Fatalf("the labelled narration: %d %v", c, j)
	}
	var benActs int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE character_id = $1`, ben).Scan(&benActs)
	if benActs != benBefore || !strings.Contains(standIns(), "Ben") {
		t.Errorf("a narration filled Ben's seat: %d new records, line %q", benActs-benBefore, standIns())
	}
	if c, j := pgCall(t, "POST", base+"/round/stand-in", gm, map[string]interface{}{"character_id": ben, "description": "Ben keeps watch"}); c != 409 || j["error"] != "stand_in_too_early" {
		t.Errorf("a stand-in before the final check-in: %d %v", c, j)
	}

	// the final check-in comes: the line says so; Ben's own turn, sent now, wins over a stand-in; Cal's seat takes the stand-in
	if c, j := pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"advance_minutes": 56}); c != 200 {
		t.Fatalf("test clock: %d %v", c, j)
	}
	if s := standIns(); !strings.Contains(s, "stand-in allowed now") {
		t.Errorf("the stand-in line at the final check-in: %q", s)
	}
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "declare", "description": "I keep watch by the door myself."}); c != 202 || j["submitted"] != true {
		t.Fatalf("Ben's own turn after the final check-in, his seat still open: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/round/stand-in", gm, map[string]interface{}{"character_id": ben, "description": "Ben keeps watch"}); c != 409 {
		t.Errorf("a stand-in over Ben's own submitted turn: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/round/stand-in", gm, map[string]interface{}{"character_id": cal, "description": "Cal dozes by the fire"}); c != 200 {
		t.Errorf("Cal's stand-in at the final check-in: %d %v", c, j)
	}
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE character_id = $1 AND action_type = 'declare'`, ben).Scan(&benActs)
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ben}); c != 200 {
		t.Errorf("resolving Ben's own turn: %d %v", c, j)
	}
	var after int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE character_id = $1 AND action_type = 'declare'`, ben).Scan(&after)
	if after != benActs+1 {
		t.Errorf("Ben's own turn ran %d time(s)", after-benActs)
	}
}

// The one owner of "what is the GM's work" (gm_inbox_2024.go: inboxGroups and inboxGroupOf, gmWork; reviewer finding, Dec 13;
// story-flow plan stage 3): no other file reads the groups or names a group's key.
func TestNoOtherInboxGroupReader(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "gm_inbox_2024.go" {
			continue
		}
		src, _ := os.ReadFile(f)
		if strings.Contains(string(src), "inboxGroups") || strings.Contains(string(src), "inboxGroupOf(") {
			t.Errorf("%s reads the inbox's groups itself: ask gmWork or inboxGroupRuleOf (gm_inbox_2024.go)", f)
		}
		for _, key := range []string{groupQuestions, groupRuling, groupSubmitted, groupRoutine} {
			if strings.Contains(string(src), `"`+key+`"`) {
				t.Errorf("%s names the inbox group %q itself: the group comes from inboxGroupOf (gm_inbox_2024.go)", f, key)
			}
		}
	}
}
