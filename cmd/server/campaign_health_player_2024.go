package main

// campaign_health_player_2024.go: the data behind a player's Campaign Health card (owner, Dec 10: "click on something in player
// cards that are yellow or red and see the data behind the alert ... how much of a disruption the player is typically being").
// GET <admin tool>/health/player?campaign=<id>&character=<id> lists each closed round the seat owed in the last
// health_player_detail_hours: when the seat's slot was, when the player submitted, how many minutes after the slot, and whether
// the GM stood in. The same rounds and the same slot rule as the card's numbers (loadCampaignParticipation).
// Also: gmWaitOf, the one rule for when a wait is on the GM (the card's reasons, its Details list, the glance's oldest wait).

import (
	"database/sql"
	"net/http"
	"strconv"
	"time"
)

// seatSlot: the seat's turn time in a round opened at openedAt: the seat's minute in the round's hour, or the next hour's
// when that minute is already past.
func seatSlot(openedAt time.Time, seatMin int) time.Time {
	o := truncMinute(openedAt)
	slot := o.Truncate(time.Hour).Add(time.Duration(seatMin) * time.Minute)
	if !slot.After(o) {
		slot = slot.Add(time.Hour)
	}
	return slot
}

// gmWait: a wait on the GM as Campaign Health times it (gmWaitOf).
type gmWait struct {
	Start   time.Time  // when the wait starts counting: the GM check-in it was due at, or when it began without one
	CheckIn *time.Time // that check-in (a running turn schedule only)
	LateAt  time.Time  // from here the GM is late on it (yellow)
	RedAt   time.Time  // from here it is red
	Window  string     // LateAt in words ("the GM's 3:10 PM ET check-in + 15m", "limit 30m")
}

// gmWaitOf is the one rule for when a wait that began at since is on the GM (Dec 15: "Waiting on <GM> 7-28m" fired between a GM's
// check-ins while the GM was on schedule). On a campaign whose turn schedule runs, the wait starts at the GM's first check-in at or
// after since (gmCheckIns, from the schedule's own gmCheckInsOf; never worked out again here), is late health_gm_wait_grace_minutes
// after it, and red at the GM's next check-in after it or health_red_after_minutes past it, whichever is later. Without one (or with
// no check-in at or after since) it starts at since, is late after health_wait_minutes and red after health_red_after_minutes. Every
// line that reports a GM wait reads it: the card's wait and GM-overdue reasons (campaignHealthReasons), its Details list and the
// glance's oldest_wait_minutes (campaignHealthListFor).
func gmWaitOf(since time.Time, scheduled bool, gmCheckIns []time.Time, cfg healthSettings) gmWait {
	if scheduled {
		if g1, ok := firstAtOrAfter(gmCheckIns, since); ok {
			w := gmWait{Start: g1, CheckIn: &g1, LateAt: g1.Add(time.Duration(cfg.GraceMinutes) * time.Minute),
				RedAt:  g1.Add(time.Duration(cfg.RedAfterMinutes) * time.Minute),
				Window: "the GM's " + easternClock(g1) + " check-in + " + strconv.Itoa(cfg.GraceMinutes) + "m"}
			if g2, ok := firstAtOrAfter(gmCheckIns, g1.Add(time.Minute)); ok && g2.After(w.RedAt) {
				w.RedAt = g2
			}
			return w
		}
	}
	return gmWait{Start: since, LateAt: since.Add(time.Duration(cfg.WaitMinutes) * time.Minute),
		RedAt: since.Add(time.Duration(cfg.RedAfterMinutes) * time.Minute), Window: "limit " + strconv.Itoa(cfg.WaitMinutes) + "m"}
}

// waited: how long the wait has counted at now (0 before it starts).
func (w gmWait) waited(now time.Time) time.Duration {
	if now.Before(w.Start) {
		return 0
	}
	return now.Sub(w.Start)
}

type playerTurn struct {
	Round       int        `json:"round"`
	OpenedAt    time.Time  `json:"opened_at"`
	SlotAt      *time.Time `json:"slot_at,omitempty"`
	SubmittedAt *time.Time `json:"submitted_at,omitempty"`
	MinutesLate *int       `json:"minutes_after_slot,omitempty"`
	StandIn     bool       `json:"stand_in"`
	// Status: on_time, late, missed (nothing submitted; stand_in says whether the GM played the turn), or submitted (no schedule)
	Status string `json:"status"`
}

// handleAdminHealthPlayer godoc
// @Summary One player's turns behind their Campaign Health card, for admins
// @Description For admins. Each closed round the seat owed in the last health_player_detail_hours (default 168), oldest first: the seat's slot, when the player submitted, minutes after the slot, on_time / late / missed (or submitted, without a schedule) and whether the GM stood in; with the counts. Reads only.
// @Tags Admin: Moderation
// @Produce json
// @Param campaign query int true "Campaign ID"
// @Param character query int true "Character ID"
// @Success 200 {object} map[string]interface{} "turns"
// @Router /admin/health/player [get]
func handleAdminHealthPlayer(w http.ResponseWriter, r *http.Request) { roleAdminRoute(w, r) }

// adminHealthPlayer: GET .../health/player?campaign=&character= (serveAdminTool).
func adminHealthPlayer(w http.ResponseWriter, r *http.Request) {
	camp, _ := strconv.Atoi(r.URL.Query().Get("campaign"))
	char, _ := strconv.Atoi(r.URL.Query().Get("character"))
	if camp <= 0 || char <= 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "missing_fields", "message": "Send campaign and character."})
		return
	}
	cfg := loadHealthSettings()
	hours := adminOptionInt("health_player_detail_hours")
	var name string
	var seat sql.NullInt64
	var maxPlayers int
	err := db.QueryRow(`SELECT COALESCE(c.name, ''), cs.seat, COALESCE(l.max_players, 0) FROM characters c
		JOIN lobbies l ON l.id = c.lobby_id LEFT JOIN campaign_seats cs ON cs.lobby_id = c.lobby_id AND cs.character_id = c.id
		WHERE c.id = $1 AND c.lobby_id = $2`, char, camp).Scan(&name, &seat, &maxPlayers)
	if err == sql.ErrNoRows {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": "That character isn't in that campaign."})
		return
	}
	if answerDBFailure(w, err, "the player's turns") {
		return
	}
	turns, err := playerTurnHistory(camp, char, int(seat.Int64), maxPlayers, time.Now().Add(-time.Duration(hours)*time.Hour), cfg)
	if answerDBFailure(w, err, "the player's turns") {
		return
	}
	counts := map[string]int{"on_time": 0, "late": 0, "missed": 0, "submitted": 0}
	standIns := 0
	for _, t := range turns {
		counts[t.Status]++
		if t.StandIn {
			standIns++
		}
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{
		"character_id": char, "character_name": name, "campaign_id": camp,
		"window_hours": hours, "on_time_minutes": cfg.OnTimeMinutes,
		"turns": turns, "turns_due": len(turns), "counts": counts, "stand_ins": standIns,
	})
}

// playerTurnHistory: each closed round since cutoff that the seat owed (opened after the seat joined), oldest first.
func playerTurnHistory(lobby, char, seat, maxPlayers int, cutoff time.Time, cfg healthSettings) ([]playerTurn, error) {
	seatMin, hasSlot := -1, false
	if sched, ok := scheduleOf(maxPlayers); ok && seat > 0 {
		if m, ok := sched.seatMinute(seat); ok {
			seatMin, hasSlot = m, true
		}
	}
	rows, err := db.Query(`
		SELECT r.number, r.opened_at,
			EXISTS (SELECT 1 FROM turn_results t WHERE t.round_id = r.id AND t.combatant_id = c.id AND t.how = 'stand_in'),
			(SELECT MIN(s.submitted_at) FROM round_submissions s WHERE s.round_id = r.id AND s.character_id = c.id AND s.status <> 'withdrawn')
		FROM characters c
		JOIN campaign_seats cs ON cs.lobby_id = c.lobby_id AND cs.character_id = c.id
		JOIN campaign_rounds r ON r.lobby_id = c.lobby_id AND r.closed_at IS NOT NULL AND r.closed_at >= $3 AND r.opened_at >= cs.joined_at
		WHERE c.lobby_id = $1 AND c.id = $2
		ORDER BY r.opened_at`, lobby, char, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []playerTurn{}
	for rows.Next() {
		var t playerTurn
		var sub sql.NullTime
		if err := rows.Scan(&t.Round, &t.OpenedAt, &t.StandIn, &sub); err != nil {
			return nil, err
		}
		if hasSlot {
			s := seatSlot(t.OpenedAt, seatMin)
			t.SlotAt = &s
		}
		switch {
		case !sub.Valid:
			t.Status = "missed"
		case t.SlotAt == nil:
			t.Status = "submitted"
		default:
			d := int(sub.Time.Sub(*t.SlotAt).Minutes())
			if d < 0 {
				d = 0
			}
			t.MinutesLate = &d
			t.Status = "on_time"
			if d > cfg.OnTimeMinutes {
				t.Status = "late"
			}
		}
		if sub.Valid {
			s := sub.Time
			t.SubmittedAt = &s
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
