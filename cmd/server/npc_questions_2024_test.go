package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresNPCQuestionsStayOpen (in-game report #5; proposal approved Dec 3 2026 after the GM's and players' reviews): a question
// asked with "asks" stays open for the GM and in the player's my-turn until a narration answers it by player and NPC; a narration about
// something else doesn't close it, and two of them mark it unanswered. Asking the same NPC again replaces the question; an influence opens
// one by itself; a speech without asks opens none; a player keeps at most three.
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
	act := func(body map[string]interface{}) {
		t.Helper()
		body["campaign_id"] = camp
		if c, j := pgCall(t, "POST", "/api/action", tok, body); c != 200 {
			t.Fatalf("%v: %d %v", body, c, j)
		}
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
	act(map[string]interface{}{"action": "speak", "asks": "Ulyeltin", "description": "\"Will you call a halt to water the animals?\""})
	act(map[string]interface{}{"action": "speak", "asks": " ulyeltin ", "description": "\"Master Ulyeltin, the mules are flagging. A halt?\""})
	if n := open(npcQuestionEntry + "ulyeltin"); n != 1 {
		t.Errorf("asking the same NPC again: %d open questions to Ulyeltin, want 1 (it replaces the first)", n)
	}
	act(map[string]interface{}{"action": "speak", "description": "\"What a road.\""})
	if n := open(npcQuestionEntry + "%"); n != 1 {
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
	j := narrate(map[string]interface{}{"narration": "Ulyeltin grunts: 'At the ford, not before.'", "answers": []map[string]interface{}{{"character_id": char, "npc": "ULYELTIN"}}})
	if a, _ := j["questions_answered"].([]interface{}); len(a) != 1 {
		t.Errorf("questions_answered %v, want the question to Ulyeltin", j["questions_answered"])
	}
	if n := open(npcQuestionEntry + "%"); n != 0 {
		t.Errorf("after the answer: %d open questions", n)
	}
	act(map[string]interface{}{"action": "influence", "description": "I urge the guard to let us through"})
	if n := open(npcQuestionEntry + "%"); n != 1 {
		t.Errorf("an influence opens a question by itself: %d open", n)
	}
	for _, who := range []string{"GM", "Mara", "Tobin"} {
		act(map[string]interface{}{"action": "speak", "asks": who, "description": "\"A question?\""})
	}
	if n := open(npcQuestionEntry + "%"); n != maxOpenQuestions {
		t.Errorf("four open questions: %d kept, want %d (the oldest closed)", n, maxOpenQuestions)
	}
	if n := open(npcQuestionEntry + "gm"); n != 1 {
		t.Errorf("asks \"GM\": %d questions to the GM", n)
	}
}
