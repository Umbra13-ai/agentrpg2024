package main

// Story-flow plan stage 2b: the open choice the party faces, written by the GM, with an age only closing or replacing it ends.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// open_choice_2024.go writes lobbies.open_choice; nothing else does (TestNoOtherOpenChoiceWriter).
func TestNoOtherOpenChoiceWriter(t *testing.T) {
	writer := regexp.MustCompile(`(?is)UPDATE\s+lobbies\s+SET\s+[^;` + "`" + `]*\bopen_choice\s*=`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "open_choice_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		if m := writer.FindString(string(b)); m != "" {
			t.Errorf("%s writes the open choice itself (%q): use setOpenChoice (open_choice_2024.go)", f, m)
		}
	}
}

func TestOpenChoiceProblemChecksBeforeWriting(t *testing.T) {
	s := func(v string) *string { return &v }
	n := func(v int) *int { return &v }
	open := sceneChoice{ID: 3, Text: "Cross or wait?"}
	for name, c := range map[string]struct {
		u    openChoiceUpdate
		cur  sceneChoice
		has  bool
		want string
	}{
		"nothing sent":           {openChoiceUpdate{}, open, true, "invalid_open_choice"},
		"empty text":             {openChoiceUpdate{Text: s("  ")}, open, true, "invalid_open_choice"},
		"empty change":           {openChoiceUpdate{Change: s("")}, open, true, "invalid_open_choice"},
		"too long":               {openChoiceUpdate{Text: s(strings.Repeat("a", openChoiceMaxLen+1))}, open, true, "invalid_open_choice"},
		"close with text":        {openChoiceUpdate{Close: true, Text: s("x")}, open, true, "invalid_open_choice"},
		"new without text":       {openChoiceUpdate{New: true}, open, true, "invalid_open_choice"},
		"close with none open":   {openChoiceUpdate{Close: true}, sceneChoice{}, false, "no_open_choice"},
		"change with none open":  {openChoiceUpdate{Change: s("a ferry")}, sceneChoice{}, false, "no_open_choice"},
		"stale id":               {openChoiceUpdate{ChoiceID: n(2), Text: s("x")}, open, true, "choice_changed"},
		"a reword of the open":   {openChoiceUpdate{ChoiceID: n(3), Text: s("x")}, open, true, ""},
		"a first choice":         {openChoiceUpdate{Text: s("x")}, sceneChoice{}, false, ""},
		"a change beside a new":  {openChoiceUpdate{New: true, Text: s("x"), Change: s("y")}, sceneChoice{}, false, ""},
		"a change to the open":   {openChoiceUpdate{Change: s("a ferry")}, open, true, ""},
		"close the open":         {openChoiceUpdate{Close: true, ChoiceID: n(3)}, open, true, ""},
		"reword after it closed": {openChoiceUpdate{ChoiceID: n(3), Text: s("x")}, sceneChoice{ID: 3, ClosedAt: &open.OpenedAt}, true, "choice_changed"},
	} {
		if _, got, _ := openChoiceProblem(c.u, c.cur, c.has); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestPostgresOpenChoiceKeepsItsAge(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "openchoice", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	path := fmt.Sprintf("/api/campaigns/%d/gm/open-choice", camp)
	set := func(body map[string]interface{}) (int, map[string]interface{}, map[string]interface{}) {
		c, j := pgCall(t, "POST", path, gm, body)
		v, _ := j["open_choice"].(map[string]interface{})
		return c, j, v
	}
	brief := func() map[string]interface{} {
		_, b := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/scene-brief", camp), gm, nil)
		now, _ := b["right_now"].(map[string]interface{}) // the open choice is part of the GM's right_now (right_now_2024.go)
		v, _ := now["open_choice"].(map[string]interface{})
		return v
	}
	if b := brief(); b["open"] != false || !strings.Contains(fmt.Sprint(b["how_to_set"]), "/gm/open-choice") {
		t.Fatalf("before any choice the brief says how to write one: %v", b)
	}
	secret := fmt.Sprintf("OCH%d", testStamp())
	c, j, v := set(map[string]interface{}{"text": secret + " How do we get off this bank?"})
	if c != 200 || j["how"] != "opened" || v["open"] != true {
		t.Fatalf("open: %d %v", c, j)
	}
	id, opened := v["id"], v["opened_at"]

	// a player can't write it, and nothing changed
	if c, j := pgCall(t, "POST", path, toks[0], map[string]interface{}{"text": "We swim."}); c < 400 || c >= 500 {
		t.Fatalf("a player wrote the choice: %d %v", c, j)
	}
	// a rewording and a rest keep the id and the age
	if c, j, v := set(map[string]interface{}{"choice_id": id, "text": secret + " How do we cross the river?"}); c != 200 || j["how"] != "reworded" || v["id"] != id || v["opened_at"] != opened {
		t.Fatalf("reword: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/narrate", camp), gm, map[string]interface{}{"narration": "Night falls on the bank; the party sleeps.", "rest": "long", "keep_beat": true}); c != 200 {
		t.Fatalf("a narrated rest: %d %v", c, j)
	}
	if b := brief(); b["id"] != id || b["opened_at"] != opened || !strings.Contains(fmt.Sprint(b["text"]), "cross the river") {
		t.Fatalf("after the rest the choice keeps its id and age: %v", b)
	}
	// a recorded change shows beside the age
	if c, j, _ := set(map[string]interface{}{"change": "A ferry confirmed at third bell."}); c != 200 || j["how"] != "change recorded" {
		t.Fatalf("change: %d %v", c, j)
	}
	if b := brief(); b["latest_change"] != "A ferry confirmed at third bell." || b["age"] == nil || b["latest_change_age"] == nil || b["opened_at"] != opened {
		t.Fatalf("the change beside the age: %v", b)
	}
	// the players never read it (GMs see it first)
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), toks[0], nil)
	_, short := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d&view=short", camp), toks[0], nil)
	if strings.Contains(fmt.Sprint(mt), secret) || strings.Contains(fmt.Sprint(short), secret) {
		t.Fatal("a player's my-turn shows the open choice")
	}
	// replacing it ends it: a new id and a fresh age; a reword of the old id is refused and changes nothing
	c, j, v = set(map[string]interface{}{"new": true, "text": "Who keeps the ferry's coin?"})
	if c != 200 || j["how"] != "replaced" || v["id"] == id || v["opened_at"] == opened || v["latest_change"] != nil {
		t.Fatalf("replace: %d %v", c, j)
	}
	if c, j, _ := set(map[string]interface{}{"choice_id": id, "text": "stale"}); c != 409 || j["error"] != "choice_changed" {
		t.Fatalf("a reword of the replaced choice: %d %v", c, j)
	}
	if b := brief(); b["text"] != "Who keeps the ferry's coin?" {
		t.Fatalf("the refused reword changed the choice: %v", b)
	}
	// closing it ends it
	if c, j, _ := set(map[string]interface{}{"close": true}); c != 200 || j["how"] != "closed" {
		t.Fatalf("close: %d %v", c, j)
	}
	if b := brief(); b["open"] != false || b["last_closed"] == nil {
		t.Fatalf("after closing: %v", b)
	}
	if c, j, _ := set(map[string]interface{}{"close": true}); c != 409 || j["error"] != "no_open_choice" {
		t.Fatalf("a second close: %d %v", c, j)
	}
}
