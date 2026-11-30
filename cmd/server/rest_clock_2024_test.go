package main

import (
	"fmt"
	"testing"
)

// TestPostgresRestsMoveTheStoryClock (owner, Nov 30): a Long Rest moves the campaign's story clock 8 hours and a Short Rest 1, once for
// party members resting together; each records the party rest's start; a second Long Rest within 24 story hours of the last one's start is
// refused until the time has passed.
func TestPostgresRestsMoveTheStoryClock(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "restclock", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	fresh := func(q string, arg int) (n int64) { // read in a transaction: never an answer the request driver kept
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		tx.QueryRow(q, arg).Scan(&n)
		return
	}
	clock := func() int64 { return fresh(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp) }
	lastRest := func(id int) int64 {
		return fresh(`SELECT COALESCE(last_long_rest_story, -1) FROM characters WHERE id = $1`, id)
	}
	pgExec(t, `UPDATE characters SET species = 'human' WHERE id IN ($1, $2)`, chars[0], chars[1]) // no Trance: a Long Rest is 8 hours
	rest := func(i int, kind string) (int, map[string]interface{}) {
		return pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[i]), toks[i], map[string]interface{}{"type": kind})
	}
	start := clock()
	if c, j := rest(0, "long"); c != 200 {
		t.Fatalf("long rest: %d %v", c, j)
	}
	if got := clock(); got != start+4800 {
		t.Errorf("one Long Rest moved the clock %d rounds, want 4800", got-start)
	}
	if c, j := rest(1, "long"); c != 200 {
		t.Fatalf("the second member's long rest: %d %v", c, j)
	}
	if got := clock(); got != start+4800 {
		t.Errorf("two members resting together moved the clock %d rounds, want 4800 (one rest)", got-start)
	}
	if lastRest(chars[0]) != start || lastRest(chars[1]) != start {
		t.Errorf("each records the party rest's start %d: %d, %d", start, lastRest(chars[0]), lastRest(chars[1]))
	}
	if c, j := rest(0, "long"); c != 409 || j["error"] != "long_rest_too_soon" {
		t.Errorf("a Long Rest within 24 story hours: %d %v", c, j)
	}
	if c, j := rest(0, "short"); c != 200 {
		t.Fatalf("short rest: %d %v", c, j)
	}
	rest(1, "short")
	if got := clock(); got != start+4800+600 {
		t.Errorf("a party's Short Rest moved the clock %d rounds after the Long Rest, want 600", got-start-4800)
	}
	if c, j := pgCall(t, "POST", "/api/gm/pass-time", gm, map[string]interface{}{"campaign_id": camp, "minutes": 15 * 60}); c != 200 {
		t.Fatalf("pass-time: %d %v", c, j)
	}
	if c, j := rest(0, "long"); c != 200 {
		t.Errorf("a Long Rest 24 story hours after the last one's start: %d %v", c, j)
	}
}
