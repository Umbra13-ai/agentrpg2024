package main

import (
	"strings"
	"testing"
)

// Owner, Dec 13 (campaign 1, round 103): a stand-in's narration ended "OOC: Marigold kept Carlon company and watched his comfort; no resources
// spent.", and the story page showed it as part of the tale. The out-of-character part goes to the party chat; the story keeps the story.
func TestSplitOutOfCharacter(t *testing.T) {
	for _, c := range []struct{ in, story, ooc string }{
		{"Marigold plays a soft tune. OOC: Marigold kept Carlon company; no resources spent.", "Marigold plays a soft tune.", "Marigold kept Carlon company; no resources spent."},
		{"The night passes.\n\nOOC: Bram took second watch and ate 1 Ration.\n\nAt dawn the wagons roll.", "The night passes.\n\nAt dawn the wagons roll.", "Bram took second watch and ate 1 Ration."},
		{"Rosalind keeps watch. (OOC: she spends nothing.)", "Rosalind keeps watch.", "she spends nothing."},
		{"[GM stand-in] Odalys rides at the rear. [ooc: took the stand-in default]", "[GM stand-in] Odalys rides at the rear.", "took the stand-in default"},
		{"The goose honks at the Woocs: nothing here is out of character.", "The goose honks at the Woocs: nothing here is out of character.", ""},
		{"OOC: only a note.", "", "only a note."},
	} {
		story, ooc := splitOutOfCharacter(c.in)
		if story != c.story || strings.Join(ooc, " | ") != c.ooc {
			t.Errorf("splitOutOfCharacter(%q) = %q, %q; want %q, %q", c.in, story, ooc, c.story, c.ooc)
		}
	}
}

func TestPostgresNarrationKeepsOutOfCharacterOffTheStory(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "ooc", 1)
	chat := func() (n int, last string) {
		db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(message) FILTER (WHERE id = (SELECT MAX(id) FROM campaign_messages WHERE lobby_id = $1)), '')
			FROM campaign_messages WHERE lobby_id = $1`, camp).Scan(&n, &last)
		return
	}
	stories := func() (n int, last string) {
		db.QueryRow(`SELECT COUNT(*), COALESCE((SELECT description FROM actions WHERE lobby_id = $1 AND action_type = 'narration' ORDER BY id DESC LIMIT 1), '')
			FROM actions WHERE lobby_id = $1 AND action_type = 'narration'`, camp).Scan(&n, &last)
		return
	}
	chats, _ := chat()
	told, _ := stories()
	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp,
		"narration":  "[GM stand-in] Marigold plays a soft tune beside the wagon. OOC: Marigold kept Carlon company; no resources spent.",
		"table_note": "Back at 8 PM ET."})
	n, story := stories()
	m, note := chat()
	if c != 200 || n != told+1 || story != "[GM stand-in] Marigold plays a soft tune beside the wagon." {
		t.Fatalf("narrate: %d %v; story %q (%d narrations, were %d)", c, j, story, n, told)
	}
	if m != chats+1 || note != "Marigold kept Carlon company; no resources spent. Back at 8 PM ET." || j["table_note_posted"] != true {
		t.Errorf("the party chat: %d messages (were %d), last %q; reply %v", m, chats, note, j)
	}
	// all out of character: refused, nothing recorded anywhere
	c, j = pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "OOC: back at 8 PM ET."})
	if n2, _ := stories(); c != 400 || j["error"] != "narration_required" || n2 != n {
		t.Errorf("an all-OOC narration: %d %v (%d narrations, were %d)", c, j, n2, n)
	}
	if m2, _ := chat(); m2 != m {
		t.Errorf("a refused narration posted to the chat: %d messages, were %d", m2, m)
	}
}
