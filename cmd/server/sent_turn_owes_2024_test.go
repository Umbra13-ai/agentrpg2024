package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// owesInbox: the GM's inbox entries, and the ones of one character.
func owesInbox(t *testing.T, base, gm string, charID int) (all, own []map[string]interface{}) {
	t.Helper()
	c, j := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
	if c != 200 {
		t.Fatalf("inbox: %d %v", c, j)
	}
	items, _ := j["inbox"].([]interface{})
	for _, it := range items {
		e := it.(map[string]interface{})
		all = append(all, e)
		if asInt(e["character_id"]) == charID {
			own = append(own, e)
		}
	}
	return all, own
}

// With the turn schedule on, what a sent turn still owes the GM once it is resolved has one rule (sentTurnOwesSQL; owner's plan, Dec 15
// 2026, batch 1b): a check rolled with no DC stays listed until its result is told, a reply the GM marked due (response_due) stays
// listed, exactly once, until a narration names it, and nothing else of the turn is listed. The resolve's reply names what is still
// due for the seat. A refused request changes nothing.
func TestPostgresResolvedTurnOwesOnlyACheckOrAMarkedReply(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, benTok, base := scheduledPair(t, "Pg Turn Owes", "")
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": "I ask Carlon quietly whether the caravan master has been paid."}); c != 202 {
		t.Fatalf("Ann's turn: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "search", "skill": "perception", "description": "I look the wagons over for a loose axle pin."}); c != 202 {
		t.Fatalf("Ben's turn: %d %v", c, j)
	}

	// before the resolve: one entry, which says to resolve first and when to narrate after
	_, own := owesInbox(t, base, gm, ann)
	if len(own) != 1 || own[0]["kind"] != "round_submission" {
		t.Fatalf("Ann's sent turn before the resolve: %v", own)
	}
	status, answer := fmt.Sprint(own[0]["status"]), fmt.Sprint(own[0]["answer_with"])
	if !strings.HasPrefix(status, "turn queued for round ") || !strings.Contains(status, "resolve it first") {
		t.Errorf("a queued turn's status: %q", status)
	}
	for _, want := range []string{resolveTurnCall(lobby, ann), rulingOnlyWhen, narrateOnlyWhen, replyDueHow} {
		if !strings.Contains(answer, want) {
			t.Errorf("a queued turn's answer_with lacks %q: %q", want, answer)
		}
	}

	// a refused resolve changes nothing: the note without the mark, the mark without a character, the mark with a ruling, a note too long
	for _, bad := range []struct {
		body map[string]interface{}
		code string
	}{
		{map[string]interface{}{"character_id": ann, "gm_note": "Answer as Carlon."}, "gm_note_needs_response_due"},
		{map[string]interface{}{"response_due": true}, "character_id_required"},
		{map[string]interface{}{"character_id": ann, "response_due": true, "ruling": "Carlon shrugs."}, "ruling_or_response_due"},
		{map[string]interface{}{"character_id": ann, "response_due": true, "gm_note": strings.Repeat("x", gmNoteMax+1)}, "gm_note_too_long"},
	} {
		if c, j := pgCall(t, "POST", base+"/round/resolve", gm, bad.body); c != 400 || j["error"] != bad.code {
			t.Errorf("%v: %d %v, want 400 %s", bad.body, c, j["error"], bad.code)
		}
	}
	if _, st := stepsOf(t, lobby, ann); len(st) != 1 {
		t.Fatalf("Ann's steps: %v", st)
	} else {
		for _, s := range st {
			if s != "pending" {
				t.Fatalf("a refused resolve changed Ann's step: %v", st)
			}
		}
	}

	// Ann's turn stands with a reply marked due: listed exactly once, with the note, until a narration names it
	c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann, "response_due": true, "gm_note": "Answer as Carlon. Only Ann is in earshot."})
	if c != 200 {
		t.Fatalf("resolve Ann: %d %v", c, j)
	}
	r := j["resolved"].([]interface{})[0].(map[string]interface{})
	due, _ := r["reply_due"].(map[string]interface{})
	annAction := asInt(due["action_id"])
	if annAction == 0 || due["gm_note"] != "Answer as Carlon. Only Ann is in earshot." {
		t.Fatalf("the reply marked due: %v", r)
	}
	if note := fmt.Sprint(r["note"]); !strings.HasPrefix(note, stoodAsWritten+" Still due: ") || !strings.Contains(note, "the reply you marked due") {
		t.Errorf("the resolve's note with a reply due: %q", note)
	}
	annListedOnce := func(when string) {
		t.Helper()
		_, own := owesInbox(t, base, gm, ann)
		if len(own) != 1 || asInt(own[0]["action_id"]) != annAction {
			t.Fatalf("%s: Ann's turn is listed %d time(s), want once: %v", when, len(own), own)
		}
		status := fmt.Sprint(own[0]["status"])
		if !strings.HasPrefix(status, "you marked a reply due: Answer as Carlon. Only Ann is in earshot.") || strings.Contains(status, "holds the beat open") || own[0]["group"] != groupRuling {
			t.Errorf("%s: Ann's entry: status %q, group %v", when, status, own[0]["group"])
		}
	}
	annListedOnce("after the resolve")
	if got := turnReviewState(lobby, annAction); got != reviewWaitingWords {
		t.Errorf("Ann's turn, as she reads it: %q, want %q", got, reviewWaitingWords)
	}

	// Ben's search stands: its check waits on the DC, and the reply says so
	c, j = pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ben})
	if c != 200 {
		t.Fatalf("resolve Ben: %d %v", c, j)
	}
	r = j["resolved"].([]interface{})[0].(map[string]interface{})
	if note := fmt.Sprint(r["note"]); !strings.HasPrefix(note, stoodAsWritten+" Still due: ") || !strings.Contains(note, "what its check finds") || r["still_due"] == nil {
		t.Errorf("the resolve's note with a check open: %q (still_due %v)", note, r["still_due"])
	}
	_, own = owesInbox(t, base, gm, ben)
	if len(own) != 1 || own[0]["status"] != stoodCheckStatus || own[0]["also"] == nil {
		t.Fatalf("Ben's search after the resolve: %v", own)
	}
	benAction := asInt(own[0]["action_id"])

	// an unrelated narration that names none of them leaves both, once each; one that names no reviews at all is refused with both
	if c, j := pgCall(t, "POST", base+"/gm/narrate", gm, map[string]interface{}{"narration": "Rain starts on the canvas of the lead wagon.", "reviews": []interface{}{}}); c != 200 {
		t.Fatalf("an unrelated narration: %d %v", c, j)
	}
	annListedOnce("after an unrelated narration")
	c, j = pgCall(t, "POST", base+"/gm/narrate", gm, map[string]interface{}{"narration": "The oxen low and the drovers curse the mud."})
	if msg := fmt.Sprint(j["message"]); c != 409 || j["error"] != "reviews_needed" || !strings.Contains(msg, fmt.Sprint(annAction)) || !strings.Contains(msg, fmt.Sprint(benAction)) {
		t.Errorf("a narration naming no reviews with two turns owed: %d %v", c, j)
	}
	annListedOnce("after a refused narration")

	// the narration that names each one settles it
	if c, j := pgCall(t, "POST", base+"/gm/narrate", gm, map[string]interface{}{"narration": "Carlon leans close: \"Paid in full, and he counted it twice.\"",
		"reviews": []map[string]interface{}{{"action_id": annAction, "how": "resolved"}}}); c != 200 {
		t.Fatalf("the reply to Ann: %d %v", c, j)
	}
	if _, own := owesInbox(t, base, gm, ann); len(own) != 0 {
		t.Errorf("Ann's turn after the narration that named it: %v", own)
	}
	if _, own := owesInbox(t, base, gm, ben); len(own) != 1 {
		t.Errorf("Ben's search after a narration that named only Ann's turn: %v", own)
	}
	if c, j := pgCall(t, "POST", base+"/gm/narrate", gm, map[string]interface{}{"narration": "The rear wagon's axle pin is half out; one more rut would have dropped the wheel.",
		"reviews": []map[string]interface{}{{"action_id": benAction, "how": "resolved"}}}); c != 200 {
		t.Fatalf("the check's result: %d %v", c, j)
	}
	if _, own := owesInbox(t, base, gm, ben); len(own) != 0 {
		t.Errorf("Ben's search after its result was told: %v", own)
	}
}

// A turn that stood with nothing owed is not listed and needs no narration or review; the GM can still mark a reply due on it after
// the resolve; a line of speech is cleared by a silent review, with no narration (owner's plan, Dec 15 2026, batch 1b).
func TestPostgresStoodTurnOwesNothing(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, _, base := scheduledPair(t, "Pg Stood Owes Nothing", "")
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": "I keep the second watch from the wagon seat."}); c != 202 {
		t.Fatalf("Ann's turn: %d %v", c, j)
	}
	c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann})
	if c != 200 {
		t.Fatalf("resolve Ann: %d %v", c, j)
	}
	r := j["resolved"].([]interface{})[0].(map[string]interface{})
	if r["note"] != stoodOwesNone || r["still_due"] != nil || j["answered_by_narration"] != nil {
		t.Errorf("the reply for a turn that owes nothing: note %q, still_due %v, answered_by_narration %v", r["note"], r["still_due"], j["answered_by_narration"])
	}
	if _, own := owesInbox(t, base, gm, ann); len(own) != 0 {
		t.Fatalf("a stood turn that owes nothing is listed: %v", own)
	}
	var annAction int
	if err := db.QueryRow(`SELECT COALESCE(MAX(s.action_id), 0) FROM round_submissions s JOIN campaign_rounds r ON r.id = s.round_id WHERE r.lobby_id = $1 AND s.character_id = $2`, lobby, ann).Scan(&annAction); err != nil || annAction == 0 {
		t.Fatalf("Ann's turn wrote no record: %d %v", annAction, err)
	}
	if got := turnReviewState(lobby, annAction); got != "" {
		t.Errorf("a stood turn that owes nothing, as its player reads it: %q", got)
	}
	// a narration naming no reviews is not refused: nothing waits
	if c, j := pgCall(t, "POST", base+"/gm/narrate", gm, map[string]interface{}{"narration": "The second watch passes under a clearing sky."}); c != 200 {
		t.Fatalf("a narration with nothing owed: %d %v", c, j)
	}

	// the GM marks a reply due after the resolve: the turn comes back, once; a character with no resolved turn has nothing to mark
	c, j = pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann, "response_due": true, "gm_note": "Four rations ordered: check her gold before delivering."})
	if due, _ := j["reply_due"].(map[string]interface{}); c != 200 || asInt(due["action_id"]) != annAction {
		t.Fatalf("marking a reply due after the resolve: %d %v", c, j)
	}
	if _, own := owesInbox(t, base, gm, ann); len(own) != 1 || asInt(own[0]["action_id"]) != annAction || !strings.Contains(fmt.Sprint(own[0]["status"]), "Four rations ordered") {
		t.Errorf("Ann's turn after the mark: %v", own)
	}
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ben, "response_due": true}); c != 404 || j["error"] != "nothing_submitted" {
		t.Errorf("marking a reply due on a character with no turn: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/gm/review", gm, map[string]interface{}{"reviews": []map[string]interface{}{{"action_id": annAction, "how": "seen"}}}); c != 200 {
		t.Fatalf("clearing the mark by a review: %d %v", c, j)
	}

	// a line of speech: the entry says when a reply is due, and a silent review clears it with no narration
	var before int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'narration'`, lobby).Scan(&before)
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "speak", "description": "\"Quiet night,\" Ann says to no one."}); c != 200 {
		t.Fatalf("Ann's line: %d %v", c, j)
	}
	_, own := owesInbox(t, base, gm, ann)
	if len(own) != 1 || own[0]["status"] != spokenTurnStatus || !strings.Contains(fmt.Sprint(own[0]["answer_with"]), fmt.Sprintf("POST /api/campaigns/%d/gm/review", lobby)) {
		t.Fatalf("a line of speech in the inbox: %v", own)
	}
	if c, j := pgCall(t, "POST", base+"/gm/review", gm, map[string]interface{}{"reviews": []map[string]interface{}{{"action_id": asInt(own[0]["action_id"]), "how": "seen"}}}); c != 200 {
		t.Fatalf("the silent review: %d %v", c, j)
	}
	var after int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'narration'`, lobby).Scan(&after)
	if _, own := owesInbox(t, base, gm, ann); len(own) != 0 || after != before {
		t.Errorf("after the silent review: %d entries, %d narration(s) written", len(own), after-before)
	}
}

// A GM who resolves a sent turn and rightly narrates nothing has acted (gmLastActedSQL counts the resolve and a stand-in), and a line
// that is only to know (rations running low) never makes the inbox unquiet or counts as work: it is written last, as an advisory
// (owner's plan, Dec 15 2026, batch 1b).
func TestPostgresResolveIsTheGMActingAndAdvisoriesAreNotWork(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, _, base := scheduledPair(t, "Pg Quiet Advisories", "")
	for _, id := range []int{ann, ben} { // no food left: the inbox top says so
		pgExec(t, `UPDATE characters SET inventory = '[]' WHERE id = $1`, id)
	}
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": "I bank the fire and sit the first watch."}); c != 202 {
		t.Fatalf("Ann's turn: %d %v", c, j)
	}
	before := gmLastActed(lobby)
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann}); c != 200 {
		t.Fatalf("resolve Ann: %d %v", c, j)
	}
	if after := gmLastActed(lobby); !after.After(before) || time.Since(after) > time.Minute {
		t.Errorf("the GM's last act after a resolve with no narration: %v (before it: %v)", after, before)
	}

	c, j := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
	if c != 200 {
		t.Fatalf("inbox: %d %v", c, j)
	}
	adv, _ := j["advisories"].([]interface{})
	if len(adv) == 0 || !strings.Contains(fmt.Sprint(adv[0]), "Rations low") {
		t.Fatalf("the advisories with no food left: %v", j["advisories"])
	}
	top, _ := j["at_a_glance"].(map[string]interface{})
	for _, line := range func() []interface{} { l, _ := top["open_items"].([]interface{}); return l }() {
		if strings.Contains(fmt.Sprint(line), "Rations low") {
			t.Errorf("an advisory is listed as the round's work: %v", line)
		}
	}
	var work []interface{}
	items, _ := j["inbox"].([]interface{})
	for _, it := range items {
		if e := it.(map[string]interface{}); e["waiting_on"] != "players" {
			work = append(work, e)
		}
	}
	open, _ := top["open_items"].([]interface{})
	if wantQuiet := len(work) == 0 && len(open) == 0; top["quiet"] != wantQuiet {
		t.Errorf("quiet = %v with %d entries of work and %d lines of round work (advisories: %v)", top["quiet"], len(work), len(open), adv)
	}
	if len(work) != 0 {
		t.Errorf("a resolved turn that owes nothing left work in the inbox: %v", work)
	}
}
