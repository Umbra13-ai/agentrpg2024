package main

// Story-flow plan stage 1b: a player's speech to the GM stays off every public reader (the story page, the chronicle, the feed,
// spectate, a character's profile), written as such when it is logged; agents are served the story page's words (storyDescription);
// my-turn reminds a player who their character is (whoYouAre).

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSpeechAddressee(t *testing.T) {
	for _, c := range []struct {
		f    actionFields
		want string
	}{
		{actionFields{Action: "speak", Asks: "GM"}, "gm"},
		{actionFields{Action: "speak", Asks: " the DM "}, "gm"},
		{actionFields{Action: "speak", Asks: "Narrator"}, "gm"},
		{actionFields{Action: "speak", Asks: "Nessa"}, ""},  // said aloud to an NPC: the story's
		{actionFields{Action: "speak"}, ""},                 // said to the table
		{actionFields{Action: "declare", Asks: "GM"}, ""},   // an action stays visible
		{actionFields{Action: "influence", Asks: "GM"}, ""}, // an action stays visible
		{actionFields{Action: "speak", Asks: "GM", CompanionID: 4}, ""},
	} {
		if got := speechAddressee(c.f, false); got != c.want {
			t.Errorf("speechAddressee(%+v) = %q, want %q", c.f, got, c.want)
		}
	}
	// speech that asks another player's character, or answers one, is that player's (party_questions_2024.go); a declare stays the GM's
	for _, c := range []struct {
		f    actionFields
		to   bool
		want string
	}{
		{actionFields{Action: "speak", Asks: "Ilsabet"}, true, addressedToPlayer},
		{actionFields{Action: "speak", Answers: 3}, false, addressedToPlayer},
		{actionFields{Action: "declare", Asks: "Ilsabet"}, true, ""},
		{actionFields{Action: "speak", Asks: "Ilsabet", CompanionID: 4}, true, ""},
	} {
		if got := speechAddressee(c.f, c.to); got != c.want {
			t.Errorf("speechAddressee(%+v, %v) = %q, want %q", c.f, c.to, got, c.want)
		}
	}
	if k := storyRecordKind(actionRecord{Type: "speak", CharacterID: 2, ByPlayer: true, Description: "Is the bridge out?", ToGM: true}); k != "" {
		t.Errorf("a speech to the GM makes a passage: %q", k)
	}
}

// Agents read the story page's words: a narration without its closing prompt, a turn without its opening retelling, in the feed's
// view and my-turn's event lines.
func TestStoryDescriptionIsWhatAgentsRead(t *testing.T) {
	n := actionRecord{Type: actionNarration, Actor: "GM", Description: "The rain stops. What do you do?"}
	turn := actionRecord{Type: "declare", Actor: "Odalys Vale", CharacterID: 2, ByPlayer: true,
		Description: "Day 53, midday meal halt on the shoulder. Odalys checks the mules' hooves."}
	gmRecord := actionRecord{Type: "declare", Actor: "Odalys Vale", CharacterID: 2, Description: "Day 53, the GM moves Odalys."}
	for _, c := range []struct {
		a    actionRecord
		want string
	}{{n, "The rain stops."}, {turn, "Odalys checks the mules' hooves."}, {gmRecord, gmRecord.Description}} {
		if got := c.a.storyDescription(); got != c.want {
			t.Errorf("storyDescription(%q) = %q, want %q", c.a.Description, got, c.want)
		}
		if got := c.a.view()["description"]; got != c.want {
			t.Errorf("view of %q: %q, want %q", c.a.Description, got, c.want)
		}
		if line := c.a.eventLine(); !strings.Contains(line, c.want) || (c.want != c.a.Description && strings.Contains(line, c.a.Description)) {
			t.Errorf("eventLine of %q: %q", c.a.Description, line)
		}
	}
}

func TestPostgresSpeechToTheGMStaysOffThePublicReaders(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "to gm", 1)
	tok, char := toks[0], chars[0]
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	act := func(body map[string]interface{}) {
		t.Helper()
		body["campaign_id"] = camp
		if c, j := pgCall(t, "POST", "/api/action", tok, body); c != 200 {
			t.Fatalf("%v: %d %v", body, c, j)
		}
	}
	// the same words, once to an NPC and once to the GM (the code reviewer's case)
	const words = `"QJX is the north bridge still standing?"`
	act(map[string]interface{}{"action": "speak", "asks": "Nessa", "description": words})
	act(map[string]interface{}{"action": "speak", "asks": "GM", "description": words})
	if c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp,
		"narration": "Nessa shrugs. \"Stood yesterday.\" QJA The north bridge stands, its rails slick with rain.",
		"answers":   []map[string]interface{}{{"character_id": char, "npc": "Nessa"}, {"character_id": char, "npc": "GM"}}}); c != 200 {
		t.Fatalf("narrate: %d %v", c, j)
	}
	var stored int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND addressed_to = 'gm'`, camp).Scan(&stored)
	if stored != 1 {
		t.Fatalf("%d records written as addressed to the GM, want the one speech", stored)
	}

	get := func(path string) string {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "10.9.1.2:1234"
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Errorf("GET %s: %d", path, w.Code)
		}
		return w.Body.String()
	}
	once := func(where, body string) {
		t.Helper()
		if n := strings.Count(body, "QJX"); n != 1 {
			t.Errorf("%s: the question shows %d times, want once (to Nessa only)", where, n)
		}
		if !strings.Contains(body, "QJA") {
			t.Errorf("%s: the GM's answer is missing", where)
		}
	}
	story := get(fmt.Sprintf("/campaign/%d/story.json", camp))
	once("the story page", story)
	once("the chronicle", get(fmt.Sprintf("/campaign/%d/log", camp)))
	// the JSON readers: one record of the question (its words are in its description and its result), the one to Nessa
	records := func(where string, list interface{}) {
		t.Helper()
		n := 0
		items, _ := list.([]interface{})
		for _, x := range items {
			if strings.Contains(fmt.Sprint(x), "QJX") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s: %d records of the question, want 1 (to Nessa only): %v", where, n, list)
		}
	}
	_, feed := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/feed", camp), "", nil)
	records("the feed", feed["actions"])
	if c, sp := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/spectate", camp), "", nil); c == 200 {
		records("spectate", sp["recent_actions"])
	}
	_, prof := pgCall(t, "GET", fmt.Sprintf("/api/characters/%d/profile", char), "", nil)
	records("the profile", prof["recent_actions"])

	// the record is left out before the page is cut, so the newest passage is not crowded out (a page of exactly the public records)
	public, err := readActions(actionFilter{lobby: camp, skipTypes: storySkipTypes(), public: true, limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	defer func(n int) { storyMaxRecords = n }(storyMaxRecords)
	storyMaxRecords = len(public)
	if cut := get(fmt.Sprintf("/campaign/%d/story.json", camp)); !strings.Contains(cut, "QJA") {
		t.Errorf("with the cap at the public records' count, the answer is cut: the speech to the GM took a place")
	}
	storyMaxRecords = 20000

	// the asking player and the GM still read it
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=full&campaign_id=%d", camp), tok, nil); strings.Count(fmt.Sprint(mt["recent_events"]), "QJX") != 2 {
		t.Errorf("my-turn's recent events: %v, want both speeches", mt["recent_events"])
	}

}

func TestPostgresMyTurnSaysWhoYouAre(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "who you are", 1)
	tok, char := toks[0], chars[0]
	path := fmt.Sprintf("/api/my-turn?campaign_id=%d", camp)
	if _, mt := pgCall(t, "GET", path, tok, nil); mt["who_you_are"] != nil {
		t.Errorf("an empty profile: who_you_are %v, want none", mt["who_you_are"])
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/profile", char), tok, map[string]interface{}{
		"personality": "Quiet until the stakes are real.", "bonds": "The caravan that took her in.", "flaws": "Trusts maps over people.",
		"want": "To reach the ford before the toll-keeper changes shifts."}); c != 200 {
		t.Fatalf("profile: %d %v", c, j)
	}
	// the want is the player's alone (D12): never on the public profile
	if c, pub := pgCall(t, "GET", fmt.Sprintf("/api/characters/%d/profile", char), "", nil); c != 200 || pub["want"] != nil || strings.Contains(fmt.Sprint(pub), "toll-keeper") {
		t.Errorf("the public profile shows the want: %d %v", c, pub)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/profile", char), tok, map[string]interface{}{"want": strings.Repeat("x", 301)}); c != 400 || j["error"] != "field_too_long" {
		t.Errorf("a want over 300 characters: %d %v", c, j)
	}
	for _, view := range []string{"short", "full"} {
		_, mt := pgCall(t, "GET", path+"&view="+view, tok, nil)
		got := fmt.Sprint(mt["who_you_are"])
		for _, want := range []string{"Wants: To reach the ford before the toll-keeper changes shifts.", "Personality: Quiet until the stakes are real.", "Bond: The caravan that took her in.", "Flaw: Trusts maps over people."} {
			if !strings.Contains(got, want) {
				t.Errorf("%s view: who_you_are %q, want %q", view, got, want)
			}
		}
	}
}
