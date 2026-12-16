package main

import (
	"fmt"
	"strings"
	"testing"
)

// With the turn schedule on, outside a fight, a narration or a review settles only the turns it names (owner, Dec 15 2026; Core
// Brainstorm, Bracken). Before this every narration answered every waiting turn of the beat, so a line of speech sent after the GM's
// read was marked resolved without the GM ever seeing it. A narration that names no reviews while turns wait is refused, before
// anything is recorded, with the turns to name; "reviews": [] says it answers none. A sent turn is listed once: its bookkeeping record
// ("X submits for round N") is never a turn the GM owes.
func TestPostgresScheduledNarrationSettlesOnlyNamedTurns(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, benTok, base := scheduledPair(t, "Pg Named Reviews", "")
	inbox := func() []map[string]interface{} {
		t.Helper()
		c, j := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
		if c != 200 {
			t.Fatalf("inbox: %d %v", c, j)
		}
		var out []map[string]interface{}
		items, _ := j["inbox"].([]interface{})
		for _, it := range items {
			out = append(out, it.(map[string]interface{}))
		}
		return out
	}
	listed := func(id int) bool {
		t.Helper()
		for _, e := range inbox() {
			if asInt(e["action_id"]) == id {
				return true
			}
		}
		return false
	}
	speak := func(tok string, char int, words string) int {
		t.Helper()
		if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "speak", "description": words}); c != 200 {
			t.Fatalf("speech %q: %d %v", words, c, j)
		}
		var id int
		db.QueryRow(`SELECT MAX(id) FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'speak'`, lobby, char).Scan(&id)
		return id
	}
	narrate := func(body map[string]interface{}) (int, map[string]interface{}) {
		t.Helper()
		return pgCall(t, "POST", base+"/gm/narrate", gm, body)
	}
	narrations := func() int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'narration'`, lobby).Scan(&n)
		return n
	}

	// Ann sends her turn for the round; Ben says a line
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": "I walk the wall and count the lamps."}); c != 202 {
		t.Fatalf("Ann's turn: %d %v", c, j)
	}
	hail := speak(benTok, ben, "\"Ho, the gate! Who keeps the watch tonight?\"")

	// a sent turn is one entry: the submission with its resolve request, never its bookkeeping record as a second turn
	var annEntries []string
	for _, e := range inbox() {
		if asInt(e["character_id"]) == ann {
			annEntries = append(annEntries, fmt.Sprint(e["kind"]))
		}
	}
	if len(annEntries) != 1 || annEntries[0] != "round_submission" {
		t.Errorf("Ann's sent turn is listed once, as round_submission: %v", annEntries)
	}

	// a narration that answers only Ben's hail, before Ann's turn is resolved: her sent turn stays and resolves as sent
	if c, j := narrate(map[string]interface{}{"narration": "A lantern lifts on the gatehouse. \"Corwin keeps it,\" a voice calls down.",
		"reviews": []map[string]interface{}{{"action_id": hail, "how": "resolved"}}}); c != 200 || j["narration_recorded"] != true {
		t.Fatalf("the narration naming the hail: %d %v", c, j)
	}
	if listed(hail) {
		t.Errorf("the hail was named: it leaves the inbox")
	}
	// (a reply marked due keeps the stood turn owed: a turn that stood with nothing owed is not listed, sent_turn_owes_2024_test.go)
	c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann, "response_due": true})
	if c != 200 {
		t.Fatalf("resolve Ann after the narration: %d %v", c, j)
	}
	var stood int
	for _, e := range inbox() {
		if asInt(e["character_id"]) == ann && e["kind"] == "gm_ruling" {
			stood = asInt(e["action_id"])
		}
	}
	if stood == 0 {
		t.Fatalf("Ann's stood turn is listed with its id: %v", inbox())
	}

	// the GM reads; Ben speaks after that read; the narration names only Ann's turn: Ben's line stays, unseen and unsettled
	inbox()
	late := speak(benTok, ben, "\"Corwin! Is there a healer inside the walls?\"")
	if c, j := narrate(map[string]interface{}{"narration": "Nine lamps burn along the wall. The tenth is dark.",
		"reviews": []map[string]interface{}{{"action_id": stood, "how": "stood"}}}); c != 200 {
		t.Fatalf("the narration naming Ann's turn: %d %v", c, j)
	}
	if !listed(late) || turnReviewState(lobby, late) != reviewWaitingWords {
		t.Fatalf("speech sent after the GM's read was settled by a narration that didn't name it: listed %v, state %q", listed(late), turnReviewState(lobby, late))
	}
	if listed(stood) {
		t.Errorf("Ann's turn was named: it leaves the inbox")
	}

	// a narration that names no reviews while a turn waits is refused before anything is recorded, with the turn to name
	before := narrations()
	c, j = narrate(map[string]interface{}{"narration": "The night wind picks up."})
	if c != 409 || j["error"] != "reviews_needed" || j["narration_recorded"] != false {
		t.Fatalf("a narration with no reviews while a turn waits: %d %v", c, j)
	}
	if narrations() != before {
		t.Errorf("the refused narration was recorded")
	}
	msg := fmt.Sprint(j["message"])
	if !strings.Contains(msg, fmt.Sprintf(`"action_id": %d`, late)) || !strings.Contains(msg, `"reviews": []`) || !strings.Contains(msg, "Nothing was recorded.") {
		t.Errorf("the refusal names the waiting turn and the empty list: %q", msg)
	}
	waiting, _ := j["waiting_turns"].([]interface{})
	if len(waiting) != 1 || asInt(waiting[0].(map[string]interface{})["action_id"]) != late {
		t.Errorf("the refusal lists the waiting turn: %v", j["waiting_turns"])
	}
	if !listed(late) {
		t.Errorf("the refusal changed nothing: the line still waits")
	}

	// "reviews": [] says the narration answers none of them: recorded, and the line still waits
	if c, j := narrate(map[string]interface{}{"narration": "The night wind picks up.", "reviews": []map[string]interface{}{}}); c != 200 || j["narration_recorded"] != true {
		t.Fatalf("a narration with an empty review list: %d %v", c, j)
	}
	if !listed(late) {
		t.Errorf("an empty review list settles nothing: the line still waits")
	}

	// gm/review with end_beat and no reviews ends the beat and settles nothing else
	c, j = pgCall(t, "POST", base+"/gm/review", gm, map[string]interface{}{"end_beat": true})
	if beat, _ := j["beat"].(map[string]interface{}); c != 200 || beat["ended"] != true {
		t.Fatalf("gm/review end_beat: %d %v", c, j)
	}
	if !listed(late) {
		t.Errorf("ending the beat by review settled a turn nobody named")
	}

	// named, it is settled; with nothing waiting a narration needs no reviews (a round's closing narration)
	if c, j := pgCall(t, "POST", base+"/gm/review", gm, map[string]interface{}{"reviews": []map[string]interface{}{{"action_id": late, "how": "seen"}}}); c != 200 {
		t.Fatalf("the line reviewed seen: %d %v", c, j)
	}
	if listed(late) {
		t.Errorf("the line was reviewed: it leaves the inbox")
	}
	if c, j := narrate(map[string]interface{}{"narration": "The watch changes at the second bell."}); c != 200 || j["narration_recorded"] != true {
		t.Fatalf("a narration with nothing waiting: %d %v", c, j)
	}
}
