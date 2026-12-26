package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresStandInLabelAndCostNote (ticket #34): the server puts the "[GM stand-in]" label on every stand-in turn's log line, once, also
// when the GM typed it, and the request's table_note (what the turn cost) goes to the party chat, never the story. Outside a fight and
// in one; a refused stand-in posts nothing.
func TestPostgresStandInLabelAndCostNote(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, _, _, base := scheduledPair(t, fmt.Sprintf("Pg Stand-in Label %d", testStamp()), "")
	chat := func(camp int) (n int, last string) { // the stand-ins' notes in the party chat (the server posts lines of its own there too)
		if err := db.QueryRow(`SELECT COUNT(*), COALESCE((array_agg(message ORDER BY id DESC))[1], '') FROM campaign_messages
			WHERE lobby_id = $1 AND message ILIKE '%stand-in%'`, camp).Scan(&n, &last); err != nil {
			t.Fatal(err)
		}
		return
	}
	standIn := func(body map[string]interface{}) (int, map[string]interface{}) {
		return pgCall(t, "POST", base+"/round/stand-in", gm, body)
	}
	before, _ := chat(lobby)
	if c, j := standIn(map[string]interface{}{"character_id": ann, "description": "Keeps watch.", "table_note": "Ate 1 Ration."}); c != 409 {
		t.Fatalf("too early: %d %v", c, j)
	}
	if n, _ := chat(lobby); n != before {
		t.Errorf("a refused stand-in posted its note")
	}
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:56:00Z"})
	for _, x := range []struct {
		id          int
		words, note string
	}{{ann, "Keeps watch by the gate.", "Took second watch and ate 1 Ration."}, {ben, "[GM stand-in] Mends the harness.", ""}} {
		body := map[string]interface{}{"character_id": x.id, "description": x.words}
		if x.note != "" {
			body["table_note"] = x.note
		}
		n0, _ := chat(lobby)
		c, j := standIn(body)
		if c != 200 {
			t.Fatalf("stand-in: %d %v", c, j)
		}
		got := storedWords(t, newestOf(t, lobby, x.id, actionStandIn))
		if !strings.HasPrefix(got, "[GM stand-in] "+characterNameOf(x.id)) || strings.Count(got, "[GM stand-in]") != 1 || !strings.HasSuffix(got, strings.TrimPrefix(x.words, "[GM stand-in] ")) {
			t.Errorf("the stand-in's log line: %q", got)
		}
		if strings.Contains(got, "Ration") {
			t.Errorf("the note is in the story: %q", got)
		}
		n, last := chat(lobby)
		if x.note == "" {
			if n != n0 || j["table_note_posted"] != nil {
				t.Errorf("no note was sent, chat %d -> %d, reply %v", n0, n, j["table_note_posted"])
			}
		} else if n != n0+1 || !strings.HasPrefix(last, "[GM stand-in] "+characterNameOf(x.id)) || !strings.HasSuffix(last, x.note) || j["table_note_posted"] != true {
			t.Errorf("the cost note: %d -> %d, %q, reply %v", n0, n, last, j["table_note_posted"])
		}
	}

	// in a fight
	gm2, _, camp, chars, _ := pgFightWith(t, "stand-in label fight", 2)
	pgTurnTo(t, camp, chars[0])
	n0, _ := chat(camp)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/stand-in", camp), gm2, map[string]interface{}{
		"steps": []map[string]interface{}{{"action": "dodge"}}, "table_note": "Dodged; nothing spent."}); c != 200 || j["table_note_posted"] != true {
		t.Fatalf("the fight's stand-in: %d %v", c, j)
	}
	var line string
	db.QueryRow(`SELECT description FROM actions WHERE lobby_id = $1 AND action_type = $2 ORDER BY id DESC LIMIT 1`, camp, actionStandIn).Scan(&line)
	n, last := chat(camp)
	if !strings.HasPrefix(line, "[GM stand-in] ") || n != n0+1 || !strings.Contains(last, characterNameOf(chars[0])) || !strings.HasSuffix(last, "nothing spent.") {
		t.Errorf("the fight's stand-in: line %q, chat %d -> %d %q", line, n0, n, last)
	}
}

// TestStandInWordsReadBack: the GM's words are read back out of a stand-in's log record, in today's form and in the form stored before the label.
func TestStandInWordsReadBack(t *testing.T) {
	for _, rec := range []string{"Stand-in for Mira, the Bold in round 12: Keeps watch: all quiet.", standInRecord("Mira, the Bold", 12, "Keeps watch: all quiet.")} {
		if got := standInRecordPrefix.ReplaceAllString(rec, ""); got != "Keeps watch: all quiet." {
			t.Errorf("%q reads back as %q", rec, got)
		}
	}
}
