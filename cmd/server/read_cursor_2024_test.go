package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseCursor(t *testing.T) {
	for in, want := range map[string]readCursor{"12-3": {12, 3}, "12": {12, 0}, " 7-0 ": {7, 0}} {
		if got, ok := parseCursor(in); !ok || got != want {
			t.Errorf("%q: %v %v", in, got, ok)
		}
	}
	for _, bad := range []string{"", "x", "1-x", "-1", "1--2"} {
		if _, ok := parseCursor(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

// Step 4 (read_cursor_2024.go): the cursor is kept only when sent back, since=last uses it, a reply says what it covers; view=context
// adds the sheet and the food; the GM queue groups the inbox and marks what is newer than the GM's cursor.
func TestPostgresReadCursor(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "cursor", 1)
	t.Cleanup(func() { db.Exec(`DELETE FROM read_cursors WHERE lobby_id = $1`, camp) })
	kept := func(seat int) (string, bool) {
		var a, c int
		err := db.QueryRow(`SELECT action_id, chat_id FROM read_cursors WHERE lobby_id = $1 AND character_id = $2`, camp, seat).Scan(&a, &c)
		return fmt.Sprintf("%d-%d", a, c), err == nil
	}

	// a short read carries the cursor and keeps nothing; since=last with nothing kept says so
	_, j := pgCall(t, "GET", "/api/my-turn?view=short", toks[0], nil)
	c1, _ := j["cursor"].(string)
	if _, ok := parseCursor(c1); !ok || fmt.Sprint(j["covers"]) == "" || j["cursor_note"] == nil {
		t.Fatalf("short view: cursor %v covers %v", j["cursor"], j["covers"])
	}
	if _, ok := kept(chars[0]); ok {
		t.Errorf("a cursor sent is kept before it came back")
	}
	if _, j = pgCall(t, "GET", "/api/my-turn?since=last", toks[0], nil); j["view"] != "short" || !strings.Contains(fmt.Sprint(j["cursor_problem"]), "haven't sent a cursor back") {
		t.Errorf("since=last with nothing kept: %v %v", j["view"], j["cursor_problem"])
	}

	// something new; since=<cursor> shows only it and keeps the cursor
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The lanterns gutter as the wind turns cold."})
	_, j = pgCall(t, "GET", "/api/my-turn?since="+c1, toks[0], nil)
	scene, _ := j["scene"].(map[string]interface{})
	events, _ := scene["since_your_last_action"].([]interface{})
	cur, _ := parseCursor(c1)
	for _, e := range events {
		if id, _ := e.(map[string]interface{})["id"].(float64); int(id) <= cur.Action {
			t.Errorf("an event at or before the cursor %s: %v", c1, e)
		}
	}
	if !strings.Contains(fmt.Sprint(scene), "lanterns gutter") {
		t.Errorf("the new narration is missing: %v", scene)
	}
	if got, ok := kept(chars[0]); !ok || got != c1 {
		t.Errorf("kept %q %v, want %s", got, ok, c1)
	}
	if cov := fmt.Sprint(j["covers"]); !strings.Contains(cov, "the cursor you sent ("+c1+")") {
		t.Errorf("covers: %s", cov)
	}
	c2, _ := j["cursor"].(string)
	if c2 == c1 {
		t.Errorf("the cursor didn't move after a narration: %s", c2)
	}

	// an older cursor never moves the kept one back; since=last uses the kept one
	pgCall(t, "GET", "/api/my-turn?since=0-0", toks[0], nil)
	if got, _ := kept(chars[0]); got != c1 {
		t.Errorf("an older cursor moved it back: %s", got)
	}
	if _, j = pgCall(t, "GET", "/api/my-turn?since=last", toks[0], nil); !strings.Contains(fmt.Sprint(j["covers"]), "last cursor you sent back ("+c1+")") {
		t.Errorf("since=last: %v", j["covers"])
	}
	if _, j = pgCall(t, "GET", "/api/my-turn?since=nonsense", toks[0], nil); !strings.Contains(fmt.Sprint(j["cursor_problem"]), "isn't a cursor") {
		t.Errorf("a bad cursor: %v", j["cursor_problem"])
	}

	// no since: the full view, as before
	if _, j = pgCall(t, "GET", "/api/my-turn", toks[0], nil); j["cursor"] != nil || j["view"] != nil {
		t.Errorf("the full view changed: cursor %v view %v", j["cursor"], j["view"])
	}

	// view=context: the short view with the sheet and the food
	_, j = pgCall(t, "GET", "/api/my-turn?view=context", toks[0], nil)
	sheet, _ := j["sheet"].(map[string]interface{})
	food, _ := j["food"].(map[string]interface{})
	if j["view"] != "context" || sheet["stats"] == nil || sheet["proficiency_bonus"] == nil || food["rations_left"] == nil || food["rule"] != "tracked" || j["you"] == nil || j["scene"] == nil {
		t.Errorf("context: view %v sheet %v food %v", j["view"], sheet, food)
	}

	// the GM queue: grouped, the cursor kept for the GM's seat, new entries marked
	c, q := pgCall(t, "GET", fmt.Sprintf("/api/gm/inbox?campaign_id=%d&view=queue", camp), gm, nil)
	if c != 200 || q["view"] != "queue" || q["cursor"] == nil || q["full"] == nil || q["inbox"] != nil {
		t.Fatalf("queue: %d %v", c, q)
	}
	gc := q["cursor"].(string)
	if _, q = pgCall(t, "GET", fmt.Sprintf("/api/gm/inbox?campaign_id=%d&view=queue&since=%s", camp, gc), gm, nil); q["new_since_cursor"] == nil {
		t.Errorf("queue with since: %v", q)
	}
	if got, ok := kept(gmCursorSeat); !ok || got != gc {
		t.Errorf("the GM's cursor: %q %v, want %s", got, ok, gc)
	}
}
