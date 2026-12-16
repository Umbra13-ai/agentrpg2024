package main

import (
	"fmt"
	"strings"
	"testing"
)

// The writer is told: the GM's narrate reply when its closing prompt is left out; a player's turn when it opens with a recap, asks a
// question with no asks (D1) or runs far over the guide's length (storyTurnNote, story-flow plan stage 7), on a direct action and a
// fight's queued turn (a round submission: TestPostgresRoundSubmissionIsCheckedWhenSent). Notes only: every one of these is taken.
func TestPostgresStoryNotesTellTheWriter(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "story notes", 5) // outside a fight a player has one story action a beat: one player a case
	if c, j := pgCall(t, "POST", "/api/pending-turn", toks[0], map[string]interface{}{"campaign_id": camp, "steps": []map[string]interface{}{
		{"action": "declare", "description": "Is the bridge behind them still standing?"}}}); c >= 300 || !strings.Contains(fmt.Sprint(j), "names no one in asks") {
		t.Errorf("a queued turn's question with no asks: %d %v", c, j)
	}
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The road is quiet. What do you do?"})
	if c != 200 || !strings.Contains(fmt.Sprint(j["story_note"]), `"What do you do?"`) {
		t.Fatalf("narrate with a closing prompt: %d story_note %v", c, j["story_note"])
	}
	if _, j = pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The road is quiet. Which fork do they take?"}); j["story_note"] != nil {
		t.Errorf("a narration's own question gets no note: %v", j["story_note"])
	}
	c, j = pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"campaign_id": camp, "action": "declare",
		"description": "Day 3, a quiet road between two forks. The hero checks the map."})
	if c != 200 || j["story_note"] == nil {
		t.Errorf("a turn opening with a recap: %d story_note %v", c, j["story_note"])
	}
	for i, tc := range []struct {
		body map[string]interface{}
		want string // "" : no note
	}{
		{map[string]interface{}{"action": "speak", "description": "\"Which road is shorter?\""}, "names no one in asks"},
		{map[string]interface{}{"action": "speak", "asks": "the carter", "description": "\"Which road is shorter?\""}, ""},
		{map[string]interface{}{"action": "declare", "description": "The hero ties the mule to the post."}, ""},
		{map[string]interface{}{"action": "declare", "description": strings.Repeat("The hero walks on and looks about. ", 22)}, "words: a turn is one to three sentences, 120 words at most"},
	} {
		tc.body["campaign_id"] = camp
		c, j := pgCall(t, "POST", "/api/action", toks[i+1], tc.body)
		note := fmt.Sprint(j["story_note"])
		if c != 200 || (tc.want == "" && j["story_note"] != nil) || (tc.want != "" && !strings.Contains(note, tc.want)) {
			t.Errorf("%v: %d story_note %v, want %q", tc.body["description"], c, j["story_note"], tc.want)
		}
	}
}

// The GM's narrate reply notes a narration that mostly retells the player turns written since the narration before it (storyEchoNote,
// story-flow plan stage 7), and not one that tells the turn's result. A note only: both narrations are recorded.
func TestPostgresStoryEchoNoteTellsTheGM(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "story echo", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The road bends toward a ruined mill."})
	turn := "The hero walks to the mill door, tries the rusted latch, and calls out to whoever might be inside."
	if c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"campaign_id": camp, "action": "declare", "description": turn}); c != 200 {
		t.Fatalf("the player's turn: %d %v", c, j)
	}
	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp,
		"narration": "The hero walks to the mill door and tries the rusted latch, then calls out to whoever might be inside."})
	if c != 200 || !strings.Contains(fmt.Sprint(j["story_note"]), "repeats what the players already wrote") {
		t.Errorf("a narration retelling the turn: %d story_note %v", c, j["story_note"])
	}
	if c, j := pgCall(t, "POST", "/api/action", toks[1], map[string]interface{}{"campaign_id": camp, "action": "declare",
		"description": "The second hero pushes the door open and steps inside."}); c != 200 {
		t.Fatalf("the player's next turn: %d %v", c, j)
	}
	c, j = pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp,
		"narration": "Hinges shriek. The room beyond smells of old flour, and something small scurries behind the millstones."})
	if c != 200 || j["story_note"] != nil {
		t.Errorf("a narration telling the result: %d story_note %v", c, j["story_note"])
	}
}

// The GM's narrate reply notes a narration that lists what didn't happen (storyNonEventNote, the GM card's rule 13), beside the closing
// prompt's note, and not one that tells a single event. A note only: every narration is recorded.
func TestPostgresStoryNonEventNoteTellsTheGM(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "story non-event", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	narrate := fmt.Sprintf("/api/campaigns/%d/gm/narrate", camp)
	c, j := pgCall(t, "POST", narrate, gm, map[string]interface{}{"narration": "The rower shakes his head and goes back to his nets. No hire, payment, or boarding."})
	if note := fmt.Sprint(j["story_note"]); c != 200 || j["narration_recorded"] != true || !strings.Contains(note, `didn't happen ("No hire, payment, or boarding")`) ||
		!strings.Contains(note, "Narrate what changes") {
		t.Errorf("a narration listing what didn't happen: %d recorded %v story_note %v", c, j["narration_recorded"], j["story_note"])
	}
	c, j = pgCall(t, "POST", narrate, gm, map[string]interface{}{"narration": "The leader nods. No coin or rations change hands. What do you do?"})
	if note := fmt.Sprint(j["story_note"]); c != 200 || !strings.Contains(note, `"What do you do?"`) || !strings.Contains(note, `("No coin or rations change hands")`) {
		t.Errorf("a list and a closing prompt, both noted: %d story_note %v", c, j["story_note"])
	}
	c, j = pgCall(t, "POST", narrate, gm, map[string]interface{}{"narration": "Two silver pieces land in the hat. No one stops to ask about the crossing."})
	if c != 200 || j["narration_recorded"] != true || j["story_note"] != nil {
		t.Errorf("a single event: %d recorded %v story_note %v", c, j["narration_recorded"], j["story_note"])
	}
}

// A narration of storyEchoMinWords words or more that mostly repeats the players' turns is refused before anything is recorded (owner's
// decision, Dec 15 2026): no narration, no review and no answer is written, the reply quotes the repeated sentences and says what is
// still due, and only the count for Campaign Health is kept. Under the refusal mark it is recorded with the note; the mark is an admin
// setting (narration_repeat_refuse_pct; 101: never refuse). A short repeat is never refused (TestPostgresStoryEchoNoteTellsTheGM).
func TestPostgresNarrationThatRepeatsTurnsIsRefused(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "story repeat", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The road bends toward a ruined mill."})
	turn := "The hero walks slowly up to the mill door, tries the rusted latch twice, then knocks three times on the grey wood and calls out to whoever might be hiding inside the old building."
	if c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"campaign_id": camp, "action": "declare", "description": turn}); c != 200 {
		t.Fatalf("the player's turn: %d %v", c, j)
	}
	var turnID int
	db.QueryRow(`SELECT MAX(id) FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'declare'`, camp, chars[0]).Scan(&turnID)
	count := func(q string) int {
		t.Helper()
		var n int
		if err := db.QueryRow(q, camp).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const narrations, reviews = `SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'narration'`, `SELECT COUNT(*) FROM action_reviews WHERE lobby_id = $1`
	n0, r0 := count(narrations), count(reviews)
	retelling := map[string]interface{}{"campaign_id": camp, "reviews": []map[string]interface{}{{"action_id": turnID, "how": "resolved"}},
		"narration": "The hero walks slowly up to the mill door and tries the rusted latch twice, then knocks three times on the grey wood and calls out to whoever might be hiding inside the old building."}

	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, retelling)
	if c != 409 || j["error"] != "narration_repeats_player_turns" || j["narration_recorded"] != false || asInt(j["repeat_percent"]) < 50 {
		t.Fatalf("a narration retelling the turn: %d %v", c, j)
	}
	if rep, _ := j["repeated"].([]interface{}); len(rep) == 0 || !strings.Contains(fmt.Sprint(j["message"]), "Nothing was recorded.") ||
		!strings.Contains(fmt.Sprint(j["next_step"]), "Nothing changed. Still due: ") {
		t.Errorf("the refusal's words: %v", j)
	}
	if due, _ := j["still_due"].([]interface{}); len(due) != 1 || !strings.Contains(fmt.Sprint(due[0]), fmt.Sprintf("action %d", turnID)) {
		t.Errorf("the refusal names the turn still due: %v", j["still_due"])
	}
	if n, r := count(narrations), count(reviews); n != n0 || r != r0 {
		t.Errorf("a refused narration wrote %d narration(s) and %d review(s)", n-n0, r-r0)
	}
	if refused, noted := narrationRepeatCounts(camp); refused != 1 || noted != 0 {
		t.Errorf("the count for Campaign Health: %d refused, %d noted, want 1 and 0", refused, noted)
	}

	// what the players could not know is recorded, with no note
	c, j = pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "reviews": []map[string]interface{}{{"action_id": turnID, "how": "resolved"}},
		"narration": "Nothing answers. Then a shutter bangs overhead and a child's face ducks back out of sight."})
	if c != 200 || j["story_note"] != nil || count(narrations) != n0+1 {
		t.Fatalf("a narration telling the result: %d story_note %v", c, j["story_note"])
	}

	// the refusal mark is a setting: with it off, the same retelling is recorded with the note, and counted between the marks
	pgExec(t, `INSERT INTO admin_options (key, value) VALUES ('narration_repeat_refuse_pct', '101') ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`)
	t.Cleanup(func() { pgExec(t, `DELETE FROM admin_options WHERE key = 'narration_repeat_refuse_pct'`) })
	if c, j := pgCall(t, "POST", "/api/action", toks[1], map[string]interface{}{"campaign_id": camp, "action": "declare", "description": turn}); c != 200 {
		t.Fatalf("the second player's turn: %d %v", c, j)
	}
	delete(retelling, "reviews")
	c, j = pgCall(t, "POST", "/api/gm/narrate", gm, retelling)
	if c != 200 || !strings.Contains(fmt.Sprint(j["story_note"]), "repeats what the players already wrote") {
		t.Errorf("the retelling with the refusal off: %d story_note %v", c, j["story_note"])
	}
	if refused, noted := narrationRepeatCounts(camp); refused != 1 || noted != 1 {
		t.Errorf("the counts after a noted narration: %d refused, %d noted, want 1 and 1", refused, noted)
	}
}
