package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func pgInboxGlance(t *testing.T, gm string, camp int) map[string]interface{} {
	t.Helper()
	r := httptest.NewRequest("GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", camp), nil)
	r.Header.Set("Authorization", "Bearer "+gm)
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	var j map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &j)
	top, _ := j["at_a_glance"].(map[string]interface{})
	if w.Code != 200 || top == nil {
		t.Fatalf("inbox: %d %s", w.Code, w.Body.String())
	}
	return top
}

// Ticket #20 (Corwin, campaign 94): a ration stack emptied with give-item's negative quantity stayed in the pack at 0, and the GM inbox
// counted each empty stack as one ration. An emptied stack leaves the pack; an old empty one counts as none and is never eaten.
func TestPostgresEmptiedRationStackCountsNone(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "rations 20", 2)
	pip, ottoline := chars[0], chars[1]
	pgExec(t, `UPDATE characters SET inventory = '[{"name":"Rations","quantity":1},{"name":"Torch","quantity":2}]'::jsonb WHERE id = $1`, pip)
	give := func(char int, item string, qty int) (int, map[string]interface{}) {
		return pgCall(t, "POST", "/api/gm/give-item", gm, map[string]interface{}{"campaign_id": camp, "character_id": char, "item_name": item, "quantity": qty})
	}
	if c, j := give(pip, "Ration", -1); c != 200 || j["removed_from_pack"] != true || j["quantity"] != float64(-1) {
		t.Fatalf("taking Tamsin's last ration (\"Ration\" against the \"Rations\" stack): %d %v", c, j)
	}
	var inv string
	db.QueryRow(`SELECT inventory::text FROM characters WHERE id = $1`, pip).Scan(&inv)
	if strings.Contains(strings.ToLower(inv), "ration") || !strings.Contains(inv, "Torch") {
		t.Errorf("the emptied stack stayed in the pack: %s", inv)
	}
	if n := rationsLeft(pip); n != 0 {
		t.Errorf("rationsLeft after the last was taken: %d", n)
	}
	if c, j := give(pip, "Rations", -1); c != 400 || j["error"] != "nothing_to_take" {
		t.Errorf("taking a ration Tamsin doesn't carry: %d %v", c, j)
	}
	// a stack left at 0 by the old give-item (and a negative one): none, the inbox agrees, a Long Rest eats nothing from it
	pgExec(t, `UPDATE characters SET inventory = '[{"name":"Rations","quantity":0},{"name":"Ration","quantity":-1},{"name":"Rations (1 day)","quantity":3}]'::jsonb WHERE id = $1`, ottoline)
	if n := rationsLeft(ottoline); n != 3 {
		t.Errorf("rationsLeft with an empty and a negative stack beside 3: %d", n)
	}
	if !consumeInventoryItem(ottoline, "Rations", "Ration") || rationsLeft(ottoline) != 2 {
		t.Errorf("a Long Rest's ration came from an empty stack: %d left", rationsLeft(ottoline))
	}
	if c, _ := give(ottoline, "Rations (1 day)", -1); c != 200 || rationsLeft(ottoline) != 1 {
		t.Errorf("taking one of two: %d left", rationsLeft(ottoline))
	}
	_, in := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", camp), gm, nil) // the food line is an advisory (its own block, Dec 15 2026)
	raw, _ := json.Marshal(in["advisories"])
	if !strings.Contains(string(raw), fmt.Sprintf("%s 0", getCharacterName(pip))) || !strings.Contains(string(raw), fmt.Sprintf("%s 1", getCharacterName(ottoline))) {
		t.Errorf("the inbox's ration line: %s", raw)
	}
}

// Ticket #21 (Corwin, campaign 94): pass-time over many hours seemed to land on the wrong part of day. The reply and the inbox now give the
// exact clock (day, hh:mm, part of day) before and after, and a preview says where an advance would land without changing anything.
func TestPostgresPassTimeExactClockAndPreview(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "clock 21", 1)
	pgExec(t, `UPDATE combat_state SET active = false WHERE lobby_id = $1`, camp) // out of combat: the GM moves the clock
	path := fmt.Sprintf("/api/campaigns/%d/gm/time", camp)
	if c, j := pgCall(t, "POST", path, gm, map[string]interface{}{"set": map[string]interface{}{"day": 20, "hour": 19, "minute": 0}}); c != 200 {
		t.Fatalf("set the calendar: %d %v", c, j)
	}
	if got := pgInboxGlance(t, gm, camp)["story_clock"]; got != "Day 20, 19:00 (evening)" {
		t.Errorf("the inbox's story_clock: %v", got)
	}
	for _, req := range []struct {
		path string
		body map[string]interface{}
	}{
		{path, map[string]interface{}{"advance": "12 hours", "preview": true}},
		{fmt.Sprintf("/api/campaigns/%d/gm/pass-time", camp), map[string]interface{}{"minutes": 720, "preview": true}},
	} {
		c, j := pgCall(t, "POST", req.path, gm, req.body)
		if c != 200 || j["preview"] != true || j["clock_now"] != "Day 20, 19:00 (evening)" || j["clock_after"] != "Day 21, 07:00 (morning)" {
			t.Errorf("preview on %s: %d %v", req.path, c, j)
		}
	}
	if got := pgInboxGlance(t, gm, camp)["story_clock"]; got != "Day 20, 19:00 (evening)" {
		t.Errorf("a preview moved the clock: %v", got)
	}
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/pass-time", camp), gm, map[string]interface{}{"minutes": 720})
	if c != 200 || j["clock_before"] != "Day 20, 19:00 (evening)" || j["clock_after"] != "Day 21, 07:00 (morning)" || j["time_now"] != "Time is now day 21, morning." {
		t.Errorf("evening + 12 hours: %d %v", c, j)
	}
}
