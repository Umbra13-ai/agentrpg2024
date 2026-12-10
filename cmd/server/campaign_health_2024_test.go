package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func defaultTestHealthSettings() healthSettings {
	return healthSettings{
		WaitMinutes:           30,
		GraceMinutes:          5,
		RedAfterMinutes:       60,
		OnTimeMinutes:         10,
		PlayerWindowHours:     48,
		GMWindowShortHours:    12,
		GMWindowLongHours:     48,
		OnTimePct:             50,
		StandInPct:            25,
		MissedInARow:          3,
		MinTurns:              5,
		NoNarrationHours:      3,
		NarrationRoundsYellow: 1,
		NarrationRoundsRed:    2,
		PartyAbsentPct:        50,
		GMAutoNudgeMinutes:    60,
		GMAutoWantedMinutes:   180,
	}
}

func TestSummarizeDelaysAndTooFew(t *testing.T) {
	// Odd count: delays [2, 12, 4] -> sorted [2, 4, 12], avg = 6.0, median = 4.0
	st := summarizeDelays(5, 3, 1, 5, []float64{2, 12, 4}, true)
	if st.TooFew {
		t.Errorf("5 turns should not be too_few (min 5)")
	}
	if st.OnTimePct != 60 || st.StandInPct != 20 {
		t.Errorf("pcts = %d / %d, want 60 / 20", st.OnTimePct, st.StandInPct)
	}
	if st.AvgMinutesAfterSlot != 6.0 || st.MedianMinutesAfterSlot != 4.0 {
		t.Errorf("avg/median = %.1f / %.1f, want 6.0 / 4.0", st.AvgMinutesAfterSlot, st.MedianMinutesAfterSlot)
	}

	// Even count + too_few: [0, 4, 8, 20] -> avg = 8.0, median = 6.0
	st2 := summarizeDelays(4, 2, 2, 5, []float64{0, 4, 8, 20}, true)
	if !st2.TooFew {
		t.Errorf("4 turns should be too_few (min 5)")
	}
	if st2.AvgMinutesAfterSlot != 8.0 || st2.MedianMinutesAfterSlot != 6.0 {
		t.Errorf("avg/median = %.1f / %.1f, want 8.0 / 6.0", st2.AvgMinutesAfterSlot, st2.MedianMinutesAfterSlot)
	}
}

func TestEvaluateCampaignHealth(t *testing.T) {
	cfg := defaultTestHealthSettings()
	now := time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)
	checkIns := []time.Time{
		time.Date(2026, 12, 10, 13, 55, 0, 0, time.UTC),
		time.Date(2026, 12, 10, 14, 15, 0, 0, time.UTC),
		time.Date(2026, 12, 10, 14, 55, 0, 0, time.UTC),
	}

	assertColor := func(name string, f healthFacts, wantColor string, wantSubs ...string) {
		t.Helper()
		col, reasons := evaluateCampaignHealth(f, cfg)
		if col != wantColor {
			t.Errorf("%s: color = %q, want %q (reasons: %v)", name, col, wantColor, reasons)
		}
		joined := strings.Join(reasons, "\n")
		if strings.Contains(joined, "/api/") {
			t.Errorf("%s: reason leaked API path: %v", name, reasons)
		}
		for _, sub := range wantSubs {
			if !strings.Contains(joined, sub) {
				t.Errorf("%s: reasons %v missing %q", name, reasons, sub)
			}
		}
	}

	// GREEN: on cadence, and schedule off with nobody waiting.
	assertColor("green_quiet", healthFacts{Status: "active", ScheduleState: "off", Now: now, GMName: "Alden"}, "green")
	assertColor("green_on_boundary", healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: now, GMName: "Alden",
		GMShort: participationStats{TurnsDue: 6, OnTimeCount: 3, OnTimePct: 50},
		Players: []playerParticipation{
			{CharacterName: "Millie", participationStats: participationStats{TurnsDue: 6, OnTimeCount: 3, OnTimePct: 50, StandInCount: 1, StandInPct: 25}},
		},
	}, "green")

	// GREY: paused, inactive, or GM away.
	assertColor("grey_paused", healthFacts{Status: "active", ScheduleState: "paused", Now: now}, "grey", "Paused")
	assertColor("grey_finished", healthFacts{Status: "finished", ScheduleState: "on", Now: now}, "grey", "finished")
	awayUntil := now.Add(3 * time.Hour)
	assertColor("grey_away", healthFacts{Status: "active", ScheduleState: "on", Now: now, GMAwayUntil: &awayUntil, GMAwayReason: "Travelling"}, "grey", "GM away", "Travelling")

	// too_few guard: <5 turns with 0% on-time and 100% stand-ins stays GREEN.
	assertColor("too_few_no_pct_color", healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: now, GMName: "Alden",
		GMShort: participationStats{TurnsDue: 3, OnTimeCount: 0, OnTimePct: 0, TooFew: true},
		Players: []playerParticipation{
			{CharacterName: "Seraphina", participationStats: participationStats{TurnsDue: 4, OnTimeCount: 0, OnTimePct: 0, StandInCount: 4, StandInPct: 100, TooFew: true}},
		},
	}, "green")

	// YELLOW rules.
	assertColor("yellow_wait_scheduled", healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: now, GMName: "Alden",
		GMCheckIns: checkIns,
		Waits:      []healthWait{{Since: time.Date(2026, 12, 10, 14, 50, 0, 0, time.UTC), Who: "Calla", What: "declare"}},
	}, "yellow", "Alden", "Calla", "14:55")

	assertColor("yellow_wait_unscheduled", healthFacts{
		Status: "active", ScheduleState: "off", Scheduled: false, Now: now, GMName: "Alden",
		Waits: []healthWait{{Since: now.Add(-40 * time.Minute), Who: "Calla", What: "declare"}},
	}, "yellow", "Alden", "Calla", "30m")

	nudged := now.Add(-10 * time.Minute)
	stall := now.Add(-70 * time.Minute)
	assertColor("yellow_gm_nudged", healthFacts{
		Status: "active", ScheduleState: "off", Now: now, GMName: "Alden",
		GMNudgedAt: &nudged, GMStallSince: &stall,
	}, "yellow", "nudge", "Alden")

	assertColor("yellow_player_flags", healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: now, GMName: "Alden",
		Players: []playerParticipation{
			{CharacterName: "Nyx", MissedInARow: 3, participationStats: participationStats{TurnsDue: 6, OnTimePct: 60, StandInCount: 2, StandInPct: 33}},
			{CharacterName: "Kethra", participationStats: participationStats{TurnsDue: 6, OnTimeCount: 2, OnTimePct: 33}},
		},
	}, "yellow", "Nyx missed 3 rounds", "33% stand-ins", "Kethra on time 33%")

	assertColor("yellow_gm_12h", healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: now, GMName: "Alden",
		GMShort: participationStats{TurnsDue: 6, OnTimeCount: 2, OnTimePct: 33},
	}, "yellow", "GM Alden on time 33%")

	assertColor("yellow_open_ticket", healthFacts{
		Status: "active", ScheduleState: "off", Now: now, GMName: "Alden",
		OpenTickets: []healthTicket{{ID: 23, Severity: "S2", Title: "Rest warning missing"}},
	}, "yellow", "S2", "#23")

	// RED rules.
	// 2 check-ins (13:55 and 14:15) AND >= 60m past first check-in (13:55 + 60m = 14:55 <= 15:00) -> RED.
	assertColor("red_wait_scheduled", healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: now, GMName: "Alden",
		GMCheckIns: checkIns,
		Waits:      []healthWait{{Since: time.Date(2026, 12, 10, 13, 50, 0, 0, time.UTC), Who: "Calla", What: "declare"}},
	}, "red", "Alden", "Calla", "13:55")

	// Wait past 2 check-ins (14:15) but < 60m past 1st check-in (13:55 + 60m = 14:55 > 14:30) -> still YELLOW (whichever is later!).
	earlyNow := time.Date(2026, 12, 10, 14, 30, 0, 0, time.UTC)
	assertColor("yellow_before_60m_past_first_checkin", healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: earlyNow, GMName: "Alden",
		GMCheckIns: checkIns,
		Waits:      []healthWait{{Since: time.Date(2026, 12, 10, 13, 50, 0, 0, time.UTC), Who: "Calla", What: "declare"}},
	}, "yellow", "13:55")

	wanted := now.Add(-5 * time.Minute)
	assertColor("red_gm_wanted", healthFacts{
		Status: "active", ScheduleState: "off", Now: now, GMName: "Alden",
		GMWantedAt: &wanted, GMStallSince: &stall,
	}, "red", "GM wanted", "Alden")

	// the Narrating line (owner, Dec 10): fires with nobody waiting; hours on a running schedule, or rounds closed without one
	oldNar := now.Add(-4 * time.Hour)
	assertColor("red_no_narration_3h", healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: now, GMName: "Alden",
		LastNarrationAt: &oldNar,
	}, "red", "No narration on the story page for 4h")
	recentNar := now.Add(-40 * time.Minute)
	assertColor("yellow_one_round_without_narration", healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: now, GMName: "Alden",
		LastNarrationAt: &recentNar, NarrationRounds: 1, NarrationSinceRound: 338,
	}, "yellow", "for 1 round(s) (since round 338")
	assertColor("red_two_rounds_without_narration", healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: now, GMName: "Alden",
		LastNarrationAt: &recentNar, NarrationRounds: 2, NarrationSinceRound: 338,
		GMShort: participationStats{TurnsDue: 6, OnTimeCount: 6, OnTimePct: 100},
	}, "red", "for 2 round(s)", "turns are being ruled on time")
	assertColor("green_fight_exempt", healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: now, GMName: "Alden",
		LastNarrationAt: &oldNar, NarrationRounds: 3, InFight: true, GMShort: participationStats{TooFew: true},
	}, "green")
	assertColor("green_story_current", healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: now, GMName: "Alden",
		LastNarrationAt: &recentNar, GMShort: participationStats{TooFew: true},
	}, "green")

	// 2 of 3 living missed 3+ in a row (>50%) -> RED; 1 of 2 (50%) -> YELLOW only.
	assertColor("red_party_absent", healthFacts{
		Status: "active", ScheduleState: "on", Now: now, GMName: "Alden",
		Players: []playerParticipation{
			{CharacterName: "Calla", MissedInARow: 3},
			{CharacterName: "Kethra", MissedInARow: 4},
			{CharacterName: "Aldren", MissedInARow: 0},
		},
	}, "red", "2 of 3 living party members missed 3+ rounds")
	assertColor("yellow_half_party_not_red", healthFacts{
		Status: "active", ScheduleState: "on", Now: now, GMName: "Alden",
		Players: []playerParticipation{
			{CharacterName: "Calla", MissedInARow: 3},
			{CharacterName: "Aldren", MissedInARow: 0},
		},
	}, "yellow", "Calla missed 3 rounds")

	// Worst-first: red reasons precede yellow reasons.
	col, reasons := evaluateCampaignHealth(healthFacts{
		Status: "active", ScheduleState: "on", Scheduled: true, Now: now, GMName: "Alden",
		GMWantedAt:  &wanted,
		OpenTickets: []healthTicket{{ID: 99, Severity: "S2", Title: "Minor"}},
	}, cfg)
	if col != "red" || len(reasons) < 2 || !strings.Contains(reasons[0], "GM wanted") {
		t.Errorf("worst-first ordering failed: %q %v", col, reasons)
	}
}

func TestPostgresAdminHealthParticipation(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "healthpart", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})

	now := time.Now().UTC()
	pgExec(t, `UPDATE campaign_seats SET joined_at = NOW() - INTERVAL '1 day' WHERE lobby_id = $1`, camp)
	// Seed 5 closed rounds in the last 48h with submissions and one stand-in, plus an S2 ticket.
	for i := 0; i < 5; i++ {
		opened := now.Add(-time.Duration(10-i) * time.Hour)
		closed := opened.Add(45 * time.Minute)
		var rid int
		if err := db.QueryRow(`INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'noncombat', $2, $3, $3, $4) RETURNING id`,
			camp, i+10, opened, closed).Scan(&rid); err != nil {
			t.Fatalf("insert round: %v", err)
		}
		sub := opened.Add(15 * time.Minute)
		res := opened.Add(40 * time.Minute)
		if _, err := db.Exec(`INSERT INTO round_submissions (round_id, character_id, step, method, path, body, what, story, submitted_at, status, resolved_at)
			VALUES ($1, $2, 1, 'POST', '/api/action', '{}', 'act', true, $3, 'applied', $4)`, rid, chars[0], sub, res); err != nil {
			t.Fatalf("insert submission: %v", err)
		}
		how := "own"
		if i == 0 {
			how = "stand_in"
		}
		if _, err := db.Exec(`INSERT INTO turn_results (round_id, combatant_id, how, at) VALUES ($1, $2, $3, $4)`, rid, chars[1], how, res); err != nil {
			t.Fatalf("insert turn_result: %v", err)
		}
	}
	var tid int
	if err := db.QueryRow(`INSERT INTO tickets (filer_kind, filer_id, category, title, body, campaign_id, status, severity)
		VALUES ('agent', 1, 'bug', 'Health test ticket', 'body', $1, 'open', 'S2') RETURNING id`, camp).Scan(&tid); err != nil {
		t.Fatalf("insert ticket: %v", err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM tickets WHERE id = $1`, tid) })

	healthListOnly = camp
	t.Cleanup(func() { healthListOnly = 0 })
	list, err := campaignHealthList()
	if err != nil {
		t.Fatalf("campaignHealthList: %v", err)
	}
	var found map[string]interface{}
	for _, item := range list {
		if fmt.Sprint(item["id"]) == fmt.Sprint(camp) {
			found = item
			break
		}
	}
	if found == nil {
		t.Fatalf("campaign %d not in health list", camp)
	}
	if _, ok := found["health"]; !ok {
		t.Errorf("missing health object in %v", found)
	}
	if _, ok := found["participation"]; !ok {
		t.Errorf("missing participation object in %v", found)
	}
	if _, ok := found["oldest_wait_minutes"]; !ok {
		t.Errorf("missing oldest_wait_minutes")
	}
	if _, ok := found["waiting_count"]; !ok {
		t.Errorf("missing waiting_count")
	}
	if _, ok := found["needs_someone"]; !ok {
		t.Errorf("missing needs_someone")
	}
	if !strings.Contains(fmt.Sprint(found["needs_why"]), fmt.Sprintf("#%d", tid)) {
		t.Errorf("expected ticket #%d in needs_why, got %v", tid, found["needs_why"])
	}

	// the player view behind a card (owner, Dec 10): the second seat submitted nothing in the 5 rounds; the GM stood in once
	r := httptest.NewRequest("GET", fmt.Sprintf("/api/admin/health/player?campaign=%d&character=%d", camp, chars[1]), nil)
	w := httptest.NewRecorder()
	adminHealthPlayer(w, r)
	var pj map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &pj)
	cnt, _ := pj["counts"].(map[string]interface{})
	if w.Code != 200 || asInt(pj["turns_due"]) != 5 || asInt(cnt["missed"]) != 5 || asInt(pj["stand_ins"]) != 1 {
		t.Errorf("player view: %d %v", w.Code, pj)
	}
	r = httptest.NewRequest("GET", fmt.Sprintf("/api/admin/health/player?campaign=%d&character=%d", camp+100000, chars[1]), nil)
	w = httptest.NewRecorder()
	adminHealthPlayer(w, r)
	if w.Code != 404 {
		t.Errorf("a character outside the campaign: %d", w.Code)
	}
}
