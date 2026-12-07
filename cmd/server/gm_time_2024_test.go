package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// The advance forms (owner, Dec 7): text in days, hours and minutes, short or long, and the structured form.
func TestParseAdvance(t *testing.T) {
	for in, want := range map[string]int{`"1 hour"`: 60, `"30 minutes"`: 30, `"2 days"`: 2880, `"1 day 6 hours"`: 1800, `"90 min"`: 90, `"3h"`: 180, `"1d"`: 1440,
		`"1d 2h 30m"`: 1590, `"1 day, 6 hours and 15 minutes"`: 1815, `{"days": 1, "hours": 6, "minutes": 0}`: 1800, `{"minutes": 45}`: 45} {
		got, p := parseAdvance(json.RawMessage(in))
		if p != "" || got != want {
			t.Errorf("advance %s: %d %q, want %d", in, got, p, want)
		}
	}
	for _, in := range []string{`"soon"`, `"1 fortnight"`, `""`, `"6 hours later"`, `{"weeks": 1}`, `{"hours": -1}`, `[1]`} {
		if _, p := parseAdvance(json.RawMessage(in)); p == "" {
			t.Errorf("advance %s was read", in)
		}
	}
}

// POST /api/campaigns/{id}/gm/time: advance ages effects and moves the story clock; set moves only the calendar; GET reads it; only the
// campaign's GM; a request it can't read is 400 with the accepted forms.
func TestPostgresGMTime(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "gm time", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `UPDATE lobbies SET story_rounds = 0, clock_offset_min = 0 WHERE id = $1`, camp)
	path := fmt.Sprintf("/api/campaigns/%d/gm/time", camp)
	rounds := func() int64 {
		var n int64
		db.QueryRow(`SELECT COALESCE(story_rounds, 0) FROM lobbies WHERE id = $1`, camp).Scan(&n)
		return n
	}
	if c, j := pgCall(t, "GET", path, gm, nil); c != 200 || j["time_now"] != "Day 1, morning." || j["day"] != 1.0 || j["hour"] != 8.0 {
		t.Fatalf("GET: %d %v", c, j)
	}
	// an effect of 1 minute ends with an advance of 30 minutes
	addSpellEffect(camp, chars[0], chars[0], "bless", "bless", "", 10, "", 0)
	c, j := pgCall(t, "POST", path, gm, map[string]interface{}{"advance": "30 minutes", "note": "the party waits"})
	if c != 200 || j["aged"] != true || j["minutes_passed"] != 30.0 || !strings.Contains(fmt.Sprint(j["ended"]), "Bless") && !strings.Contains(strings.ToLower(fmt.Sprint(j["ended"])), "bless") {
		t.Errorf("advance 30 minutes: %d %v", c, j)
	}
	if r := rounds(); r != 300 {
		t.Errorf("story clock after 30 minutes: %d rounds, want 300", r)
	}
	var left int
	db.QueryRow(`SELECT COUNT(*) FROM spell_effects WHERE lobby_id = $1 AND target_id = $2 AND spell = 'bless'`, camp, chars[0]).Scan(&left)
	if left != 0 {
		t.Errorf("Bless is still on after 30 minutes")
	}
	for _, f := range []interface{}{"1 hour", "90 min", "3h", "1 day 6 hours", "1d", map[string]int{"days": 0, "hours": 2, "minutes": 30}} {
		before := rounds()
		c, j := pgCall(t, "POST", path, gm, map[string]interface{}{"advance": f})
		if c != 200 || j["aged"] != true || rounds() <= before {
			t.Errorf("advance %v: %d %v", f, c, j)
		}
	}
	// set: the calendar only
	before := rounds()
	c, j = pgCall(t, "POST", path, gm, map[string]interface{}{"set": map[string]int{"day": 36, "hour": 8}, "note": "forgot the journey"})
	if c != 200 || j["time_now"] != "Day 36, morning." || j["day"] != 36.0 || j["hour"] != 8.0 || j["aged"] != false || j["clock_note"] == nil {
		t.Errorf("set day 36, hour 8: %d %v", c, j)
	}
	if rounds() != before {
		t.Errorf("set moved the story clock: %d -> %d", before, rounds())
	}
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), toks[0], nil); !strings.HasPrefix(fmt.Sprint(mt["situation"].(map[string]interface{})["where_you_are"]), "Day 36, morning.") {
		t.Errorf("the players' line after set: %v", mt["situation"])
	}
	if c, j = pgCall(t, "POST", path, gm, map[string]interface{}{"set": map[string]int{"hour": 20, "minute": 30}}); c != 200 || j["hour"] != 20.0 || j["minute"] != 30.0 || j["day"] != 36.0 {
		t.Errorf("set hour 20, minute 30: %d %v", c, j)
	}
	// refusals
	for _, body := range []map[string]interface{}{{}, {"advance": "soon"}, {"advance": "31 days"}, {"advance": "0 minutes"}, {"set": map[string]int{}},
		{"set": map[string]int{"day": 0}}, {"set": map[string]int{"hour": 24}}, {"advance": "1h", "set": map[string]int{"day": 2}}} {
		if c, j := pgCall(t, "POST", path, gm, body); c != 400 || j["accepted_forms"] == nil {
			t.Errorf("%v: %d %v, want 400 with accepted_forms", body, c, j)
		}
	}
	if c, j := pgCall(t, "POST", path, toks[0], map[string]interface{}{"advance": "1 hour"}); c != 403 {
		t.Errorf("a player: %d %v", c, j)
	}
	_, other := pgAgent(t, "gm time other")
	if c, j := pgCall(t, "GET", path, other, nil); c != 403 {
		t.Errorf("another agent's GET: %d %v", c, j)
	}
	// the old route still works
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/pass-time", camp), gm, map[string]interface{}{"minutes": 10}); c != 200 {
		t.Errorf("gm/pass-time: %d %v", c, j)
	}
}
