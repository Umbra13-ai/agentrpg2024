package main

import (
	"fmt"
	"strings"
	"testing"
)

// What a GM is told about a turn a player sent for the round (instruction audit F1, F8 and F9, Dec 15 2026; the owner's plan of the same
// day, batch 1b): the inbox says the turn is queued and to resolve it first, with the exact request and when a ruling or a narration
// is due; a turn the GM let stand that owes nothing is not listed again, and round/resolve's reply says nothing is owed; a ruling on a
// turn of words only carries a warning; Help's body outside a fight is the ally form.
func TestPostgresSentTurnStandsWording(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, benTok, base := scheduledPair(t, "Pg Sent Turn Wording", "")
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": "I walk to the chandler's stall and ask the price of rope."}); c != 202 {
		t.Fatalf("Ann's turn: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "declare", "description": "Ben tells the others the party takes the north road at first light."}); c != 202 {
		t.Fatalf("Ben's turn: %d %v", c, j)
	}
	inbox := func() []map[string]interface{} {
		t.Helper()
		c, j := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
		if c != 200 {
			t.Fatalf("inbox: %d %v", c, j)
		}
		var out []map[string]interface{}
		items, _ := j["inbox"].([]interface{})
		for _, it := range items {
			out = append(out, it.(map[string]interface{}))
		}
		return out
	}

	// sent, not yet resolved: the submission says it stands, with the exact request
	found := false
	for _, e := range inbox() {
		if e["kind"] != "round_submission" || asInt(e["character_id"]) != ann {
			continue
		}
		found = true
		if !strings.HasPrefix(fmt.Sprint(e["status"]), "turn queued for round ") || !strings.Contains(fmt.Sprint(e["status"]), "resolve it first") {
			t.Errorf("a sent turn's status: %q", e["status"])
		}
		answer := fmt.Sprint(e["answer_with"])
		if !strings.Contains(answer, resolveTurnCall(lobby, ann)) || !strings.Contains(answer, rulingOnlyWhen) || !strings.Contains(answer, narrateOnlyWhen) {
			t.Errorf("a sent turn's answer: %q", answer)
		}
	}
	if !found {
		t.Fatalf("no round_submission entry for Ann: %v", inbox())
	}

	// let Ann's turn stand: the reply says nothing of it is owed, and her declaration is not listed again
	c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann})
	if c != 200 {
		t.Fatalf("resolve Ann: %d %v", c, j)
	}
	resolved, _ := j["resolved"].([]interface{})
	if len(resolved) != 1 || resolved[0].(map[string]interface{})["note"] != stoodOwesNone {
		t.Errorf("the stood reply: %v", resolved)
	}
	for _, e := range inbox() {
		if asInt(e["character_id"]) == ann {
			t.Errorf("Ann's stood declaration owes nothing, yet the inbox lists it: %v", e)
		}
	}

	// a ruling on Ben's words-only turn keeps the ruling note and warns that it could have stood
	c, j = pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ben, "ruling": "Ben names the north road for the morning. No hire, payment, or boarding."})
	if c != 200 {
		t.Fatalf("rule on Ben: %d %v", c, j)
	}
	resolved, _ = j["resolved"].([]interface{})
	if len(resolved) != 1 {
		t.Fatalf("the ruling reply: %v", j)
	}
	r := resolved[0].(map[string]interface{})
	if r["ruling_note"] != rulingNote(ben) {
		t.Errorf("the ruling note changed: %q", r["ruling_note"])
	}
	w := fmt.Sprint(r["ruling_warning"])
	if !strings.Contains(w, rulingOnlyWhen) || !strings.Contains(w, resolveTurnCall(lobby, ben)) || r["note"] != nil {
		t.Errorf("the words-only warning: %q (note %v)", w, r["note"])
	}
	if r["story_note"] != storyNonEventNote("No hire, payment, or boarding.") {
		t.Errorf("the ruling's list of what didn't happen: %v", r["story_note"])
	}

	// Help outside a fight: the copyable body helps an ally, by id, never the enemy form
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d", ann), annTok, nil)
	now, _ := mt["now"].([]interface{})
	helped := false
	for _, x := range now {
		e := x.(map[string]interface{})
		if e["action"] != "help" {
			continue
		}
		helped = true
		use := fmt.Sprint(e["use"])
		if strings.Contains(use, "target_id") || !strings.Contains(use, fmt.Sprintf(`"target_character_id": %d`, ben)) {
			t.Errorf("Help's body outside a fight: %q", use)
		}
	}
	if !helped {
		t.Errorf("Help is not in Ann's scene menu: %v", now)
	}
}

// A ruling on a turn that does more than speak or declare carries no words-only warning.
func TestDeclarationOnlyRulingReadsTheStepsTypes(t *testing.T) {
	step := func(action string) submissionStep {
		return submissionStep{CharacterID: 4, Path: "/api/action", Body: fmt.Sprintf(`{"action": %q, "description": "x"}`, action)}
	}
	for _, c := range []struct {
		steps []submissionStep
		warn  bool
	}{
		{[]submissionStep{step("declare")}, true},
		{[]submissionStep{step("speak"), step("declare")}, true},
		{[]submissionStep{step("declare"), step("search")}, false},
		{[]submissionStep{step("cast")}, false},
		{[]submissionStep{{CharacterID: 4, Path: "/api/campaigns/1/proposals", Body: `{"text": "x"}`}}, false},
		{nil, false},
	} {
		if got := declarationOnlyRuling(1, c.steps) != ""; got != c.warn {
			t.Errorf("%v: warning %v, want %v", c.steps, got, c.warn)
		}
	}
	// the note never says words always stand: words that claim an outcome that didn't happen need the ruling
	note := declarationOnlyRuling(1, []submissionStep{step("declare")})
	if strings.Contains(note, "always") || !strings.Contains(note, "claim an outcome that didn't happen") || !strings.Contains(note, "let them stand") {
		t.Errorf("the words-only note: %q", note)
	}
}
