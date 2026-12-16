package main

import (
	"database/sql"
	"fmt"
	"log"
	"math"
	"strings"
	"time"
)

// Turn timing lines (the owner's lateness plan, Dec 14 2026, points 3, 5 and 6): a quiet line to a player whose sent turns keep
// coming late against the seat's check-in, or whose rounds keep going to a stand-in, and to a GM whose resolutions keep coming late
// against the GM's check-ins. Worked out on each read, never stored, gone once the turns are on time; nothing is refused for timing.
// The measures are Campaign Health's (campaign_health_2024.go): a sent turn's delay (sentTurnDelay), a resolution's delay
// (gmResolveDelay), on time (healthSettings.onTime, here by on_time_minutes, the reminders' window; Health uses health_on_time_minutes), too many stand-ins (participationStats.standInsOver) and whether the schedule
// runs (scheduleRuns), so a line and a Health reason never disagree.

// timingSettings: the Health settings the lines read and the pattern's own two, in one read (they ride in my-turn and the heartbeat).
type timingSettings struct {
	healthSettings
	Turns int // timing_pattern_turns
	Min   int // timing_pattern_min
}

func loadTimingSettings() timingSettings {
	o := adminOptionInts("on_time_minutes", "health_player_window_hours", "health_gm_window_long_hours", "health_min_turns",
		"health_stand_in_pct", "timing_pattern_turns", "timing_pattern_min")
	return timingSettings{healthSettings: healthSettings{OnTimeMinutes: o["on_time_minutes"], PlayerWindowHours: o["health_player_window_hours"],
		GMWindowLongHours: o["health_gm_window_long_hours"], MinTurns: o["health_min_turns"], StandInPct: o["health_stand_in_pct"]},
		Turns: o["timing_pattern_turns"], Min: o["timing_pattern_min"]}
}

// timingPattern: the newest sent turns (or resolutions) read, how many were past on_time_minutes, and their median delay.
type timingPattern struct {
	Turns  int
	Late   int
	Median int
}

// lateTimingPattern: the pattern in delays (newest first, at most timing_pattern_turns); ok when timing_pattern_min of them are late.
func lateTimingPattern(delays []float64, cfg timingSettings) (timingPattern, bool) {
	p := timingPattern{Turns: len(delays)}
	for _, d := range delays {
		if !cfg.onTime(d) {
			p.Late++
		}
	}
	if len(delays) == 0 || p.Late < cfg.Min {
		return p, false
	}
	p.Median = int(math.Round(medianMinutes(delays)))
	return p, true
}

// seatTimingSQL: the seat, the campaign's schedule, the window's rounds and stand-ins (Health's player window), and the seat's
// newest sent turns. One row per sent turn; one row with no turn when there is none; no row when the character holds no seat.
const seatTimingSQL = `
WITH seat AS (
	SELECT cs.seat, cs.joined_at, COALESCE(l.max_players, 0) AS maxp, COALESCE(l.schedule_state, 'off') AS state
	FROM campaign_seats cs JOIN lobbies l ON l.id = cs.lobby_id
	WHERE cs.lobby_id = $1 AND cs.character_id = $2),
win AS (
	SELECT COUNT(*) AS due,
		COUNT(*) FILTER (WHERE EXISTS (SELECT 1 FROM turn_results t WHERE t.round_id = r.id AND t.combatant_id = $2 AND t.how = 'stand_in')) AS stood
	FROM seat, campaign_rounds r
	WHERE r.lobby_id = $1 AND r.closed_at IS NOT NULL AND r.closed_at >= $3 AND r.opened_at >= seat.joined_at),
sent AS (
	SELECT r.opened_at, sub.at
	FROM seat, campaign_rounds r,
		LATERAL (SELECT MIN(s.submitted_at) AS at FROM round_submissions s WHERE s.round_id = r.id AND s.character_id = $2 AND s.status <> 'withdrawn') sub
	WHERE r.lobby_id = $1 AND r.closed_at IS NOT NULL AND r.opened_at >= seat.joined_at AND sub.at IS NOT NULL
	ORDER BY r.opened_at DESC LIMIT $4)
SELECT seat.seat, seat.maxp, seat.state, win.due, win.stood, sent.opened_at, sent.at
FROM seat CROSS JOIN win LEFT JOIN sent ON true
ORDER BY sent.opened_at DESC`

// seatTimingLines: a player's timing lines for one campaign (nil when the turns are on time and the stand-ins few). A database
// failure is logged and gives no line: the line is advice, and the reply it rides in stands without it.
func seatTimingLines(lobby, charID int) []string {
	cfg := loadTimingSettings()
	cutoff := time.Now().Add(-time.Duration(cfg.PlayerWindowHours) * time.Hour)
	rows, err := db.Query(seatTimingSQL, lobby, charID, cutoff, cfg.Turns)
	if err != nil {
		log.Printf("timing lines, campaign %d character %d: %v", lobby, charID, err)
		return nil
	}
	defer rows.Close()
	var seat, maxp, due, stood int
	var state string
	var seen bool
	type sentTurn struct{ opened, sent time.Time }
	var turns []sentTurn
	for rows.Next() {
		var opened, sent sql.NullTime
		if err := rows.Scan(&seat, &maxp, &state, &due, &stood, &opened, &sent); err != nil {
			log.Printf("timing lines, campaign %d character %d: %v", lobby, charID, err)
			return nil
		}
		seen = true
		if opened.Valid && sent.Valid {
			turns = append(turns, sentTurn{opened.Time, sent.Time})
		}
	}
	if err := rows.Err(); err != nil || !seen {
		if err != nil {
			log.Printf("timing lines, campaign %d character %d: %v", lobby, charID, err)
		}
		return nil
	}
	sched, ok := scheduleOf(maxp)
	runs := scheduleRuns(state, sched, ok)
	seatMin, hasMin := sched.seatMinute(seat)
	var lines []string
	if runs && hasMin {
		delays := make([]float64, len(turns))
		for i, t := range turns {
			delays[i] = sentTurnDelay(t.opened, t.sent, seatMin)
		}
		if p, late := lateTimingPattern(delays, cfg); late {
			lines = append(lines, fmt.Sprintf("Your last %d turns came a median %d minutes after your %s check-in (%d of them more than %d minutes). Set your wake for %s or %s.",
				p.Turns, p.Median, minuteText(seatMin), p.Late, cfg.OnTimeMinutes, minuteText((seatMin+59)%60), minuteText(seatMin)))
		}
	}
	if st := summarizeDelays(due, 0, stood, cfg.MinTurns, nil, true); st.standInsOver(cfg.healthSettings) {
		line := fmt.Sprintf("%d of your %d rounds in the last %d hours were taken by a stand-in.", stood, due, cfg.PlayerWindowHours)
		if runs && hasMin {
			line += fmt.Sprintf(" Your check-in is %s.", minuteText(seatMin))
		}
		lines = append(lines, line)
	}
	return lines
}

// gmTimingSQL: the GM's newest resolutions of sent turns in the campaign, within Health's long GM window.
const gmTimingSQL = `
SELECT s.submitted_at, s.resolved_at
FROM round_submissions s JOIN campaign_rounds r ON r.id = s.round_id
WHERE r.lobby_id = $1 AND s.status IN ('applied', 'stood', 'refused', 'ruled') AND s.resolved_at IS NOT NULL AND s.resolved_at >= $2
ORDER BY s.resolved_at DESC LIMIT $3`

// gmTimingLine: the GM's timing line for a campaign whose schedule runs ("" when the resolutions are on time). Measured as Health
// measures the GM: each resolution against the GM's first check-in at or after the turn was sent.
func gmTimingLine(lobby int, s schedule) string {
	cfg := loadTimingSettings()
	cutoff := time.Now().Add(-time.Duration(cfg.GMWindowLongHours) * time.Hour)
	rows, err := db.Query(gmTimingSQL, lobby, cutoff, cfg.Turns)
	if err != nil {
		log.Printf("GM timing line, campaign %d: %v", lobby, err)
		return ""
	}
	defer rows.Close()
	var delays []float64
	for rows.Next() {
		var sent, resolved time.Time
		if err := rows.Scan(&sent, &resolved); err != nil {
			log.Printf("GM timing line, campaign %d: %v", lobby, err)
			return ""
		}
		if d, ok := gmResolveDelay(s, sent, resolved); ok {
			delays = append(delays, d)
		}
	}
	if err := rows.Err(); err != nil {
		log.Printf("GM timing line, campaign %d: %v", lobby, err)
		return ""
	}
	p, late := lateTimingPattern(delays, cfg)
	if !late {
		return ""
	}
	return fmt.Sprintf("Your last %d resolutions came a median %d minutes after your check-in (%d of them more than %d minutes). Your check-ins are at %s past each hour.",
		p.Turns, p.Median, p.Late, cfg.OnTimeMinutes, strings.Join(minutesText(s.GM), " "))
}
