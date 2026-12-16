package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lib/pq"
)

// pgRawCall: pgCall's request, answering the reply's bytes (a test of which key comes first reads them as sent).
func pgRawCall(t *testing.T, method, path, token string, body interface{}) (int, []byte) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, path, rd)
	r.RemoteAddr = fmt.Sprintf("10.7.%d.%d:1234", testStamp()%250, testStamp()/250%250)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	return w.Code, w.Body.Bytes()
}

// firstKey: the first key of a JSON object as written.
func firstKey(t *testing.T, raw []byte) string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		t.Fatalf("not a JSON object: %.200s", raw)
	}
	tok, err := dec.Token()
	if err != nil {
		t.Fatalf("no first key: %.200s", raw)
	}
	k, _ := tok.(string)
	return k
}

// storyEntries: the passages of a campaign's story as the story page and the Live Table's reader read them (GET /campaign/{id}/story.json).
func storyEntries(t *testing.T, lobby int) []map[string]interface{} {
	t.Helper()
	c, j := pgCall(t, "GET", fmt.Sprintf("/campaign/%d/story.json", lobby), "", nil)
	if c != 200 {
		t.Fatalf("story.json: %d %v", c, j)
	}
	var out []map[string]interface{}
	chapters, _ := j["chapters"].([]interface{})
	for _, ch := range chapters {
		entries, _ := ch.(map[string]interface{})["entries"].([]interface{})
		for _, e := range entries {
			out = append(out, e.(map[string]interface{}))
		}
	}
	return out
}

// chroniclePages: the Live Table Chronicle's pages (GET /campaign/{id}/chronicle.json), each page's entries in order.
func chroniclePages(t *testing.T, lobby int) [][]map[string]interface{} {
	t.Helper()
	c, j := pgCall(t, "GET", fmt.Sprintf("/campaign/%d/chronicle.json?page=1&span=100", lobby), "", nil)
	if c != 200 {
		t.Fatalf("chronicle.json: %d %v", c, j)
	}
	var out [][]map[string]interface{}
	pages, _ := j["pages"].([]interface{})
	for _, p := range pages {
		var page []map[string]interface{}
		entries, _ := p.(map[string]interface{})["entries"].([]interface{})
		for _, e := range entries {
			page = append(page, e.(map[string]interface{}))
		}
		out = append(out, page)
	}
	return out
}

// storyCountMatches: the story's page count (storyRecordSQL, the Campaigns tab's) is the number of passages the story shows: one a record.
func storyCountMatches(t *testing.T, lobby int, entries []map[string]interface{}) {
	t.Helper()
	var got int
	if err := db.QueryRow(fmt.Sprintf(`SELECT count(*) FROM actions x WHERE x.lobby_id = $2 AND %s`, storyRecordSQL(1)), pq.Array(storySkipTypes()), lobby).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != len(entries) {
		t.Errorf("storyRecordSQL counts %d records, the story shows %d passages", got, len(entries))
	}
}

func submitTurn(t *testing.T, tok, desc string) map[string]interface{} {
	t.Helper()
	c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "search", "description": desc})
	if c != 202 {
		t.Fatalf("submit %q: %d %v", desc, c, j)
	}
	return j
}

// A turn the GM ruled on is one passage in the player's own words, with the ruling as a small "GM ruling: ..." line under them, on the
// story page and the Live Table's Chronicle; a ruling never hides the player's words and is no passage of its own (owner, Dec 15 2026).
func TestPostgresRulingIsALineUnderThePlayersWords(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, benTok, base := scheduledPair(t, "Pg Ruling Line", "")
	submitTurn(t, annTok, "I lower the bucket into the old well and feel for the lost key.")
	submitTurn(t, benTok, "I search the hedge by the gate for tracks.")
	ruling := "The bucket comes up with weed and, under it, a brass key."
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann, "ruling": ruling}); c != 200 {
		t.Fatalf("ruling: %d %v", c, j)
	}
	benSteps, _ := stepsOf(t, lobby, ben)
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"stands": benSteps}); c != 200 {
		t.Fatalf("stands: %d %v", c, j)
	}
	annName, benName := getCharacterName(ann), getCharacterName(ben)
	entries := storyEntries(t, lobby)
	var annSeen, benSeen int
	for _, e := range entries {
		text := fmt.Sprint(e["text"])
		if strings.Contains(text, "The bucket comes up") {
			t.Errorf("the ruling is a passage of its own: %v", e)
		}
		switch e["speaker"] {
		case annName:
			annSeen++
			if e["type"] != "pc" || !strings.Contains(text, "feel for the lost key") || e["ruling"] != "GM ruling: "+ruling {
				t.Errorf("Ann's ruled turn: %v", e)
			}
		case benName:
			benSeen++
			if e["ruling"] != nil {
				t.Errorf("Ben's turn stood: no ruling line: %v", e)
			}
		}
	}
	if annSeen != 1 || benSeen != 1 {
		t.Errorf("passages: Ann %d, Ben %d; want one each (%v)", annSeen, benSeen, entries)
	}
	storyCountMatches(t, lobby, entries)
	found := false
	for _, page := range chroniclePages(t, lobby) {
		for _, e := range page {
			if strings.Contains(fmt.Sprint(e["text"]), "feel for the lost key") {
				found = true
				if e["ruling"] != "GM ruling: "+ruling {
					t.Errorf("the Chronicle's card for Ann's ruled turn: %v", e)
				}
			}
			if strings.Contains(fmt.Sprint(e["text"]), "The bucket comes up") {
				t.Errorf("the Chronicle shows the ruling as a card of its own: %v", e)
			}
		}
	}
	if !found {
		t.Error("the Chronicle has no card for Ann's ruled turn")
	}
}

// my-turn says how the GM resolved the player's last turn, in one word derived from it (resolved_as: stood or ruled), and gm_review in
// the same terms, in the full and the short view (owner, Dec 15 2026).
func TestPostgresMyTurnSaysStoodOrRuled(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	_, gm, ann, ben, annTok, benTok, base := scheduledPair(t, "Pg Stood Or Ruled", "")
	submitTurn(t, annTok, "I pry at the loose flagstone by the hearth.")
	submitTurn(t, benTok, "I search the rafters for the missing ledger.")
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann, "ruling": "The flagstone is mortared fast."}); c != 200 {
		t.Fatalf("ruling: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ben}); c != 200 { // applied: run as sent
		t.Fatalf("resolve: %d %v", c, j)
	}
	for _, c := range []struct {
		tok, how, review string
	}{{annTok, "ruled", "ruled by the GM"}, {benTok, "stood", "stood as written"}} {
		for _, view := range []string{"", "?view=short"} {
			_, j := pgCall(t, "GET", "/api/my-turn"+view, c.tok, nil)
			lt, _ := j["your_last_turn"].(map[string]interface{})
			if lt["resolved_as"] != c.how || lt["gm_review"] != c.review {
				t.Errorf("my-turn%s's your_last_turn: resolved_as %v, gm_review %v; want %s, %s", view, lt["resolved_as"], lt["gm_review"], c.how, c.review)
			}
		}
	}
}

// Marigold's timing, the round still open (the GM field guide's late posts): the GM stands in for her at :56 while another seat's turn
// still waits, and her own turn at :58 replaces the stand-in: the stand-in's turn result goes, its log record is marked replaced (never
// deleted), the GM resolves her own turn, and the story shows her turn, not both.
func TestPostgresLateTurnReplacesTheStandInWhileTheRoundIsOpen(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, _, annTok, benTok, base := scheduledPair(t, "Pg Late Open", "") // round 1 opens at 10:00
	submitTurn(t, benTok, "I search the stable loft for the stolen saddle.")
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:56:00Z"})
	c, j := pgCall(t, "POST", base+"/round/stand-in", gm, map[string]interface{}{"character_id": ann, "description": "Ann keeps watch by the fire"})
	if c != 200 || j["round_complete"] != nil {
		t.Fatalf("the stand-in at :56, Ben's turn still waiting: %d %v", c, j)
	}
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:58:00Z"})
	j = submitTurn(t, annTok, "I search the well's rim for fresh scratches.")
	if j["round"] != float64(1) || !strings.Contains(fmt.Sprint(j["replaces_stand_in"]), "Replaced by") {
		t.Errorf("her own turn at :58, round 1 still open, replaces the stand-in: %v", j)
	}
	var results, marked, records int
	db.QueryRow(`SELECT count(*) FROM turn_results t JOIN campaign_rounds r ON r.id = t.round_id WHERE r.lobby_id = $1 AND r.number = 1 AND t.combatant_id = $2`, lobby, ann).Scan(&results)
	db.QueryRow(`SELECT count(*), count(*) FILTER (WHERE result LIKE 'Replaced by%') FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'stand_in'`, lobby, ann).Scan(&records, &marked)
	if results != 0 || records != 1 || marked != 1 {
		t.Errorf("after the replacement: %d turn results for Ann in round 1 (want 0), %d stand-in records (want 1, kept), %d marked replaced (want 1)", results, records, marked)
	}
	c, j = pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{})
	if c != 200 || j["next_round"] != float64(2) {
		t.Fatalf("the GM resolves both turns and the round closes: %d %v", c, j)
	}
	var how string
	db.QueryRow(`SELECT t.how FROM turn_results t JOIN campaign_rounds r ON r.id = t.round_id WHERE r.lobby_id = $1 AND r.number = 1 AND t.combatant_id = $2`, lobby, ann).Scan(&how)
	if how != "own" {
		t.Errorf("Ann's turn in round 1 ended as %q, want own", how)
	}
	entries := storyEntries(t, lobby)
	mine := 0
	for _, e := range entries {
		text := fmt.Sprint(e["text"])
		if strings.Contains(text, "keeps watch by the fire") || strings.Contains(text, "no turn from") {
			t.Errorf("the story shows the replaced stand-in or an empty seat: %v", e)
		}
		if strings.Contains(text, "fresh scratches") {
			mine++
		}
	}
	if mine != 1 {
		t.Errorf("the story shows Ann's own turn %d times, want once: %v", mine, entries)
	}
	if _, j := pgCall(t, "GET", "/api/my-turn", annTok, nil); j["last_round_stand_in"] != nil {
		t.Errorf("a replaced stand-in is not last round's stand-in: %v", j["last_round_stand_in"])
	}
}

// Marigold's timing, the round closed: the GM's stand-in at :56 completes the round, so her own turn at :00 is filed under the next round
// (never rewind: the stand-in stays her turn of round 1), and she is told first, in the submission's reply and in my-turn (both views):
// "Round 1: the GM stood in for you: <the stand-in>. This turn is round 2: go on from there."
func TestPostgresLateTurnAfterTheRoundClosedGoesToTheNext(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, benTok, base := scheduledPair(t, "Pg Late Closed", "")
	submitTurn(t, benTok, "I search the chapel steps for the bell rope.")
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ben}); c != 200 || j["round_complete"] != nil {
		t.Fatalf("Ben's turn resolves, the round waits for Ann: %d %v", c, j)
	}
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:56:00Z"})
	if c, j := pgCall(t, "POST", base+"/round/stand-in", gm, map[string]interface{}{"character_id": ann, "description": "Ann keeps watch by the fire"}); c != 200 || j["next_round"] != float64(2) {
		t.Fatalf("the stand-in at :56 completes round 1: %d %v", c, j)
	}
	want := "Round 1: the GM stood in for you: Ann keeps watch by the fire. This turn is round 2: go on from there."
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T11:00:00Z"})
	c, raw := pgRawCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "search", "description": "I search the hayloft for the lost lantern."})
	var reply map[string]interface{}
	json.Unmarshal(raw, &reply)
	if c != 202 || reply["round"] != float64(2) || reply["replaces_stand_in"] != nil {
		t.Errorf("her own turn at :00 is saved for round 2: %d %s", c, raw)
	}
	if k := firstKey(t, raw); k != "last_round_stand_in" || reply["last_round_stand_in"] != want {
		t.Errorf("the submission's reply starts with %q, last_round_stand_in %q; want %q", k, reply["last_round_stand_in"], want)
	}
	var how, result string
	db.QueryRow(`SELECT t.how FROM turn_results t JOIN campaign_rounds r ON r.id = t.round_id WHERE r.lobby_id = $1 AND r.number = 1 AND t.combatant_id = $2`, lobby, ann).Scan(&how)
	db.QueryRow(`SELECT COALESCE(result, '') FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'stand_in'`, lobby, ann).Scan(&result)
	if how != "stand_in" || result != "" {
		t.Errorf("round 1 is not rewound: Ann's turn ended as %q, the stand-in record's result %q", how, result)
	}
	for _, view := range []string{"", "?view=short"} {
		_, raw := pgRawCall(t, "GET", "/api/my-turn"+view, annTok, nil)
		var j map[string]interface{}
		json.Unmarshal(raw, &j)
		if k := firstKey(t, raw); k != "last_round_stand_in" || j["last_round_stand_in"] != want {
			t.Errorf("my-turn%s starts with %q, last_round_stand_in %v", view, k, j["last_round_stand_in"])
		}
	}
	if _, j := pgCall(t, "GET", "/api/my-turn", benTok, nil); j["last_round_stand_in"] != nil {
		t.Errorf("Ben had no stand-in: %v", j["last_round_stand_in"])
	}
	for _, e := range storyEntries(t, lobby) {
		if strings.Contains(fmt.Sprint(e["text"]), "no turn from") {
			t.Errorf("a stand-in is a turn: no empty-seat line: %v", e)
		}
	}
}

// A seat with no turn when a round outside a fight closes leaves one line on the story page, "(no turn from <name> this round)": a
// seated living character with no turn result that counts as a turn (own, fallback, stand_in, death_save, automatic). A dead character
// leaves none, a seat that took its turn none. The line is last on its round's Chronicle page, and the story's page count counts it.
func TestPostgresEmptySeatLeavesOneLine(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, _, base := scheduledPair(t, "Pg Empty Seat", "")
	annName, benName := getCharacterName(ann), getCharacterName(ben)
	submitTurn(t, annTok, "I search the cart for the missing crate.")
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann}); c != 200 {
		t.Fatalf("resolve: %d %v", c, j)
	}
	if c, j := pgCall(t, "PATCH", base+"/schedule", gm, map[string]interface{}{"state": "off"}); c != 200 {
		t.Fatalf("schedule off closes round 1: %d %v", c, j)
	}
	line := func(name string) string { return "(no turn from " + name + " this round)" }
	count := func() (ann, ben int, entries []map[string]interface{}) {
		entries = storyEntries(t, lobby)
		for _, e := range entries {
			switch e["text"] {
			case line(annName):
				ann++
			case line(benName):
				ben++
				if e["type"] != "note" {
					t.Errorf("the empty seat's line is a note: %v", e)
				}
			}
		}
		return
	}
	if a, b, _ := count(); a != 0 || b != 1 {
		t.Errorf("after round 1: Ann's line %d (want 0), Ben's %d (want 1)", a, b)
	}
	noted := false
	for _, page := range chroniclePages(t, lobby) {
		for i, e := range page {
			if e["text"] == line(benName) {
				noted = true
				if e["kind"] != "note" || i != len(page)-1 {
					t.Errorf("the Chronicle's note: kind %v, place %d of %d on its page", e["kind"], i+1, len(page))
				}
			}
		}
	}
	if !noted {
		t.Error("the Chronicle has no line for Ben's empty seat")
	}
	if c, j := pgCall(t, "PATCH", base+"/schedule", gm, map[string]interface{}{"state": "on"}); c != 200 {
		t.Fatalf("schedule on opens round 2: %d %v", c, j)
	}
	pgExec(t, `UPDATE characters SET is_dead = true WHERE id = $1`, ann)
	if c, j := pgCall(t, "PATCH", base+"/schedule", gm, map[string]interface{}{"state": "off"}); c != 200 {
		t.Fatalf("schedule off closes round 2: %d %v", c, j)
	}
	a, b, entries := count()
	if a != 0 || b != 2 {
		t.Errorf("after round 2 (Ann dead): Ann's line %d (want 0), Ben's %d (want 2)", a, b)
	}
	storyCountMatches(t, lobby, entries)
}

// One owner each (seat_story_2024.go): the empty seat's line is written only by recordEmptySeats, a stand-in's record only through
// standInRecord, last round's stand-in only in lastRoundStandIn's words, and a stand-in gives way only through standInGivesWay.
func TestNoOtherSeatStoryWriter(t *testing.T) {
	jobs := regexp.MustCompile(`writeAction\([^)]*actionNoTurn|"no_turn"|"\(no turn from|"Stand-in for %s in round|"Round %d: the GM stood in for you|standInReplaced\(`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "seat_story_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, m := range jobs.FindAllString(string(b), -1) {
			if !(f == "schedule_walk_2024.go" && m == "standInReplaced(") { // its definition: turn_results' one writer's file
				t.Errorf("%s does the job of seat_story_2024.go (%q)", f, m)
			}
		}
	}
}

// A stand-in that ran an action as the character is never replaced: what it did can't be undone, so the player's own turn, sent
// while the round is still open, is refused for that round and counts from the next one (never rewind; the character never acts
// twice in one round).
func TestPostgresStandInThatActedIsNotReplaced(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, _, annTok, benTok, base := scheduledPair(t, "Pg Late Acted", "") // round 1 opens at 10:00
	submitTurn(t, benTok, "I search the stable loft for the stolen saddle.")
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:56:00Z"})
	c, j := pgCall(t, "POST", base+"/round/stand-in", gm, map[string]interface{}{"character_id": ann, "description": "Ann searches the woodpile",
		"action": map[string]interface{}{"action": "search", "description": "Ann searches the woodpile for kindling"}})
	if c != 200 {
		t.Fatalf("the stand-in with an action at :56: %d %v", c, j)
	}
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:58:00Z"})
	c, j = pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "search", "description": "I search the well's rim for fresh scratches."})
	if c != 409 || j["error"] != codeTurnAlreadyResolve {
		t.Errorf("her own turn after a stand-in that acted: %d %v, want 409 %s", c, j, codeTurnAlreadyResolve)
	}
	var how string
	var marked int
	db.QueryRow(`SELECT t.how FROM turn_results t JOIN campaign_rounds r ON r.id = t.round_id WHERE r.lobby_id = $1 AND r.number = 1 AND t.combatant_id = $2`, lobby, ann).Scan(&how)
	db.QueryRow(`SELECT count(*) FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'stand_in' AND result = $3`, lobby, ann, standInActed).Scan(&marked)
	if how != howStandIn || marked != 1 {
		t.Errorf("the stand-in stays: turn result %q (want %s), %d records marked acted (want 1)", how, howStandIn, marked)
	}
}
