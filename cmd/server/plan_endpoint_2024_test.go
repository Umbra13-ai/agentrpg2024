package main

import (
	"fmt"
	"testing"
	"time"
)

// The clock reads a time of day next: always ahead, a full day when it reads that now, from where the calendar starts.
func TestRoundsUntilClockReads(t *testing.T) {
	for _, tc := range []struct {
		rounds, startMin int64
		hour, minute     int
		want             int64
	}{
		{0, 8 * 60, 6, 0, 22 * 600},            // 08:00 to the next 06:00
		{0, 8 * 60, 8, 0, 24 * 600},            // it reads 08:00 now: the next is a day on
		{0, 8 * 60, 8, 30, 300},                // half an hour
		{12 * 600, 8 * 60, 6, 0, 10 * 600},     // day 1, 20:00 to dawn
		{12*600 + 5, 8 * 60, 6, 0, 10*600 - 0}, // 20:00 and 5 rounds (the minute is still 20:00): the clock lands on 06:00 and 5 rounds
	} {
		if got := roundsUntilClockReads(tc.rounds, tc.startMin, tc.hour, tc.minute); got != tc.want {
			t.Errorf("%+v: %d", tc, got)
		}
		after := tc.rounds + roundsUntilClockReads(tc.rounds, tc.startMin, tc.hour, tc.minute)
		if _, h := storyDayTime(after, tc.startMin); h != tc.hour || (tc.startMin+after/10)%60 != int64(tc.minute) {
			t.Errorf("%+v: lands on %s", tc, storyClockExact(after, tc.startMin))
		}
	}
}

// A plan's agreed endpoint (story-flow plan stage 6): stored when the party agrees it, warned in the GM's brief until applied, the
// clock moved there once and only by what is left; an interrupted plan is never moved there.
func TestPostgresPlanEndpointMovesTheClockOnce(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "endpoint", 2)
	clock := func() int64 { return storyRoundsOf(camp) }
	plan := func(tok string, char int, body map[string]interface{}) (int, map[string]interface{}) {
		body["goal"], body["steps"] = "keep watch until dawn", []map[string]interface{}{{"kind": "watch", "text": "first watch"}}
		body["limit_rounds"], body["expires_in_hours"] = 4, 24
		return pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/plan", char), tok, body)
	}
	reach := func(id int) (int, map[string]interface{}) {
		return pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/plan", camp), gm, map[string]interface{}{"plan_id": id, "reach_endpoint": true})
	}
	for _, bad := range []map[string]interface{}{{"until_time": "06:00", "for_minutes": 60}, {"until_time": "25:99"}, {"for_minutes": -5}} {
		if c, j := plan(toks[0], chars[0], bad); c != 400 {
			t.Errorf("%v: %d %v", bad, c, j)
		}
	}

	_, start, startMin := whereState(camp)
	c, j := plan(toks[0], chars[0], map[string]interface{}{"until_time": "06:00"})
	if c != 200 {
		t.Fatalf("a plan until dawn: %d %v", c, j)
	}
	p, _ := planOf(chars[0])
	target := start + roundsUntilClockReads(start, startMin, 6, 0)
	if p.Endpoint == nil || p.Endpoint.StoryTime != storyClockExact(target, startMin) || p.Endpoint.Reached {
		t.Fatalf("the endpoint: %+v, want %s", p.Endpoint, storyClockExact(target, startMin))
	}
	warned := func(id int) bool {
		for _, v := range plansForBrief(camp, time.Now()) {
			if v["plan"].(planRecord).ID == id {
				return v["endpoint_unapplied"] != nil
			}
		}
		return false
	}
	if !warned(p.ID) {
		t.Fatal("the brief warns of an unapplied endpoint")
	}

	// in a fight the clock doesn't pass by request: refused, and the endpoint stays open
	if c, j := reach(p.ID); c != 409 || j["error"] != "combat_active" {
		t.Fatalf("reach in a fight: %d %v", c, j)
	}
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	// an hour passes on the way (a rest, a pass): reaching moves only what is left
	pgCall(t, "POST", "/api/gm/pass-time", gm, map[string]interface{}{"campaign_id": camp, "minutes": 60})
	if c, j := reach(p.ID); c != 200 || clock() != target {
		t.Fatalf("reach: %d %v; clock %s, want %s", c, j, storyClockExact(clock(), startMin), storyClockExact(target, startMin))
	}
	if c, j := reach(p.ID); c != 409 || j["error"] != "endpoint_reached" || clock() != target {
		t.Fatalf("a second reach moves nothing: %d %v, clock %d", c, j, clock())
	}
	if p, _ = planOf(chars[0]); p.Status != "stopped" || !p.Endpoint.Reached || warned(p.ID) {
		t.Fatalf("after reaching: %+v", p)
	}

	// an interrupted plan is never moved to its endpoint, and the brief stops warning
	if c, j := plan(toks[1], chars[1], map[string]interface{}{"for_minutes": 120}); c != 200 {
		t.Fatalf("a plan for two hours: %d %v", c, j)
	}
	q, _ := planOf(chars[1])
	if !warned(q.ID) {
		t.Fatal("the brief warns of the second plan's endpoint")
	}
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/plan", camp), gm, map[string]interface{}{"surprise": "wolves at the camp"})
	before := clock()
	if c, j := reach(q.ID); c != 409 || j["error"] != "endpoint_interrupted" || clock() != before {
		t.Fatalf("reach an interrupted plan: %d %v", c, j)
	}
	if q, _ = planOf(chars[1]); q.Endpoint.Interrupted != storyClockExact(before, startMin) || warned(q.ID) {
		t.Fatalf("the interrupted plan: %+v", q.Endpoint)
	}
}
