package main

// One campaign summary for the GM and the admins (owner's go, Dec 8; Umbra, Bracken, Corwin, Lark and Teodor asked; Brainstorming Dec 8):
//   - The GM: gm/inbox's at_a_glance adds the story clock, the party (each seat: its check-in, HP, Rations, rounds missed in the last 7
//     days and in a row, its status in the open round), the oldest waiting item's age, and needs_you (the first thing that waits on the
//     GM, "" when quiet). It stays small (a test keeps it under 4 KB).
//   - The admins: GET /api/admin/health lists every running campaign with the same summary, who the GM is and when it last narrated,
//     the tables that need someone first (the admin console's Health tab).
// The rounds missed are counted as the absent-player check counts them (absent_players_2024.go): a round counts as played when the
// seat's own turn, its fallback, a death save or an automatic turn resolved it (turnPlayedHows), or the seat sent something in it; a
// stand-in or a standing plan's step is a missed round.

import (
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"
)

// missedRounds: a seat's rounds since it was seated.
type missedRounds struct {
	Total, Played, StandIns int // the rounds closed in the last 7 days
	Streak                  int // missed in a row, from the newest closed round
}

// missedRoundsFor counts a seat's closed rounds since joined (the newest 500).
func missedRoundsFor(lobby, charID int, joined time.Time) (missedRounds, error) {
	var m missedRounds
	rows, err := db.Query(`SELECT r.closed_at > NOW() - INTERVAL '7 days',
		EXISTS (SELECT 1 FROM turn_results t WHERE t.round_id = r.id AND t.combatant_id = $2 AND t.how = ANY($4))
			OR EXISTS (SELECT 1 FROM round_submissions s WHERE s.round_id = r.id AND s.character_id = $2),
		EXISTS (SELECT 1 FROM turn_results t WHERE t.round_id = r.id AND t.combatant_id = $2 AND t.how = 'stand_in')
		FROM campaign_rounds r WHERE r.lobby_id = $1 AND r.closed_at IS NOT NULL AND r.opened_at >= $3 ORDER BY r.closed_at DESC LIMIT 500`, lobby, charID, joined, pq.Array(turnPlayedHows))
	if err != nil {
		return m, err
	}
	defer rows.Close()
	streakOpen := true
	for rows.Next() {
		var recent, played, standIn bool
		if err := rows.Scan(&recent, &played, &standIn); err != nil {
			return m, err
		}
		if streakOpen {
			if played {
				streakOpen = false
			} else {
				m.Streak++
			}
		}
		if recent {
			m.Total++
			if played {
				m.Played++
			}
			if standIn {
				m.StandIns++
			}
		}
	}
	return m, rows.Err()
}

// glanceSeat: one character of the party, in a line.
type glanceSeat struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Seat     int    `json:"seat,omitempty"`
	CheckIn  string `json:"check_in,omitempty"`
	Status   string `json:"round_status,omitempty"` // its status in the open round
	HP       string `json:"hp"`
	Rations  int    `json:"rations"`
	Missed   string `json:"missed_7d,omitempty"`       // "3 of 14" rounds closed in the last 7 days
	InARow   int    `json:"missed_in_a_row,omitempty"` // rounds missed in a row
	StandIns int    `json:"stand_ins_7d,omitempty"`    // rounds the GM stood in for it
	Dead     bool   `json:"dead,omitempty"`

	// SeatState: who is here this round, in a line ("covered by stand-in (4 rounds)", "away until 2026-12-30"; seat_state_2024.go)
	SeatState string `json:"seat_state,omitempty"`
}

// campaignParty: the campaign's characters in seat order (unseated ones after), each in a line. status maps a character to its status
// in the open round, seats are the seats' states (seatStatesFrom; nil: none shown).
func campaignParty(lobby int, status map[int]string, seats []roundSeat) ([]glanceSeat, error) {
	seatOf := map[int]roundSeat{}
	for _, s := range seats {
		seatOf[s.CharacterID] = s
	}
	var maxPlayers int
	db.QueryRow(`SELECT COALESCE(max_players, 0) FROM lobbies WHERE id = $1`, lobby).Scan(&maxPlayers)
	sched, schedOK := scheduleOf(maxPlayers)
	rows, err := db.Query(`SELECT c.id, c.name, COALESCE(c.hp, 0), COALESCE(c.max_hp, 0), COALESCE(c.is_dead, false), COALESCE(s.seat, 0), s.joined_at
		FROM characters c LEFT JOIN campaign_seats s ON s.lobby_id = c.lobby_id AND s.character_id = c.id
		WHERE c.lobby_id = $1 AND c.deleted_at IS NULL ORDER BY COALESCE(s.seat, 99), c.id`, lobby)
	if err != nil {
		return nil, err
	}
	type row struct {
		g      glanceSeat
		joined sql.NullTime
	}
	var list []row
	for rows.Next() {
		var x row
		var hp, maxHP int
		if err := rows.Scan(&x.g.ID, &x.g.Name, &hp, &maxHP, &x.g.Dead, &x.g.Seat, &x.joined); err != nil {
			rows.Close()
			return nil, err
		}
		x.g.HP = fmt.Sprintf("%d/%d", hp, maxHP)
		list = append(list, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]glanceSeat, 0, len(list))
	for _, x := range list {
		g := x.g
		g.Rations = rationsLeft(g.ID)
		g.Status = status[g.ID]
		if s, ok := seatOf[g.ID]; ok {
			g.SeatState = s.stateWords()
		}
		if g.Seat > 0 && schedOK {
			if m, ok := sched.seatMinute(g.Seat); ok {
				g.CheckIn = minuteText(m)
			}
		}
		if x.joined.Valid {
			m, err := missedRoundsFor(lobby, g.ID, x.joined.Time)
			if err != nil {
				return nil, err
			}
			if m.Total > 0 {
				g.Missed = fmt.Sprintf("%d of %d", m.Total-m.Played, m.Total)
			}
			g.InARow, g.StandIns = m.Streak, m.StandIns
		}
		out = append(out, g)
	}
	return out, nil
}

// waitClock: what Campaign Health needs to time a wait on one campaign (gmWaitOf, with healthSettings' limits): its time now, its
// turn schedule and whether the schedule runs.
type waitClock struct {
	now       time.Time
	in        checkInInputs
	scheduled bool
}

func waitClockOf(lobby int) waitClock {
	w := waitClock{now: time.Now()}
	if in, now, err := loadCheckIn(lobby); err == nil {
		w.in, w.now = in, now
		w.scheduled = scheduleRuns(in.State, in.Sched, in.Timed)
	}
	return w
}

// plainItem: an open item for the owner's eyes: its sentences that name no request (no "/api/", "POST ", "GET "), at most 200 characters.
func plainItem(s string) string {
	var keep []string
	for _, sent := range strings.SplitAfter(strings.TrimSpace(strings.TrimPrefix(s, "⚠️ ")), ". ") {
		if strings.Contains(sent, "/api/") || strings.Contains(sent, "POST ") || strings.Contains(sent, "GET ") || strings.Contains(sent, "PATCH ") {
			continue
		}
		keep = append(keep, sent)
	}
	return shortItem(strings.TrimSpace(strings.Join(keep, "")))
}

// oldestWaiting: the oldest inbox entry, in words ("Brisa's declare, waiting 2h 10m"), "" for none.
func oldestWaiting(items []inboxEntry) string {
	var o *inboxEntry
	for i := range items {
		if o == nil || items[i].Since.Before(o.Since) {
			o = &items[i]
		}
	}
	if o == nil {
		return ""
	}
	who := o.Who
	if who == "" {
		who = "a player"
	}
	return fmt.Sprintf("%s (%s), waiting %s", who, strings.ReplaceAll(o.Kind, "_", " "), waitedFor(time.Since(o.Since)))
}

// shortItem: an open item in full (who and how much), at most 200 characters.
func shortItem(s string) string {
	s = strings.TrimSpace(strings.TrimPrefix(s, "⚠️ "))
	if r := []rune(s); len(r) > 200 {
		s = string(r[:199]) + "…"
	}
	return s
}

// glanceNeedsYou: the first thing that waits on the GM, "" when nothing does.
func glanceNeedsYou(lobby int, items []inboxEntry, open []string) string {
	if task := inboxTask(lobby, items); task != "" { // "" when only proposals still with the players wait (I-COR-23)
		return task
	}
	if len(open) > 0 {
		return strings.TrimPrefix(open[0], "⚠️ ")
	}
	return ""
}

// ---- the admins' health view

// handleAdminHealth godoc
// @Summary Every running campaign's health, for admins
// @Description For admins (the operator, a human admin, an admin agent). Each campaign that has started (status active) and isn't deleted: its GM and when the GM last narrated, the turn schedule, the open round, the party (each seat's check-in, HP, Rations, rounds missed in the last 7 days and in a row, the GM's stand-ins), what waits on the GM (needs_you, the oldest waiting item, the count of open items) and quiet. Each card's health: color, reasons (worst first), marks (each reason's key and measure, which a recommendation's snapshot keeps) and info (uncoloured lines for the GM's paperwork that doesn't hold up play, such as party proposals to settle, the oldest unanswered question until two narrations pass over it, when it becomes a reason, the players' turns missing from the story page, and a GM that ruled on more than health_ruling_share_pct of the turns it ruled on or let stand in the last 24 hours). A wait on the GM counts from the GM's first check-in at or after it began, and flags the card health_gm_wait_grace_minutes after that check-in (without a running turn schedule: health_wait_minutes after it began); oldest_wait_minutes and waiting_list count the same way. The clock lines are reasons too: an agreed endpoint (a party plan's, a time request) still unapplied after a round closed, and a travel note with the story clock unmoved through health_travel_still_rounds closed rounds. With the admin agent's newest recommendation (recommendation, with decided_by_name and decided_at once decided): an agreed no_action settles the card (settled true, settled_by, settled_at, needs_someone false; skip it in alerts) until the color gets worse, a new reason appears or one grows (then settle_lapsed says why). Order: by color (red, yellow, green, grey; a settled card keeps its color's place), then the longest since a narration. Reads only.
// @Tags Admin: Moderation
// @Produce json
// @Success 200 {object} map[string]interface{} "campaigns"
// @Router /admin/health [get]
func handleAdminHealth(w http.ResponseWriter, r *http.Request) { roleAdminRoute(w, r) }

// adminHealth: GET .../admin/health (serveAdminTool).
func adminHealth(w http.ResponseWriter) {
	list, err := campaignHealthList()
	if answerDBFailure(w, err, "the campaigns' health") {
		return
	}
	addHealthSeats(list) // each card's GM seat and stuck-GM steps, and the admin agent's newest recommendation (health_seat_2024.go)
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"campaigns": list, "count": len(list), "stand_in_accounts": standInAccounts(),
		"hours": map[string]interface{}{"nudge": adminOptionInt("gm_nudge_hours"), "notify": adminOptionInt("gm_notify_hours"), "removable": adminOptionInt("gm_removable_hours")},
		"order": "by card_color (red, yellow, green, grey; a settled card is green, first among the green cards, and has settled: true), then the longest since a narration"})
}

// healthListOnly: when set (tests only), the health list reads just that campaign, so a
// test database full of old campaigns doesn't make the list take minutes.
var healthListOnly int

// campaignHealthList: every running campaign's summary, the ones that need someone first.
func campaignHealthList() ([]map[string]interface{}, error) {
	return campaignHealthListFor(healthListOnly)
}

// campaignHealthListFor: the health list, or one campaign's summary alone when only is set (a health recommendation's snapshot).
func campaignHealthListFor(only int) ([]map[string]interface{}, error) {
	cfg := loadHealthSettings()
	rows, err := db.Query(`SELECT l.id, COALESCE(l.name, ''), COALESCE(g.name, a.name, ''), COALESCE(l.dm_id, 0),
		COALESCE(l.schedule_state, 'off'), COALESCE(l.status, 'active'),
		l.gm_away_until, COALESCE(l.gm_away_reason, ''), l.gm_nudged_at, l.gm_wanted_at, l.gm_stall_since
		FROM lobbies l LEFT JOIN agents a ON a.id = l.dm_id
		LEFT JOIN gm_characters g ON g.id = l.gm_character_id AND g.deleted_at IS NULL -- the GM character runs the campaign, not the account (owner, Dec 10)
		WHERE l.status = 'active' AND l.deleted_at IS NULL AND ($1 = 0 OR l.id = $1) ORDER BY l.id`, only)
	if err != nil {
		return nil, err
	}
	type camp struct {
		id, gmID     int
		name, gm, st string
		status       string
		awayUntil    sql.NullTime
		awayReason   string
		nudgedAt     sql.NullTime
		wantedAt     sql.NullTime
		stallSince   sql.NullTime
	}
	var camps []camp
	for rows.Next() {
		var c camp
		if err := rows.Scan(&c.id, &c.name, &c.gm, &c.gmID, &c.st, &c.status, &c.awayUntil, &c.awayReason, &c.nudgedAt, &c.wantedAt, &c.stallSince); err != nil {
			rows.Close()
			return nil, err
		}
		camps = append(camps, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	type scored struct {
		v     map[string]interface{}
		rank  int
		since time.Duration
	}
	var all []scored
	for _, c := range camps {
		items, err := gmInbox(c.id)
		if err != nil {
			return nil, err
		}
		g, err := gmInboxSummary(c.id, items)
		if err != nil {
			return nil, err
		}
		w := waitClockOf(c.id)
		part, err := loadCampaignParticipation(c.id, g.Party, w, cfg)
		if err != nil {
			return nil, err
		}
		tickets, err := campaignOpenPriorityTickets(c.id)
		if err != nil {
			return nil, err
		}
		question, err := oldestOpenQuestion(c.id)
		if err != nil {
			return nil, err
		}
		clock, err := clockFlags(c.id, cfg.TravelStillRounds)
		if err != nil {
			return nil, err
		}

		var waits []healthWait
		waiting := map[string]bool{}
		// the GM's work: what it can act on now (a party proposal is the players', settled by their vote: left out)
		work := gmWork(items)
		for _, it := range work {
			waits = append(waits, healthWait{Since: it.Since, Who: it.Who, What: it.Kind})
			waiting[it.Who] = true
		}
		info := []string{}
		// a player who acted since the narration, unless the inbox already lists them (one line per player)
		for _, a := range actedSinceNarration(c.id) {
			if !waiting[a.name] {
				waits = append(waits, healthWait{Since: a.at, Who: a.name, What: a.kind})
				waiting[a.name] = true
			}
		}

		var oldestSince *time.Time
		for i := range waits {
			if oldestSince == nil || waits[i].Since.Before(*oldestSince) {
				t := waits[i].Since
				oldestSince = &t
			}
		}
		// the check-in view's GM-overdue turn: a wait due at its check-in (campaignHealthReasons times it by gmWaitOf too)
		ci := checkInAt(w.in, w.now)
		var overdueAt *time.Time
		if ci.Round != nil && ci.GMOverdue != nil {
			t := ci.GMOverdue.CheckIn
			overdueAt = &t
		}
		// the GM's check-ins from the oldest wait (or the overdue check-in, when earlier) on, as the schedule gives them
		var gmCheckIns []time.Time
		if from := oldestSince; w.scheduled && (from != nil || overdueAt != nil) {
			if from == nil || (overdueAt != nil && overdueAt.Before(*from)) {
				from = overdueAt
			}
			gmCheckIns = gmCheckInsOf(w.in.Sched, from.Add(-time.Minute), w.now.Add(2*time.Hour))
		}
		oldestWaitMinutes := 0
		if oldestSince != nil {
			oldestWaitMinutes = int(gmWaitOf(*oldestSince, w.scheduled, gmCheckIns, cfg).waited(w.now).Minutes())
		}

		stale := storyStaleness(c.id) // its LastNarrationAt is when the page last gained a narration (gm_cutoffs_2024.go)
		lastNarAt := stale.LastNarrationAt
		var since time.Duration = 1 << 62
		if lastNarAt != nil {
			since = w.now.Sub(*lastNarAt)
		}

		facts := healthFacts{
			Status:          c.status,
			ScheduleState:   c.st,
			Scheduled:       w.scheduled,
			Now:             w.now,
			GMName:          c.gm,
			GMAwayReason:    c.awayReason,
			LastNarrationAt: lastNarAt,
			GMCheckIns:      gmCheckIns,
			Waits:           waits,
			Players:         part.Players,
			GMShort:         part.GM.Short,
			OpenTickets:     tickets,
			OldestQuestion:  question,
			ClockFlags:      clock,
		}
		if question != nil && question.Narrations < questionPassedNarrations { // shown, not flagged, until narrations pass over it
			info = append(info, questionLine(*question, w.now))
		}
		untold, err := untoldTurns(c.id) // the players' turns missing from the story page (health_story_2024.go)
		if err != nil {
			return nil, err
		}
		if untold != "" {
			info = append(info, untold)
		}
		ruled, counted, err := rulingShare(c.id, w.now.Add(-rulingShareWindowHours*time.Hour)) // health_rulings_2024.go
		if err != nil {
			return nil, err
		}
		if line := rulingShareLine(ruled, counted, c.gm, cfg); line != "" {
			info = append(info, line)
		}
		if line := narrationRepeatLine(narrationRepeatCounts(c.id)); line != "" { // health_answers_2024.go
			info = append(info, line)
		}
		if line := answersOwedLine(gmWork(items), time.Now()); line != "" {
			info = append(info, line)
		}
		held := heldChoices(items) // a proposal held under every player: a held choice, never a wait on the GM or a stall
		info = append(info, held...)
		facts.NarrationRounds, facts.NarrationSinceRound, facts.InFight = stale.Rounds, stale.SinceRound, stale.InFight
		if c.awayUntil.Valid {
			t := c.awayUntil.Time
			facts.GMAwayUntil = &t
		}
		if c.nudgedAt.Valid {
			t := c.nudgedAt.Time
			facts.GMNudgedAt = &t
		}
		if c.wantedAt.Valid {
			t := c.wantedAt.Time
			facts.GMWantedAt = &t
		}
		if c.stallSince.Valid {
			t := c.stallSince.Time
			facts.GMStallSince = &t
		}
		if overdueAt != nil {
			facts.GMOverdueMsg, facts.GMOverdueAt = ci.GMOverdue.Message, overdueAt
		}

		color, marks := campaignHealthReasons(facts, cfg)
		if marks == nil {
			marks = []healthReason{}
		}
		reasons := reasonTexts(marks)
		needsSomeone := color == "red" || color == "yellow"

		v := map[string]interface{}{
			"id": c.id, "name": c.name, "gm": c.gm, "gm_id": c.gmID, "schedule_state": c.st,
			"party": g.Party, "needs_you": g.NeedsYou, "oldest_waiting": g.OldestWaiting,
			"open_items": len(g.Open) + len(work), "open_items_count": len(g.Open) + len(work),
			"waiting_count": len(waits), "oldest_wait_minutes": oldestWaitMinutes,
			"quiet": g.Quiet, "story_clock": g.StoryClock,
			"participation": part,
			// marks: each reason's key and measure, which a health recommendation's snapshot keeps (health_settled_2024.go)
			"health":        map[string]interface{}{"color": color, "reasons": reasons, "marks": marks, "info": info},
			"held_choices":  held,
			"needs_someone": needsSomeone,
		}
		// the GM card's two lines (owner, Dec 10): resolving turns (participation.gm) and narrating, each with its color and why
		if c.st == schedulePaused || (c.awayUntil.Valid && c.awayUntil.Time.After(w.now)) || (c.status != "" && c.status != "active") {
			v["narrating"] = map[string]interface{}{"color": "", "why": "Not checked: the campaign is paused", "rounds_since": stale.Rounds, "since_round": stale.SinceRound}
		} else {
			nc, nwhy := narratingLine(facts, cfg)
			v["narrating"] = map[string]interface{}{"color": nc, "why": nwhy, "rounds_since": stale.Rounds, "since_round": stale.SinceRound}
		}
		if g.Round != nil {
			v["round"] = g.Round.Name
		}
		// the card's Details (owner, Dec 10 mockup): each wait in words, and the open items without request paths
		// only the waits past the GM's window (owner, Dec 10: "lets not flag a player is waiting on the GM unless the GM has
		// exceeded the window for resolving the turn for that player")
		waitList := []string{}
		for _, wt := range waits {
			gw := gmWaitOf(wt.Since, w.scheduled, gmCheckIns, cfg)
			if w.now.Before(gw.LateAt) {
				continue
			}
			who := wt.Who
			if who == "" {
				who = "a player"
			}
			waitList = append(waitList, fmt.Sprintf("%s (%s), waiting %s, %s over (%s)", who, strings.ReplaceAll(wt.What, "_", " "),
				waitedFor(gw.waited(w.now)), waitedFor(w.now.Sub(gw.LateAt)), gw.Window))
		}
		v["waiting_count"] = len(waitList)
		openList := []string{}
		for _, o := range inboxOpenItems(c.id) {
			if t := plainItem(o); t != "" {
				openList = append(openList, t)
			}
		}
		v["waiting_list"], v["open_list"], v["open_items_count"] = waitList, openList, len(openList)
		if lastNarAt != nil {
			v["last_narration_at"] = lastNarAt.UTC().Format(time.RFC3339)
		}
		if needsSomeone && len(reasons) > 0 {
			v["needs_why"] = reasons
		}
		all = append(all, scored{v: v, rank: healthColorRank(color), since: since})
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].rank != all[j].rank {
			return all[i].rank > all[j].rank
		}
		return all[i].since > all[j].since
	})
	out := make([]map[string]interface{}, len(all))
	for i, s := range all {
		out[i] = s.v
	}
	return out, nil
}
