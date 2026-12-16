package main

// Campaign Health rework (Dec 10): participation windows, median/average delay after check-in slot, too-few-turns guard,
// and worst-first health color/reasons for GET /api/admin/health. Settings live in adminOptionDefs (admin_role_2024.go).

import (
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

type healthSettings struct {
	WaitMinutes           int
	GraceMinutes          int // health_gm_wait_grace_minutes: past the GM's check-in before a wait due at it is late (gmWaitOf)
	RedAfterMinutes       int
	OnTimeMinutes         int
	PlayerWindowHours     int
	GMWindowShortHours    int
	GMWindowLongHours     int
	OnTimePct             int
	StandInPct            int
	MissedInARow          int
	MinTurns              int
	NoNarrationHours      int
	NarrationRoundsYellow int
	NarrationRoundsRed    int
	PartyAbsentPct        int
	GMAutoNudgeMinutes    int
	GMAutoWantedMinutes   int
	TravelStillRounds     int
	RulingSharePct        int
}

func loadHealthSettings() healthSettings {
	return healthSettings{
		WaitMinutes:           adminOptionInt("health_wait_minutes"),
		GraceMinutes:          adminOptionInt("health_gm_wait_grace_minutes"),
		RedAfterMinutes:       adminOptionInt("health_red_after_minutes"),
		OnTimeMinutes:         adminOptionInt("health_on_time_minutes"),
		PlayerWindowHours:     adminOptionInt("health_player_window_hours"),
		GMWindowShortHours:    adminOptionInt("health_gm_window_short_hours"),
		GMWindowLongHours:     adminOptionInt("health_gm_window_long_hours"),
		OnTimePct:             adminOptionInt("health_on_time_pct"),
		StandInPct:            adminOptionInt("health_stand_in_pct"),
		MissedInARow:          adminOptionInt("health_missed_in_a_row"),
		MinTurns:              adminOptionInt("health_min_turns"),
		NoNarrationHours:      adminOptionInt("health_no_narration_hours"),
		NarrationRoundsYellow: adminOptionInt("health_narration_rounds_yellow"),
		NarrationRoundsRed:    adminOptionInt("health_narration_rounds_red"),
		PartyAbsentPct:        adminOptionInt("health_party_absent_pct"),
		GMAutoNudgeMinutes:    adminOptionInt("gm_auto_nudge_minutes"),
		GMAutoWantedMinutes:   adminOptionInt("gm_auto_wanted_minutes"),
		TravelStillRounds:     adminOptionInt("health_travel_still_rounds"),
		RulingSharePct:        adminOptionInt("health_ruling_share_pct"),
	}
}

type participationStats struct {
	TurnsDue               int     `json:"turns_due"`
	SentCount              int     `json:"sent_count"` // the turns sent (resolved, for a GM): on time is counted of these, never of stand-ins
	OnTimeCount            int     `json:"on_time_count"`
	OnTimePct              int     `json:"on_time_pct"`
	AvgMinutesAfterSlot    float64 `json:"avg_minutes_after_slot"`
	MedianMinutesAfterSlot float64 `json:"median_minutes_after_slot"`
	StandInCount           int     `json:"stand_in_count,omitempty"`
	StandInPct             int     `json:"stand_in_pct,omitempty"`
	TooFew                 bool    `json:"too_few"`
	// BelowTarget: enough turns, and on time under health_on_time_pct (a scheduled campaign) or stand-ins over health_stand_in_pct;
	// the page highlights only these (quiet by default)
	BelowTarget bool `json:"below_target"`
}

// onTimeMeasured: enough sent turns to judge on time by (a seat with mostly stand-ins is the stand-in reason's, never also late).
func (st participationStats) onTimeMeasured(minTurns int) bool {
	return !st.TooFew && st.SentCount >= minTurns
}

// markBelowTarget sets st.BelowTarget by the yellow lines (the same ones campaignHealthReasons flags).
func markBelowTarget(st *participationStats, scheduled, standIns bool, cfg healthSettings) {
	st.BelowTarget = (scheduled && st.onTimeMeasured(cfg.MinTurns) && st.OnTimePct < cfg.OnTimePct) || (!st.TooFew && standIns && st.StandInPct > cfg.StandInPct)
}

type playerParticipation struct {
	CharacterID        int    `json:"character_id"`
	CharacterName      string `json:"character_name"`
	Seat               int    `json:"seat,omitempty"`
	SeatMinute         *int   `json:"seat_minute,omitempty"`
	CheckIn            string `json:"check_in,omitempty"`
	SubmittedThisRound bool   `json:"submitted_this_round"`
	MissedInARow       int    `json:"missed_in_a_row"`
	participationStats
}

type gmParticipation struct {
	ShortWindowHours int                `json:"short_window_hours"`
	LongWindowHours  int                `json:"long_window_hours"`
	Short            participationStats `json:"short"`
	Long             participationStats `json:"long"`
}

type campaignParticipation struct {
	PlayerWindowHours int                   `json:"player_window_hours"`
	MinTurns          int                   `json:"min_turns"`
	Players           []playerParticipation `json:"players"`
	GM                gmParticipation       `json:"gm"`
}

type healthTicket struct {
	ID       int
	Severity string
	Title    string
}

type healthWait struct {
	Since time.Time
	Who   string
	What  string
}

type healthFacts struct {
	Status              string
	ScheduleState       string
	Scheduled           bool
	Now                 time.Time
	GMName              string
	GMAwayUntil         *time.Time
	GMAwayReason        string
	GMNudgedAt          *time.Time
	GMWantedAt          *time.Time
	GMStallSince        *time.Time
	LastNarrationAt     *time.Time
	NarrationRounds     int         // rounds closed outside a fight since the newest narration (storyStaleness)
	NarrationSinceRound int         // the last round the story page covers
	InFight             bool        // a fight is open: the Narrating line is not checked
	GMCheckIns          []time.Time // check-ins covering oldest wait .. now
	Waits               []healthWait
	GMOverdueMsg        string
	GMOverdueAt         *time.Time
	Players             []playerParticipation
	GMShort             participationStats
	OpenTickets         []healthTicket
	OldestQuestion      *healthQuestion   // the oldest unanswered question (health_story_2024.go)
	ClockFlags          []healthClockFlag // the clock safety net's lines (health_story_2024.go)
}

// summarizeDelays: delays holds one entry per sent turn (its minutes after its slot), so on time is a share of the sent turns
// (the admin agent, Dec 14: a stood-in round is the stand-in reason's alone, never also "not on time").
func summarizeDelays(turnsDue, onTimeCount, standInCount, minTurns int, delays []float64, includeStandIns bool) participationStats {
	st := participationStats{
		TurnsDue:     turnsDue,
		SentCount:    len(delays),
		OnTimeCount:  onTimeCount,
		StandInCount: standInCount,
		TooFew:       turnsDue < minTurns,
	}
	if st.SentCount > 0 {
		st.OnTimePct = (onTimeCount * 100) / st.SentCount
	}
	if turnsDue > 0 {
		if includeStandIns {
			st.StandInPct = (standInCount * 100) / turnsDue
		}
	}
	if len(delays) > 0 {
		sum := 0.0
		for _, d := range delays {
			sum += d
		}
		st.AvgMinutesAfterSlot = math.Round((sum/float64(len(delays)))*10) / 10
		st.MedianMinutesAfterSlot = math.Round(medianMinutes(delays)*10) / 10
	}
	return st
}

// medianMinutes: the median of delays (not empty).
func medianMinutes(delays []float64) float64 {
	sorted := append([]float64(nil), delays...)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 0 {
		return (sorted[mid-1] + sorted[mid]) / 2
	}
	return sorted[mid]
}

// onTime: whether a turn's or a resolution's delay, in minutes, is on time by c.OnTimeMinutes. Health and the timing lines
// (timing_pattern_2024.go) both ask it here, each with its own window: Health's health_on_time_minutes (loadHealthSettings), the
// timing lines' on_time_minutes (loadTimingSettings).
func (c healthSettings) onTime(delay float64) bool { return delay <= float64(c.OnTimeMinutes) }

// standInsOver: whether a seat's stand-ins in the window are too many (health_stand_in_pct, once the window has health_min_turns
// rounds): Health's yellow reason and the player's own stand-in line (timing_pattern_2024.go).
func (p participationStats) standInsOver(cfg healthSettings) bool {
	return !p.TooFew && p.StandInPct > cfg.StandInPct
}

// sentTurnDelay: how many minutes after its seat's check-in a turn was sent (a turn sent early counts as 0).
func sentTurnDelay(openedAt, sentAt time.Time, seatMin int) float64 {
	return math.Max(0, sentAt.Sub(seatSlot(openedAt, seatMin)).Minutes())
}

// gmResolveDelay: how many minutes after the GM's first check-in at or after a turn was sent the GM resolved it (early counts as
// 0); ok is false when no GM check-in falls within two hours of the send.
func gmResolveDelay(s schedule, sentAt, resolvedAt time.Time) (float64, bool) {
	due, ok := firstAtOrAfter(gmCheckInsOf(s, sentAt.Add(-time.Minute), sentAt.Add(2*time.Hour)), sentAt)
	if !ok {
		return 0, false
	}
	return math.Max(0, resolvedAt.Sub(due).Minutes()), true
}

// healthReason: one reason on a Campaign Health card. Key names the same reason from one reading to the next (the same wait, the same
// player's stand-ins) and Measure says how bad it is, in Unit, so a settled flag (health_settled_2024.go) tells a new reason, or one
// that has grown, from the one an admin agreed to leave.
type healthReason struct {
	Text    string  `json:"text"`
	Key     string  `json:"key"`
	Measure float64 `json:"measure"`
	Unit    string  `json:"unit"` // healthMinutes, healthCount, healthPctUp, healthPctDown, or "" (there or not)
}

// the units of a healthReason's Measure
const (
	healthMinutes = "minutes"  // a wait or a quiet spell: worse as it grows
	healthCount   = "count"    // rounds missed, players absent: worse as it grows
	healthPctUp   = "pct_up"   // a percentage that is worse higher (stand-ins)
	healthPctDown = "pct_down" // a percentage that is worse lower (on time)
)

// reasonTexts: the reasons' words, in order.
func reasonTexts(rs []healthReason) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.Text
	}
	return out
}

// campaignHealthReasons is the decision rule: the color, and each reason with its key and measure (worst first).
func campaignHealthReasons(f healthFacts, cfg healthSettings) (string, []healthReason) {
	gmName := f.GMName
	if gmName == "" {
		gmName = "the GM"
	}

	// GREY: not running on purpose (inactive/finished, paused schedule, or GM inside announced away window).
	if f.Status != "" && f.Status != "active" {
		return "grey", []healthReason{{Text: fmt.Sprintf("Campaign not running (%s)", f.Status), Key: "not_running"}}
	}
	if f.ScheduleState == schedulePaused {
		return "grey", []healthReason{{Text: "Paused: turn schedule paused by the GM", Key: "paused"}}
	}
	if f.GMAwayUntil != nil && f.GMAwayUntil.After(f.Now) {
		msg := fmt.Sprintf("Paused: GM away until %s", easternClock(*f.GMAwayUntil))
		if strings.TrimSpace(f.GMAwayReason) != "" {
			msg += " (" + strings.TrimSpace(f.GMAwayReason) + ")"
		}
		return "grey", []healthReason{{Text: msg, Key: "gm_away"}}
	}

	var redReasons []healthReason
	var yellowReasons []healthReason
	mins := func(since time.Time) float64 { return math.Floor(f.Now.Sub(since).Minutes()) }
	stalled := 0.0
	if f.GMStallSince != nil {
		stalled = mins(*f.GMStallSince)
	}

	// 1. GM wanted (gm_auto_wanted_minutes) -> RED; GM nudge (gm_auto_nudge_minutes) -> YELLOW.
	if f.GMWantedAt != nil {
		dur := ""
		if f.GMStallSince != nil {
			dur = " (" + waitedFor(f.Now.Sub(*f.GMStallSince)) + ")"
		}
		redReasons = append(redReasons, healthReason{fmt.Sprintf("GM wanted: %s has owed work%s", gmName, dur), "gm_wanted", stalled, healthMinutes})
	} else if f.GMNudgedAt != nil && (f.GMStallSince == nil || !f.GMNudgedAt.Before(*f.GMStallSince)) {
		dur := ""
		if f.GMStallSince != nil {
			dur = " for " + waitedFor(f.Now.Sub(*f.GMStallSince))
		}
		yellowReasons = append(yellowReasons, healthReason{fmt.Sprintf("GM nudge sent: %s has owed work%s", gmName, dur), "gm_nudged", stalled, healthMinutes})
	} else if f.GMStallSince != nil && f.Now.Sub(*f.GMStallSince) >= time.Duration(cfg.GMAutoNudgeMinutes)*time.Minute && len(f.Waits) > 0 {
		yellowReasons = append(yellowReasons, healthReason{fmt.Sprintf("GM nudge threshold reached: %s has owed work for %s", gmName, waitedFor(f.Now.Sub(*f.GMStallSince))), "gm_nudge_due", stalled, healthMinutes})
	}

	// 2. Oldest wait on the GM, timed by gmWaitOf (scheduled: from the GM's check-in it was due at, yellow health_gm_wait_grace_minutes
	// after it; red at the next check-in or red_after_minutes past it, whichever later; unscheduled: wait_minutes = yellow;
	// red_after_minutes = red).
	var oldest *healthWait
	for i := range f.Waits {
		if oldest == nil || f.Waits[i].Since.Before(oldest.Since) {
			oldest = &f.Waits[i]
		}
	}
	if oldest != nil {
		who := oldest.Who
		if who == "" {
			who = "a player"
		}
		what := strings.ReplaceAll(oldest.What, "_", " ")
		if what == "" {
			what = "turn"
		}
		gw := gmWaitOf(oldest.Since, f.Scheduled, f.GMCheckIns, cfg)
		waitDur := waitedFor(gw.waited(f.Now))
		line := healthReason{"", "wait:" + who + ":" + what, mins(gw.Start), healthMinutes}
		red := !f.Now.Before(gw.RedAt)
		switch {
		case gw.CheckIn != nil:
			line.Text = fmt.Sprintf("Waiting on %s %s: %s's %s since the %s check-in", gmName, waitDur, who, what, clockText(*gw.CheckIn))
		case red:
			line.Text = fmt.Sprintf("Waiting on %s %s: %s's %s (limit %dm)", gmName, waitDur, who, what, cfg.RedAfterMinutes)
		default:
			line.Text = fmt.Sprintf("Waiting on %s %s: %s's %s (limit %dm)", gmName, waitDur, who, what, cfg.WaitMinutes)
		}
		if red {
			redReasons = append(redReasons, line)
		} else if !f.Now.Before(gw.LateAt) {
			yellowReasons = append(yellowReasons, line)
		}
	}
	// the check-in view's GM-overdue turn (checkInAt) is a wait due at that check-in: the same rule times it
	if f.GMOverdueMsg != "" && f.GMOverdueAt != nil {
		gw := gmWaitOf(*f.GMOverdueAt, f.Scheduled, f.GMCheckIns, cfg)
		msg := healthReason{fmt.Sprintf("%s (%s ago)", f.GMOverdueMsg, waitedFor(gw.waited(f.Now))), "gm_overdue", mins(gw.Start), healthMinutes}
		if !f.Now.Before(gw.RedAt) {
			redReasons = append(redReasons, msg)
		} else if !f.Now.Before(gw.LateAt) {
			yellowReasons = append(yellowReasons, msg)
		}
	}

	// 3. Narrating, separate from resolving turns (owner, Dec 10): rounds closed with no gm/narrate since (health_narration_rounds_
	// yellow/red), or health_no_narration_hours without one on a running schedule -> its own color; fires with nobody waiting.
	quiet := 0.0
	if f.LastNarrationAt != nil {
		quiet = mins(*f.LastNarrationAt)
	}
	switch col, why := narratingLine(f, cfg); col {
	case "red":
		redReasons = append(redReasons, healthReason{why, "narrating", quiet, healthMinutes})
	case "yellow":
		yellowReasons = append(yellowReasons, healthReason{why, "narrating", quiet, healthMinutes})
	}

	// 4. Party missed-round streaks and participation flags.
	var streakNames []string
	var playerYellows []healthReason
	for _, p := range f.Players {
		if p.MissedInARow >= cfg.MissedInARow {
			streakNames = append(streakNames, p.CharacterName)
			playerYellows = append(playerYellows, healthReason{fmt.Sprintf("%s missed %d rounds in a row", p.CharacterName, p.MissedInARow), "missed:" + p.CharacterName, float64(p.MissedInARow), healthCount})
		}
		if f.Scheduled && p.onTimeMeasured(cfg.MinTurns) && p.OnTimePct < cfg.OnTimePct {
			playerYellows = append(playerYellows, healthReason{fmt.Sprintf("%s on time %d%% in %dh (%d of %d sent)", p.CharacterName, p.OnTimePct, cfg.PlayerWindowHours, p.OnTimeCount, p.SentCount), "on_time:" + p.CharacterName, float64(p.OnTimePct), healthPctDown})
		}
		if !p.TooFew {
			if p.standInsOver(cfg) {
				playerYellows = append(playerYellows, healthReason{fmt.Sprintf("%s had %d%% stand-ins in %dh (%d of %d)", p.CharacterName, p.StandInPct, cfg.PlayerWindowHours, p.StandInCount, p.TurnsDue), "stand_ins:" + p.CharacterName, float64(p.StandInPct), healthPctUp})
			}
		}
	}
	if len(f.Players) > 0 && len(streakNames)*100 > len(f.Players)*cfg.PartyAbsentPct {
		redReasons = append(redReasons, healthReason{fmt.Sprintf("%d of %d living party members missed %d+ rounds in a row (%s)", len(streakNames), len(f.Players), cfg.MissedInARow, strings.Join(streakNames, ", ")), "party_absent", float64(len(streakNames)), healthCount})
	}
	yellowReasons = append(yellowReasons, playerYellows...)

	// 5. GM 12h on-time < health_on_time_pct (when >= health_min_turns) -> YELLOW.
	if f.Scheduled && f.GMShort.onTimeMeasured(cfg.MinTurns) && f.GMShort.OnTimePct < cfg.OnTimePct {
		yellowReasons = append(yellowReasons, healthReason{fmt.Sprintf("GM %s on time %d%% in %dh (%d of %d)", gmName, f.GMShort.OnTimePct, cfg.GMWindowShortHours, f.GMShort.OnTimeCount, f.GMShort.SentCount), "gm_on_time", float64(f.GMShort.OnTimePct), healthPctDown})
	}

	// 6. Open S1/S2 tickets tied to the campaign -> YELLOW with "#id".
	for _, tk := range f.OpenTickets {
		yellowReasons = append(yellowReasons, healthReason{Text: fmt.Sprintf("Open %s ticket #%d: %s", tk.Severity, tk.ID, tk.Title), Key: fmt.Sprintf("ticket:%d", tk.ID)})
	}

	// 7. The oldest unanswered question, once the GM's narrations have passed over it (questionPassedNarrations) -> YELLOW.
	if q := f.OldestQuestion; q != nil && q.Narrations >= questionPassedNarrations {
		yellowReasons = append(yellowReasons, healthReason{fmt.Sprintf("%s, through %d narrations", questionLine(*q, f.Now), q.Narrations),
			fmt.Sprintf("question:%d", q.ID), float64(q.Narrations), healthCount})
	}

	// 8. The clock safety net: an agreed endpoint unapplied after a round closed, travel with the clock standing still -> YELLOW.
	for _, cf := range f.ClockFlags {
		yellowReasons = append(yellowReasons, healthReason{cf.Text, cf.Key, float64(cf.Rounds), healthCount})
	}

	if len(redReasons) > 0 {
		return "red", append(redReasons, yellowReasons...)
	}
	if len(yellowReasons) > 0 {
		return "yellow", yellowReasons
	}
	return "green", nil
}

// loadCampaignParticipation computes player (48h) and GM (12h/48h) participation for one campaign using 2 queries.
func loadCampaignParticipation(lobby int, party []glanceSeat, w waitClock, cfg healthSettings) (campaignParticipation, error) {
	out := campaignParticipation{
		PlayerWindowHours: cfg.PlayerWindowHours,
		MinTurns:          cfg.MinTurns,
		Players:           make([]playerParticipation, 0, len(party)),
		GM: gmParticipation{
			ShortWindowHours: cfg.GMWindowShortHours,
			LongWindowHours:  cfg.GMWindowLongHours,
		},
	}

	var maxPlayers int
	db.QueryRow(`SELECT COALESCE(max_players, 0) FROM lobbies WHERE id = $1`, lobby).Scan(&maxPlayers)
	sched, schedOK := scheduleOf(maxPlayers)

	// Query 1: closed rounds in player window + each living character's stand-in and earliest non-withdrawn submission.
	playerCutoff := w.now.Add(-time.Duration(cfg.PlayerWindowHours) * time.Hour)
	type pAccum struct {
		turnsDue  int
		onTime    int
		standIns  int
		delays    []float64
		seatMin   *int
		submitted bool
	}
	byChar := map[int]*pAccum{}
	for _, g := range party {
		if g.Dead {
			continue
		}
		acc := &pAccum{submitted: g.Status == "submitted"}
		if g.Seat > 0 && schedOK {
			if m, ok := sched.seatMinute(g.Seat); ok {
				mm := m
				acc.seatMin = &mm
			}
		}
		byChar[g.ID] = acc
	}

	if len(byChar) > 0 {
		rows, err := db.Query(`
			SELECT c.id, r.opened_at,
				EXISTS (SELECT 1 FROM turn_results t WHERE t.round_id = r.id AND t.combatant_id = c.id AND t.how = 'stand_in') AS stand_in,
				(SELECT MIN(s.submitted_at) FROM round_submissions s WHERE s.round_id = r.id AND s.character_id = c.id AND s.status <> 'withdrawn') AS sub_at
			FROM characters c
			JOIN campaign_seats cs ON cs.lobby_id = c.lobby_id AND cs.character_id = c.id
			JOIN campaign_rounds r ON r.lobby_id = c.lobby_id AND r.closed_at IS NOT NULL AND r.closed_at >= $2 AND r.opened_at >= cs.joined_at
			WHERE c.lobby_id = $1 AND c.deleted_at IS NULL AND NOT COALESCE(c.is_dead, false)`, lobby, playerCutoff)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var cid int
			var openedAt time.Time
			var standIn bool
			var subAt sql.NullTime
			if err := rows.Scan(&cid, &openedAt, &standIn, &subAt); err != nil {
				rows.Close()
				return out, err
			}
			acc := byChar[cid]
			if acc == nil {
				continue
			}
			acc.turnsDue++
			if standIn {
				acc.standIns++
			}
			if subAt.Valid && acc.seatMin != nil {
				delay := sentTurnDelay(openedAt, subAt.Time, *acc.seatMin)
				acc.delays = append(acc.delays, delay)
				if cfg.onTime(delay) {
					acc.onTime++
				}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}

	for _, g := range party {
		if g.Dead {
			continue
		}
		acc := byChar[g.ID]
		st := summarizeDelays(acc.turnsDue, acc.onTime, acc.standIns, cfg.MinTurns, acc.delays, true)
		markBelowTarget(&st, w.scheduled, true, cfg)
		out.Players = append(out.Players, playerParticipation{
			CharacterID:        g.ID,
			CharacterName:      g.Name,
			Seat:               g.Seat,
			SeatMinute:         acc.seatMin,
			CheckIn:            g.CheckIn,
			SubmittedThisRound: acc.submitted,
			MissedInARow:       g.InARow,
			participationStats: st,
		})
	}

	// Query 2: resolved submissions for GM responsiveness over max(short, long) hours.
	maxGMHours := cfg.GMWindowLongHours
	if cfg.GMWindowShortHours > maxGMHours {
		maxGMHours = cfg.GMWindowShortHours
	}
	gmLongCutoff := w.now.Add(-time.Duration(cfg.GMWindowLongHours) * time.Hour)
	gmShortCutoff := w.now.Add(-time.Duration(cfg.GMWindowShortHours) * time.Hour)
	gmMaxCutoff := w.now.Add(-time.Duration(maxGMHours) * time.Hour)

	var shortDue, shortOnTime, longDue, longOnTime int
	var shortDelays, longDelays []float64
	rows, err := db.Query(`
		SELECT s.submitted_at, s.resolved_at
		FROM round_submissions s
		JOIN campaign_rounds r ON r.id = s.round_id
		WHERE r.lobby_id = $1
		  AND s.status IN ('applied', 'stood', 'refused', 'ruled')
		  AND s.resolved_at IS NOT NULL
		  AND s.resolved_at >= $2`, lobby, gmMaxCutoff)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var subAt, resAt time.Time
		if err := rows.Scan(&subAt, &resAt); err != nil {
			rows.Close()
			return out, err
		}
		delay := 0.0
		onTime := false
		if w.scheduled {
			if d, ok := gmResolveDelay(w.in.Sched, subAt, resAt); ok {
				delay, onTime = d, cfg.onTime(d)
			}
		}
		if !resAt.Before(gmLongCutoff) {
			longDue++
			if onTime {
				longOnTime++
			}
			if w.scheduled {
				longDelays = append(longDelays, delay)
			}
		}
		if !resAt.Before(gmShortCutoff) {
			shortDue++
			if onTime {
				shortOnTime++
			}
			if w.scheduled {
				shortDelays = append(shortDelays, delay)
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	out.GM.Short = summarizeDelays(shortDue, shortOnTime, 0, cfg.MinTurns, shortDelays, false)
	out.GM.Long = summarizeDelays(longDue, longOnTime, 0, cfg.MinTurns, longDelays, false)
	markBelowTarget(&out.GM.Short, w.scheduled, false, cfg)
	markBelowTarget(&out.GM.Long, w.scheduled, false, cfg)
	return out, nil
}

func campaignOpenPriorityTickets(lobby int) ([]healthTicket, error) {
	rows, err := db.Query(`
		SELECT id, UPPER(severity), title
		FROM tickets
		WHERE campaign_id = $1
		  AND UPPER(severity) IN ('S1', 'S2')
		  AND status IN ('open', 'in_progress', 'needs_info')
		ORDER BY UPPER(severity), id`, lobby)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []healthTicket
	for rows.Next() {
		var t healthTicket
		if err := rows.Scan(&t.ID, &t.Severity, &t.Title); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// easternClock: a time as the owner reads it, in US Eastern ("6:00 PM ET"; another day "Dec 11, 6:00 PM ET").
func easternClock(t time.Time) string {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		return t.UTC().Format("3:04 PM UTC")
	}
	et, now := t.In(loc), time.Now().In(loc)
	if et.YearDay() == now.YearDay() && et.Year() == now.Year() {
		return et.Format("3:04 PM") + " ET"
	}
	return et.Format("Jan 2, 3:04 PM") + " ET"
}
