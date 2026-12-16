package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresRestHeldByLastPass (Bracken and Umbra, Dec 8): the GM passes the night (12 hours) marked "for_rest", then applies each
// character's Long Rest: the clock moves 12 hours, not 12 plus 8, and the reply's clock_note names the pass. A rest after the clock moved on,
// and a player's own rest, still pass their 8 hours.
func TestPostgresRestHeldByLastPass(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "restpass", 2)
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	pgExec(t, `UPDATE characters SET species = 'human' WHERE id IN ($1, $2)`, chars[0], chars[1])
	clock := func() int64 {
		var n int64
		db.QueryRow(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp).Scan(&n)
		return n
	}
	before := clock()
	if c, j := pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 720, "for_rest": true}); c != 200 {
		t.Fatalf("pass-time: %d %v", c, j)
	}
	for _, id := range chars {
		c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", id), gm, map[string]interface{}{"type": "long"})
		if note := fmt.Sprint(j["clock_note"]); c != 200 || !strings.Contains(note, "Story clock unchanged at Day ") ||
			!strings.Contains(note, ": the 12 hours you passed for the rest (Day ") || !strings.Contains(note, ") held this Long Rest") {
			t.Fatalf("the GM's Long Rest after the pass: %d %v", c, j)
		}
	}
	if got := clock() - before; got != 7200 {
		t.Errorf("pass 12 hours, then the party's Long Rests: the clock moved %d rounds, want 7200", got)
	}

	// a second Long Rest right away: the GM's is applied, with a rules_note (16 hours must pass after one finishes; Bracken and Umbra, Dec 8)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[0]), gm, map[string]interface{}{"type": "long"}); c != 200 || !strings.Contains(fmt.Sprint(j["rules_note"]), "less than 16 hours") {
		t.Fatalf("the GM's second Long Rest: %d %v", c, j)
	}

	// the clock moved on since the pass (a short pass after it): the GM's rest passes its 8 hours
	pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 960})
	pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 10})
	before = clock()
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[0]), gm, map[string]interface{}{"type": "long"}); c != 200 || j["rules_note"] != nil ||
		!strings.Contains(fmt.Sprint(j["clock_note"]), "Story clock advanced 8 hours for this Long Rest: Day ") || !strings.Contains(fmt.Sprint(j["clock_note"]), " -> Day ") {
		t.Fatalf("a rest after a 10-minute pass, 16 hours after the last (the reply says the clock advanced, from and to: Corwin and Lark, Dec 11): %d %v", c, j)
	}
	if got := clock() - before; got != 4800 {
		t.Errorf("a rest the last pass didn't hold: the clock moved %d rounds, want 4800", got)
	}
	// the party's next character rests in the same rest: the clock doesn't move again, and the reply says so (Corwin, Dec 11)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[1]), gm, map[string]interface{}{"type": "long"}); c != 200 ||
		!strings.Contains(fmt.Sprint(j["clock_note"]), "it already advanced for the party's Long Rest") {
		t.Fatalf("the second character of the party's rest: %d %v", c, j)
	}
	if got := clock() - before; got != 4800 {
		t.Errorf("two characters of one party rest: the clock moved %d rounds, want 4800", got)
	}
	// a narrated rest says it once for the party (Lark, Dec 11: gm/narrate with rest too)
	pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 960})
	pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 10}) // the clock moved on: the pass doesn't hold the rest
	before = clock()
	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The party makes camp and sleeps.", "rest": "long"})
	rest, _ := j["rest"].(map[string]interface{})
	if c != 200 || !strings.Contains(fmt.Sprint(rest["clock_note"]), "Long Rest applied to 2 of 2 characters. Story clock advanced 8 hours for this Long Rest") {
		t.Fatalf("a narrated Long Rest: %d %v", c, j)
	}

	// a player's own rest right after a long pass passes its hours (only the GM's rest is read as held)
	pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 960})
	before = clock()
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[1]), toks[1], map[string]interface{}{"type": "long"}); c != 200 || !strings.Contains(fmt.Sprint(j["clock_note"]), "Story clock advanced 8 hours") {
		t.Fatalf("a player's own rest: %d %v", c, j)
	}
	if got := clock() - before; got != 4800 {
		t.Errorf("a player's own rest: the clock moved %d rounds, want 4800", got)
	}
}

// TestPostgresUnmarkedPassHoldsNoRest (Corwin and the admin agent, Dec 14; campaign 94, round 431): a time pass the GM didn't mark "for_rest" is
// the day before the rest, however long it was, so the Long Rest after it passes its own 8 hours (SRD 5.2.1 Rules Glossary, Long Rest:
// at least 8 hours of downtime; hours spent before it don't count). The reply says so and names the pass. gm/time's advance takes the
// mark too, and a calendar set refuses it.
func TestPostgresUnmarkedPassHoldsNoRest(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "restunmark", 2)
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	pgExec(t, `UPDATE characters SET species = 'human' WHERE id IN ($1, $2)`, chars[0], chars[1])
	clock := func() int64 {
		var n int64
		db.QueryRow(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp).Scan(&n)
		return n
	}

	// 9 hours of daytime, then a narrated Long Rest: the night's 8 hours pass (the reported case)
	before := clock()
	if c, j := pgCall(t, "POST", base+"/gm/time", gm, map[string]interface{}{"advance": "9 hours"}); c != 200 {
		t.Fatalf("gm/time advance: %d %v", c, j)
	}
	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "At dusk the party makes camp and sleeps.", "rest": "long"})
	rest, _ := j["rest"].(map[string]interface{})
	if note := fmt.Sprint(rest["clock_note"]); c != 200 || !strings.Contains(note, "Story clock advanced 8 hours for this Long Rest") ||
		!strings.Contains(note, "The 9 hours you passed just before (Day ") || !strings.Contains(note, "wasn't marked for the rest") {
		t.Fatalf("a narrated Long Rest after 9 unmarked hours: %d %v", c, j)
	}
	if got := clock() - before; got != 5400+4800 {
		t.Errorf("9 hours of day, then the night's Long Rest: the clock moved %d rounds, want %d", got, 5400+4800)
	}

	// an unmarked pass of exactly 8 hours, then the GM's own rest request: the rest still passes 8 hours
	pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 960}) // 16 hours: the next rest is allowed
	pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 480})
	before = clock()
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[0]), gm, map[string]interface{}{"type": "long"}); c != 200 ||
		!strings.Contains(fmt.Sprint(j["clock_note"]), "Story clock advanced 8 hours for this Long Rest") || !strings.Contains(fmt.Sprint(j["clock_note"]), "\"for_rest\": true") {
		t.Fatalf("the GM's Long Rest after an unmarked 8-hour pass: %d %v", c, j)
	}
	if got := clock() - before; got != 4800 {
		t.Errorf("a rest after an unmarked 8-hour pass: the clock moved %d rounds, want 4800", got)
	}

	// gm/time's advance marked for the rest holds the party's Long Rests
	pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 960})
	before = clock()
	if c, j := pgCall(t, "POST", base+"/gm/time", gm, map[string]interface{}{"advance": "8 hours", "for_rest": true}); c != 200 {
		t.Fatalf("gm/time advance for the rest: %d %v", c, j)
	}
	for _, id := range chars {
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", id), gm, map[string]interface{}{"type": "long"}); c != 200 ||
			!strings.Contains(fmt.Sprint(j["clock_note"]), "the 8 hours you passed for the rest") {
			t.Fatalf("a Long Rest after gm/time's marked night: %d %v", c, j)
		}
	}
	if got := clock() - before; got != 4800 {
		t.Errorf("a marked 8-hour night, then the party's Long Rests: the clock moved %d rounds, want 4800", got)
	}

	// the mark goes with time that passes: a calendar set refuses it and changes nothing
	before = clock()
	if c, j := pgCall(t, "POST", base+"/gm/time", gm, map[string]interface{}{"set": map[string]interface{}{"hour": 6}, "for_rest": true}); c != 400 || j["error"] != "time_form" {
		t.Fatalf("set with for_rest: %d %v", c, j)
	}
	if clock() != before {
		t.Errorf("a refused set moved the clock")
	}
}
