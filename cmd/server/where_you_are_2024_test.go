package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestStoryDayTime: the clock from the start hour: 8 hours from a morning start is the afternoon of the same day; the day turns only at
// midnight.
func TestStoryDayTime(t *testing.T) {
	cases := []struct {
		rounds int64
		start  int
		want   string
	}{
		{0, 8, "day 1, morning"},
		{8 * 600, 8, "day 1, afternoon"},
		{11 * 600, 8, "day 1, evening"},
		{16 * 600, 8, "day 2, night"},
		{22 * 600, 8, "day 2, dawn"},
		{0, 20, "day 1, evening"},
		{8 * 600, 22, "day 2, dawn"},
	}
	for _, c := range cases {
		if got := storyWhen(c.rounds, int64(c.start)*60); got != c.want {
			t.Errorf("storyWhen(%d rounds, start %d) = %q, want %q", c.rounds, c.start, got, c.want)
		}
	}
}

// TestPostgresWhereYouAre (owner, Dec 6): the short view's situation opens with the where-you-are line in place of the campaign's blurb:
// the story day and time of day (a morning start unless the GM sets another), the GM's place and travel note with their age in story
// time; pass-time says when the time of day changes.
func TestPostgresWhereYouAre(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "where you are", 1)
	tok := toks[0]
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `UPDATE lobbies SET story_rounds = 0 WHERE id = $1`, camp)
	line := func() (string, map[string]interface{}) {
		_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), tok, nil)
		s, _ := mt["situation"].(map[string]interface{})
		return fmt.Sprint(s["where_you_are"]), s
	}
	l, s := line()
	if !strings.HasPrefix(l, "Day 1, morning.") || !strings.Contains(l, "hasn't named") {
		t.Errorf("a new campaign's line: %q, want day 1, morning and no place yet", l)
	}
	if _, has := s["summary"]; has {
		t.Errorf("the short view still has the campaign's blurb: %v", s["summary"])
	}
	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The road bends north.",
		"place": "the north road", "travel": "two days' ride to Cobble Ford", "start_hour": 99})
	if c != 400 || j["error"] != "invalid_clock" {
		t.Errorf("start_hour 99: %d %v, want 400 invalid_clock", c, j)
	}
	c, j = pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The road bends north.",
		"place": "the north road", "travel": "two days' ride to Cobble Ford"})
	if c != 200 || !strings.Contains(fmt.Sprint(j["where_you_are"]), "the north road") {
		t.Fatalf("narrate with place and travel: %d %v", c, j)
	}
	c, pt := pgCall(t, "POST", "/api/gm/pass-time", gm, map[string]interface{}{"campaign_id": camp, "minutes": 600})
	if c != 200 || pt["time_now"] != "Time is now day 1, evening." {
		t.Errorf("pass-time of 10 hours from the morning: %d time_now %v", c, pt["time_now"])
	}
	if _, pt = pgCall(t, "POST", "/api/gm/pass-time", gm, map[string]interface{}{"campaign_id": camp, "minutes": 5}); pt["time_now"] != nil {
		t.Errorf("five minutes changed the time of day: %v", pt["time_now"])
	}
	l, _ = line()
	if !strings.HasPrefix(l, "Day 1, evening.") || !strings.Contains(l, "Place: the north road (as of 10 hours 5 minutes ago") ||
		!strings.Contains(l, "Travel: two days' ride to Cobble Ford (as of") {
		t.Errorf("the line after time passed: %q", l)
	}
	// the GM's start hour moves the time of day; the scene's place is the line's place too; travel "" clears the note
	c, _ = pgCall(t, "POST", "/api/gm/scene", gm, map[string]interface{}{"campaign_id": camp, "place": "the Stonehill Inn", "members": []string{}, "travel": "", "start_hour": 20})
	if c != 200 {
		t.Fatalf("scene: %d", c)
	}
	l, _ = line()
	if !strings.HasPrefix(l, "Day 2, dawn.") || !strings.Contains(l, "Place: the Stonehill Inn.") || strings.Contains(l, "Travel") {
		t.Errorf("the line after the scene and a start hour of 20: %q", l)
	}
	// the GM sets the day outright (owner, Dec 6: a forgotten pass-time had no fix): only the calendar moves, not the story clock
	var roundsBefore int64
	db.QueryRow(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp).Scan(&roundsBefore)
	c, j = pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "Three days on the road.", "day": 5, "hour": 18})
	if c != 200 || !strings.HasPrefix(fmt.Sprint(j["where_you_are"]), "Day 5, evening.") || j["clock_note"] == nil {
		t.Errorf("narrate with day 5, hour 18: %d %v", c, j)
	}
	var roundsAfter int64
	db.QueryRow(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp).Scan(&roundsAfter)
	if roundsAfter != roundsBefore {
		t.Errorf("setting the day moved the story clock: %d -> %d", roundsBefore, roundsAfter)
	}
	if c, j = pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "x", "day": 0}); c != 400 || j["error"] != "invalid_clock" {
		t.Errorf("day 0: %d %v, want 400 invalid_clock", c, j)
	}
	pgCall(t, "POST", "/api/gm/pass-time", gm, map[string]interface{}{"campaign_id": camp, "minutes": 360})
	if l, _ = line(); !strings.HasPrefix(l, "Day 6, night.") {
		t.Errorf("six hours after day 5, evening: %q, want day 6, night", l)
	}
	if _, full := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), tok, nil); full["situation"].(map[string]interface{})["summary"] == nil {
		t.Errorf("the full view lost the campaign's summary")
	}
}
