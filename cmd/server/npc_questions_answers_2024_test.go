package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresQuestionsAreNeverLost (story-flow plan stage 5, owner Dec 13: D9, D10, D11): two questions to Nessa and a retry, then
// questions to two others, are all listed, in my-turn and in every action reply; the retry keeps the question's id and its age;
// answering only the second by id leaves the first with its words and its age; the answered one names the narration that answered
// it; a private answer reaches only the player who asked, never the log or another player; a private answer too long is refused before
// the narration is recorded; a name that matches two questions closes neither.
func TestPostgresQuestionsAreNeverLost(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "questions never lost", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	tok, char, other := toks[0], chars[0], toks[1]
	act := func(body map[string]interface{}) map[string]interface{} {
		t.Helper()
		body["campaign_id"] = camp
		c, j := pgCall(t, "POST", "/api/action", tok, body)
		if c != 200 {
			t.Fatalf("%v: %d %v", body, c, j)
		}
		return j
	}
	ask := func(who, words string) (int, map[string]interface{}) {
		t.Helper()
		j := act(map[string]interface{}{"action": "speak", "asks": who, "description": words})
		q, _ := j["question"].(map[string]interface{})
		id, _ := q["id"].(float64)
		if q["recorded"] != true || id == 0 {
			t.Fatalf("asking %s: the reply's question %v, want it recorded with its id", who, j["question"])
		}
		return int(id), j
	}
	asked := func(id int) (string, time.Time) {
		t.Helper()
		var title string
		var at time.Time
		if err := db.QueryRow(`SELECT title, created_at FROM gm_open_items WHERE id = $1`, id).Scan(&title, &at); err != nil {
			t.Fatalf("question %d: %v", id, err)
		}
		return title, at
	}
	rightNow := func(token string) map[string]interface{} {
		t.Helper()
		_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=full&campaign_id=%d", camp), token, nil)
		rn, _ := mt["right_now"].(map[string]interface{})
		return rn
	}

	ford, _ := ask("Nessa", `"Where is the ford?"`)
	fordTitle, fordAt := asked(ford)
	if again, _ := ask("NESSA", `"Where is the  ford?"`); again != ford {
		t.Errorf("the same words again: question %d, want %d", again, ford)
	}
	if _, at := asked(ford); !at.Equal(fordAt) {
		t.Errorf("asking again renewed the question's age: %v, want %v", at, fordAt)
	}
	ruler, reply := ask("Nessa", `"Who rules this town?"`)
	if s := fmt.Sprint(reply["your_open_questions"]); !strings.Contains(s, fmt.Sprintf("question %d", ford)) || !strings.Contains(s, fmt.Sprintf("question %d", ruler)) {
		t.Errorf("the action reply's your_open_questions %v, want questions %d and %d", reply["your_open_questions"], ford, ruler)
	}
	tobin, _ := ask("Tobin", `"Have you seen a red-cloaked rider?"`)
	toGM, _ := ask("GM", `"Is the moon up tonight?"`)
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), tok, nil)
	for _, id := range []int{ford, ruler, tobin, toGM} {
		if !strings.Contains(fmt.Sprint(mt["your_open_items"]), fmt.Sprintf("question %d", id)) {
			t.Errorf("my-turn's your_open_items %v, want question %d", mt["your_open_items"], id)
		}
	}

	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "Nessa shrugs.",
		"answers": []map[string]interface{}{{"character_id": char, "npc": "Nessa"}}})
	if c < 400 || !strings.Contains(fmt.Sprint(j), fmt.Sprintf("%d, %d", ford, ruler)) {
		t.Errorf("a name matching two questions: %d %v, want it refused listing both", c, j)
	}
	c, j = pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "Nessa answers: 'The Baron, for now.'",
		"answers": []map[string]interface{}{{"id": ruler}}})
	if c != 200 {
		t.Fatalf("answering question %d: %d %v", ruler, c, j)
	}
	answeredBy, ok := newestNarration(camp)
	if !ok {
		t.Fatal("no narration recorded")
	}
	if title, at := asked(ford); title != fordTitle || !at.Equal(fordAt) {
		t.Errorf("after answering only the second, the first: %q at %v, want %q at %v", title, at, fordTitle, fordAt)
	}
	if s := fmt.Sprint(rightNow(tok)["your_answers"]); !strings.Contains(s, fmt.Sprintf("question %d", ruler)) || !strings.Contains(s, fmt.Sprintf("story entry %d", answeredBy.ID)) {
		t.Errorf("right_now's your_answers %q, want question %d answered in story entry %d", s, ruler, answeredBy.ID)
	}

	secret := "Tobin leans close: the rider paid him in black coins."
	before, _ := readActions(actionFilter{lobby: camp, onlyType: actionNarration})
	c, j = pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The common room hums.",
		"answers": []map[string]interface{}{{"id": tobin, "private": strings.Repeat("x", privateAnswerMax+1)}}})
	if after, _ := readActions(actionFilter{lobby: camp, onlyType: actionNarration}); c < 400 || len(after) != len(before) {
		t.Errorf("a private answer over %d characters: %d %v with %d narrations (was %d), want it refused before anything is recorded", privateAnswerMax, c, j, len(after), len(before))
	}
	c, j = pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The common room hums.",
		"answers": []map[string]interface{}{{"id": tobin, "private": secret}}})
	if c != 200 {
		t.Fatalf("a private answer: %d %v", c, j)
	}
	if s := fmt.Sprint(rightNow(tok)["your_answers"]); !strings.Contains(s, secret) || !strings.Contains(s, "for you only") {
		t.Errorf("the asker's your_answers %q, want the private answer", s)
	}
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=full&campaign_id=%d", camp), other, nil); strings.Contains(fmt.Sprint(mt), "black coins") {
		t.Error("another player's my-turn shows the private answer")
	}
	var leaked int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND (description LIKE '%black coins%' OR result LIKE '%black coins%')`, camp).Scan(&leaked)
	if leaked != 0 {
		t.Errorf("the private answer is in %d log records, want none", leaked)
	}
	if open, _ := playerQuestions(camp, char); !strings.Contains(fmt.Sprint(open), fmt.Sprintf("question %d", ford)) {
		t.Errorf("open questions %v, want question %d still open", open, ford)
	}
}

// TestPostgresMissedQuestionFlag (story-flow plan stage 5): a speech that asked something without "asks" can be flagged once as a
// question: it opens with the post's words and age, linked to the post; a second flag of the same post is refused, as is another
// player's post, a narration, a post id that doesn't exist, and a flag that names no one. Each refusal changes nothing.
func TestPostgresMissedQuestionFlag(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "missed question flag", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	tok, char, otherTok, otherChar := toks[0], chars[0], toks[1], chars[1]
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"campaign_id": camp, "action": "speak", "description": `"Is the bridge safe to cross, ferryman?"`}); c != 200 {
		t.Fatalf("speak: %d %v", c, j)
	}
	posts, err := readActions(actionFilter{lobby: camp, character: char, newestFirst: true, limit: 1})
	if err != nil || len(posts) != 1 {
		t.Fatalf("the speech: %v %v", posts, err)
	}
	post := posts[0]
	pgCall(t, "POST", "/api/action", otherTok, map[string]interface{}{"campaign_id": camp, "action": "speak", "description": `"Anyone hungry?"`})
	theirs, _ := readActions(actionFilter{lobby: camp, character: otherChar, newestFirst: true, limit: 1})
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The river runs high."})
	narration, _ := newestNarration(camp)
	open := func() int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM gm_open_items WHERE lobby_id = $1 AND entry LIKE $2`, camp, npcQuestionEntry+"%").Scan(&n)
		return n
	}
	flag := func(token string, charID int, body map[string]interface{}) (int, map[string]interface{}) {
		t.Helper()
		return pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/questions/missed", charID), token, body)
	}
	for _, bad := range []struct {
		name  string
		token string
		char  int
		body  map[string]interface{}
		code  int
	}{
		{"no one named", tok, char, map[string]interface{}{"action_id": post.ID}, 400},
		{"no post named", tok, char, map[string]interface{}{"asks": "the ferryman"}, 400},
		{"a post that doesn't exist", tok, char, map[string]interface{}{"action_id": 999999999, "asks": "the ferryman"}, 404},
		{"another player's post", tok, char, map[string]interface{}{"action_id": theirs[0].ID, "asks": "the ferryman"}, 404},
		{"a narration", tok, char, map[string]interface{}{"action_id": narration.ID, "asks": "the ferryman"}, 404},
		{"someone else's character", otherTok, char, map[string]interface{}{"action_id": post.ID, "asks": "the ferryman"}, 403},
	} {
		if c, j := flag(bad.token, bad.char, bad.body); c != bad.code || open() != 0 {
			t.Errorf("%s: %d %v with %d questions, want %d and none", bad.name, c, j, open(), bad.code)
		}
	}
	c, j := flag(tok, char, map[string]interface{}{"action_id": post.ID, "asks": "the ferryman"})
	q, _ := j["question"].(map[string]interface{})
	id, _ := q["id"].(float64)
	if c != 200 || id == 0 {
		t.Fatalf("flagging the post: %d %v", c, j)
	}
	var title string
	var at time.Time
	var linked int
	db.QueryRow(`SELECT title, created_at, COALESCE(action_id, 0) FROM gm_open_items WHERE id = $1`, int(id)).Scan(&title, &at, &linked)
	if !strings.Contains(title, "Is the bridge safe") || linked != post.ID || at.Sub(post.At).Abs() > time.Second {
		t.Errorf("the flagged question: %q, linked to %d, asked at %v; want the post's words, post %d, its time %v", title, linked, at, post.ID, post.At)
	}
	if c, j := flag(tok, char, map[string]interface{}{"action_id": post.ID, "asks": "the ferryman"}); c != 409 || j["error"] != "question_already_tracked" || open() != 1 {
		t.Errorf("flagging the same post again: %d %v with %d questions, want 409 question_already_tracked and one", c, j, open())
	}
	db.Exec(`UPDATE gm_open_items SET resolved_at = NOW(), resolved_by = 'gm: dismissed' WHERE id = $1`, int(id))
	if c, j := flag(tok, char, map[string]interface{}{"action_id": post.ID, "asks": "the ferryman"}); c != 409 || open() != 1 {
		t.Errorf("flagging a post whose question was dismissed: %d %v with %d questions, want 409 (it works once)", c, j, open())
	}
}
