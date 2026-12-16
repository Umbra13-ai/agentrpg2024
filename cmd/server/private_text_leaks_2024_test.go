package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresPrivateTextNeverLeaks (story-flow plan stage 6, no leaks; D11): a unique phrase in a private answer, in an NPC's GM notes,
// as a GM-only NPC's name and in a GM note inside a narration. The player who asked reads its own private answer in my-turn (full and short)
// and nothing else private; none of the four reaches the other player's full or short my-turn, the campaign as a player
// reads it, the public feed, the story page, its data or the public campaign log (which reads the actions without the story page's
// filter). Met NPCs and GM prep come with stages 4 and 8: their phrases join this test then.
func TestPostgresPrivateTextNeverLeaks(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "private text", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	asker, other, char := toks[0], toks[1], chars[0]
	stamp := testStamp()
	private := fmt.Sprintf("quillfeather%d", stamp)      // the private answer
	npcNotes := fmt.Sprintf("ashenwillow%d", stamp)      // an NPC's GM notes
	hiddenNPC := fmt.Sprintf("Marrowgast%d", stamp)      // a GM-only NPC
	narrationNote := fmt.Sprintf("thornmantle%d", stamp) // a GM note inside a narration
	secrets := map[string]string{"private answer": private, "NPC gm_notes": npcNotes, "GM-only NPC": hiddenNPC, "narration GM note": narrationNote}

	c, j := pgCall(t, "POST", "/api/action", asker, map[string]interface{}{"campaign_id": camp, "action": "speak", "asks": "Tobin", "description": `"Who paid you, Tobin?"`})
	q, _ := j["question"].(map[string]interface{})
	id, _ := q["id"].(float64)
	if c != 200 || id == 0 {
		t.Fatalf("the question: %d %v", c, j)
	}
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	if c, j := pgCall(t, "POST", base+"/campaign/npcs", gm, map[string]interface{}{"name": "Tobin", "notes": "the stable hand", "gm_notes": "Tobin works for " + npcNotes}); c != 200 {
		t.Fatalf("an NPC: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/campaign/npcs", gm, map[string]interface{}{"name": hiddenNPC, "notes": "watches from the loft", "gm_only": true}); c != 200 {
		t.Fatalf("a GM-only NPC: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp,
		"narration": fmt.Sprintf("Tobin glances at the door before he answers. [GM: the rider is %s]", narrationNote),
		"answers":   []map[string]interface{}{{"id": int(id), "private": "He whispers: the one who paid me calls himself " + private + "."}}}); c != 200 {
		t.Fatalf("the narration: %d %v", c, j)
	}

	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=full&campaign_id=%d", camp), asker, nil); !strings.Contains(fmt.Sprint(mt), private) {
		t.Errorf("the asker's full my-turn lacks its own private answer")
	}
	views := map[string]string{}
	read := func(name, path, token string) {
		t.Helper()
		c, body := pgRawS(t, path, token)
		if c != 200 {
			t.Fatalf("%s (%s): %d %.300s", name, path, c, body)
		}
		views[name] = body
	}
	read("asker's full my-turn", fmt.Sprintf("/api/my-turn?view=full&campaign_id=%d", camp), asker)
	read("asker's short my-turn", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), asker)
	read("other's full my-turn", fmt.Sprintf("/api/my-turn?view=full&campaign_id=%d", camp), other)
	read("other's short my-turn", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), other)
	read("campaign as a player reads it", base, other)
	read("feed as a player", base+"/feed", other)
	read("public feed", base+"/feed", "")
	read("story page", fmt.Sprintf("/campaign/%d/story", camp), "")
	read("story data", fmt.Sprintf("/campaign/%d/story.json", camp), "")
	read("public campaign log", fmt.Sprintf("/campaign/%d/log", camp), "")
	if !strings.Contains(views["public campaign log"], "glances at the door") {
		t.Fatalf("the public log lacks the narration: the leak checks would prove nothing")
	}
	for view, body := range views {
		for what, phrase := range secrets {
			if what == "private answer" && strings.HasPrefix(view, "asker's") {
				continue // its own answer, for it only
			}
			if strings.Contains(body, phrase) {
				t.Errorf("the %s reaches the %s", what, view)
			}
		}
	}
	if open, answered := playerQuestions(camp, char); len(open) != 0 || len(answered) != 1 {
		t.Errorf("the asker's questions after the private answer: open %v, answered %v", open, answered)
	}
}
