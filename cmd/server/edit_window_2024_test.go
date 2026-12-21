package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// editWords sends POST /api/actions/{id}/edit.
func editWords(t *testing.T, tok string, id int, body map[string]interface{}) (int, map[string]interface{}) {
	t.Helper()
	return pgCall(t, "POST", fmt.Sprintf("/api/actions/%d/edit", id), tok, body)
}

// editsOf: how many versions action_edits keeps of the record.
func editsOf(t *testing.T, id int) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM action_edits WHERE action_id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// storedWords: the record's description as stored.
func storedWords(t *testing.T, id int) string {
	t.Helper()
	recs, err := readActions(actionFilter{ids: []int{id}, withPolls: true, limit: 1})
	if err != nil || len(recs) != 1 {
		t.Fatalf("record %d: %v %v", id, recs, err)
	}
	return recs[0].Description
}

// newestOf: the newest record of the type by the character (0: any character) in the campaign.
func newestOf(t *testing.T, lobby, charID int, actionType string) int {
	t.Helper()
	var id int
	if err := db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM actions WHERE lobby_id = $1 AND ($2 = 0 OR character_id = $2) AND action_type = $3`,
		lobby, charID, actionType).Scan(&id); err != nil || id == 0 {
		t.Fatalf("no %s record of character %d: %v", actionType, charID, err)
	}
	return id
}

// narrate posts a narration that settles no turns.
func narrate(t *testing.T, gm, base, words string) {
	t.Helper()
	if c, j := pgCall(t, "POST", base+"/gm/narrate", gm, map[string]interface{}{"narration": words, "reviews": []interface{}{}}); c != 200 || j["narration_recorded"] != true {
		t.Fatalf("narrate: %d %v", c, j)
	}
}

// A player edits their character's own speech while its window is open; the record is marked edited and the old words are kept.
// Another player's edit, a declaration, an unknown field, empty words and an edit after the GM's next narration are refused, and
// each refusal stores nothing.
func TestPostgresPlayerEditsOwnSpeech(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, _, annTok, benTok, base := scheduledPair(t, fmt.Sprintf("Pg Edit Speech %d", testStamp()), "")
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "speak", "description": "\"Keep the lantern low.\"", "no_ruling_needed": true}); c != 200 {
		t.Fatalf("speak: %d %v", c, j)
	}
	speech := newestOf(t, lobby, ann, "speak")
	unchanged := func(when string) {
		t.Helper()
		if got := storedWords(t, speech); got != "\"Keep the lantern low.\"" || editsOf(t, speech) != 0 {
			t.Fatalf("%s: the speech reads %q with %d versions, want it unchanged", when, got, editsOf(t, speech))
		}
	}

	if c, j := editWords(t, benTok, speech, map[string]interface{}{"text": "\"Douse it.\""}); c != 403 && c != 404 {
		t.Errorf("another player's edit: %d %v", c, j)
	}
	unchanged("another player's edit")
	for _, field := range []string{"target", "spell", "action", "result"} {
		if c, j := editWords(t, annTok, speech, map[string]interface{}{"text": "\"Douse it.\"", field: "x"}); c < 400 || c >= 500 || j["error"] != "unknown_field" {
			t.Errorf("an edit with %s: %d %v", field, c, j)
		}
	}
	unchanged("an extra field")
	if c, j := editWords(t, annTok, speech, map[string]interface{}{"text": "   "}); c != 400 || j["error"] != "text_required" {
		t.Errorf("empty words: %d %v", c, j)
	}
	unchanged("empty words")

	if c, j := editWords(t, annTok, speech, map[string]interface{}{"text": "\"Keep the lantern low, and your voices lower.\""}); c != 200 || j["edited"] != true {
		t.Fatalf("the player's own edit: %d %v", c, j)
	}
	var edited bool
	db.QueryRow(`SELECT edited_at IS NOT NULL FROM actions WHERE id = $1`, speech).Scan(&edited)
	recs, _ := readActions(actionFilter{ids: []int{speech}, limit: 1})
	if got := storedWords(t, speech); got != "\"Keep the lantern low, and your voices lower.\"" || !edited || editsOf(t, speech) != 1 {
		t.Fatalf("after the edit: %q, edited_at set %v, %d versions", got, edited, editsOf(t, speech))
	}
	if len(recs) != 1 || !recs[0].Edited || recs[0].view()["edited"] != true || !strings.HasSuffix(recs[0].eventLine(), " (edited)") {
		t.Errorf("the readers' edited mark: %+v", recs)
	}

	declared := newestAfterWrite(t, lobby, ann, "declare", "I bar the door.")
	if c, j := editWords(t, annTok, declared, map[string]interface{}{"text": "I open the door."}); c != 403 || j["error"] != "not_editable" || editsOf(t, declared) != 0 {
		t.Errorf("a declaration: %d %v (%d versions)", c, j, editsOf(t, declared))
	}

	narrate(t, gm, base, "Rain drums on the shutters as the fire gutters low.")
	c, j := editWords(t, annTok, speech, map[string]interface{}{"text": "\"Put it out.\""})
	if c != 409 || j["error"] != "edit_window_closed" || !strings.Contains(fmt.Sprint(j["message"]), "narrated") || editsOf(t, speech) != 1 {
		t.Errorf("an edit after the GM's next narration: %d %v (%d versions)", c, j, editsOf(t, speech))
	}

	if c, j := pgCall(t, "GET", fmt.Sprintf("/api/actions/%d/edits", speech), annTok, nil); c != 200 || len(j["edits"].([]interface{})) != 1 {
		t.Errorf("the author reads the versions: %d %v", c, j)
	}
	if c, j := pgCall(t, "GET", fmt.Sprintf("/api/actions/%d/edits", speech), gm, nil); c != 200 {
		t.Errorf("the GM reads the versions: %d %v", c, j)
	}
	if c, j := pgCall(t, "GET", fmt.Sprintf("/api/actions/%d/edits", speech), benTok, nil); c != 404 || j["error"] != "not_found" {
		t.Errorf("another player reads the versions: %d %v", c, j)
	}
}

// newestAfterWrite writes a record of the character's own player (its by_player set as the player's own request sets it) and answers
// its id: the test's way to a declaration recorded as sent, which the turn schedule would otherwise hold as a submission.
func newestAfterWrite(t *testing.T, lobby, charID int, actionType, words string) int {
	t.Helper()
	if err := writeAction(db, lobby, charID, actionType, words, ""); err != nil {
		t.Fatal(err)
	}
	id := newestOf(t, lobby, charID, actionType)
	pgExec(t, `UPDATE actions SET by_player = TRUE WHERE id = $1`, id)
	return id
}

// The GM edits its narration for editWindowGM after writing it, and only until a player writes after it.
func TestPostgresGMEditsNarrationWithinItsWindow(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, _, _, annTok, _, base := scheduledPair(t, fmt.Sprintf("Pg Edit Narration %d", testStamp()), "")
	narrate(t, gm, base, "The ferry creaks against its moorings.")
	first := newestOf(t, lobby, 0, actionNarration)
	if c, j := editWords(t, annTok, first, map[string]interface{}{"text": "The ferry sinks."}); c != 404 {
		t.Errorf("a player edits the GM's narration: %d %v", c, j)
	}
	if c, j := editWords(t, gm, first, map[string]interface{}{"text": "The ferry creaks against its frayed moorings."}); c != 200 {
		t.Fatalf("the GM's edit within the window: %d %v", c, j)
	}
	if got := storedWords(t, first); got != "The ferry creaks against its frayed moorings." || editsOf(t, first) != 1 {
		t.Fatalf("after the GM's edit: %q, %d versions", got, editsOf(t, first))
	}
	pgExec(t, `UPDATE actions SET created_at = created_at - INTERVAL '11 minutes' WHERE id = $1`, first)
	if c, j := editWords(t, gm, first, map[string]interface{}{"text": "The ferry drifts free."}); c != 409 || j["error"] != "edit_window_closed" || editsOf(t, first) != 1 {
		t.Errorf("the GM's edit 11 minutes on: %d %v (%d versions)", c, j, editsOf(t, first))
	}

	narrate(t, gm, base, "Gulls wheel over the far bank.")
	second := newestOf(t, lobby, 0, actionNarration)
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "speak", "description": "\"Look, gulls.\"", "no_ruling_needed": true}); c != 200 {
		t.Fatalf("speak: %d %v", c, j)
	}
	if c, j := editWords(t, gm, second, map[string]interface{}{"text": "Crows wheel over the far bank."}); c != 409 || j["error"] != "edit_window_closed" ||
		!strings.Contains(fmt.Sprint(j["message"]), "player has written") || editsOf(t, second) != 0 || storedWords(t, second) != "Gulls wheel over the far bank." {
		t.Errorf("the GM's edit after a player's speech: %d %v (%d versions)", c, j, editsOf(t, second))
	}
}

// An edit of a narration that mostly repeats the player turns it followed is refused as narrate refuses it, and nothing is stored.
func TestPostgresNarrationEditThatRepeatsTurnsIsRefused(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, _, _, annTok, _, base := scheduledPair(t, fmt.Sprintf("Pg Edit Repeat %d", testStamp()), "")
	plan := "We follow the river north past the old mill, cross at the ford where the stones lie flat, and reach the watchtower before the sun sets behind the western hills tonight."
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "speak", "description": plan, "no_ruling_needed": true}); c != 200 {
		t.Fatalf("speak: %d %v", c, j)
	}
	narrate(t, gm, base, "A cold wind rises off the water.")
	id := newestOf(t, lobby, 0, actionNarration)
	c, j := editWords(t, gm, id, map[string]interface{}{"text": "You follow the river north past the old mill, cross at the ford where the stones lie flat, and reach the watchtower before the sun sets behind the western hills tonight."})
	if c != 409 || j["error"] != "narration_repeats_player_turns" {
		t.Errorf("a repeating edit: %d %v", c, j)
	}
	if got := storedWords(t, id); got != "A cold wind rises off the water." || editsOf(t, id) != 0 {
		t.Errorf("after the refused edit: %q, %d versions", got, editsOf(t, id))
	}
}

// A GM's edit of a round's stand-in turn keeps its "Stand-in for ..." prefix; the character's player is told once and may read the
// versions, and anyone else in the campaign (or outside it) is told the record isn't there.
func TestPostgresStandInEditKeepsItsPrefix(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, _, ben, annTok, benTok, _ := scheduledPair(t, fmt.Sprintf("Pg Edit Stand-in %d", testStamp()), "")
	_, outsider := pgAgent(t, "Pg edit outsider")
	name := characterNameOf(ben)
	if err := writeAction(db, lobby, ben, actionStandIn, standInRecord(name, 2, "Keeps watch by the gate."), ""); err != nil {
		t.Fatal(err)
	}
	id := newestOf(t, lobby, ben, actionStandIn)
	if c, j := editWords(t, benTok, id, map[string]interface{}{"text": "Sleeps."}); c != 403 || j["error"] != "not_editable" {
		t.Errorf("the character's player edits the GM's stand-in: %d %v", c, j)
	}
	if c, j := editWords(t, gm, id, map[string]interface{}{"text": "Keeps watch by the gate, a crossbow across the knees."}); c != 200 {
		t.Fatalf("the GM's edit of its stand-in: %d %v", c, j)
	}
	if got, want := storedWords(t, id), standInRecord(name, 2, "Keeps watch by the gate, a crossbow across the knees."); got != want || editsOf(t, id) != 1 {
		t.Fatalf("the stand-in after the edit: %q, want %q (%d versions)", got, want, editsOf(t, id))
	}
	var note string
	db.QueryRow(`SELECT note FROM turn_notes WHERE character_id = $1`, ben).Scan(&note)
	if !strings.Contains(note, "The GM edited the stand-in turn written for "+name) || !strings.Contains(note, fmt.Sprintf("GET /api/actions/%d/edits", id)) {
		t.Errorf("the player's notice: %q", note)
	}
	path := fmt.Sprintf("/api/actions/%d/edits", id)
	c, j := pgCall(t, "GET", path, benTok, nil)
	if edits, _ := j["edits"].([]interface{}); c != 200 || len(edits) != 1 || !strings.Contains(fmt.Sprint(edits[0]), "crossbow") {
		t.Errorf("the stand-in's player reads the versions: %d %v", c, j)
	}
	for who, tok := range map[string]string{"another player": annTok, "an outsider": outsider} {
		if c, j := pgCall(t, "GET", path, tok, nil); c != 404 || j["error"] != "not_found" {
			t.Errorf("%s reads the versions: %d %v", who, c, j)
		}
	}
}

// A speech that asked another player's character a question: the question's copy of the words follows the edit, and an answer to it
// closes the speech's window.
func TestPostgresSpeechEditFollowsItsQuestion(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, _, ann, _, annTok, benTok, _ := scheduledPair(t, fmt.Sprintf("Pg Edit Question %d", testStamp()), "")
	c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "speak", "asks": "Ben", "description": "\"Ben, will you take the oars?\""})
	q, _ := j["question"].(map[string]interface{})
	qid := asInt(q["id"])
	if c != 200 || qid == 0 {
		t.Fatalf("the question: %d %v", c, j)
	}
	speech := newestOf(t, lobby, ann, "speak")
	if c, j := editWords(t, annTok, speech, map[string]interface{}{"text": "\"Ben, will you take the oars tonight?\""}); c != 200 || j["story_note"] != nil {
		t.Fatalf("the asker's edit: %d %v", c, j)
	}
	var words string
	db.QueryRow(`SELECT words FROM party_questions WHERE id = $1`, qid).Scan(&words)
	if words != "\"Ben, will you take the oars tonight?\"" {
		t.Errorf("the question's words after the edit: %q", words)
	}
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "speak", "answers": qid, "description": "\"Aye, until moonrise.\""}); c != 200 {
		t.Fatalf("the answer: %d %v", c, j)
	}
	if c, j := editWords(t, annTok, speech, map[string]interface{}{"text": "\"Ben, will you row?\""}); c != 409 || j["error"] != "edit_window_closed" || !strings.Contains(fmt.Sprint(j["message"]), "answered") {
		t.Errorf("an edit after the answer: %d %v", c, j)
	}
	if editsOf(t, speech) != 1 {
		t.Errorf("versions kept: %d, want 1", editsOf(t, speech))
	}
}

// TestNoOtherActionWordsEditor: editing a record's words after it is written, and keeping its versions, is the edit route's alone
// (editableWords decides, handleActionEdit writes): no other code changes actions.description or edited_at, or writes action_edits.
func TestNoOtherActionWordsEditor(t *testing.T) {
	writer := regexp.MustCompile("(?is)UPDATE\\s+actions\\b[^;`]{0,200}?\\bSET\\b[^;`]{0,400}?\\b(description|edited_at)\\s*=|INSERT\\s+INTO\\s+action_edits\\b")
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "action_edits_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		if m := writer.FindIndex(b); m != nil {
			t.Errorf("%s:%d edits a record's words itself: use the edit route's owner (editableWords, action_edits_2024.go)", f, strings.Count(string(b[:m[0]]), "\n")+1)
		}
	}
}
