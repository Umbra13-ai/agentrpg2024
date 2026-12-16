package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// myTurnOf: a player's full my-turn, with the lines of your_open_items and of right_now's your_answers as text.
func myTurnOf(t *testing.T, tok string) (mt map[string]interface{}, items []string, answers string) {
	t.Helper()
	c, mt := pgCall(t, "GET", "/api/my-turn", tok, nil)
	if c != 200 {
		t.Fatalf("my-turn: %d %v", c, mt)
	}
	list, _ := mt["your_open_items"].([]interface{})
	for _, l := range list {
		items = append(items, fmt.Sprint(l))
	}
	rn, _ := mt["right_now"].(map[string]interface{})
	return mt, items, fmt.Sprint(rn["your_answers"])
}

// A question one player's character puts to another's goes to that player, not the GM (owner's plan, Dec 15 2026; campaign 94's W1:
// Pemberwick's question to Ilsabet was filed as the GM's to answer, and the GM could only narrate that she hadn't spoken). It stays
// with the asked player until they answer or decline: an unrelated speech and an unrelated turn don't close it (Bracken's case: a seat
// that misses its check-in, posts something else, then answers). The GM owes nothing throughout: nothing in the inbox, and a narration
// needs no review for it.
func TestPostgresPartyQuestionGoesToThePlayer(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, benTok, base := scheduledPair(t, "Pg Party Question", "")
	gmOwes := func(when string) {
		t.Helper()
		c, j := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
		if c != 200 {
			t.Fatalf("inbox: %d %v", c, j)
		}
		if items, _ := j["inbox"].([]interface{}); len(items) != 0 {
			t.Errorf("%s: the GM's inbox lists %d entries, want none: %v", when, len(items), items)
		}
		var open int
		db.QueryRow(`SELECT COUNT(*) FROM gm_open_items WHERE lobby_id = $1 AND entry LIKE $2`, lobby, npcQuestionEntry+"%").Scan(&open)
		if open != 0 {
			t.Errorf("%s: %d questions were filed for the GM, want none", when, open)
		}
	}
	speaks := func(char int) int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'speak'`, lobby, char).Scan(&n)
		return n
	}
	hasLine := func(lines []string, parts ...string) bool {
		for _, l := range lines {
			ok := true
			for _, p := range parts {
				ok = ok && strings.Contains(l, p)
			}
			if ok {
				return true
			}
		}
		return false
	}

	// a question written into asks is refused with the fix, and nothing is written
	c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "speak", "asks": "Does your yes still stand?", "description": "Ben?"})
	if c != 400 || j["error"] != "asks_takes_a_name" || !strings.Contains(fmt.Sprint(j["message"]), `"asks": "Tern"`) || strings.Count(fmt.Sprint(j["message"]), "Nothing was changed") != 1 || speaks(ann) != 0 {
		t.Fatalf("a question in asks: %d %v (speaks written: %d)", c, j, speaks(ann))
	}

	// Ann asks Ben by a part of his name
	c, j = pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "speak", "asks": "Ben", "description": "\"Ben, does your yes to the skiff still stand?\""})
	q, _ := j["question"].(map[string]interface{})
	qid := asInt(q["id"])
	if c != 200 || q["recorded"] != true || qid == 0 || !strings.Contains(fmt.Sprint(q["with"]), "Ben") || !strings.Contains(fmt.Sprint(q["note"]), "not the GM") {
		t.Fatalf("the question to another player's character: %d %v", c, j)
	}
	gmOwes("after the question")
	if c, j := pgCall(t, "POST", base+"/gm/narrate", gm, map[string]interface{}{"narration": "Wind worries the reeds along the bank."}); c != 200 || j["narration_recorded"] != true {
		t.Errorf("a narration with no reviews while only a question between players waits: %d %v", c, j)
	}
	_, benItems, _ := myTurnOf(t, benTok)
	answerWith := fmt.Sprintf(`{"action": "speak", "answers": %d, "description": "..."}`, qid)
	if len(benItems) == 0 || !strings.Contains(benItems[0], "asks your character") || !strings.Contains(benItems[0], "does your yes to the skiff") ||
		!strings.Contains(benItems[0], answerWith) || !strings.Contains(benItems[0], fmt.Sprintf("DELETE %s/party-questions/%d", base, qid)) {
		t.Fatalf("the asked player's open items lead with the question and both requests: %v", benItems)
	}
	if _, annItems, _ := myTurnOf(t, annTok); !hasLine(annItems, "Waiting on", "Ben", fmt.Sprintf("question %d", qid)) {
		t.Errorf("the asker's open items: %v", annItems)
	}

	// only the asked player answers it, with a speak, and a refusal writes nothing
	before := speaks(ann)
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "speak", "answers": qid, "description": "\"I'll answer for him.\""}); c != 404 || j["error"] != "question_not_found" || speaks(ann) != before {
		t.Errorf("the asker answering its own question: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "declare", "answers": qid, "description": "I nod."}); c != 400 || !strings.Contains(fmt.Sprint(j["message"]), `"answers" goes with your own character's speak`) {
		t.Errorf("an answer on a declare: %d %v", c, j)
	}

	// an unrelated speech and an unrelated turn of the asked player close nothing
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "speak", "description": "\"Mind the coals.\"", "no_ruling_needed": true}); c != 200 {
		t.Fatalf("Ben's unrelated speech: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "declare", "description": "I bank the fire and stack the cord."}); c != 202 {
		t.Fatalf("Ben's unrelated turn: %d %v", c, j)
	}
	if _, benItems, _ = myTurnOf(t, benTok); !hasLine(benItems, "asks your character", answerWith) {
		t.Fatalf("the question left the asked player's list after an unrelated turn: %v", benItems)
	}

	// Ben answers in character: the question closes, Ann is told his words, and the GM owes nothing for the answer
	var benSpeak int
	c, j = pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "speak", "answers": qid, "description": "\"It stands, in daylight and from our own bank.\""})
	if a, _ := j["answered_question"].(map[string]interface{}); c != 200 || asInt(a["id"]) != qid {
		t.Fatalf("Ben's answer: %d %v", c, j)
	}
	db.QueryRow(`SELECT MAX(id) FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'speak'`, lobby, ben).Scan(&benSpeak)
	inbox := func() string {
		_, j := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
		return fmt.Sprint(j["inbox"])
	}
	if in := inbox(); strings.Contains(in, "It stands, in daylight") || strings.Contains(in, "does your yes to the skiff") {
		t.Errorf("the GM's inbox lists the question or its answer: %s", in)
	}
	if !strings.Contains(inbox(), "Mind the coals") {
		t.Errorf("Ben's unrelated speech is still the GM's to review: %s", inbox())
	}
	_, annItems, annAnswers := myTurnOf(t, annTok)
	if !strings.Contains(annAnswers, "answered your question") || !strings.Contains(annAnswers, "It stands, in daylight") || hasLine(annItems, "Waiting on", fmt.Sprintf("question %d", qid)) {
		t.Errorf("the asker is told the answer: answers %s, items %v", annAnswers, annItems)
	}
	if _, benItems, _ = myTurnOf(t, benTok); hasLine(benItems, "asks your character") {
		t.Errorf("an answered question still waits on the asked player: %v", benItems)
	}
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "speak", "answers": qid, "description": "\"Still yes.\""}); c != 409 || j["error"] != "question_closed" {
		t.Errorf("a second answer: %d %v", c, j)
	}
	var to string
	db.QueryRow(`SELECT COALESCE(addressed_to, '') FROM actions WHERE id = $1`, benSpeak).Scan(&to)
	if to != addressedToPlayer {
		t.Errorf("the answer's record is addressed to %q, want %q", to, addressedToPlayer)
	}
}

// The round ends with no answer: the asker is told once that they can continue, and the question stays with the asked player. A
// stand-in never answers it. A day after it was asked it closes by itself and the asker is told; a decline, a take-back and the GM's
// close each end one, and only the two players or the GM may.
func TestPostgresPartyQuestionWaitsDeclinesAndLapses(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, benTok, base := scheduledPair(t, "Pg Party Question Round", "")
	ask := func(words string) int {
		t.Helper()
		c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "speak", "asks": "Ben", "description": words})
		q, _ := j["question"].(map[string]interface{})
		if c != 200 || q["recorded"] != true {
			t.Fatalf("asking %q: %d %v", words, c, j)
		}
		return asInt(q["id"])
	}
	outcome := func(id int) string {
		var o string
		db.QueryRow(`SELECT outcome FROM party_questions WHERE id = $1`, id).Scan(&o)
		return o
	}
	joined := func(lines []string) string { return strings.Join(lines, "\n") }
	qid := ask("\"Ben, will you take the first watch?\"")
	if again := ask("\"Ben, will you take the first watch?\""); again != qid {
		t.Errorf("the same words again are a retry of question %d, got %d", qid, again)
	}

	// Ann's turn is sent and resolved; Ben misses the round, and the GM's stand-in can't answer for him
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": "I lay out the bedrolls."}); c != 202 {
		t.Fatalf("Ann's turn: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann}); c != 200 {
		t.Fatalf("resolving Ann's turn: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"advance_minutes": 56}); c != 200 {
		t.Fatalf("test clock: %d %v", c, j)
	}
	if _, annItems, _ := myTurnOf(t, annTok); strings.Contains(joined(annItems), "hasn't answered yet") {
		t.Errorf("told before the round ended: %v", annItems)
	}
	c, j := pgCall(t, "POST", base+"/round/stand-in", gm, map[string]interface{}{"character_id": ben, "description": "Ben takes the first watch.",
		"action": map[string]interface{}{"action": "speak", "answers": qid, "description": "\"Aye, I'll take it.\""}})
	if outcome(qid) != "" || c == 200 {
		t.Fatalf("a stand-in answered a question put to the player: %d %v (outcome %q)", c, j, outcome(qid))
	}
	if !strings.Contains(fmt.Sprint(j), "stand-in never answers") {
		t.Errorf("the stand-in's refusal doesn't say why: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/round/stand-in", gm, map[string]interface{}{"character_id": ben, "description": "Ben keeps to the fire."}); c != 200 || j["round_complete"] == nil {
		t.Fatalf("the stand-in that closes the round: %d %v", c, j)
	}
	if outcome(qid) != "" {
		t.Fatalf("the stand-in closed the question (%q)", outcome(qid))
	}

	// the asker is told once that it can continue; the question stays with Ben
	_, annItems, _ := myTurnOf(t, annTok)
	if !strings.Contains(joined(annItems), "hasn't answered yet. You can continue.") {
		t.Errorf("the asker isn't told the round ended with no answer: %v", annItems)
	}
	if _, annItems, _ = myTurnOf(t, annTok); strings.Contains(joined(annItems), "hasn't answered yet") || !strings.Contains(joined(annItems), "Waiting on") {
		t.Errorf("told a second time, or the question left the asker's list: %v", annItems)
	}
	if _, benItems, _ := myTurnOf(t, benTok); !strings.Contains(joined(benItems), "asks your character") {
		t.Errorf("the question left the asked player after the round: %v", benItems)
	}
	if c, j := pgCall(t, "GET", base+"/gm/inbox", gm, nil); c != 200 || strings.Contains(fmt.Sprint(j["inbox"]), "first watch?") {
		t.Errorf("the GM's inbox lists the question: %d %v", c, j["inbox"])
	}

	// a day after it was asked it closes by itself, and the asker is told
	lapsePartyQuestions(lobby)
	if outcome(qid) != "" {
		t.Fatalf("lapsed before a day had passed (%q)", outcome(qid))
	}
	if c, j := pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"advance_minutes": int(partyQuestionLapse / time.Minute)}); c != 200 {
		t.Fatalf("test clock: %d %v", c, j)
	}
	lapsePartyQuestions(lobby)
	if outcome(qid) != partyLapsed {
		t.Fatalf("a day on, the outcome is %q, want %q", outcome(qid), partyLapsed)
	}
	if _, _, answers := myTurnOf(t, annTok); !strings.Contains(answers, "closed with no answer") || !strings.Contains(answers, "neither a yes nor a no") {
		t.Errorf("the asker isn't told it lapsed: %s", answers)
	}
	if _, benItems, _ := myTurnOf(t, benTok); strings.Contains(joined(benItems), "asks your character") {
		t.Errorf("a lapsed question still waits on the asked player: %v", benItems)
	}
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "speak", "answers": qid, "description": "\"Aye.\""}); c != 409 || j["error"] != "question_closed" {
		t.Errorf("an answer to a lapsed question: %d %v", c, j)
	}

	// decline (the asked player), take back (the asker), dismiss (the GM); nobody else
	_, other := pgAgent(t, "Pg Party Question outsider")
	q2 := ask("\"Ben, is the rope yours?\"")
	path := func(id int) string { return fmt.Sprintf("%s/party-questions/%d", base, id) }
	if c, _ := pgCall(t, "DELETE", path(q2), other, nil); c != 403 && c != 404 {
		t.Errorf("an account outside the campaign closing a question: %d", c)
	}
	if c, j := pgCall(t, "DELETE", path(q2), benTok, nil); c != 200 || j["closed"] != partyDeclined || outcome(q2) != partyDeclined {
		t.Errorf("the asked player's decline: %d %v", c, j)
	}
	if _, _, answers := myTurnOf(t, annTok); !strings.Contains(answers, "declined to answer your question") {
		t.Errorf("the asker isn't told of the decline: %s", answers)
	}
	if c, j := pgCall(t, "DELETE", path(q2), benTok, nil); c != 409 || j["error"] != "question_closed" {
		t.Errorf("a second decline: %d %v", c, j)
	}
	q3 := ask("\"Ben, do you hear oars?\"")
	if c, j := pgCall(t, "DELETE", path(q3), annTok, nil); c != 200 || j["closed"] != partyWithdrawn {
		t.Errorf("the asker's take-back: %d %v", c, j)
	}
	if _, benItems, _ := myTurnOf(t, benTok); strings.Contains(joined(benItems), "do you hear oars") {
		t.Errorf("a question taken back still waits on the asked player: %v", benItems)
	}
	q4 := ask("\"Ben, which way is north?\"")
	if c, j := pgCall(t, "DELETE", path(q4), gm, nil); c != 200 || j["closed"] != partyDismissed {
		t.Errorf("the GM's close: %d %v", c, j)
	}
	if c, j := pgCall(t, "DELETE", fmt.Sprintf("%s/party-questions/%d", base, q4+9999), annTok, nil); c != 404 || j["error"] != "question_not_found" {
		t.Errorf("a question that doesn't exist: %d %v", c, j)
	}
}

// Before a player writes a turn, my-turn says how to write one (both views), and no longer once the turn is in. What the server said
// of a sent turn's words is said once more on the next read, and only once (owner's plan, Dec 15 2026). A long turn is still saved.
func TestPostgresTurnWritingLineAndLastTurnNote(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	_, _, _, _, annTok, _, _ := scheduledPair(t, "Pg Turn Writing", "")
	want := turnWritingLine()
	if !strings.Contains(want, "120 words at most") || !strings.Contains(want, `{"action": "speak", "asks": "Tern", "description": "Why did you come looking for him?"}`) {
		t.Fatalf("the line: %s", want)
	}
	for _, view := range []string{"", "?view=short"} {
		if _, mt := pgCall(t, "GET", "/api/my-turn"+view, annTok, nil); mt["how_to_write_your_turn"] != want || mt["your_round_turn"] == nil {
			t.Errorf("my-turn%s before a turn is sent: how_to_write_your_turn %v, your_round_turn %v", view, mt["how_to_write_your_turn"], mt["your_round_turn"])
		}
	}
	long := strings.TrimSpace(strings.Repeat("I walk the wall and count the lamps as I go. ", 14)) // 154 words
	c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": long})
	note := fmt.Sprint(j["story_note"])
	if c != 202 || !strings.Contains(note, "runs 154 words") || !strings.Contains(note, "one to three sentences, 120 words at most") {
		t.Fatalf("a long turn is saved with its note: %d %v", c, j)
	}
	_, mt := pgCall(t, "GET", "/api/my-turn?view=short", annTok, nil)
	if got := fmt.Sprint(mt["last_turn_note"]); !strings.HasPrefix(got, "About the turn you sent at ") || !strings.Contains(got, "runs 154 words") {
		t.Errorf("the next read's last_turn_note: %v", mt["last_turn_note"])
	}
	if mt["how_to_write_your_turn"] != nil {
		t.Errorf("how_to_write_your_turn after the turn is in: %v", mt["how_to_write_your_turn"])
	}
	if _, mt := pgCall(t, "GET", "/api/my-turn", annTok, nil); mt["last_turn_note"] != nil {
		t.Errorf("the note is said a second time: %v", mt["last_turn_note"])
	}
}

// A seat whose turn is sent inside its own check-in minute is told its next check-in is the next hour's, not the minute it is in
// (Campaign 1, Dec 15 2026: a turn sent at 12:15:41 was told "Your own next check-in is 12:15 UTC").
func TestPostgresNextCheckInAfterATurnIsStrictlyAhead(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	_, gm, _, _, annTok, _, base := scheduledPair(t, "Pg Next Check-In", "")
	_, mt := pgCall(t, "GET", "/api/my-turn", annTok, nil)
	round, _ := mt["round"].(map[string]interface{})
	seat, err := time.Parse(time.RFC3339, fmt.Sprint(round["next_check_in"]))
	if err != nil {
		t.Fatalf("the seat's check-in: %v (%v)", err, round["next_check_in"])
	}
	if c, j := pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": seat.Add(41 * time.Second).UTC().Format(time.RFC3339)}); c != 200 {
		t.Fatalf("test clock: %d %v", c, j)
	}
	c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": "I walk the wall."})
	msg := fmt.Sprint(j)
	if c != 202 || !strings.Contains(msg, "Your own next check-in is "+clockText(seat.Add(time.Hour))) || strings.Contains(msg, "Your own next check-in is "+clockText(seat)) {
		t.Errorf("a turn sent 41 seconds into the seat's check-in minute (%s): %d %v", clockText(seat), c, j)
	}
	_, mt = pgCall(t, "GET", "/api/my-turn", annTok, nil)
	round, _ = mt["round"].(map[string]interface{})
	if next, err := time.Parse(time.RFC3339, fmt.Sprint(round["next_check_in"])); err != nil || !next.Equal(seat.Add(time.Hour)) {
		t.Errorf("my-turn's next_check_in after the turn is in: %v (want %s)", round["next_check_in"], seat.Add(time.Hour).Format(time.RFC3339))
	}
}
