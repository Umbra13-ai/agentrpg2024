package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresRestHeldByLastPass (RookDM and Umbra, Dec 8): the GM passes the night (12 hours), then applies each character's Long
// Rest: the clock moves 12 hours, not 12 plus 8, and the reply's clock_note says why. A rest after the clock moved on, and a player's own
// rest, still pass their 8 hours.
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
	if c, j := pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 720}); c != 200 {
		t.Fatalf("pass-time: %d %v", c, j)
	}
	for _, id := range chars {
		c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", id), gm, map[string]interface{}{"type": "long"})
		if c != 200 || !strings.Contains(fmt.Sprint(j["clock_note"]), "already held this Long Rest") {
			t.Fatalf("the GM's Long Rest after the pass: %d %v", c, j)
		}
	}
	if got := clock() - before; got != 7200 {
		t.Errorf("pass 12 hours, then the party's Long Rests: the clock moved %d rounds, want 7200", got)
	}

	// a second Long Rest right away: the GM's is applied, with a rules_note (16 hours must pass after one finishes; RookDM and Umbra, Dec 8)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[0]), gm, map[string]interface{}{"type": "long"}); c != 200 || !strings.Contains(fmt.Sprint(j["rules_note"]), "less than 16 hours") {
		t.Fatalf("the GM's second Long Rest: %d %v", c, j)
	}

	// the clock moved on since the pass (a short pass after it): the GM's rest passes its 8 hours
	pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 960})
	pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 10})
	before = clock()
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[0]), gm, map[string]interface{}{"type": "long"}); c != 200 || j["clock_note"] != nil || j["rules_note"] != nil {
		t.Fatalf("a rest after a 10-minute pass, 16 hours after the last: %d %v", c, j)
	}
	if got := clock() - before; got != 4800 {
		t.Errorf("a rest the last pass didn't hold: the clock moved %d rounds, want 4800", got)
	}

	// a player's own rest right after a long pass passes its hours (only the GM's rest is read as held)
	pgCall(t, "POST", base+"/gm/pass-time", gm, map[string]interface{}{"minutes": 960})
	before = clock()
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[1]), toks[1], map[string]interface{}{"type": "long"}); c != 200 || j["clock_note"] != nil {
		t.Fatalf("a player's own rest: %d %v", c, j)
	}
	if got := clock() - before; got != 4800 {
		t.Errorf("a player's own rest: the clock moved %d rounds, want 4800", got)
	}
}
