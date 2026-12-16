package main

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The pattern fires at timing_pattern_min late turns of the newest timing_pattern_turns (7 of 10 by default) and stays quiet at
// one fewer; its median is the turns' median delay. On time is on_time_minutes or less (3 by default).
func TestLateTimingPattern(t *testing.T) {
	cfg := timingSettings{healthSettings: healthSettings{OnTimeMinutes: 3}, Turns: 10, Min: 7}
	seven := []float64{5, 5, 5, 5, 5, 5, 5, 1, 1, 1}
	if p, ok := lateTimingPattern(seven, cfg); !ok || p.Late != 7 || p.Turns != 10 || p.Median != 5 {
		t.Errorf("7 of 10 late: %+v %v", p, ok)
	}
	six := []float64{5, 5, 5, 5, 5, 5, 3, 1, 1, 1} // 3 minutes is on time
	if p, ok := lateTimingPattern(six, cfg); ok || p.Late != 6 {
		t.Errorf("6 of 10 late: %+v %v", p, ok)
	}
	if _, ok := lateTimingPattern(nil, cfg); ok {
		t.Error("no turns gave a pattern")
	}
}

// The owner's lateness plan, points 3, 5 and 6 (Dec 14 2026): a seat whose newest sent turns keep coming late gets its own line in
// my-turn and in the heartbeat's index; a seat whose rounds keep going to a stand-in gets the stand-in line (with or without a
// running schedule); a GM whose resolutions keep coming late gets a line in gm/status; seats and a GM on time get none.
func TestPostgresTimingLines(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "timinglines", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `UPDATE lobbies SET schedule_state = 'on' WHERE id = $1`, camp)
	pgExec(t, `UPDATE campaign_seats SET joined_at = NOW() - INTERVAL '2 days' WHERE lobby_id = $1`, camp)
	// the fight's own rounds fall before the seats joined, so only the rounds below are due
	pgExec(t, `UPDATE campaign_rounds SET opened_at = opened_at - INTERVAL '30 days', closed_at = closed_at - INTERVAL '30 days' WHERE lobby_id = $1`, camp)
	var maxp int
	db.QueryRow(`SELECT max_players FROM lobbies WHERE id = $1`, camp).Scan(&maxp)
	sched, ok := scheduleOf(maxp)
	if !ok {
		t.Fatalf("no schedule for %d seats", maxp)
	}
	minute := map[int]int{}
	for _, c := range chars {
		var seat int
		db.QueryRow(`SELECT seat FROM campaign_seats WHERE lobby_id = $1 AND character_id = $2`, camp, c).Scan(&seat)
		m, ok := sched.seatMinute(seat)
		if !ok {
			t.Fatalf("seat %d has no minute", seat)
		}
		minute[c] = m
	}

	// 12 closed rounds over the last 12 hours. The first seat sends in the newest 10, 7 of them 5 minutes late and 3 a minute late;
	// the second sends in 8 (4 late, too few for the pattern) and a stand-in takes the other 4 (4 of 12, over 25%). Every turn is
	// resolved 10 minutes after the GM's check-in, but the two oldest are resolved on time: the GM's newest 10 are all late.
	now := time.Now().UTC()
	late := 0
	for i := 0; i < 12; i++ {
		opened := now.Add(-time.Duration(12-i) * time.Hour).Truncate(time.Hour).Add(-10 * time.Minute)
		var rid int
		if err := db.QueryRow(`INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'noncombat', $2, $3, $3, $4) RETURNING id`,
			camp, i+10, opened, opened.Add(55*time.Minute)).Scan(&rid); err != nil {
			t.Fatalf("insert round: %v", err)
		}
		send := func(c int, delay time.Duration) {
			sent := seatSlot(opened, minute[c]).Add(delay)
			resolved := sent
			if due, ok := firstAtOrAfter(gmCheckInsOf(sched, sent.Add(-time.Minute), sent.Add(2*time.Hour)), sent); ok {
				resolved = due.Add(10 * time.Minute)
				if i < 2 {
					resolved = due.Add(time.Minute)
				}
			}
			if _, err := db.Exec(`INSERT INTO round_submissions (round_id, character_id, step, method, path, body, what, story, submitted_at, status, resolved_at)
				VALUES ($1, $2, 1, 'POST', '/api/action', '{}', 'act', true, $3, 'applied', $4)`, rid, c, sent, resolved); err != nil {
				t.Fatalf("insert submission: %v", err)
			}
		}
		if i >= 2 {
			d := time.Minute
			if late < 7 {
				d, late = 5*time.Minute, late+1
			}
			send(chars[0], d)
		}
		if i%3 == 0 {
			if _, err := db.Exec(`INSERT INTO turn_results (round_id, combatant_id, how, at) VALUES ($1, $2, 'stand_in', $3)`, rid, chars[1], opened.Add(50*time.Minute)); err != nil {
				t.Fatalf("insert stand-in: %v", err)
			}
		} else {
			d := time.Minute
			if i%3 == 1 {
				d = 6 * time.Minute
			}
			send(chars[1], d)
		}
	}

	wantLate := fmt.Sprintf("Your last 10 turns came a median 5 minutes after your %s check-in (7 of them more than 3 minutes). Set your wake for %s or %s.",
		minuteText(minute[chars[0]]), minuteText((minute[chars[0]]+59)%60), minuteText(minute[chars[0]]))
	wantStood := fmt.Sprintf("4 of your 12 rounds in the last %d hours were taken by a stand-in.", adminOptionInt("health_player_window_hours"))

	_, mt := pgCall(t, "GET", "/api/my-turn", toks[0], nil)
	if got := fmt.Sprint(mt["timing"]); !strings.Contains(got, wantLate) || strings.Contains(got, "stand-in") {
		t.Errorf("late seat's my-turn timing: %v", mt["timing"])
	}
	_, mt = pgCall(t, "GET", "/api/my-turn?view=short", toks[1], nil)
	if got := fmt.Sprint(mt["timing"]); !strings.Contains(got, wantStood+" Your check-in is "+minuteText(minute[chars[1]])+".") || strings.Contains(got, "median") {
		t.Errorf("stood-in seat's my-turn timing: %v", mt["timing"])
	}
	_, hb := pgCall(t, "GET", "/api/heartbeat", toks[0], nil)
	if got := fmt.Sprint(hb["campaigns_as_player"]); !strings.Contains(got, wantLate) {
		t.Errorf("heartbeat index: %v", got)
	}
	_, st := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?campaign_id=%d", camp), gm, nil)
	if got := fmt.Sprint(st["timing"]); !strings.Contains(got, "Your last 10 resolutions came a median 10 minutes after your check-in (10 of them more than 3 minutes)") ||
		!strings.Contains(got, strings.Join(minutesText(sched.GM), " ")) {
		t.Errorf("gm/status timing: %v", st["timing"])
	}

	// A paused schedule measures nothing against check-in times: the late line and the GM's line go, the stand-in line stays
	// without its check-in.
	pgExec(t, `UPDATE lobbies SET schedule_state = 'paused' WHERE id = $1`, camp)
	if _, mt = pgCall(t, "GET", "/api/my-turn", toks[0], nil); mt["timing"] != nil {
		t.Errorf("paused, late seat: %v", mt["timing"])
	}
	_, mt = pgCall(t, "GET", "/api/my-turn", toks[1], nil)
	if got := fmt.Sprint(mt["timing"]); !strings.Contains(got, wantStood) || strings.Contains(got, "check-in") {
		t.Errorf("paused, stood-in seat: %v", mt["timing"])
	}
	if _, st = pgCall(t, "GET", fmt.Sprintf("/api/gm/status?campaign_id=%d&view=full", camp), gm, nil); st["timing"] != nil {
		t.Errorf("paused, gm/status: %v", st["timing"])
	}
}

// adminOptionInts reads several options in one query and answers each as adminOptionInt does: the stored number, else the default
// (unset, or stored text that is not a number).
func TestPostgresAdminOptionInts(t *testing.T) {
	testPostgres(t)
	var had sql.NullString
	db.QueryRow(`SELECT value FROM admin_options WHERE key = 'timing_pattern_turns'`).Scan(&had)
	db.Exec(`DELETE FROM admin_options WHERE key IN ('timing_pattern_turns', 'timing_pattern_min')`)
	t.Cleanup(func() {
		db.Exec(`DELETE FROM admin_options WHERE key IN ('timing_pattern_turns', 'timing_pattern_min')`)
		if had.Valid {
			db.Exec(`INSERT INTO admin_options (key, value) VALUES ('timing_pattern_turns', $1)`, had.String)
		}
	})
	pgExec(t, `INSERT INTO admin_options (key, value) VALUES ('timing_pattern_turns', '12')`)
	o := adminOptionInts("timing_pattern_turns", "timing_pattern_min")
	if o["timing_pattern_turns"] != 12 || o["timing_pattern_min"] != 7 || o["timing_pattern_turns"] != adminOptionInt("timing_pattern_turns") {
		t.Errorf("stored and default: %v", o)
	}
	pgExec(t, `UPDATE admin_options SET value = 'many' WHERE key = 'timing_pattern_turns'`)
	if o = adminOptionInts("timing_pattern_turns"); o["timing_pattern_turns"] != 10 || adminOptionInt("timing_pattern_turns") != 10 {
		t.Errorf("not a number: %v", o)
	}
}
