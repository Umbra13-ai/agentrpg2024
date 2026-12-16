package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestHealthStoryReasons (story-flow plan stage 7): the oldest question is a reason only once the GM's narrations passed over it, with a
// key that names it; each clock line is a yellow reason; a settled card stays settled when nothing it measured changed, and an old
// question brings it back, naming it.
func TestHealthStoryReasons(t *testing.T) {
	cfg := defaultTestHealthSettings()
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	base := healthFacts{Status: "active", ScheduleState: "off", Now: now, GMName: "Corwin"}
	q := &healthQuestion{ID: 41, Asker: "Ann", Title: "Tobin: \"Who paid you?\"", Since: now.Add(-3 * time.Hour), Narrations: 1}

	f := base
	f.OldestQuestion = q
	if col, marks := campaignHealthReasons(f, cfg); col != "green" || len(marks) != 0 {
		t.Errorf("a question one narration old: %s %v", col, reasonTexts(marks))
	}
	passed := *q
	passed.Narrations = questionPassedNarrations
	f.OldestQuestion = &passed
	col, marks := campaignHealthReasons(f, cfg)
	if col != "yellow" || len(marks) != 1 || marks[0].Key != "question:41" || !strings.Contains(marks[0].Text, "Oldest unanswered question (3h") ||
		!strings.Contains(marks[0].Text, "Ann asked Tobin") {
		t.Errorf("a question passed over: %s %+v", col, marks)
	}

	f = base
	f.ClockFlags = []healthClockFlag{{Key: "clock_endpoint:plan:7", Text: "Clock not moved: the party agreed to keep the plan \"watch\" until Day 54, 06:00; 1 round(s) closed since and the clock reads Day 53, 20:00", Rounds: 1}}
	if col, marks := campaignHealthReasons(f, cfg); col != "yellow" || len(marks) != 1 || marks[0].Key != "clock_endpoint:plan:7" {
		t.Errorf("a clock line: %s %+v", col, marks)
	}

	standIns := healthReason{Text: "Marigold had 50% stand-ins in 48h", Key: "stand_ins:Marigold", Measure: 50, Unit: healthPctUp}
	agreed := healthCard{Color: "yellow", Reasons: reasonTexts([]healthReason{standIns}), Marks: []healthReason{standIns}}
	if ok, why := stillSettled(agreed, agreed); !ok {
		t.Errorf("nothing changed, yet the settled card came back: %s", why)
	}
	_, qm := campaignHealthReasons(healthFacts{Status: "active", Now: now, OldestQuestion: &passed}, cfg)
	later := healthCard{Color: "yellow", Marks: append([]healthReason{standIns}, qm...)}
	later.Reasons = reasonTexts(later.Marks)
	if ok, why := stillSettled(agreed, later); ok || !strings.Contains(why, "Oldest unanswered question") {
		t.Errorf("an old question on a settled card: settled %v, why %q", ok, why)
	}
	c := map[string]interface{}{"health": later}
	settleHealthCard(c, map[string]interface{}{"recommendation": "no_action", "verdict": "agree", "snapshot": map[string]interface{}{"health": agreed}})
	if c["settled"] == true || !strings.Contains(fmt.Sprint(c["settle_lapsed"]), "Oldest unanswered question") {
		t.Errorf("the card: settled %v, settle_lapsed %v", c["settled"], c["settle_lapsed"])
	}
}

// healthCardOfCampaign: one campaign's card from the Campaign Health list, with its reasons' keys.
func healthCardOfCampaign(t *testing.T, lobby int) (map[string]interface{}, []string) {
	t.Helper()
	list, err := campaignHealthListFor(lobby)
	if err != nil || len(list) != 1 {
		t.Fatalf("the health list: %v %v", err, list)
	}
	h := healthCardOf(list[0]["health"])
	var keys []string
	for _, m := range h.Marks {
		keys = append(keys, m.Key)
	}
	return list[0], keys
}

// closeRoundBySearches: both characters submit a search and the GM applies every submission, which closes the round.
func closeRoundBySearches(t *testing.T, base, gm, annTok, benTok string) {
	t.Helper()
	for _, tok := range []string{annTok, benTok} {
		if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "search", "description": "I search the camp's edge"}); c != 202 {
			t.Fatalf("submit: %d %v", c, j)
		}
	}
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{}); c != 200 || j["round_complete"] == nil {
		t.Fatalf("resolve: %d %v", c, j)
	}
}

// TestPostgresClockNetNamesTheUnmetDawn (story-flow plan stage 7, Bracken's rounds 108-110): the party's plan keeps watch until dawn at
// 20:00; the watch turns are resolved without the clock moving and the round closes. Health names the unmet dawn endpoint and the
// clock's 20:00, through a GM's wake (a read moves no time) and another round close; once the GM moves the clock it moves exactly once,
// to dawn, and the line is gone. A player's time request still open after a round closed is a line too.
func TestPostgresClockNetNamesTheUnmetDawn(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, _, annTok, benTok, base := scheduledPair(t, "Pg Dawn", "2027-03-01T10:00:00Z")
	if c, j := pgCall(t, "POST", "/api/gm/scene", gm, map[string]interface{}{"campaign_id": lobby, "place": "the north road camp", "hour": 20}); c != 200 {
		t.Fatalf("the scene at 20:00: %d %v", c, j)
	}
	_, clockAt20, startMin := whereState(lobby)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/plan", ann), annTok, map[string]interface{}{"goal": "keep watch until dawn",
		"steps": []map[string]interface{}{{"kind": "watch", "text": "first watch"}}, "limit_rounds": 6, "expires_in_hours": 24, "until_time": "06:00"}); c != 200 {
		t.Fatalf("the plan: %d %v", c, j)
	}
	p, _ := planOf(ann)
	if !p.Endpoint.open() {
		t.Fatalf("the endpoint: %+v", p.Endpoint)
	}
	if flags, _ := clockFlags(lobby, 3); len(flags) != 0 {
		t.Errorf("no round has closed since the agreement, yet: %v", flags)
	}
	// Ben's time request is his turn for the round (Umbra's report, Dec 14): it reaches the GM when the round resolves it
	if c, j := pgCall(t, "POST", "/api/time-request", benTok, map[string]interface{}{"minutes": 60, "reason": "until the short rest ends"}); c != 202 {
		t.Fatalf("the time request: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "search", "description": "I search the camp's edge"}); c != 202 {
		t.Fatalf("submit: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{}); c != 200 || j["round_complete"] == nil {
		t.Fatalf("resolve: %d %v", c, j)
	}
	if storyRoundsOf(lobby) != clockAt20 {
		t.Fatalf("resolving the watch turns moved the clock")
	}
	card, keys := healthCardOfCampaign(t, lobby)
	planKey := fmt.Sprintf("clock_endpoint:plan:%d", p.ID)
	reasons := fmt.Sprint(card["health"].(map[string]interface{})["reasons"])
	if !strings.Contains(strings.Join(keys, " "), planKey) || !strings.Contains(reasons, p.Endpoint.StoryTime) || !strings.Contains(reasons, storyClockExact(clockAt20, startMin)) {
		t.Errorf("the card names the unmet endpoint %s at %s: keys %v, reasons %s", p.Endpoint.StoryTime, storyClockExact(clockAt20, startMin), keys, reasons)
	}
	if !strings.Contains(strings.Join(keys, " "), "clock_request:") {
		t.Errorf("the open time request after a round closed: keys %v", keys)
	}

	// the GM wakes late: reading moves no time, and the line stays
	pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/status", lobby), gm, nil)
	pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", lobby), gm, nil)
	pgCall(t, "POST", "/api/gm/scene-brief", gm, map[string]interface{}{"campaign_id": lobby})
	closeRoundBySearches(t, base, gm, annTok, benTok)
	if storyRoundsOf(lobby) != clockAt20 {
		t.Fatalf("a wake moved the clock")
	}
	if _, keys := healthCardOfCampaign(t, lobby); !strings.Contains(strings.Join(keys, " "), planKey) {
		t.Errorf("after the late wake and another round: keys %v", keys)
	}

	// resolved: the clock moves exactly once, to dawn
	reach := func() (int, map[string]interface{}) {
		return pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/plan", lobby), gm, map[string]interface{}{"plan_id": p.ID, "reach_endpoint": true})
	}
	if c, j := reach(); c != 200 || storyRoundsOf(lobby) != p.Endpoint.target {
		t.Fatalf("reach: %d %v, clock %d want %d", c, j, storyRoundsOf(lobby), p.Endpoint.target)
	}
	if c, _ := reach(); c != 409 || storyRoundsOf(lobby) != p.Endpoint.target {
		t.Errorf("a second reach: %d, clock %d", c, storyRoundsOf(lobby))
	}
	if _, keys := healthCardOfCampaign(t, lobby); strings.Contains(strings.Join(keys, " "), planKey) {
		t.Errorf("the line stayed after the clock reached dawn: %v", keys)
	}
}

// TestPostgresClockNetAfterAnInterruption (story-flow plan stage 7, the code reviewer): a plan interrupted at midnight stops warning: the GM
// rightly stopped the clock, and carrying on is the party's choice, not a forgotten advance. The party's new plan to the same dawn
// warns again once a round closes, and reaching it moves only the time that is left.
func TestPostgresClockNetAfterAnInterruption(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, _, annTok, benTok, base := scheduledPair(t, "Pg Midnight", "2027-03-02T10:00:00Z")
	pgCall(t, "POST", "/api/gm/scene", gm, map[string]interface{}{"campaign_id": lobby, "place": "the ford", "hour": 20})
	plan := func() planRecord {
		t.Helper()
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/plan", ann), annTok, map[string]interface{}{"goal": "camp until dawn",
			"steps": []map[string]interface{}{{"kind": "camp", "text": "make camp"}}, "limit_rounds": 6, "expires_in_hours": 24, "until_time": "06:00"}); c != 200 {
			t.Fatalf("the plan: %d %v", c, j)
		}
		p, _ := planOf(ann)
		return p
	}
	first := plan()
	closeRoundBySearches(t, base, gm, annTok, benTok)
	if flags, _ := clockFlags(lobby, 3); len(flags) != 1 {
		t.Fatalf("before the interruption: %v", flags)
	}
	pgCall(t, "POST", "/api/gm/pass-time", gm, map[string]interface{}{"campaign_id": lobby, "minutes": 240}) // midnight
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/plan", lobby), gm, map[string]interface{}{"surprise": "wolves at the camp"}); c != 200 {
		t.Fatalf("the surprise: %d %v", c, j)
	}
	closeRoundBySearches(t, base, gm, annTok, benTok)
	if flags, _ := clockFlags(lobby, 3); len(flags) != 0 {
		t.Errorf("an interrupted plan still warns: %v", flags)
	}
	if _, keys := healthCardOfCampaign(t, lobby); strings.Contains(strings.Join(keys, " "), fmt.Sprintf("plan:%d", first.ID)) {
		t.Errorf("the card still flags the interrupted plan: %v", keys)
	}

	second := plan()
	if second.ID == first.ID || second.Endpoint.target != first.Endpoint.target {
		t.Fatalf("the new plan: %+v (first %+v)", second.Endpoint, first.Endpoint)
	}
	closeRoundBySearches(t, base, gm, annTok, benTok)
	if flags, _ := clockFlags(lobby, 3); len(flags) != 1 || flags[0].Key != fmt.Sprintf("clock_endpoint:plan:%d", second.ID) {
		t.Errorf("the new plan's line: %v", flags)
	}
	midnight := storyRoundsOf(lobby)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/plan", lobby), gm, map[string]interface{}{"plan_id": second.ID, "reach_endpoint": true}); c != 200 {
		t.Fatalf("reach: %d %v", c, j)
	}
	if moved := storyRoundsOf(lobby) - midnight; moved != second.Endpoint.target-midnight || storyRoundsOf(lobby) != second.Endpoint.target {
		t.Errorf("the clock moved %d rounds; only what was left (%d) should", moved, second.Endpoint.target-midnight)
	}
}

// TestPostgresClockNetTravelStandingStill (story-flow plan stage 7): a travel note with no time passed is quiet for two closed rounds
// and a line at the third (health_travel_still_rounds); passing time quiets it.
func TestPostgresClockNetTravelStandingStill(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, _, _, annTok, benTok, base := scheduledPair(t, "Pg Travel", "2027-03-03T10:00:00Z")
	if c, j := pgCall(t, "POST", "/api/gm/scene", gm, map[string]interface{}{"campaign_id": lobby, "travel": "north along the river road"}); c != 200 {
		t.Fatalf("the travel note: %d %v", c, j)
	}
	for i := 1; i <= 3; i++ {
		closeRoundBySearches(t, base, gm, annTok, benTok)
		flags, err := clockFlags(lobby, 3)
		if err != nil {
			t.Fatal(err)
		}
		if want := i >= 3; (len(flags) == 1 && flags[0].Key == "clock_travel") != want || (!want && len(flags) != 0) {
			t.Errorf("after %d closed rounds: %v", i, flags)
		}
	}
	pgCall(t, "POST", "/api/gm/pass-time", gm, map[string]interface{}{"campaign_id": lobby, "minutes": 120})
	if flags, _ := clockFlags(lobby, 3); len(flags) != 0 {
		t.Errorf("after time passed: %v", flags)
	}
}
