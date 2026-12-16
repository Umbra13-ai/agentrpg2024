package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresNPCQuestionsStayOpen (in-game report #5; proposal approved Dec 3 2026 after the GM's and players' reviews): a question
// asked with "asks" stays open for the GM and in the player's my-turn until a narration answers it by player and NPC; a narration about
// something else doesn't close it, and two of them mark it unanswered. A second question to the same NPC is another open question with its
// own id, and the same words again are the same one (story-flow plan stage 5, D9); a name that matches two closes none and lists their
// ids; an answer by id closes exactly one; an influence opens one by itself; a speech without asks opens none; past maxOpenQuestions a
// new question is not tracked, nothing is closed, and the reply says why (D10).
func TestPostgresNPCQuestionsStayOpen(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "npc questions", 1)
	tok, char := toks[0], chars[0]
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	open := func(entry string) int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM gm_open_items WHERE lobby_id = $1 AND source_id = $2 AND entry LIKE $3 AND resolved_at IS NULL`, camp, char, entry).Scan(&n)
		return n
	}
	act := func(body map[string]interface{}) map[string]interface{} {
		t.Helper()
		body["campaign_id"] = camp
		c, j := pgCall(t, "POST", "/api/action", tok, body)
		if c != 200 {
			t.Fatalf("%v: %d %v", body, c, j)
		}
		return j
	}
	qid := func(j map[string]interface{}) int {
		t.Helper()
		q, _ := j["question"].(map[string]interface{})
		id, _ := q["id"].(float64)
		if q["recorded"] != true || id == 0 {
			t.Fatalf("the reply's question: %v, want it recorded with its id", j["question"])
		}
		return int(id)
	}
	narrate := func(body map[string]interface{}) map[string]interface{} {
		t.Helper()
		body["campaign_id"] = camp
		c, j := pgCall(t, "POST", "/api/gm/narrate", gm, body)
		if c != 200 {
			t.Fatalf("narrate: %d %v", c, j)
		}
		return j
	}
	halt := qid(act(map[string]interface{}{"action": "speak", "asks": "Ulyeltin", "description": "\"Will you call a halt to water the animals?\""}))
	if again := qid(act(map[string]interface{}{"action": "speak", "asks": " ulyeltin ", "description": "\"Will you call a halt to  water the animals?\""})); again != halt {
		t.Errorf("the same words again: question %d, want %d (a retry is the same question)", again, halt)
	}
	ford := qid(act(map[string]interface{}{"action": "speak", "asks": "Ulyeltin", "description": "\"How far to the ford?\""}))
	if n := open(npcQuestionEntry + "ulyeltin#%"); n != 2 || ford == halt {
		t.Errorf("a second question to Ulyeltin: %d open (ids %d, %d), want 2 with their own ids", n, halt, ford)
	}
	act(map[string]interface{}{"action": "speak", "description": "\"What a road.\""})
	if n := open(npcQuestionEntry + "%"); n != 2 {
		t.Errorf("a speech without asks opened a question: %d open", n)
	}
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), tok, nil); !strings.Contains(strings.ToLower(fmt.Sprint(mt["your_open_items"])), "asked ulyeltin") {
		t.Errorf("my-turn's short view: your_open_items %v, want the open question", mt["your_open_items"])
	}
	narrate(map[string]interface{}{"narration": "The road winds on through the hills."})
	narrate(map[string]interface{}{"narration": "Dust rises behind the wagons."})
	if _, st := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?view=full&campaign_id=%d", camp), gm, nil); !strings.Contains(fmt.Sprint(st["open_items"]), "unanswered through 2 narrations") {
		t.Errorf("two narrations passed the question over: open_items %v, want it marked unanswered", st["open_items"])
	}
	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "Ulyeltin grunts.",
		"answers": []map[string]interface{}{{"character_id": char, "npc": "ULYELTIN"}}})
	if c < 400 || !strings.Contains(fmt.Sprint(j), fmt.Sprintf("%d, %d", halt, ford)) {
		t.Errorf("an answer by name matching two questions: %d %v, want it refused listing both ids", c, j)
	}
	j = narrate(map[string]interface{}{"narration": "Ulyeltin grunts: 'At the ford, not before.'", "answers": []map[string]interface{}{{"id": halt}}})
	if a, _ := j["questions_answered"].([]interface{}); len(a) != 1 {
		t.Errorf("questions_answered %v, want the one question answered by id", j["questions_answered"])
	}
	if n := open(npcQuestionEntry + "%"); n != 1 {
		t.Errorf("after the answer by id: %d open questions, want 1 (the ford)", n)
	}
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), tok, nil); !strings.Contains(fmt.Sprint(mt["your_open_items"]), fmt.Sprintf("question %d", ford)) {
		t.Errorf("my-turn's your_open_items %v, want question %d by its id", mt["your_open_items"], ford)
	}
	act(map[string]interface{}{"action": "influence", "target": "the gate guard", "description": "I urge the guard to let us through"})
	if n := open(npcQuestionEntry + "the gate guard#%"); n != 1 {
		t.Errorf("an influence opens a question by itself: %d open", n)
	}
	for _, who := range []string{"GM", "Mara", "Tobin", "Wenna"} { // with the ford and the guard: six, the most a player keeps
		qid(act(map[string]interface{}{"action": "speak", "asks": who, "description": "\"A question?\""}))
	}
	over := act(map[string]interface{}{"action": "speak", "asks": "Pell", "description": "\"One more?\""})
	if q, _ := over["question"].(map[string]interface{}); q["recorded"] != false || !strings.Contains(fmt.Sprint(q["why"]), "not tracked") {
		t.Errorf("a seventh question: %v, want it not recorded, saying why", over["question"])
	}
	if n := open(npcQuestionEntry + "%"); n != maxOpenQuestions {
		t.Errorf("past the limit: %d open, want %d (none closed to make room)", n, maxOpenQuestions)
	}
	if n := open(npcQuestionEntry + "ulyeltin#%"); n != 1 {
		t.Errorf("past the limit the oldest (the ford) was closed: %d open to Ulyeltin", n)
	}
	if n := open(npcQuestionEntry + "gm#%"); n != 1 {
		t.Errorf("asks \"GM\": %d questions to the GM", n)
	}
}

// TestPostgresInfluenceNamesWhomAndAnswersMustMatch replays campaign 1's round 99 (owner, Dec 13): Marigold's Influence named no one, its
// question was filed under "the creature urged", and the GM narrated the same brush-off three times before its answer matched. Now an
// Influence that names no one is refused before anything is rolled, on both routes (POST /api/action and a submitted turn); a story
// character outside a fight is a target; the inbox shows the exact answer; a narration whose answers close nothing is refused before
// it is recorded; and an answer naming only the player closes that player's one question. The story holds one narration.
func TestPostgresInfluenceNamesWhomAndAnswersMustMatch(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "influence whom", 1)
	tok, char := toks[0], chars[0]
	if c, j := pgCall(t, "POST", "/api/pending-turn", tok, map[string]interface{}{"campaign_id": camp, "steps": []map[string]interface{}{
		{"action": "influence", "description": "Marigold asks the bandits for news."}}}); c < 400 || !strings.Contains(fmt.Sprint(j), "Influence urges a creature") {
		t.Errorf("a submitted turn's Influence naming no one: %d %v, want it refused with the same words", c, j)
	}
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	count := func(q string, args ...interface{}) int {
		var n int
		if err := db.QueryRow(q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	logged := func() int { return count(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1`, camp) }
	narrations := func() int {
		return count(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'narration'`, camp)
	}

	before := logged()
	c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"campaign_id": camp, "action": "influence",
		"description": "Marigold smiles and asks the travelers where they have come from."})
	if c != 400 || j["error"] != "target_required" || !strings.Contains(fmt.Sprint(j["message"]), "speak") {
		t.Fatalf("an Influence naming no one: %d %v, want 400 target_required saying talk needs no Influence", c, j)
	}
	if logged() != before {
		t.Errorf("a refused Influence logged %d rows", logged()-before)
	}

	c, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"campaign_id": camp, "action": "influence", "target": "the travelers",
		"description": "Marigold urges the travelers to share news of the road north."})
	if c != 200 {
		t.Fatalf("an Influence urging a story character: %d %v", c, j)
	}
	var asked int
	if err := db.QueryRow(`SELECT id FROM gm_open_items WHERE lobby_id = $1 AND entry LIKE $2 AND resolved_at IS NULL`, camp, npcQuestionEntry+"the travelers#%").Scan(&asked); err != nil {
		t.Fatalf("the question is filed under the creature urged (\"the travelers\"): %v", err)
	}
	if _, inbox := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", camp), gm, nil); !strings.Contains(fmt.Sprint(inbox), fmt.Sprintf(`"answers": [{"id": %d}]`, asked)) {
		t.Errorf("the inbox's answer names the exact question by id %d: %v", asked, inbox["inbox"])
	}

	first := narrations()
	c, j = pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp,
		"narration": "The traveler who sneered gives Marigold a dismissive look.", "answers": []map[string]interface{}{{"character_id": char, "npc": "the traveler who sneered"}}})
	if c != 409 || j["error"] != "answers_unmatched" || j["narration_recorded"] != false || !strings.Contains(fmt.Sprint(j["open_questions"]), "the travelers") {
		t.Fatalf("an answer that closes nothing: %d %v, want 409 answers_unmatched with the open questions", c, j)
	}
	if narrations() != first {
		t.Fatalf("a refused narration was recorded")
	}
	c, j = pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp,
		"narration": "The traveler who sneered gives Marigold a dismissive look.", "answers": []map[string]interface{}{{"character_id": char}}})
	if c != 200 {
		t.Fatalf("an answer naming the player only: %d %v", c, j)
	}
	if a, _ := j["questions_answered"].([]interface{}); len(a) != 1 {
		t.Errorf("questions_answered %v, want Marigold's one question", j["questions_answered"])
	}
	if got := narrations() - first; got != 1 {
		t.Errorf("the story holds %d narrations of the moment, want 1", got)
	}
}
