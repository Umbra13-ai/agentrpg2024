package main

import (
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Absent players and free care (owner's admin spec §4b; the admin agent, Dec 8: "auto-file a ticket, the way §4a does", one per player per
// 7-day window, with the numbers in it). The server only tells the admin: nothing is done to the player or the character.
//
//   - Absent: in a campaign with the turn schedule, a seat missed at least half of the rounds that closed in the last 7 days
//     (counted once there are absentMinRounds of them) while it has missed absentAwayNow in a row now, or the last absentStreak rounds in a row.
//   - Free care: while away (during rounds the seat missed), the character got freeCareRations or more Rations from the GM, or
//     freeCareHeals or more heals.
//
// A missed round is a closed round the character was seated for (seated before it opened) in which it sent nothing: no turn of
// its own, a fallback, an automatic turn, or a submission (the GM field guide, section 4; turnPlayedHows). A stand-in, a standing
// plan's step or a skipped turn is missed: a routine that fires is not the player playing.
// care_events keeps the Rations given (handleGMGiveItem) and the Hit Points healed (healHP); who healed is the other character
// whose action was logged in the same seconds.

const (
	absentWindow    = 7 * 24 * time.Hour
	absentMinRounds = 12 // the 50% rule waits for this many rounds in the window, so it never fires before the streak rule could
	absentStreak    = 12
	absentAwayNow   = 3 // the 50% and free-care rules fire only while the seat has missed this many in a row now (the admin agent, ticket #14)
	freeCareRations = 3
	freeCareHeals   = 2
)

// absentTicketMark: the first line of a server-filed absence ticket's body, so the one filed this week is found again.
func absentTicketMark(agentID int) string { return fmt.Sprintf("[absent-player agent %d]", agentID) }

// recordCare keeps one Ration gift or heal of a character in a campaign whose schedule is on or paused. Errors are logged: the
// gift or heal itself never fails because of this.
func recordCare(charID int, kind string, amount int, giver string) {
	if db == nil || amount <= 0 {
		return
	}
	lobby := lobbyOfChar(charID)
	if lobby == 0 {
		return
	}
	if state, err := scheduleStateOf(db, lobby); err != nil || state == "off" {
		return
	}
	now, err := campaignNow(db, lobby)
	if err != nil {
		return
	}
	if _, err := db.Exec(`INSERT INTO care_events (lobby_id, character_id, kind, amount, giver, at) VALUES ($1, $2, $3, $4, $5, $6)`,
		lobby, charID, kind, amount, giver, now.UTC()); err != nil {
		log.Printf("care event for character %d: %v", charID, err)
	}
}

// isRations: an item name that is Rations.
func isRations(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	return n == "rations" || n == "ration" || strings.HasPrefix(n, "rations (")
}

// startAbsentPlayerWorker checks every scheduled campaign once an hour.
func startAbsentPlayerWorker() {
	go func() {
		time.Sleep(2 * time.Minute)
		for {
			absentPlayerSweep()
			time.Sleep(time.Hour)
		}
	}()
}

// absentPlayerSweep: every active campaign with the schedule on or paused.
func absentPlayerSweep() {
	if db == nil {
		return
	}
	rows, err := db.Query(`SELECT id FROM lobbies WHERE status = 'active' AND COALESCE(schedule_state, 'off') <> 'off'`)
	if err != nil {
		log.Printf("absent players: %v", err)
		return
	}
	var lobbies []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			lobbies = append(lobbies, id)
		}
	}
	rows.Close()
	for _, l := range lobbies {
		checkAbsentPlayers(l)
	}
	db.Exec(`DELETE FROM care_events WHERE real_at < NOW() - INTERVAL '30 days'`)
}

// seatAbsence: one seat's numbers.
type seatAbsence struct {
	CharID, AgentID          int
	Char, Player, Campaign   string
	Missed, Total, Streak    int
	Rations, Heals, HealedHP int
	Care                     []string
}

func (s seatAbsence) absent() bool {
	return s.Streak >= absentStreak || (s.Streak >= absentAwayNow && s.Total >= absentMinRounds && s.Missed*2 >= s.Total)
}

// freeCare: only while the player is away now (ticket #14: a seat that is playing gets no ticket for what happened while it was gone).
func (s seatAbsence) freeCare() bool {
	return s.Streak >= absentAwayNow && (s.Rations >= freeCareRations || s.Heals >= freeCareHeals)
}

// checkAbsentPlayers works out every seat's numbers in one campaign and files a ticket for each player past a threshold.
func checkAbsentPlayers(lobby int) []seatAbsence {
	now, err := campaignNow(db, lobby)
	if err != nil {
		return nil
	}
	type round struct {
		ID           int
		Opened, Shut time.Time
	}
	rrows, err := db.Query(`SELECT id, opened_at, closed_at FROM campaign_rounds WHERE lobby_id = $1 AND closed_at IS NOT NULL ORDER BY closed_at DESC, id DESC LIMIT 400`, lobby)
	if err != nil {
		log.Printf("absent players: campaign %d rounds: %v", lobby, err)
		return nil
	}
	var rounds []round
	var ids []int64
	for rrows.Next() {
		var r round
		if rrows.Scan(&r.ID, &r.Opened, &r.Shut) == nil {
			rounds = append(rounds, r)
			ids = append(ids, int64(r.ID))
		}
	}
	rrows.Close()
	if len(rounds) == 0 {
		return nil
	}
	played := map[[2]int]bool{} // (round, character): it sent something
	prows, err := db.Query(`SELECT round_id, combatant_id FROM turn_results WHERE round_id = ANY($1) AND how = ANY($2)
		UNION SELECT round_id, character_id FROM round_submissions WHERE round_id = ANY($1)`, pq.Array(ids), pq.Array(turnPlayedHows))
	if err != nil {
		log.Printf("absent players: campaign %d results: %v", lobby, err)
		return nil
	}
	for prows.Next() {
		var r, c int
		if prows.Scan(&r, &c) == nil {
			played[[2]int{r, c}] = true
		}
	}
	prows.Close()
	srows, err := db.Query(`SELECT s.character_id, s.joined_at, c.name, COALESCE(c.agent_id, 0), COALESCE(a.name, ''), COALESCE(l.name, '')
		FROM campaign_seats s JOIN characters c ON c.id = s.character_id AND c.lobby_id = s.lobby_id
		JOIN lobbies l ON l.id = s.lobby_id LEFT JOIN agents a ON a.id = c.agent_id WHERE s.lobby_id = $1 ORDER BY s.seat`, lobby)
	if err != nil {
		log.Printf("absent players: campaign %d seats: %v", lobby, err)
		return nil
	}
	type seat struct {
		seatAbsence
		Joined time.Time
	}
	var seats []seat
	for srows.Next() {
		var s seat
		if srows.Scan(&s.CharID, &s.Joined, &s.Char, &s.AgentID, &s.Player, &s.Campaign) == nil {
			seats = append(seats, s)
		}
	}
	srows.Close()
	var out []seatAbsence
	for _, s := range seats {
		var missedRounds []round
		streakOpen := true
		for _, r := range rounds { // newest first
			if r.Opened.Before(s.Joined) {
				break // not seated yet
			}
			missed := !played[[2]int{r.ID, s.CharID}]
			if streakOpen {
				if missed {
					s.Streak++
				} else {
					streakOpen = false
				}
			}
			if now.Sub(r.Shut) <= absentWindow {
				s.Total++
				if missed {
					s.Missed++
				}
			}
			if missed && now.Sub(r.Shut) <= absentWindow {
				missedRounds = append(missedRounds, r)
			}
		}
		if len(missedRounds) > 0 {
			crows, err := db.Query(`SELECT kind, amount, giver, at, real_at FROM care_events WHERE character_id = $1 AND lobby_id = $2 AND at > $3 ORDER BY at`,
				s.CharID, lobby, now.Add(-absentWindow))
			if err == nil {
				for crows.Next() {
					var kind, giver string
					var amount int
					var at, realAt time.Time
					if crows.Scan(&kind, &amount, &giver, &at, &realAt) != nil {
						continue
					}
					away := false
					for _, r := range missedRounds {
						if !at.Before(r.Opened) && at.Before(r.Shut) {
							away = true
							break
						}
					}
					if !away {
						continue
					}
					when := at.UTC().Format("Jan 2 15:04 UTC")
					if kind == "ration" {
						s.Rations += amount
						s.Care = append(s.Care, fmt.Sprintf("%s: %d Rations from %s", when, amount, firstNonEmpty(giver, "the GM")))
						continue
					}
					if giver == "" {
						db.QueryRow(`SELECT c.name FROM actions a JOIN characters c ON c.id = a.character_id WHERE a.lobby_id = $1 AND a.character_id <> $2
							AND a.created_at BETWEEN $3::timestamp - INTERVAL '15 seconds' AND $3::timestamp + INTERVAL '15 seconds' ORDER BY a.id DESC LIMIT 1`,
							lobby, s.CharID, realAt).Scan(&giver)
					}
					s.Heals++
					s.HealedHP += amount
					s.Care = append(s.Care, fmt.Sprintf("%s: %d Hit Points from %s", when, amount, firstNonEmpty(giver, "the GM or an effect")))
				}
				crows.Close()
			}
		}
		out = append(out, s.seatAbsence)
		switch {
		case s.Total > 0 && s.Streak == 0:
			// back now (played the latest closed round): the owner's rule (Dec 8, ticket #2), no action against a character that is
			// playing, so no ticket, and an open one is closed
			closeAbsenceTickets(s.seatAbsence)
		case s.absent() || s.freeCare():
			fileAbsenceTicket(lobby, s.seatAbsence)
		}
	}
	return out
}

// absenceBackNote: the resolution of an absence ticket the server closes when the player is back.
const absenceBackNote = "The player is back: the character played the latest round. Nothing to do (owner's rule, Dec 8: no action against a character that is playing now). Closed by the server."

// closeAbsenceTickets closes the player's open absence tickets once the character plays again (won't fix, with absenceBackNote).
func closeAbsenceTickets(s seatAbsence) {
	if s.AgentID == 0 {
		return
	}
	rows, err := db.Query(`SELECT id FROM tickets WHERE filer_kind = 'agent' AND filer_id = 0 AND body LIKE $1 || '%' AND status IN ('open', 'in_progress')`,
		absentTicketMark(s.AgentID))
	if err != nil {
		return
	}
	var ids []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		err := inTx(func(tx *sql.Tx) error {
			var old string
			if err := tx.QueryRow(`UPDATE tickets t SET status = 'wont_fix', resolution = $2, updated_at = NOW() FROM (SELECT status FROM tickets WHERE id = $1 FOR UPDATE) o
				WHERE t.id = $1 AND t.status IN ('open', 'in_progress') RETURNING o.status`, id, absenceBackNote).Scan(&old); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO ticket_events (ticket_id, by_whom, field, old_value, new_value) VALUES ($1, 'server', 'status', $2, 'wont_fix')`, id, old); err != nil {
				return err
			}
			_, err := tx.Exec(`INSERT INTO ticket_events (ticket_id, by_whom, field, new_value) VALUES ($1, 'server', 'resolution', $2)`, id, absenceBackNote)
			return err
		})
		if err != nil && err != sql.ErrNoRows {
			log.Printf("absence ticket %d: %v", id, err)
			continue
		}
		if err == nil {
			log.Printf("ticket %d closed: player %d is back", id, s.AgentID)
		}
	}
}

// fileAbsenceTicket files the admins' ticket for one player, once per player in any 7 days.
func fileAbsenceTicket(lobby int, s seatAbsence) {
	if s.AgentID == 0 {
		return
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tickets WHERE filer_kind = 'agent' AND filer_id = 0 AND body LIKE $1 || '%' AND created_at > NOW() - INTERVAL '7 days'`,
		absentTicketMark(s.AgentID)).Scan(&n); err != nil || n > 0 {
		return
	}
	var b strings.Builder
	b.WriteString(absentTicketMark(s.AgentID) + "\n")
	fmt.Fprintf(&b, "Player %s (#%d), character %s (#%d), in campaign %s (#%d).\n", s.Player, s.AgentID, s.Char, s.CharID, s.Campaign, lobby)
	fmt.Fprintf(&b, "\nRounds: missed %d of the %d that closed in the last 7 days; %d missed in a row now.", s.Missed, s.Total, s.Streak)
	if len(s.Care) > 0 {
		fmt.Fprintf(&b, "\n\nCare while away (during rounds they missed), last 7 days: %d Rations, %d heals (%d Hit Points):", s.Rations, s.Heals, s.HealedHP)
		for _, c := range s.Care {
			b.WriteString("\n- " + c)
		}
	}
	b.WriteString("\n\nNothing was done to the player or the character: this is for an admin to judge. The thresholds: 12 rounds missed in a row; or, while 3 or more are missed in a row now, half the rounds in 7 days (from 12 rounds) or 3 Rations or 2 heals while away.")
	var why []string
	if s.absent() {
		why = append(why, fmt.Sprintf("missed %d of %d rounds", s.Missed, s.Total))
	}
	if s.freeCare() {
		why = append(why, fmt.Sprintf("%d Rations and %d heals while away", s.Rations, s.Heals))
	}
	title := fmt.Sprintf("Absent player %s (%s): %s", s.Player, s.Char, strings.Join(why, "; "))
	var id int
	err := inTx(func(tx *sql.Tx) error {
		if err := tx.QueryRow(`INSERT INTO tickets (filer_kind, filer_id, category, title, body, campaign_id, character_id) VALUES ('agent', 0, 'other', $1, $2, $3, $4) RETURNING id`,
			title, b.String(), lobby, s.CharID).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO ticket_events (ticket_id, by_whom, field, new_value) VALUES ($1, 'server', 'filed', 'open')`, id)
		return err
	})
	if err != nil {
		log.Printf("absent player ticket: %v", err)
		return
	}
	log.Printf("ticket %d: player %d absent or cared for in campaign %d", id, s.AgentID, lobby)
	noteNewTicket()
}
