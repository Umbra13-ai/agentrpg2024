package main

// Story-flow plan stage 2 (schedule off): a beat ends by its own record once every turn that used it is reviewed; a narration that
// names no reviews settles exactly what the GM's newest read showed (owner, Dec 14 2026: the read receipt).

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// beats_2024.go writes the beat's tables; nothing else does (TestNoOtherBeatWriter).
func TestNoOtherBeatWriter(t *testing.T) {
	writer := regexp.MustCompile(`(?i)(INSERT INTO|UPDATE|DELETE FROM)\s+(campaign_beats|action_reviews|gm_read_receipts)\b`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "beats_2024.go" || f == "database_init.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		if m := writer.FindString(string(b)); m != "" {
			t.Errorf("%s writes the beat's records itself (%q): use settleBeat or keepReadReceipt (beats_2024.go)", f, m)
		}
	}
}

func TestPostgresBeatEndsWhenEveryTurnIsReviewed(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "beat", 3)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	act := func(i int, action, words string) (int, map[string]interface{}) {
		t.Helper()
		return pgCall(t, "POST", "/api/action", toks[i], map[string]interface{}{"campaign_id": camp, "action": action, "description": words})
	}
	mustAct := func(i int, action, words string) int {
		t.Helper()
		c, j := act(i, action, words)
		if c != 200 {
			t.Fatalf("%d %s %q: %d %v", i, action, words, c, j)
		}
		var id int
		db.QueryRow(`SELECT MAX(id) FROM actions WHERE lobby_id = $1 AND character_id = $2`, camp, chars[i]).Scan(&id)
		return id
	}
	narrate := func(body map[string]interface{}) (int, map[string]interface{}, map[string]interface{}) {
		t.Helper()
		body["campaign_id"] = camp
		if body["narration"] == nil {
			body["narration"] = "The road goes on."
		}
		c, j := pgCall(t, "POST", "/api/gm/narrate", gm, body)
		beat, _ := j["beat"].(map[string]interface{})
		return c, j, beat
	}
	inbox := func() (int, []int) {
		t.Helper()
		_, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", camp), gm, nil)
		b, _ := j["beat"].(map[string]interface{})
		var ids []int
		items, _ := j["inbox"].([]interface{})
		for _, x := range items {
			if id := asInt(x.(map[string]interface{})["action_id"]); id > 0 {
				ids = append(ids, id)
			}
		}
		return asInt(b["beat_id"]), ids
	}
	owedIDs := func(beat map[string]interface{}) []int {
		var ids []int
		list, _ := beat["still_owed"].([]interface{})
		for _, x := range list {
			ids = append(ids, asInt(x.(map[string]interface{})["action_id"]))
		}
		return ids
	}
	// the opening narration: nothing to hold, the beat ends
	if c, j, beat := narrate(map[string]interface{}{"narration": "Dusk on the river road."}); c != 200 || beat["ended"] != true {
		t.Fatalf("opening: %d %v", c, j)
	}
	b1, _ := inbox()
	if b1 == 0 {
		t.Fatal("the inbox shows the beat's id")
	}

	// 10:00 A and B act; 10:01 the GM reads; 10:02 C acts; then a narration with no reviews
	a := mustAct(0, "declare", "I stow the letter in my pack.")
	b := mustAct(1, "declare", "I check the wagon wheels.")
	if _, shown := inbox(); !containsInt(shown, a) || !containsInt(shown, b) {
		t.Fatalf("the inbox shows A and B by id: %v", shown)
	}
	cTurn := mustAct(2, "declare", "I climb the bank to look downriver.")
	c, j, beat := narrate(map[string]interface{}{"narration": "The letter is stowed; the wheels hold."})
	if c != 200 || j["narration_recorded"] != true || beat["ended"] != false {
		t.Fatalf("narration after C acted: %d %v", c, j)
	}
	if owed := owedIDs(beat); len(owed) != 1 || owed[0] != cTurn {
		t.Fatalf("C's turn stays owed, and only it: %v", beat)
	}
	if read, _ := beat["settled_by_your_read"].(map[string]interface{}); len(read) != 2 {
		t.Fatalf("A and B are settled by the read: %v", beat)
	}
	if turnReviewState(camp, a) != "read by the GM" || turnReviewState(camp, cTurn) != reviewWaitingWords {
		t.Fatalf("review states: A %q, C %q", turnReviewState(camp, a), turnReviewState(camp, cTurn))
	}
	lastTurnReview := func(i int) interface{} { // the player's own view: my-turn's your_last_turn
		_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), toks[i], nil)
		last, _ := mt["your_last_turn"].(map[string]interface{})
		return last["gm_review"]
	}
	if got := lastTurnReview(2); got != reviewWaitingWords {
		t.Fatalf("C's my-turn says its turn is %v, want %q", got, reviewWaitingWords)
	}
	if got := lastTurnReview(0); got != "read by the GM" { // the GM read it and narrated without naming it: nothing needed resolving
		t.Fatalf("A's my-turn says its turn is %v, want %q", got, "read by the GM")
	}
	// the beat is still open: nobody who acted acts again, but A may still speak
	for _, i := range []int{0, 2} {
		if c, j := act(i, "declare", "Again."); c != 409 || j["error"] != "awaiting_narration" {
			t.Fatalf("player %d's second action in the open beat: %d %v", i, c, j)
		}
	}
	speech := mustAct(0, "speak", "\"Anyone see the ferry?\"")

	// a review names C: the beat ends though A's speech is unreviewed (a free comment never holds it)
	cur, shown := inbox()
	if cur != b1 || !containsInt(shown, cTurn) || !containsInt(shown, speech) {
		t.Fatalf("the inbox keeps C and the speech: beat %d, %v", cur, shown)
	}
	c, j, beat = narrate(map[string]interface{}{"narration": "From the bank the ferry lamp shows.", "beat_id": b1,
		"reviews": []map[string]interface{}{{"action_id": cTurn, "how": "stood"}}})
	if c != 200 || beat["ended"] != true {
		t.Fatalf("narration with C reviewed: %d %v", c, j)
	}
	b2 := asInt(beat["next_beat_id"])
	if got := lastTurnReview(2); got != "stood as written" {
		t.Fatalf("C's my-turn after the review: %v", got)
	}
	if turnReviewState(camp, cTurn) != "stood as written" || turnReviewState(camp, speech) != reviewWaitingWords {
		t.Fatalf("C stood, the speech still unreviewed: %q %q", turnReviewState(camp, cTurn), turnReviewState(camp, speech))
	}
	if _, shown := inbox(); !containsInt(shown, speech) {
		t.Fatalf("the unreviewed speech stays in the inbox after the beat ended: %v", shown)
	}
	// a retry of that end changes nothing
	if c, j, _ := narrate(map[string]interface{}{"narration": "From the bank the ferry lamp shows.", "beat_id": b1}); c != 409 || j["error"] != "beat_already_ended" || j["narration_recorded"] != false {
		t.Fatalf("a retried end of beat: %d %v", c, j)
	}

	// beat 2: everyone acts once more; a stale read (before B acted) leaves B owed
	a2 := mustAct(0, "declare", "I hail the ferry.")
	if c, j := act(0, "declare", "I hail it again."); c != 409 {
		t.Fatalf("one action a beat: %d %v", c, j)
	}
	inbox()
	b2turn := mustAct(1, "declare", "I lead the mules down.")
	if _, _, beat := narrate(map[string]interface{}{"narration": "The ferryman waves."}); beat["ended"] != false || !containsInt(owedIDs(beat), b2turn) || containsInt(owedIDs(beat), a2) {
		t.Fatalf("a stale read: %v", beat)
	}
	// reviews: [] sent: the read is not used, nothing more is settled
	if _, _, beat := narrate(map[string]interface{}{"narration": "The ferry nears.", "reviews": []map[string]interface{}{}}); beat["ended"] != false {
		t.Fatalf("an explicit empty review list settles nothing: %v", beat)
	}
	// keep_beat: B reviewed, the beat stays open on purpose
	if _, _, beat := narrate(map[string]interface{}{"narration": "The mules balk.", "keep_beat": true,
		"reviews": []map[string]interface{}{{"action_id": b2turn, "how": "resolved"}}}); beat["ended"] != false {
		t.Fatalf("keep_beat: %v", beat)
	}
	// gm/review checks what it names; then ends the beat
	review := func(body map[string]interface{}) (int, map[string]interface{}) {
		body["campaign_id"] = camp
		return pgCall(t, "POST", "/api/gm/review", gm, body)
	}
	for _, how := range []string{"maybe", reviewHowRead} { // read is the receipt's own mark: the GM never sends it
		if c, j := review(map[string]interface{}{"reviews": []map[string]interface{}{{"action_id": a2, "how": how}}}); c != 400 || j["error"] != "invalid_review" {
			t.Fatalf("how %q from the GM: %d %v", how, c, j)
		}
	}
	if c, j := review(map[string]interface{}{"reviews": []map[string]interface{}{{"action_id": 1 << 30, "how": "seen"}}}); c != 404 || j["error"] != "action_not_in_campaign" {
		t.Fatalf("a turn of no campaign of yours: %d %v", c, j)
	}
	if c, j := review(map[string]interface{}{"beat_id": b2, "end_beat": true}); c != 200 || j["beat"].(map[string]interface{})["ended"] != true {
		t.Fatalf("gm/review ends the beat: %d %v", c, j)
	}
	if c, j := act(0, "declare", "I step aboard."); c != 200 {
		t.Fatalf("a new beat, a new action: %d %v", c, j)
	}
}

// pgNewBeat: the GM moves the scene on to a new exploration beat as the rule asks: it reads the inbox (the read receipt), then
// narrates; the narration settles the turns that read showed and ends the beat. A beat left open (a turn still owed) fails the test.
func pgNewBeat(t *testing.T, gm string, camp int, narration string) (int, map[string]interface{}) {
	t.Helper()
	if c, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", camp), gm, nil); c != 200 {
		t.Fatalf("the GM's inbox before a new beat: %d %v", c, j)
	}
	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": narration})
	if c != 200 {
		t.Fatalf("the narration that starts a new beat: %d %v", c, j)
	}
	if beat, _ := j["beat"].(map[string]interface{}); beat != nil && beat["ended"] != true {
		t.Fatalf("the narration left the beat open: %v", beat)
	}
	return c, j
}
