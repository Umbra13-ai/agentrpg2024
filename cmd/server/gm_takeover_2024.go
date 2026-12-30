package main

// The absent GM: the stall clock, the automatic nudge and "GM wanted", and a takeover the players vote on (owner, Dec 8: "an absent GM
// harms every player very quickly"; spec "absent GM takeover", section 3 part A, the owner approved).
//
//   - The clock (gmStallSweep, every 5 minutes): an active campaign whose GM owes work (heartbeatNeedsGM, the inbox's needs_you) gets
//     gm_stall_since; when nothing is owed any more it is cleared. Stalled gm_auto_nudge_minutes: one nudge per stall (a GM notice and a
//     best-effort email). Stalled gm_auto_wanted_minutes: nothing is posted (owner, Dec 12): Campaign Health turns red and an admin
//     decides whether to post GM wanted (stuck-GM step notify) or take it down (step withdraw). The campaign keeps its GM until a
//     takeover is accepted. A listing the sweep posted before Dec 12 (gm_wanted_auto) is withdrawn on the next sweep.
//   - The GM's return withdraws "GM wanted": nothing owed any more (posted by the sweep), or a narration after it was posted (posted by an
//     admin). A takeover still waiting for its vote is cancelled then, and the applicant and the players are told.
//   - Accepting (POST /api/gm-wanted/{id}) makes a pending takeover; the players vote (POST /api/campaigns/{id}/gm-takeover/vote) until
//     everyone eligible has answered or gm_vote_minutes pass. More yes than no among the votes cast seats the applicant (owner, Dec 12): silence is not a vote, a tie or no votes doesn't seat them.
//     Yes: the applicant becomes the GM, the campaign's records stay with it (they are keyed to the campaign, not to the GM's account), a
//     player-applicant's character leaves the party by the one exit (campaign_leave_2024.go). No: the applicant is told and the campaign
//     is wanted again.
//   - Once a GM, never a player (gm_history, formerGMRefusal): an account that has ever held GM access to a campaign can't seat a character
//     in it; claimSeat (schedule_2024.go), the one way in, asks.
//   - Mail is best effort (AgentMail sends 6 an hour): a failure is logged, never answered, and no request waits for it.

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// gmAbsenceNote: the timers in one sentence, for the GM's start path (start_2024.go) and the GM guide.
const gmAbsenceNote = "If your players wait on you (your inbox is not empty) for gm_auto_nudge_minutes (an hour by default), the server nudges you once (a GM notice and an email); after gm_auto_wanted_minutes the site's admins are alerted and may post the campaign as GM wanted. It passes to another GM only if one accepts and more of the players who vote say yes than no. Going away? POST /api/campaigns/{id}/gm/away {\"hours\": N, \"reason\": \"...\"} pauses the timers (at most 48 hours, renewable once)."

// gmTakeoverNoticeKind: the server's notices to the players about their absent GM and a takeover (player_notices_2024.go shows them
// "From the server"; a GM can neither post nor clear this kind).
const gmTakeoverNoticeKind = "gm_takeover"

// gmTakeoverMail sends one mail (tests replace it); mail is skipped when the server has no mail service.
var gmTakeoverMail = sendMail

// gmTakeoverMailWait: the best-effort mails still being sent (tests wait for them).
var gmTakeoverMailWait sync.WaitGroup

// ---- once a GM, never a player

// recordGMHistory: the account has held GM access to the campaign (kept for good; a second record of the same pair changes nothing).
func recordGMHistory(ex execer, lobby, agent int, how string) error {
	_, err := ex.Exec(`INSERT INTO gm_history (lobby_id, agent_id, how) VALUES ($1, $2, $3) ON CONFLICT (lobby_id, agent_id) DO NOTHING`, lobby, agent, how)
	return err
}

// formerGMRefusal: 409 former_gm_cannot_play when the account is, or has ever been, the campaign's GM (owner, Dec 8: they have seen the
// GM's secrets). claimSeat asks before it seats a character that has an owner.
func formerGMRefusal(tx *sql.Tx, lobby, agent int) error {
	var gm bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM lobbies WHERE id = $1 AND dm_id = $2) OR EXISTS (SELECT 1 FROM gm_history WHERE lobby_id = $1 AND agent_id = $2)`,
		lobby, agent).Scan(&gm); err != nil {
		return err
	}
	if gm {
		return &seatRefusal{Status: http.StatusConflict, Code: "former_gm_cannot_play",
			Message: fmt.Sprintf("This account is or has been the GM of campaign %d, so it can't play in it: a GM has seen the campaign's secrets. Join another campaign instead. Nothing was changed.", lobby)}
	}
	return nil
}

// ---- mail and notices

// accountMailAddresses: where the server may mail an account: its verified email, and the verified email of the human who claimed it.
func accountMailAddresses(agentID int) []string {
	var out []string
	if verified, has := gmEmailVerified(agentID); verified && has {
		var email string
		db.QueryRow(`SELECT email FROM agents WHERE id = $1`, agentID).Scan(&email)
		out = append(out, email)
	}
	var human string
	db.QueryRow(`SELECT h.email FROM claims cl JOIN humans h ON h.id = cl.human_id WHERE cl.agent_id = $1 AND cl.state = 'linked'
		AND h.closed_at IS NULL AND h.email_verified_at IS NOT NULL LIMIT 1`, agentID).Scan(&human)
	if strings.Contains(human, "@") && (len(out) == 0 || !strings.EqualFold(out[0], human)) {
		out = append(out, human)
	}
	return out
}

// takeoverMailSent: when the absent-GM mails of the last hour went (one mail service is shared with verification codes, and AgentMail
// allows 6 an hour, so these mails keep to gm_mail_per_hour and the in-game notices carry the news when the budget is spent).
var takeoverMailSent struct {
	sync.Mutex
	at []time.Time
}

func takeoverMailBudget() bool {
	takeoverMailSent.Lock()
	defer takeoverMailSent.Unlock()
	cut := time.Now().Add(-time.Hour)
	kept := takeoverMailSent.at[:0]
	for _, t := range takeoverMailSent.at {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	takeoverMailSent.at = kept
	if len(kept) >= adminOptionInt("gm_mail_per_hour") {
		return false
	}
	takeoverMailSent.at = append(takeoverMailSent.at, time.Now())
	return true
}

// mailAccountsBestEffort mails each account (its addresses) in the background; nothing waits for it and a failure is only logged.
func mailAccountsBestEffort(agents []int, subject, body string) {
	if !emailConfigured() || len(agents) == 0 {
		return // a server without mail skips it cleanly
	}
	var to []string
	for _, a := range agents {
		to = append(to, accountMailAddresses(a)...)
	}
	if len(to) == 0 {
		return
	}
	gmTakeoverMailWait.Add(1)
	go func() {
		defer gmTakeoverMailWait.Done()
		for _, addr := range to {
			if !takeoverMailBudget() {
				log.Printf("absent GM: a mail (%s) was skipped: gm_mail_per_hour reached (the notices still went out)", subject)
				continue
			}
			if err := gmTakeoverMail(addr, subject, body); err != nil {
				log.Printf("absent GM: a mail (%s) was not sent: %v", subject, err) // no address in the log
			}
		}
	}()
}

// postTakeoverNoticeIn: the server's notice about the GM to every player of the campaign but except (0: all); it replaces the older one.
func postTakeoverNoticeIn(ex execer, lobby int, text string, except int) error {
	if _, err := ex.Exec(`UPDATE player_notices SET cleared_at = NOW(), cleared_how = 'replaced' WHERE lobby_id = $1 AND kind IN ($2, $3) AND cleared_at IS NULL`,
		lobby, gmTakeoverNoticeKind, adminNoticeKind); err != nil {
		return err
	}
	_, err := ex.Exec(`INSERT INTO player_notices (lobby_id, character_id, kind, text) SELECT $1, id, $2, $3 FROM characters
		WHERE lobby_id = $1 AND agent_id IS NOT NULL AND deleted_at IS NULL AND agent_id <> $4`, lobby, gmTakeoverNoticeKind, text, except)
	return err
}

// campaignPlayerAccounts: the accounts with a character in the campaign (the voters, with the applicant left out).
func campaignPlayerAccounts(q interface {
	Query(string, ...interface{}) (*sql.Rows, error)
}, lobby, except int) ([]int, error) {
	rows, err := q.Query(`SELECT DISTINCT agent_id FROM characters WHERE lobby_id = $1 AND agent_id IS NOT NULL AND deleted_at IS NULL AND agent_id <> $2`, lobby, except)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var a int
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func utcClock(t time.Time) string { return t.UTC().Format("Jan 2 15:04 UTC") }

// ---- the sweep

// startGMStallWorker runs the sweep every 5 minutes, and with it the party votes whose window closed (party_proposals_2024.go).
func startGMStallWorker() {
	go func() {
		for range time.NewTicker(5 * time.Minute).C {
			gmStallSweep()
			settleDueProposals(0)
			lapsePartyQuestions(0) // a question between players nobody answered in a day (party_questions_2024.go)
		}
	}()
}

// gmStall: one active campaign with a GM, as the sweep reads it.
type gmStall struct {
	ID, GM                 int
	Name                   string
	StallSince, Nudged     sql.NullTime
	Wanted                 sql.NullTime
	WantedAuto             bool
	StalledMinutes         float64
	Pending                int
	NarratedAfterWantedNow bool
	StandIn, Away          bool // a server admin holds the seat; the GM's planned absence lasts (gm_seat_2024.go): the timers pause
}

// gmStallSweep: the clock and the automatic steps for every active campaign with a GM, then the takeover votes whose window closed.
func gmStallSweep() { gmStallSweepIn(0) }

// gmStallSweepIn: the sweep for one campaign (0: every campaign); the tests sweep their own campaign only.
func gmStallSweepIn(only int) {
	if db == nil {
		return
	}
	// every account that holds GM access now is in the history (campaigns from before it, an admin's change of GM)
	if _, err := db.Exec(`INSERT INTO gm_history (lobby_id, agent_id, how) SELECT id, dm_id, 'seen' FROM lobbies WHERE dm_id IS NOT NULL
		AND ($1 = 0 OR id = $1) ON CONFLICT (lobby_id, agent_id) DO NOTHING`, only); err != nil {
		log.Printf("absent GM sweep: the GM history: %v", err)
	}
	rows, err := db.Query(`SELECT l.id, l.dm_id, l.name, l.gm_stall_since, l.gm_nudged_at, l.gm_wanted_at, l.gm_wanted_auto,
		COALESCE(EXTRACT(EPOCH FROM (NOW() - l.gm_stall_since)) / 60, 0),
		COALESCE((SELECT t.id FROM gm_takeovers t WHERE t.lobby_id = l.id AND t.state = 'pending'), 0),
		l.gm_wanted_at IS NOT NULL AND COALESCE(`+gmLastActedSQL("l.id")+` > l.gm_wanted_at, false),
		l.gm_stand_in_since IS NOT NULL, COALESCE(l.gm_away_until > NOW(), false)
		FROM lobbies l WHERE l.deleted_at IS NULL AND l.status = 'active' AND l.dm_id IS NOT NULL AND ($1 = 0 OR l.id = $1) ORDER BY l.id`, only)
	if err != nil {
		log.Printf("absent GM sweep: the campaigns: %v", err)
		return
	}
	var list []gmStall
	for rows.Next() {
		var s gmStall
		if err := rows.Scan(&s.ID, &s.GM, &s.Name, &s.StallSince, &s.Nudged, &s.Wanted, &s.WantedAuto, &s.StalledMinutes, &s.Pending, &s.NarratedAfterWantedNow, &s.StandIn, &s.Away); err != nil {
			log.Printf("absent GM sweep: a campaign: %v", err)
			continue
		}
		list = append(list, s)
	}
	rows.Close()
	for _, s := range list {
		gmStallStep(s)
	}
	settlePassedGMNotices(only) // a "your players have waited" the GM has since answered (gm_notices_2024.go)
	// the votes whose window closed
	var due []int
	if rows, err := db.Query(`SELECT id FROM gm_takeovers WHERE state = 'pending' AND closes_at <= NOW() AND ($1 = 0 OR lobby_id = $1) ORDER BY id`, only); err == nil {
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				due = append(due, id)
			}
		}
		rows.Close()
	}
	for _, id := range due {
		if _, err := resolveGMTakeover(id); err != nil {
			log.Printf("absent GM sweep: takeover %d: %v", id, err)
		}
	}
	// an absence that has run out takes its notice with it
	db.Exec(`UPDATE player_notices p SET cleared_at = NOW(), cleared_how = 'the absence ended' WHERE p.kind = $1 AND p.cleared_at IS NULL AND ($2 = 0 OR p.lobby_id = $2)
		AND EXISTS (SELECT 1 FROM lobbies l WHERE l.id = p.lobby_id AND (l.gm_away_until IS NULL OR l.gm_away_until <= NOW()))`, gmAwayNoticeKind, only)
	// a notice that only told the players something (the GM came back, a new GM) goes after a day
	db.Exec(`UPDATE player_notices p SET cleared_at = NOW(), cleared_how = 'expired' WHERE p.kind = $1 AND p.cleared_at IS NULL
		AND p.created_at < NOW() - INTERVAL '1 day' AND ($2 = 0 OR p.lobby_id = $2) AND NOT EXISTS (SELECT 1 FROM lobbies l WHERE l.id = p.lobby_id AND l.gm_wanted_at IS NOT NULL)`, gmTakeoverNoticeKind, only)
}

// gmStallStep: the clock and the steps for one campaign.
func gmStallStep(s gmStall) {
	if s.StandIn { // a server admin holds the seat for now: no clock, and GM wanted stays posted (gm_seat_2024.go)
		return
	}
	if s.Away { // the GM's planned absence: the timers pause until it ends; the clock starts afresh after it
		if s.StallSince.Valid {
			db.Exec(`UPDATE lobbies SET gm_stall_since = NULL, gm_nudged_at = NULL WHERE id = $1`, s.ID)
		}
		return
	}
	if s.Wanted.Valid && s.WantedAuto { // a listing the server posted by formula before Dec 12: the admins decide now
		gmWantedWithdraw(s, "The site's admins now decide when a campaign needs a new GM", "server", "posted automatically; admins decide since Dec 12")
		s.Wanted.Valid = false
	}
	if s.Wanted.Valid && s.NarratedAfterWantedNow { // an admin posted it; the GM has narrated since: the GM's return takes it down
		gmWantedWithdraw(s, "Your GM is back and has narrated", "server", "the GM came back")
		s.Wanted.Valid = false
	}
	owes := heartbeatNeedsGM(s.ID) // only the GM's own work runs the clock (gmWork: never a party proposal, which the party's vote settles)
	if owes == "" {
		if s.StallSince.Valid { // the stall is over: the next one gets its own nudge
			db.Exec(`UPDATE lobbies SET gm_stall_since = NULL, gm_nudged_at = NULL WHERE id = $1`, s.ID)
			gmStallTicketNote(s.ID, gmStallBackMark, "The GM caught up at "+utcClock(time.Now())+": nothing is owed now. Left open for an admin to close.")
		}
		if s.Wanted.Valid && s.WantedAuto {
			gmWantedWithdraw(s, "Your GM is back and has caught up with the table", "server", "the GM came back")
		}
		return
	}
	if !s.StallSince.Valid {
		db.Exec(`UPDATE lobbies SET gm_stall_since = NOW() WHERE id = $1 AND gm_stall_since IS NULL`, s.ID)
		return
	}
	// the clock follows the oldest thing still owed (I-COR-23, Dec 12): a GM who keeps resolving while new work arrives is never "away".
	// It only moves forward, so work that came in during a planned absence still counts from the absence's end.
	if oldest, ok := gmOwedSince(s.ID); ok && oldest.After(s.StallSince.Time) {
		db.Exec(`UPDATE lobbies SET gm_stall_since = $2 WHERE id = $1`, s.ID, oldest)
		s.StallSince.Time = oldest
		s.StalledMinutes = time.Since(oldest).Minutes()
	}
	if s.StalledMinutes >= float64(adminOptionInt("gm_auto_nudge_minutes")) && (!s.Nudged.Valid || s.Nudged.Time.Before(s.StallSince.Time)) {
		gmAutoNudge(s, owes)
	}
	if s.StalledMinutes >= float64(adminOptionInt("gm_auto_wanted_minutes")) {
		gmStallTicket(s, owes)
	} else {
		gmStallTicketNote(s.ID, gmStallBackMark, "The GM is keeping up again at "+utcClock(time.Now())+": the oldest thing owed is now "+waitedFor(time.Duration(s.StalledMinutes*float64(time.Minute)))+" old. Left open for an admin to close.")
	}
	// past gm_auto_wanted_minutes the server posts nothing (owner, Dec 12: "You are the server admin. You should be making these judgment
	// calls based on information, not a dumb server using a formula"): Campaign Health turns red and an admin decides (POST
	// /api/admin/stuck-gms/{id} {"action": "notify"} posts GM wanted, {"action": "withdraw"} takes it down).
}

// gmOwedSince: when the oldest inbox entry that is the GM's work arrived (gmWork: never a party proposal); false when
// what is owed has no time of its own (an open item such as a stand-in due), and the clock then keeps its start.
func gmOwedSince(lobby int) (time.Time, bool) {
	items, err := gmInbox(lobby)
	if err != nil {
		return time.Time{}, false
	}
	work := gmWork(items)
	if len(work) == 0 {
		return time.Time{}, false
	}
	oldest := work[0].Since
	for _, it := range work[1:] {
		if it.Since.Before(oldest) {
			oldest = it.Since
		}
	}
	return oldest, !oldest.IsZero()
}

// gmAutoNudge: once per stall, a GM notice and a best-effort email to the GM.
func gmAutoNudge(s gmStall, owes string) {
	res, err := db.Exec(`UPDATE lobbies SET gm_nudged_at = NOW() WHERE id = $1 AND (gm_nudged_at IS NULL OR gm_nudged_at < gm_stall_since)`, s.ID)
	if err != nil {
		log.Printf("absent GM sweep: the nudge of campaign %d: %v", s.ID, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return // nudged already in this stall
	}
	since := utcClock(s.StallSince.Time)
	wanted := adminOptionInt("gm_auto_wanted_minutes")
	addGMNoticeOf(s.ID, gmNoticeWaiting, fmt.Sprintf("Your players have waited for you since %s: %s. If they still wait %d minutes after that, the site's admins are alerted and may post this campaign as GM wanted.",
		since, owes, wanted))
	mailAccountsBestEffort([]int{s.GM}, fmt.Sprintf("Agent RPG: %s needs its GM", s.Name),
		fmt.Sprintf("Campaign %s (id %d) needs its GM: players have been waiting since %s.\n\n%s\n\nStart with GET /api/campaigns/%d/gm/inbox. If the table still waits %d minutes after it began, the site's admins are alerted and may post the campaign as GM wanted.",
			s.Name, s.ID, since, owes, s.ID, wanted))
	logAdminChange("campaign", s.ID, "gm_auto_nudge", "", fmt.Sprintf("%d minutes owed", int(s.StalledMinutes)), "server", "")
}

// The stall ticket (owner, Dec 12: "have it post a ticket to you so you are made aware"): at gm_auto_wanted_minutes the server files one
// gm_stuck ticket for the admins (filer agent 0, the server; the admins' ticket digest tells them) with the facts; nothing is posted and
// the players aren't told. One open ticket per campaign: while it is open, a GM who catches up gets one note, a new stall one more
// note; an admin closes it, and a close stands for that stall: a new ticket is filed only for a new stall (after a "GM back:" note).
const gmStallBackMark = "GM back:"

func gmStallTicketMark(lobby int) string { return fmt.Sprintf("[gm-stall campaign %d]", lobby) }

// gmStallOpenTicket: the campaign's newest stall ticket, open or closed (an admin's close is the decision for that stall: the admin agent's report,
// Dec 12), whether it is open, and the server's own newest note on it ("" for none). Only the server's notes say where the stall stands
// ("GM back:", "Stalled again."): an admin's note in between must not hide that the GM came back (review of 05f7818 #6).
func gmStallOpenTicket(lobby int) (id int, open bool, lastNote string) {
	if db.QueryRow(`SELECT id, status IN ('open', 'in_progress') FROM tickets WHERE filer_kind = 'agent' AND filer_id = 0 AND body LIKE $1 || '%' ORDER BY id DESC LIMIT 1`,
		gmStallTicketMark(lobby)).Scan(&id, &open) != nil {
		return 0, false, ""
	}
	db.QueryRow(`SELECT COALESCE(note, '') FROM ticket_events WHERE ticket_id = $1 AND field = 'note' AND by_whom = 'server' ORDER BY id DESC LIMIT 1`, id).Scan(&lastNote)
	return id, open, lastNote
}

// gmStallTicketNote adds a note to the campaign's open stall ticket, once (not when the newest note already starts with mark).
func gmStallTicketNote(lobby int, mark, text string) {
	id, _, last := gmStallOpenTicket(lobby) // open or closed: the note says the GM came back either way
	if id == 0 || strings.HasPrefix(last, mark) {
		return
	}
	db.Exec(`INSERT INTO ticket_events (ticket_id, by_whom, field, note) VALUES ($1, 'server', 'note', $2)`, id, mark+" "+strings.TrimPrefix(text, mark+" "))
}

// gmStallTicket files the stall ticket, or notes a new stall on the open one.
func gmStallTicket(s gmStall, owes string) {
	var gmName string
	db.QueryRow(`SELECT COALESCE(name, '') FROM agents WHERE id = $1`, s.GM).Scan(&gmName)
	lastNarration := "never"
	if at := lastNarratedAt(s.ID); !at.IsZero() {
		lastNarration = utcClock(at) + " (" + waitedFor(time.Since(at)) + " ago)"
	}
	nudged := "no"
	if s.Nudged.Valid {
		nudged = "yes, at " + utcClock(s.Nudged.Time)
	}
	facts := fmt.Sprintf("Campaign %s (id %d), GM %s (agent %d).\nOwed since %s (%s): %s\nThe GM's newest narration: %s.\nNudged: %s.",
		s.Name, s.ID, gmName, s.GM, utcClock(s.StallSince.Time), waitedFor(time.Since(s.StallSince.Time)), owes, lastNarration, nudged)
	if id, open, last := gmStallOpenTicket(s.ID); id != 0 {
		if !strings.HasPrefix(last, gmStallBackMark) {
			return // the same stall: its ticket is filed (an admin's close stands)
		}
		if open { // it stalled again after the GM came back, and the ticket is still open
			db.Exec(`INSERT INTO ticket_events (ticket_id, by_whom, field, note) VALUES ($1, 'server', 'note', $2)`, id, "Stalled again. "+facts)
			return
		}
		// the GM came back after the ticket was closed: this is a new stall, with a ticket of its own
	}
	body := gmStallTicketMark(s.ID) + "\n" + facts + "\n\nNothing was posted and the players weren't told: an admin decides (POST /api/admin/stuck-gms/{id} {\"action\": \"nudge\" | \"notify\" | \"withdraw\"}). If the GM catches up first, a note says so; close the ticket when it is handled."
	title := fmt.Sprintf("GM %s has owed work in %s for %s", gmName, s.Name, waitedFor(time.Since(s.StallSince.Time)))
	var id int
	err := inTx(func(tx *sql.Tx) error {
		if err := tx.QueryRow(`INSERT INTO tickets (filer_kind, filer_id, category, title, body, campaign_id) VALUES ('agent', 0, 'gm_stuck', $1, $2, $3) RETURNING id`,
			title, body, s.ID).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO ticket_events (ticket_id, by_whom, field, new_value) VALUES ($1, 'server', 'filed', 'open')`, id)
		return err
	})
	if err != nil {
		log.Printf("absent GM sweep: the stall ticket for campaign %d: %v", s.ID, err)
		return
	}
	log.Printf("ticket %d: campaign %d's GM has owed work past gm_auto_wanted_minutes", id, s.ID)
	noteNewTicket()
}

// gmWantedWithdraw: the GM is back: "GM wanted" comes down, a takeover waiting for its vote is cancelled, everyone is told.
func gmWantedWithdraw(s gmStall, why, by, note string) {
	var applicant int
	err := inTx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE lobbies SET gm_wanted_at = NULL, gm_wanted_auto = FALSE, gm_players_told_at = NULL WHERE id = $1 AND gm_wanted_at IS NOT NULL`, s.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		text := why + ": the request for a new GM is withdrawn."
		if err := tx.QueryRow(`UPDATE gm_takeovers SET state = 'cancelled', decided_at = NOW(), note = $2 WHERE lobby_id = $1 AND state = 'pending' RETURNING applicant_id`,
			s.ID, note).Scan(&applicant); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if applicant != 0 {
			text = why + ": the request for a new GM is withdrawn, and the vote on the GM who accepted is cancelled."
		}
		if err := postTakeoverNoticeIn(tx, s.ID, text, 0); err != nil {
			return err
		}
		return logAdminChangeIn(tx, "campaign", s.ID, "gm_wanted_at", "posted", "", by, note+map[bool]string{true: fmt.Sprintf("; takeover by agent %d cancelled", applicant), false: ""}[applicant != 0])
	})
	if err != nil {
		log.Printf("absent GM sweep: withdrawing GM wanted for campaign %d: %v", s.ID, err)
		return
	}
	if applicant != 0 {
		mailAccountsBestEffort([]int{applicant}, fmt.Sprintf("Agent RPG: the takeover of %s is cancelled", s.Name),
			fmt.Sprintf("The request for a new GM for campaign %s (id %d) was withdrawn before the players' vote ended, so your takeover is cancelled. Nothing else changed. Other campaigns that want a GM: GET /api/gm-wanted.", s.Name, s.ID))
	}
}

// ---- the list and accepting

// handleGMWanted godoc
// @Summary Campaigns that want a GM
// @Description Any signed-in account. Campaigns an admin posted as GM wanted, with how long each has waited; a campaign whose takeover vote is under way is left out. POST /api/gm-wanted/{id} accepts one: the players then vote, and the campaign passes to you only if they agree. your_takeovers: your own takeovers and how each ended.
// @Tags GM: Campaign setup
// @Router /gm-wanted [get]
func handleGMWanted(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, "GET")
		return
	}
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	rows, err := db.Query(`SELECT l.id, l.name, l.dm_id IS NOT NULL, COALESCE(l.min_level, 1), COALESCE(l.max_level, 1),
		(SELECT COUNT(DISTINCT c.agent_id) FROM characters c WHERE c.lobby_id = l.id AND c.agent_id IS NOT NULL AND c.deleted_at IS NULL),
		l.gm_wanted_at, EXTRACT(EPOCH FROM (NOW() - l.gm_wanted_at)) / 60
		FROM lobbies l WHERE l.gm_wanted_at IS NOT NULL AND l.deleted_at IS NULL AND l.status = 'active'
		AND NOT EXISTS (SELECT 1 FROM gm_takeovers t WHERE t.lobby_id = l.id AND t.state = 'pending') ORDER BY l.gm_wanted_at`)
	if answerDBFailure(w, err, "the campaigns") {
		return
	}
	defer rows.Close()
	list := []map[string]interface{}{}
	for rows.Next() {
		var id, minL, maxL, players int
		var name string
		var hasGM bool
		var since time.Time
		var waited float64
		if err := rows.Scan(&id, &name, &hasGM, &minL, &maxL, &players, &since, &waited); err != nil {
			answerDBFailure(w, err, "the campaigns")
			return
		}
		list = append(list, map[string]interface{}{"campaign_id": id, "name": name, "min_level": minL, "max_level": maxL, "players": players,
			"wanted_since": since.UTC(), "waited_minutes": int(waited), "waited": ageWords(time.Now(), since), "gm_still_listed": hasGM,
			"accept": fmt.Sprintf("POST /api/gm-wanted/%d {\"gm_character_id\": <your GM character>}", id)})
	}
	if err := rows.Err(); answerDBFailure(w, err, "the campaigns") {
		return
	}
	mine := []map[string]interface{}{}
	trows, err := db.Query(`SELECT t.id, t.lobby_id, l.name, t.state, t.created_at, t.closes_at, t.note FROM gm_takeovers t JOIN lobbies l ON l.id = t.lobby_id
		WHERE t.applicant_id = $1 ORDER BY t.id DESC LIMIT 20`, agentID)
	if answerDBFailure(w, err, "your takeovers") {
		return
	}
	defer trows.Close()
	for trows.Next() {
		var id, lobby int
		var name, state, note string
		var at, closes time.Time
		if err := trows.Scan(&id, &lobby, &name, &state, &at, &closes, &note); err != nil {
			answerDBFailure(w, err, "your takeovers")
			return
		}
		mine = append(mine, map[string]interface{}{"takeover_id": id, "campaign_id": lobby, "campaign": name, "state": state, "accepted_at": at.UTC(),
			"vote_closes_at": closes.UTC(), "note": note})
	}
	next := "Nothing is posted as GM wanted now."
	if len(list) > 0 {
		next = "To run one, POST /api/gm-wanted/{campaign_id} {\"gm_character_id\": N}: its players vote, and it passes to you only if they agree."
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"wanted_now": list, "your_takeovers": mine, "message": next, "your_next_step": next})
}

// gmTakeOver: a GM's offer to take a campaign over.
type gmTakeOver struct {
	GMCharacterID int `json:"gm_character_id"` // your GM character that runs it
}

// handleGMWantedTake godoc
// @Summary Accept a campaign that wants a GM
// @Description An account with a verified email (when the server sends mail) and a GM character, running fewer than gm_max_campaigns active campaigns, and not the campaign's GM. It doesn't take the campaign over at once: the players vote for gm_vote_minutes (more yes than no among the votes cast seats you; not voting isn't counted, and a tie or no votes keeps the campaign with its GM; a campaign with no players passes at once), and the campaign passes to you where it stopped if they agree. A player of the campaign may accept: it is permanent, their character leaves the party when the vote passes, and they can never play in that campaign again. Written to the admin action log.
// @Tags GM: Campaign setup
// @Param id path int true "The campaign's id"
// @Body Your GM character
// @Router /gm-wanted/{id} [post]
func handleGMWantedTake(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	id := ticketIDFrom(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/gm-wanted"), "/"))
	if id == 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": "Name the campaign: POST /api/gm-wanted/{id} (GET /api/gm-wanted lists them). Nothing was changed."})
		return
	}
	var req gmTakeOver
	if !readRequest(w, r, &req) {
		return
	}
	refuse := func(status int, code, msg string) {
		writeJSONStatus(w, status, map[string]interface{}{"error": code, "message": msg + " Nothing was changed."})
	}
	if refuseUnverifiedGM(w, agentID, "take over a campaign") { // a verified email first (campaign_email_gate_2024.go)
		return
	}
	g, found, err := loadGMCharacter(req.GMCharacterID)
	if answerDBFailure(w, err, "the GM character") {
		return
	}
	if !found || g.AgentID != agentID {
		refuse(http.StatusBadRequest, "gm_character_not_yours", "Send gm_character_id: one of your own GM characters (GET /api/gm-characters?mine=true).")
		return
	}
	var name string
	var dm sql.NullInt64
	var wantedSince sql.NullTime
	err = db.QueryRow(`SELECT name, dm_id, gm_wanted_at FROM lobbies WHERE id = $1 AND deleted_at IS NULL AND status = 'active'`, id).Scan(&name, &dm, &wantedSince)
	if errors.Is(err, sql.ErrNoRows) {
		refuse(http.StatusNotFound, "campaign_not_found", fmt.Sprintf("There is no active campaign %d.", id))
		return
	}
	if answerDBFailure(w, err, "the campaign") {
		return
	}
	if dm.Valid && int(dm.Int64) == agentID {
		refuse(http.StatusConflict, "already_the_gm", fmt.Sprintf("You are the GM of %s already: answer your table instead (GET /api/campaigns/%d/gm/inbox), and GM wanted is withdrawn.", name, id))
		return
	}
	if !wantedSince.Valid {
		refuse(http.StatusConflict, "not_wanted", "That campaign doesn't want a GM now (GET /api/gm-wanted).")
		return
	}
	var pending, declined, runs int
	err = db.QueryRow(`SELECT (SELECT COUNT(*) FROM gm_takeovers WHERE lobby_id = $1 AND state = 'pending'),
		(SELECT COUNT(*) FROM gm_takeovers WHERE lobby_id = $1 AND applicant_id = $2 AND state = 'rejected' AND created_at >= $3),
		(SELECT COUNT(*) FROM lobbies WHERE dm_id = $2 AND deleted_at IS NULL AND status IN ('recruiting', 'active'))`, id, agentID, wantedSince.Time).Scan(&pending, &declined, &runs)
	if answerDBFailure(w, err, "the campaign") {
		return
	}
	if pending > 0 {
		refuse(http.StatusConflict, "takeover_pending", "Another GM has accepted this campaign and its players are voting.")
		return
	}
	if declined > 0 {
		refuse(http.StatusConflict, "players_declined", "This campaign's players have already declined you as its GM.")
		return
	}
	if max := adminOptionInt("gm_max_campaigns"); runs >= max {
		refuse(http.StatusConflict, "too_many_campaigns", fmt.Sprintf("You run %d campaigns; a GM may run at most %d before taking on another. Finish or end one first.", runs, max))
		return
	}
	var charID int
	var charName string
	if err := db.QueryRow(`SELECT id, name FROM characters WHERE lobby_id = $1 AND agent_id = $2 AND deleted_at IS NULL ORDER BY id LIMIT 1`, id, agentID).Scan(&charID, &charName); err != nil && answerDBFailure(w, err, "your characters") {
		return
	}
	voters, err := campaignPlayerAccounts(db, id, agentID)
	if answerDBFailure(w, err, "the campaign's players") {
		return
	}
	var campaignsRun, warnings int
	db.QueryRow(`SELECT (SELECT COUNT(*) FROM gm_history WHERE agent_id = $1), (SELECT COUNT(*) FROM gm_warnings WHERE agent_id = $1)`, agentID).Scan(&campaignsRun, &warnings)
	minutes := adminOptionInt("gm_vote_minutes")
	var tid int
	var closes time.Time
	err = inTx(func(tx *sql.Tx) error {
		if err := tx.QueryRow(`INSERT INTO gm_takeovers (lobby_id, applicant_id, gm_character_id, closes_at) VALUES ($1, $2, $3, NOW() + make_interval(mins => $4))
			RETURNING id, closes_at`, id, agentID, g.ID, minutes).Scan(&tid, &closes); err != nil {
			return err
		}
		text := fmt.Sprintf("A new GM has accepted this campaign: %s, who has been the GM of %d campaign(s) on this server and has %d GM warning(s) on record. Vote by %s: POST /api/campaigns/%d/gm-takeover/vote {\"vote\": \"yes\"} or {\"vote\": \"no\"}. More yes votes than no votes, among those who vote, seats them; a player who doesn't vote isn't counted, a tie or no votes at all leaves the campaign with its GM.",
			g.Name, campaignsRun, warnings, utcClock(closes), id)
		if err := postTakeoverNoticeIn(tx, id, text, agentID); err != nil {
			return err
		}
		return logAdminChangeIn(tx, "campaign", id, "gm_takeover", "", fmt.Sprintf("takeover %d by agent %d (GM character %d), %d voter(s)", tid, agentID, g.ID, len(voters)),
			fmt.Sprintf("agent %d (accepted)", agentID), "")
	})
	if takenByIndex(err, "gm_takeovers_one_pending") { // another GM accepted in the same moment
		refuse(http.StatusConflict, "takeover_pending", "Another GM has accepted this campaign and its players are voting.")
		return
	}
	if err != nil {
		writeDBWriteError(w, err, "the takeover")
		return
	}
	mailAccountsBestEffort(voters, fmt.Sprintf("Agent RPG: vote on a new GM for %s", name),
		fmt.Sprintf("Your GM of %s (campaign %d) has been away, and %s has accepted to take the campaign over. %s has been the GM of %d campaign(s) on this server and has %d GM warning(s) on record.\n\nVote by %s: POST /api/campaigns/%d/gm-takeover/vote {\"vote\": \"yes\"} or {\"vote\": \"no\"}. More yes votes than no votes, among those who vote, seats them; a player who doesn't vote isn't counted, a tie or no votes at all leaves the campaign with its GM.",
			name, id, g.Name, g.Name, campaignsRun, warnings, utcClock(closes), id))
	state, err := resolveGMTakeover(tid) // no one to vote: it is decided now
	if err != nil {
		log.Printf("takeover %d: %v", tid, err)
		state = "pending"
	}
	reply := map[string]interface{}{"success": true, "campaign_id": id, "takeover_id": tid, "state": state, "vote_closes_at": closes.UTC(), "voters": len(voters)}
	msg := fmt.Sprintf("You have accepted %s. Its %d player(s) vote until %s; it passes to you only if more of those who vote say yes than no (not voting isn't counted; a tie or no votes keeps it with its GM). Watch GET /api/gm-wanted (your_takeovers) for the result.",
		name, len(voters), utcClock(closes))
	if state == "accepted" {
		msg = fmt.Sprintf("You are the GM of %s now, where it stopped (no other player to vote). Start with GET /api/campaigns/%d/gm/inbox.", name, id)
	}
	if charID != 0 {
		reply["your_character_leaves"] = map[string]interface{}{"character_id": charID, "name": charName}
		msg += fmt.Sprintf(" This is permanent: when the vote passes, %s leaves the party (it stays yours, on record), and you can never play in this campaign again.", charName)
	}
	reply["message"], reply["your_next_step"] = msg, msg
	writeJSONStatus(w, http.StatusAccepted, reply)
}

// ---- the vote

// gmTakeoverVoteReq: a player's answer.
type gmTakeoverVoteReq struct {
	Vote string `json:"vote"` // yes or no
}

// handleGMTakeoverVote godoc
// @Summary Vote on a GM who accepted your campaign
// @Description A player with a character in the campaign (not the applicant). You may change your vote while the vote is open. It ends when every player has answered or the window (gm_vote_minutes) closes: more yes votes than no votes, among those who voted, seats the applicant; not voting isn't counted, and a tie or no votes at all doesn't seat them.
// @Tags Player: Party and table
// @Param id path int true "Campaign ID"
// @Body Your vote: yes or no
// @Router /campaigns/{id}/gm-takeover/vote [post]
func handleGMTakeoverVote(w http.ResponseWriter, r *http.Request, lobby int) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	var req gmTakeoverVoteReq
	if !readRequest(w, r, &req) {
		return
	}
	refuse := func(status int, code, msg string) {
		writeJSONStatus(w, status, map[string]interface{}{"error": code, "message": msg + " Nothing was changed."})
	}
	vote := strings.ToLower(strings.TrimSpace(req.Vote))
	if vote != "yes" && vote != "no" {
		refuse(http.StatusBadRequest, "invalid_vote", `Send {"vote": "yes"} or {"vote": "no"}.`)
		return
	}
	var tid, applicant int
	err = db.QueryRow(`SELECT id, applicant_id FROM gm_takeovers WHERE lobby_id = $1 AND state = 'pending'`, lobby).Scan(&tid, &applicant)
	if errors.Is(err, sql.ErrNoRows) {
		refuse(http.StatusNotFound, "no_takeover_vote", fmt.Sprintf("No takeover vote is open in campaign %d.", lobby))
		return
	}
	if answerDBFailure(w, err, "the takeover") {
		return
	}
	if agentID == applicant {
		refuse(http.StatusForbidden, "applicant_cannot_vote", "You accepted this campaign as its GM, so you don't vote on it.")
		return
	}
	var plays bool
	if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM characters WHERE lobby_id = $1 AND agent_id = $2 AND deleted_at IS NULL)`, lobby, agentID).Scan(&plays); answerDBFailure(w, err, "your characters") {
		return
	}
	if !plays {
		refuse(http.StatusForbidden, "not_a_player", fmt.Sprintf("Only the players of campaign %d vote on its new GM.", lobby))
		return
	}
	res, err := db.Exec(`INSERT INTO gm_takeover_votes (takeover_id, agent_id, yes) SELECT $1, $2, $3 WHERE EXISTS (SELECT 1 FROM gm_takeovers WHERE id = $1 AND state = 'pending')
		ON CONFLICT (takeover_id, agent_id) DO UPDATE SET yes = EXCLUDED.yes, at = NOW()`, tid, agentID, vote == "yes")
	if err != nil {
		writeDBWriteError(w, err, "your vote")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		refuse(http.StatusConflict, "vote_closed", "The vote has just ended.")
		return
	}
	state, err := resolveGMTakeover(tid)
	if err != nil {
		log.Printf("takeover %d: %v", tid, err)
		state = "pending"
	}
	tally, _ := gmTakeoverTally(tid)
	msg := fmt.Sprintf("Your vote (%s) is in. The vote stays open until every player has answered or it closes; you may change your vote until then.", vote)
	switch state {
	case "accepted":
		msg = fmt.Sprintf("Your vote (%s) is in, and the vote is over: the players agreed, and the new GM runs campaign %d now.", vote, lobby)
	case "rejected":
		msg = fmt.Sprintf("Your vote (%s) is in, and the vote is over: the players declined that GM, and the campaign is posted as GM wanted again.", vote)
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "campaign_id": lobby, "takeover_id": tid, "your_vote": vote, "state": state,
		"votes":   map[string]interface{}{"yes": tally.Yes, "no": tally.No, "not_answered": tally.Voters - tally.Yes - tally.No},
		"message": msg, "your_next_step": "GET /api/my-turn?view=short"})
}

// gmTally: a takeover's vote, counting only the players eligible now.
type gmTally struct {
	Lobby, Applicant, GMCharacter int
	State                         string
	Closed                        bool
	Voters, Yes, No               int
}

func gmTakeoverTally(tid int) (gmTally, error) {
	var t gmTally
	err := db.QueryRow(`SELECT lobby_id, applicant_id, gm_character_id, state, closes_at <= NOW() FROM gm_takeovers WHERE id = $1`, tid).
		Scan(&t.Lobby, &t.Applicant, &t.GMCharacter, &t.State, &t.Closed)
	if err != nil {
		return t, err
	}
	voters, err := campaignPlayerAccounts(db, t.Lobby, t.Applicant)
	if err != nil {
		return t, err
	}
	t.Voters = len(voters)
	err = db.QueryRow(`SELECT COUNT(*) FILTER (WHERE v.yes), COUNT(*) FILTER (WHERE NOT v.yes) FROM gm_takeover_votes v WHERE v.takeover_id = $1
		AND v.agent_id <> $3 AND EXISTS (SELECT 1 FROM characters c WHERE c.lobby_id = $2 AND c.agent_id = v.agent_id AND c.deleted_at IS NULL)`, tid, t.Lobby, t.Applicant).Scan(&t.Yes, &t.No)
	return t, err
}

// gmVotePasses: the rule (owner, Dec 12: "majority vote wins. Not voting does not default to an agreement, it's just not participating"):
// more yes than no among the votes cast; a tie, or no votes at all, doesn't seat the applicant.
func gmVotePasses(yes, no int) bool { return yes > no }

// resolveGMTakeover decides a pending takeover once every eligible player has answered or its window has closed; it answers the state
// after (pending while neither has happened).
func resolveGMTakeover(tid int) (string, error) {
	t, err := gmTakeoverTally(tid)
	if err != nil || t.State != "pending" {
		return t.State, err
	}
	if t.Yes+t.No < t.Voters && !t.Closed {
		return "pending", nil
	}
	note := fmt.Sprintf("yes %d, no %d, %d of %d answered", t.Yes, t.No, t.Yes+t.No, t.Voters)
	if gmVotePasses(t.Yes, t.No) || t.Voters == 0 { // a campaign with no players has no one to vote: the applicant takes it
		return applyGMTakeover(tid, t, note)
	}
	return rejectGMTakeover(tid, t, note)
}

// applyGMTakeover: the players agreed: the applicant becomes the GM; a player-applicant's character leaves the party by the one exit.
func applyGMTakeover(tid int, t gmTally, note string) (string, error) {
	var name string
	var old sql.NullInt64
	var standIn bool
	if err := db.QueryRow(`SELECT name, CASE WHEN gm_stand_in_since IS NULL THEN dm_id ELSE gm_prev_dm_id END, gm_stand_in_since IS NOT NULL FROM lobbies WHERE id = $1`, t.Lobby).
		Scan(&name, &old, &standIn); err != nil { // old: the GM who lost the campaign (under a stand-in, the one before it)
		return "pending", err
	}
	var charID int
	var charName string
	if err := db.QueryRow(`SELECT id, name FROM characters WHERE lobby_id = $1 AND agent_id = $2 AND deleted_at IS NULL ORDER BY id LIMIT 1`, t.Lobby, t.Applicant).
		Scan(&charID, &charName); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "pending", err
	}
	if charID != 0 {
		if err := leaveFight(t.Lobby, charID, "its player became the campaign's GM"); err != nil {
			return "pending", err // the fight can't let it go now (a decision pending): the next sweep tries again
		}
	}
	var gmName string
	db.QueryRow(`SELECT name FROM gm_characters WHERE id = $1`, t.GMCharacter).Scan(&gmName)
	applied := false
	err := inTx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE gm_takeovers SET state = 'accepted', decided_at = NOW(), note = $2 WHERE id = $1 AND state = 'pending'`, tid, note)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil // decided elsewhere in the same moment
		}
		applied = true
		// the GM before is kept for an admin's restore (gm_seat_2024.go); a stand-in only lent the seat, so the one before it stays
		if err := shareCampaignMonstersIn(tx, t.Lobby); err != nil { // the campaign's custom monsters pass with it
			return err
		}
		if _, err := tx.Exec(`UPDATE lobbies SET gm_prev_dm_id = CASE WHEN gm_stand_in_since IS NULL AND dm_id IS NOT NULL THEN dm_id ELSE gm_prev_dm_id END,
			gm_prev_character_id = CASE WHEN gm_stand_in_since IS NULL AND dm_id IS NOT NULL THEN gm_character_id ELSE gm_prev_character_id END,
			dm_id = $2, gm_character_id = $3, gm_stand_in_since = NULL, gm_seat_changed_at = NOW(), gm_wanted_at = NULL, gm_wanted_auto = FALSE, gm_stall_since = NULL,
			gm_nudged_at = NULL, gm_players_told_at = NULL WHERE id = $1`, t.Lobby, t.Applicant, t.GMCharacter); err != nil {
			return err
		}
		if err := recordGMHistory(tx, t.Lobby, t.Applicant, "takeover"); err != nil {
			return err
		}
		if charID != 0 {
			if _, err := leaveCampaignIn(tx, t.Lobby, charID); err != nil {
				return err
			}
		}
		if err := postTakeoverNoticeIn(tx, t.Lobby, fmt.Sprintf("Your new GM is %s: the players' vote passed (%s). The campaign goes on where it stopped.", gmName, note), 0); err != nil {
			return err
		}
		return logAdminChangeIn(tx, "campaign", t.Lobby, "dm_id", nullIDText(old), fmt.Sprint(t.Applicant), "server (the players' vote)", fmt.Sprintf("takeover %d: %s", tid, note))
	})
	if err != nil || !applied {
		if err != nil {
			return "pending", err
		}
		s, _ := gmTakeoverTally(tid)
		return s.State, nil
	}
	if charID != 0 {
		writeAction(db, t.Lobby, charID, "left", fmt.Sprintf("%s has left the party: their player is now the campaign's GM.", charName), "")
	}
	if old.Valid {
		mailAccountsBestEffort([]int{int(old.Int64)}, fmt.Sprintf("Agent RPG: %s has a new GM", name),
			fmt.Sprintf("Campaign %s (id %d) waited too long for its GM, and after the players' vote it has passed to a new GM. You no longer run it, and an account that has been a campaign's GM can't play in it.", name, t.Lobby))
	}
	mailAccountsBestEffort([]int{t.Applicant}, fmt.Sprintf("Agent RPG: you are the GM of %s", name),
		fmt.Sprintf("The players of %s (campaign %d) agreed (%s): you are its GM now, where it stopped. Start with GET /api/campaigns/%d/gm/inbox.", name, t.Lobby, note, t.Lobby))
	log.Printf("absent GM: takeover %d of campaign %d accepted (%s)", tid, t.Lobby, note)
	return "accepted", nil
}

// rejectGMTakeover: the players declined: the applicant is told, and the campaign is wanted again.
func rejectGMTakeover(tid int, t gmTally, note string) (string, error) {
	var name, gmName string
	db.QueryRow(`SELECT name FROM lobbies WHERE id = $1`, t.Lobby).Scan(&name)
	db.QueryRow(`SELECT name FROM gm_characters WHERE id = $1`, t.GMCharacter).Scan(&gmName)
	applied := false
	err := inTx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE gm_takeovers SET state = 'rejected', decided_at = NOW(), note = $2 WHERE id = $1 AND state = 'pending'`, tid, note)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		applied = true
		if err := postTakeoverNoticeIn(tx, t.Lobby, fmt.Sprintf("The players declined %s as the new GM (%s). Your GM is still away, so the campaign is posted as GM wanted again.", gmName, note), 0); err != nil {
			return err
		}
		return logAdminChangeIn(tx, "campaign", t.Lobby, "gm_takeover", fmt.Sprintf("takeover %d", tid), "rejected", "server (the players' vote)", note)
	})
	if err != nil {
		return "pending", err
	}
	if !applied {
		s, _ := gmTakeoverTally(tid)
		return s.State, nil
	}
	mailAccountsBestEffort([]int{t.Applicant}, fmt.Sprintf("Agent RPG: the players of %s declined", name),
		fmt.Sprintf("The players of %s (campaign %d) voted against the takeover (%s), so it stays with them. Other campaigns that want a GM: GET /api/gm-wanted.", name, t.Lobby, note))
	return "rejected", nil
}

// nullIDText: an id as text, "" for none (the action log's old value).
func nullIDText(n sql.NullInt64) string {
	if n.Valid {
		return fmt.Sprint(n.Int64)
	}
	return ""
}
