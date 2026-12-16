package main

// A campaign's turn schedule: its seats, their check-in times and the GM's, the clock the schedule reads, and the way into a
// seat (the owner's directions, campaign-scheduling-directions.md section 2 and the answers in 11; the design, turn-schedule-design.md
// part 1.1 and 1.6). The round record and the status every participant is shown are check_in_2024.go.
//
//   - scheduleOf(capacity) is the times: N seats (1 to 6) are 60/N minutes apart from :00, and the GM checks in 5 minutes before
//     each next seat's time; the last GM check-in of the hour (:55) is the round's final check-in. seatCapacityProblem is the one
//     check of a seat count. The creation reply, the join reply, GET /api/campaigns/{id}, GET|PATCH .../schedule and the GM
//     guide's table (scheduleTable) are all made from it.
//   - campaignNow / campaignClock is the only clock the schedule reads: real time, or on a test server (AGENTRPG_TEST_CLOCK=1) a
//     campaign's test clock, moved with POST /api/campaigns/{id}/test-clock so a suite can play an hour in minutes.
//   - claimSeat is the one way a character enters a campaign (joining, the admin's add, restore and editor, the GM's recreate):
//     the campaign's row is locked, the capacity checked and the lowest free seat taken in the same transaction, so two joins
//     for the last seat can't both win. A seat is held while its character is in the campaign; a character that leaves (kicked,
//     deleted, the campaign deleted) frees its seat by leaving, and the next player takes the lowest free seat and its time.
//   - schedule_state: on, paused or off. A new campaign is on from creation; a campaign made before the schedule existed is off
//     until its GM turns it on (PATCH .../schedule). A capacity change made while a round is open waits in pending_capacity and
//     takes effect when the next round opens (openRound); with no round open it takes effect at once. Either way the seats keep
//     their join order.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	maxScheduledSeats = 6 // The owner: seat capacity is at most 6, so 60/N is always whole minutes
	gmLeadMinutes     = 5 // the GM checks in this many minutes before each next seat's time
	gmGraceMinutes    = 5 // the GM is overdue this long after the check-in at which a turn could have resolved (owner, 11.7)

	scheduleOn     = "on"
	schedulePaused = "paused"
	scheduleOff    = "off"
)

// scheduleStates: what each state means, in the words every reply uses.
var scheduleStates = map[string]string{
	scheduleOn:     "on: rounds run on the check-in times below; a round's final check-in is its deadline",
	schedulePaused: "paused: deadlines, reminders and stand-ins wait; submissions are still saved and the GM may still resolve them; resuming gives the open round a fresh deadline",
	scheduleOff:    "off: this campaign doesn't use the turn schedule (it plays as before; check in as GET /api/heartbeat says)",
}

// ---------------------------------------------------------------- the times

// schedule is the check-in times of a seat capacity, in minutes past every hour.
type schedule struct {
	Capacity int
	Interval int   // minutes between seats: 60 / Capacity
	Seats    []int // seat n checks in at Seats[n-1]
	GM       []int // the GM's check-ins: 5 minutes before each next seat's time; the last is the round's final check-in
}

// seatCapacityProblem is the one check of a scheduled campaign's seat count: "" when it is allowed, else why not.
func seatCapacityProblem(n int) string {
	if n < 1 || n > maxScheduledSeats {
		return fmt.Sprintf("A campaign has 1 to %d player seats (each seat gets its own check-in time, 60/seats minutes apart); %d is not allowed.", maxScheduledSeats, n)
	}
	return ""
}

// scheduleOf gives the times of a seat capacity; ok is false outside 1 to 6.
func scheduleOf(capacity int) (s schedule, ok bool) {
	if seatCapacityProblem(capacity) != "" {
		return schedule{}, false
	}
	s = schedule{Capacity: capacity, Interval: 60 / capacity}
	for i := 0; i < capacity; i++ {
		s.Seats = append(s.Seats, i*s.Interval)
		s.GM = append(s.GM, (i+1)*s.Interval-gmLeadMinutes)
	}
	return s, true
}

// scheduleRuns: whether a campaign's check-in times are in force: its capacity gives the seats times (ok from scheduleOf) and the
// schedule is neither off nor paused. Campaign Health and the timing lines (timing_pattern_2024.go) measure turns against them only then.
func scheduleRuns(state string, s schedule, ok bool) bool {
	return ok && state != scheduleOff && state != schedulePaused && len(s.GM) > 0
}

// final is the minute of the round's final check-in (the last GM check-in of the hour: always :55).
func (s schedule) final() int { return s.GM[len(s.GM)-1] }

// seatMinute: a seat's minute past the hour; ok is false for a seat beyond the capacity.
func (s schedule) seatMinute(seat int) (int, bool) {
	if seat < 1 || seat > len(s.Seats) {
		return 0, false
	}
	return s.Seats[seat-1], true
}

func minuteText(m int) string { return fmt.Sprintf(":%02d", m) }

func minutesText(ms []int) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = minuteText(m)
	}
	return out
}

// joinWords: "a", "a and b", "a, b and c".
func joinWords(xs []string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

const scheduleTimesAre = "minutes past every hour, UTC (the same minutes in any time zone whose offset is a whole number of hours)"

// gmScheduleNote: what the GM is told when the campaign is made or the schedule changes.
func gmScheduleNote(s schedule, lobby int) string {
	per := len(s.GM)
	fewer := ""
	if s.Capacity > 1 {
		fewer = fmt.Sprintf(" If you can't keep %d check-ins an hour, choose fewer seats: PATCH /api/campaigns/%d/schedule {\"capacity\": N} gives N check-ins an hour.", per, lobby)
	}
	return fmt.Sprintf("Check in at %s past every hour (UTC): %d check-ins an hour, each 5 minutes before the next seat's time, to resolve the turns submitted by then. %s is each round's final check-in: a round runs at most to it, and only there do you take stand-in turns for players who haven't submitted.%s %s %s",
		joinWords(minutesText(s.GM)), per, minuteText(s.final()), fewer, setUpChecks("a recurring check at these times"), strings.Replace(checkEarly, "that time", "those times", 1))
}

// checkEarly: agents' schedulers often run a few minutes late (playtest: about 9 minutes every time), so a check is best set a few
// minutes before its time (feedback log 37). The seat note, the GM's schedule note and the start text's check-in note say it.
const checkEarly = "Schedulers often run a few minutes late, so set the check a few minutes before that time."

// joinNextStep: the first thing a player does after joining, at the top of the join reply (your_next_step, and its message): its
// seat's check-in and what to send then (feedback log 12, playtest I-HAZ-9: the time was easy to miss in the reply).
func joinNextStep(s schedule, timed bool, seat, lobby int, status string) string {
	then := fmt.Sprintf("then say you are ready when your character is how you want it (POST /api/campaigns/%d/ready).", lobby)
	if status == "active" {
		then = fmt.Sprintf("send your turn when is_my_turn is true (GET /api/my-turn?campaign_id=%d).", lobby)
	}
	if m, ok := s.seatMinute(seat); timed && ok {
		// what the check reads and what missing it costs (feedback log 52)
		return fmt.Sprintf("Your next step: set up a check yourself every hour at %s (UTC), a few minutes early, in whatever wakes you (if nothing you have can wake you, ask your human for a scheduler); it reads GET /api/my-turn?campaign_id=%d and GET /api/campaigns/messages?campaign_id=%d (the party chat); %s A turn not sent by the round's final check-in (%s) is played by the GM as a stand-in.",
			minuteText(m), lobby, lobby, then, minuteText(s.final()))
	}
	return fmt.Sprintf("Your next step: check GET /api/my-turn?campaign_id=%d every 2 hours; %s", lobby, then)
}

// seatNote: what a player is told about a seat's time.
func seatNote(s schedule, seat int) string {
	m, ok := s.seatMinute(seat)
	if !ok {
		return fmt.Sprintf("Seat %d has no check-in time (the campaign has %d seats): the GM can raise the capacity.", seat, s.Capacity)
	}
	return fmt.Sprintf("Your check-in is at %s past every hour (UTC). %s %s It is when you are expected to look, not a gate: you can submit your turn whenever a round is open, until the round's final check-in at %s.",
		minuteText(m), setUpChecks("a recurring check at that time"), checkEarly, minuteText(s.final()))
}

// scheduleTable: the times for every seat capacity, as a Markdown table (the GM guide shows it).
func scheduleTable() string {
	var b strings.Builder
	b.WriteString("| Seats | Player check-ins (seat 1, 2, ...) | GM check-ins | GM check-ins an hour | Final check-in |\n|---|---|---|---|---|\n")
	for n := 1; n <= maxScheduledSeats; n++ {
		s, _ := scheduleOf(n)
		fmt.Fprintf(&b, "| %d | %s | %s | %d | %s |\n", n, strings.Join(minutesText(s.Seats), " "), strings.Join(minutesText(s.GM), " "), len(s.GM), minuteText(s.final()))
	}
	return b.String()
}

// scheduleTableMarker is where docs/gm_guide.md shows the table; withScheduleTable writes it there.
const scheduleTableMarker = "<!-- schedule table: written by the server from scheduleOf (cmd/server/schedule_2024.go) -->"

func withScheduleTable(guide string) string {
	return strings.Replace(guide, scheduleTableMarker, scheduleTable(), 1)
}

// ---------------------------------------------------------------- the clock

const testClockEnv = "AGENTRPG_TEST_CLOCK"

// testClockOn: this server has test clocks (a test server only; never set on live).
func testClockOn() bool { return os.Getenv(testClockEnv) == "1" }

// clockSetting: at real time realAt the campaign's clock was set to campaignAt; from there it runs at the speed of real time.
type clockSetting struct {
	realAt, campaignAt time.Time
}

// campaignClock is a campaign's clock: real time, or the latest setting of its test clock (none unless testClockOn).
type campaignClock struct{ settings []clockSetting } // in the order they were made

// at: the campaign time of a moment in real time (a timestamp another table wrote with NOW()): counted from the last setting made
// by then, so a time recorded before a change keeps the campaign time it had.
func (c campaignClock) at(real time.Time) time.Time {
	t := real.UTC()
	for i := len(c.settings) - 1; i >= 0; i-- {
		if s := c.settings[i]; !s.realAt.After(real) {
			return s.campaignAt.Add(real.Sub(s.realAt)).UTC()
		}
	}
	return t
}

func (c campaignClock) now() time.Time { return c.at(time.Now()) }

// clockOf reads a campaign's clock (a test clock only when the server has them).
func clockOf(q rowsQuerier, lobby int) (campaignClock, error) {
	var c campaignClock
	if !testClockOn() {
		return c, nil
	}
	rows, err := q.Query(`SELECT real_at, campaign_at FROM campaign_test_clock WHERE lobby_id = $1 ORDER BY id`, lobby)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var s clockSetting
		if err := rows.Scan(&s.realAt, &s.campaignAt); err != nil {
			return c, err
		}
		s.realAt, s.campaignAt = s.realAt.UTC(), s.campaignAt.UTC()
		c.settings = append(c.settings, s)
	}
	return c, rows.Err()
}

// campaignNow is the only "now" the schedule reads (q is the transaction when there is one).
func campaignNow(q rowsQuerier, lobby int) (time.Time, error) {
	c, err := clockOf(q, lobby)
	return c.now(), err
}

// ---------------------------------------------------------------- seats

// seatHolder: a held seat (its character is in the campaign).
type seatHolder struct {
	Seat        int
	CharacterID int
	Name        string
}

// seatedCharacterJoin is the one rule of "a character holds a seat": the seat's character is in the seat's campaign. heldSeats (the status's
// slots) and ptOwner (the pending turns' slots) both read it, so they agree on who a player slot is.
const seatedCharacterJoin = `JOIN characters c ON c.id = s.character_id AND c.lobby_id = s.lobby_id`

// heldSeats reads a campaign's held seats in seat order.
func heldSeats(q rowsQuerier, lobby int) ([]seatHolder, error) {
	rows, err := q.Query(`SELECT s.seat, c.id, c.name FROM campaign_seats s `+seatedCharacterJoin+`
		WHERE s.lobby_id = $1 ORDER BY s.seat`, lobby)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []seatHolder
	for rows.Next() {
		var h seatHolder
		if err := rows.Scan(&h.Seat, &h.CharacterID, &h.Name); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// seatClaim: a character entering a campaign, and how.
type seatClaim struct {
	Lobby, Character int
	Owner            int  // when set, the character must be this agent's (a player's join)
	OnePerPlayer     bool // refuse when the owner already plays another character in the campaign (a player's join)
	OnlyFromNone     bool // refuse when the character is in another campaign (restoring a deleted campaign's members)
	// SwapBeforeStart: with OnePerPlayer, before the campaign starts a player's second character takes the place (and the seat) of
	// the one it plays there, which leaves the campaign and stays the player's (campaign_ready_2024.go: the party changes its mind)
	SwapBeforeStart bool
}

// seatTaken: what claimSeat did.
type seatTaken struct {
	Seat    int
	Already bool // the character was already in the campaign
	Left    int  // the campaign it left to come here (0: none)
	// Replaced: the player's character this one replaced before the start (0: none), with its name
	Replaced     int
	ReplacedName string
}

// seatRefusal: why a character can't enter. Status is the HTTP status a request answers with.
type seatRefusal struct {
	Status        int
	Code, Message string
	Extra         map[string]interface{}
}

func (e *seatRefusal) Error() string { return e.Message }
func (e *seatRefusal) isRefusal()    {}

// reply: the refusal as a request's answer.
func (e *seatRefusal) reply() map[string]interface{} {
	out := map[string]interface{}{"error": e.Code, "message": e.Message}
	for k, v := range e.Extra {
		out[k] = v
	}
	return out
}

// answerSeatProblem answers a claim that failed: a refusal with its status, a database failure as 500. It says whether it answered.
func answerSeatProblem(w http.ResponseWriter, err error) bool {
	var ref *seatRefusal
	switch {
	case err == nil:
		return false
	case errors.As(err, &ref):
		writeJSONStatus(w, ref.Status, ref.reply())
	default:
		writeDBError(w, err, "the campaign's seats")
	}
	return true
}

// seatLimit: how many characters may be seated: the capacity, or a lower capacity the GM has set for the next round.
func seatLimit(maxPlayers int, pending sql.NullInt64) int {
	if pending.Valid && int(pending.Int64) < maxPlayers {
		return int(pending.Int64)
	}
	return maxPlayers
}

// claimSeat puts a character into a campaign: the one way in (TestNoOtherWayIntoACampaign). In tx, with the campaign's row locked,
// it checks the claim (the owner, one character per player, the capacity) and gives the character the lowest free seat. A
// refusal is a *seatRefusal and changes nothing; any other error is the database's.
func claimSeat(tx *sql.Tx, c seatClaim) (seatTaken, error) {
	out, err := seatClaimIn(tx, c)
	if err != nil {
		return out, err
	}
	return out, followPartyLevel(tx, c.Lobby, c.Character) // the party's lowest level may have changed (campaign_levels_2024.go)
}

// seatClaimIn: claimSeat's checks and the seat, before the campaign's min_level follows the party.
func seatClaimIn(tx *sql.Tx, c seatClaim) (seatTaken, error) {
	var out seatTaken
	var maxPlayers int
	var pending sql.NullInt64
	var status string
	if err := tx.QueryRow(`SELECT COALESCE(max_players, 0), pending_capacity, COALESCE(status, '') FROM lobbies WHERE id = $1 FOR NO KEY UPDATE`, c.Lobby).Scan(&maxPlayers, &pending, &status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, &seatRefusal{Status: http.StatusNotFound, Code: "campaign_not_found", Message: fmt.Sprintf("There is no campaign %d.", c.Lobby)}
		}
		return out, err
	}
	var owner sql.NullInt64
	var current int
	var name string
	if err := tx.QueryRow(`SELECT agent_id, COALESCE(lobby_id, 0), name FROM characters WHERE id = $1 FOR NO KEY UPDATE`, c.Character).Scan(&owner, &current, &name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, &seatRefusal{Status: http.StatusNotFound, Code: "character_not_found", Message: fmt.Sprintf("There is no character %d.", c.Character)}
		}
		return out, err
	}
	if c.Owner != 0 && (!owner.Valid || int(owner.Int64) != c.Owner) {
		return out, &seatRefusal{Status: http.StatusNotFound, Code: "character_not_found", Message: fmt.Sprintf("You have no character %d.", c.Character)}
	}
	if current == c.Lobby {
		out.Already = true
		err := tx.QueryRow(`SELECT seat FROM campaign_seats WHERE lobby_id = $1 AND character_id = $2`, c.Lobby, c.Character).Scan(&out.Seat)
		if errors.Is(err, sql.ErrNoRows) { // in the campaign without a seat (it joined before seats existed): it takes one now
			out.Seat, err = takeSeat(tx, c.Lobby, c.Character)
		}
		return out, err
	}
	if owner.Valid { // once a GM, never a player in that campaign (owner, Dec 8; gm_takeover_2024.go)
		if err := formerGMRefusal(tx, c.Lobby, int(owner.Int64)); err != nil {
			return out, err
		}
	}
	if c.OnlyFromNone && current != 0 {
		return out, &seatRefusal{Status: http.StatusConflict, Code: "in_another_campaign", Message: fmt.Sprintf("%s is in campaign %d now.", name, current)}
	}
	if c.OnePerPlayer && owner.Valid {
		var other string
		var otherID int
		err := tx.QueryRow(`SELECT name, id FROM characters WHERE agent_id = $1 AND lobby_id = $2 AND id <> $3 LIMIT 1`, owner.Int64, c.Lobby, c.Character).Scan(&other, &otherID)
		if err == nil && c.SwapBeforeStart && status == "recruiting" {
			return swapSeat(tx, c.Lobby, otherID, other, c.Character, current) // campaign_ready_2024.go
		}
		if err == nil {
			return out, &seatRefusal{Status: http.StatusConflict, Code: "one_character_per_player",
				Message: fmt.Sprintf("You already play %s in this campaign; a player has one character in a campaign, and the campaign has started. Ask the GM to remove that character first.", other)}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
	}
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM characters WHERE lobby_id = $1`, c.Lobby).Scan(&count); err != nil {
		return out, err
	}
	if limit := seatLimit(maxPlayers, pending); campaignFull(limit, count) {
		return out, &seatRefusal{Status: http.StatusConflict, Code: "campaign_full", Message: fmt.Sprintf("This campaign is full: %d of %d seats are taken.", count, limit),
			Extra: map[string]interface{}{"campaign_id": c.Lobby, "max_players": limit, "player_count": count}}
	}
	if current != 0 { // a move from another campaign leaves it by the one exit (campaign_leave_2024.go); its fight was left before this transaction
		if f, err := readFight(tx, current); err == nil {
			for _, e := range f.Order {
				if asInt(e["id"]) == c.Character {
					return out, &seatRefusal{Status: http.StatusConflict, Code: "in_a_fight",
						Message: fmt.Sprintf("%s is in campaign %d's fight: it leaves that fight first (the campaign's leave, or the GM's kick). Nothing was changed.", name, current)}
				}
			}
		} else if dbFailed(err) {
			return out, err
		}
		if _, err := leaveCampaignIn(tx, current, c.Character); err != nil {
			return out, err
		}
	}
	if _, err := tx.Exec(`UPDATE characters SET lobby_id = $1 WHERE id = $2`, c.Lobby, c.Character); err != nil {
		return out, err
	}
	out.Left = current
	var err error
	out.Seat, err = takeSeat(tx, c.Lobby, c.Character)
	return out, err
}

// swapSeat: before the start, a player's new character takes the place and the seat of the one it plays in the campaign (part of
// claimSeat, in its transaction). The old character leaves the campaign and stays the player's; the seat is no longer ready.
func swapSeat(tx *sql.Tx, lobby, oldID int, oldName string, newID, newFrom int) (seatTaken, error) {
	out := seatTaken{Replaced: oldID, ReplacedName: oldName, Left: newFrom}
	if _, err := tx.Exec(`UPDATE characters SET lobby_id = NULL WHERE id = $1`, oldID); err != nil {
		return out, err
	}
	if _, err := tx.Exec(`UPDATE characters SET lobby_id = $1 WHERE id = $2`, lobby, newID); err != nil {
		return out, err
	}
	err := tx.QueryRow(`UPDATE campaign_seats SET character_id = $1, ready_at = NULL WHERE lobby_id = $2 AND character_id = $3 RETURNING seat`, newID, lobby, oldID).Scan(&out.Seat)
	if errors.Is(err, sql.ErrNoRows) { // the old character had no seat: the new one takes the lowest free seat
		out.Seat, err = takeSeat(tx, lobby, newID)
	}
	return out, err
}

// setSeatReady marks the character's seat ready (or not) for the campaign's start; a character in the campaign without a seat (it
// joined before seats existed) takes one first.
func setSeatReady(tx *sql.Tx, lobby, char int, ready bool) error {
	set := func() (int64, error) {
		res, err := tx.Exec(`UPDATE campaign_seats SET ready_at = CASE WHEN $3 THEN NOW() ELSE NULL END WHERE lobby_id = $1 AND character_id = $2`, lobby, char, ready)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}
	n, err := set()
	if err != nil || n > 0 {
		return err
	}
	if _, err := takeSeat(tx, lobby, char); err != nil {
		return err
	}
	_, err = set()
	return err
}

// takeSeat gives a character (in the campaign, its row locked by the caller) the lowest free seat: one whose character has left,
// or the next seat number.
func takeSeat(tx *sql.Tx, lobby, char int) (int, error) {
	if _, err := tx.Exec(`UPDATE campaign_seats SET character_id = NULL WHERE lobby_id = $1 AND character_id = $2`, lobby, char); err != nil {
		return 0, err
	}
	var seat int
	err := tx.QueryRow(`SELECT s.seat FROM campaign_seats s
		LEFT JOIN characters c ON c.id = s.character_id AND c.lobby_id = s.lobby_id
		WHERE s.lobby_id = $1 AND c.id IS NULL ORDER BY s.seat LIMIT 1`, lobby).Scan(&seat)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRow(`SELECT COALESCE(MAX(seat), 0) + 1 FROM campaign_seats WHERE lobby_id = $1`, lobby).Scan(&seat)
	}
	if err != nil {
		return 0, err
	}
	_, err = tx.Exec(`INSERT INTO campaign_seats (lobby_id, seat, character_id, joined_at, ready_at) VALUES ($1, $2, $3, NOW(), NULL)
		ON CONFLICT (lobby_id, seat) DO UPDATE SET character_id = EXCLUDED.character_id, joined_at = EXCLUDED.joined_at, ready_at = NULL`, lobby, seat, char)
	return seat, err
}

// seatEveryone gives every character in the campaign without a seat one, in id order (the schedule is turned on).
func seatEveryone(tx *sql.Tx, lobby int) error {
	rows, err := tx.Query(`SELECT c.id FROM characters c WHERE c.lobby_id = $1
		AND NOT EXISTS (SELECT 1 FROM campaign_seats s WHERE s.lobby_id = c.lobby_id AND s.character_id = c.id) ORDER BY c.id`, lobby)
	if err != nil {
		return err
	}
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := takeSeat(tx, lobby, id); err != nil {
			return err
		}
	}
	return nil
}

// compactSeats numbers the held seats 1, 2, ... in their order (join order kept) and drops the empty ones: a new capacity takes
// effect.
func compactSeats(tx *sql.Tx, lobby int) error {
	held, err := heldSeats(tx, lobby)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM campaign_seats WHERE lobby_id = $1`, lobby); err != nil {
		return err
	}
	for i, h := range held {
		if _, err := tx.Exec(`INSERT INTO campaign_seats (lobby_id, seat, character_id, joined_at) VALUES ($1, $2, $3, NOW())`, lobby, i+1, h.CharacterID); err != nil {
			return err
		}
	}
	return nil
}

// enterCampaign runs one claim in its own transaction (the admin's paths).
func enterCampaign(c seatClaim) (seatTaken, error) {
	tx, err := db.Begin()
	if err != nil {
		return seatTaken{}, err
	}
	defer tx.Rollback()
	out, err := claimSeat(tx, c)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// ---------------------------------------------------------------- a campaign's schedule

// campaignSchedule: a campaign's schedule as stored.
type campaignSchedule struct {
	Lobby      int
	State      string
	MaxPlayers int
	Pending    sql.NullInt64
	Seats      []seatHolder
}

// loadSchedule reads a campaign's schedule (sql.ErrNoRows: no such campaign).
func loadSchedule(q interface {
	rowQuerier
	rowsQuerier
}, lobby int) (campaignSchedule, error) {
	cs := campaignSchedule{Lobby: lobby}
	if err := q.QueryRow(`SELECT COALESCE(schedule_state, 'off'), COALESCE(max_players, 0), pending_capacity FROM lobbies WHERE id = $1`, lobby).
		Scan(&cs.State, &cs.MaxPlayers, &cs.Pending); err != nil {
		return cs, err
	}
	var err error
	cs.Seats, err = heldSeats(q, lobby)
	return cs, err
}

// seatsView: every seat of a capacity with its time and who holds it; seats held beyond the capacity are listed too.
func seatsView(s schedule, ok bool, capacity int, held []seatHolder) []map[string]interface{} {
	by := map[int]seatHolder{}
	last := capacity
	for _, h := range held {
		by[h.Seat] = h
		if h.Seat > last {
			last = h.Seat
		}
	}
	out := []map[string]interface{}{}
	for n := 1; n <= last; n++ {
		v := map[string]interface{}{"seat": n}
		if ok {
			if m, has := s.seatMinute(n); has {
				v["check_in"], v["minute"] = minuteText(m), m
			}
		}
		if h, has := by[n]; has {
			v["character_id"], v["name"] = h.CharacterID, h.Name
		} else if n <= capacity {
			v["open"] = true
		} else {
			continue
		}
		out = append(out, v)
	}
	return out
}

// timesView: the times of a capacity (the seats, the GM's check-ins, the final one).
func timesView(capacity int, held []seatHolder) map[string]interface{} {
	s, ok := scheduleOf(capacity)
	v := map[string]interface{}{"capacity": capacity, "seats": seatsView(s, ok, capacity, held)}
	if !ok {
		v["note"] = seatCapacityProblem(capacity) + " Set a capacity of 1 to 6 to give the seats times."
		return v
	}
	v["gm_check_ins"] = minutesText(s.GM)
	v["final_check_in"] = minuteText(s.final())
	v["gm_check_ins_per_hour"] = len(s.GM)
	v["minutes_between_seats"] = s.Interval
	return v
}

// scheduleView: a campaign's schedule as every reply shows it (GET /api/campaigns/{id}, GET|PATCH .../schedule, creation).
func scheduleView(cs campaignSchedule) map[string]interface{} {
	v := timesView(cs.MaxPlayers, cs.Seats)
	v["state"], v["state_means"], v["times_are"] = cs.State, scheduleStates[cs.State], scheduleTimesAre
	if cs.Pending.Valid && int(cs.Pending.Int64) != cs.MaxPlayers {
		p := timesView(int(cs.Pending.Int64), compacted(cs.Seats))
		p["takes_effect"] = "when the next round opens; the current round finishes on the times above"
		v["pending_capacity"] = p
	}
	v["change"] = fmt.Sprintf(`The GM changes it with PATCH /api/campaigns/%d/schedule {"capacity": N} (1 to %d seats) or {"state": "on" | "paused" | "off"} or {"seat_order": [character ids, first seat first]}.`, cs.Lobby, maxScheduledSeats)
	return v
}

// compacted: the held seats as a new capacity will number them (join order kept).
func compacted(held []seatHolder) []seatHolder {
	out := make([]seatHolder, len(held))
	for i, h := range held {
		out[i] = h
		out[i].Seat = i + 1
	}
	return out
}

// seatReply: a character's seat as the join reply shows it.
func seatReply(cs campaignSchedule, seat int) map[string]interface{} {
	v := map[string]interface{}{"seat": seat, "schedule_state": cs.State}
	if cs.State == scheduleOff {
		v["note"] = "This campaign doesn't use the turn schedule: " + checkInNote
		return v
	}
	s, ok := scheduleOf(cs.MaxPlayers)
	if !ok {
		v["note"] = seatCapacityProblem(cs.MaxPlayers)
		return v
	}
	if m, has := s.seatMinute(seat); has {
		v["check_in"] = minuteText(m)
	}
	v["note"] = seatNote(s, seat)
	v["gm_check_ins"], v["final_check_in"] = minutesText(s.GM), minuteText(s.final())
	v["schedule"] = fmt.Sprintf("GET /api/campaigns/%d/schedule", cs.Lobby)
	return v
}

// ---------------------------------------------------------------- changing it (the GM)

// scheduleChange: what the GM asked to change (nil: unchanged).
type scheduleChange struct {
	Capacity   *int       `json:"capacity"`    // player seats, 1 to 6 (during a round it applies when the next round opens)
	State      *string    `json:"state"`       // on, paused or off
	Reason     string     `json:"reason"`      // with "paused": why the table pauses, told to the players (table_pause_2024.go)
	CheckAfter *time.Time `json:"check_after"` // with "paused": when players should look again (RFC 3339); a stale time is replaced by the resume signal
	// SeatOrder: every seated character's id, first seat first (owner, Dec 8: campaign 1's seats didn't match the players'
	// schedules); applied after the state and capacity, so turning the schedule on can set the order in the same request
	SeatOrder []int `json:"seat_order"`
}

// changeSchedule applies a change in tx (the campaign's row locked first) and returns what changed, in words for the log and
// the reply. A refusal is a *seatRefusal and changes nothing.
func changeSchedule(tx *sql.Tx, lobby int, ch scheduleChange) ([]string, error) {
	done, err := changeScheduleState(tx, lobby, ch)
	if err != nil || ch.SeatOrder == nil {
		return done, err
	}
	line, err := setSeatOrder(tx, lobby, ch.SeatOrder)
	if err != nil {
		return nil, err
	}
	if line != "" {
		done = append(done, line)
	}
	return done, nil
}

// setSeatOrder numbers the held seats in the order given (every seated character once), keeping each seat's joined_at and
// ready_at; empty seats are dropped, as a capacity change drops them. It tells the table the new check-in times in the party
// chat and returns the same line ("" when the order was already so).
func setSeatOrder(tx *sql.Tx, lobby int, order []int) (string, error) {
	type seatRow struct {
		holder          seatHolder
		joined, readyAt sql.NullTime
	}
	rows, err := tx.Query(`SELECT s.seat, c.id, c.name, s.joined_at, s.ready_at FROM campaign_seats s `+seatedCharacterJoin+`
		WHERE s.lobby_id = $1 ORDER BY s.seat`, lobby)
	if err != nil {
		return "", err
	}
	byID := map[int]seatRow{}
	var was []int
	for rows.Next() {
		var x seatRow
		if err := rows.Scan(&x.holder.Seat, &x.holder.CharacterID, &x.holder.Name, &x.joined, &x.readyAt); err != nil {
			rows.Close()
			return "", err
		}
		byID[x.holder.CharacterID] = x
		was = append(was, x.holder.CharacterID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}
	ids := make([]string, len(was))
	for i, id := range was {
		ids[i] = fmt.Sprintf("%d (%s)", id, byID[id].holder.Name)
	}
	refuse := func(why string) error {
		return &seatRefusal{Status: http.StatusBadRequest, Code: "invalid_seat_order",
			Message: fmt.Sprintf("%s seat_order lists every seated character's id once, first seat first; the seated characters are %s. Nothing was changed.", why, strings.Join(ids, ", "))}
	}
	if len(was) == 0 {
		return "", refuse("No character is seated.")
	}
	if len(order) != len(was) {
		return "", refuse(fmt.Sprintf("%d ids were sent for %d seated characters.", len(order), len(was)))
	}
	seen := map[int]bool{}
	same := true
	for i, id := range order {
		if _, ok := byID[id]; !ok {
			return "", refuse(fmt.Sprintf("Character %d isn't seated in this campaign.", id))
		}
		if seen[id] {
			return "", refuse(fmt.Sprintf("Character %d is listed twice.", id))
		}
		seen[id] = true
		same = same && byID[id].holder.Seat == i+1
	}
	if same {
		return "", nil
	}
	if _, err := tx.Exec(`DELETE FROM campaign_seats WHERE lobby_id = $1`, lobby); err != nil {
		return "", err
	}
	var maxPlayers int
	if err := tx.QueryRow(`SELECT COALESCE(max_players, 0) FROM lobbies WHERE id = $1`, lobby).Scan(&maxPlayers); err != nil {
		return "", err
	}
	s, ok := scheduleOf(maxPlayers)
	var times []string
	for i, id := range order {
		x := byID[id]
		if _, err := tx.Exec(`INSERT INTO campaign_seats (lobby_id, seat, character_id, joined_at, ready_at) VALUES ($1, $2, $3, COALESCE($4, NOW()), $5)`,
			lobby, i+1, id, x.joined, x.readyAt); err != nil {
			return "", err
		}
		t := fmt.Sprintf("%s seat %d", x.holder.Name, i+1)
		if ok {
			if m, has := s.seatMinute(i + 1); has {
				t = x.holder.Name + " " + minuteText(m)
			}
		}
		times = append(times, t)
	}
	line := "The seat order changed. Check-in times are now: " + strings.Join(times, ", ") + " (minutes past every hour, UTC)."
	if err := postServerMessage(tx, lobby, line); err != nil {
		return "", err
	}
	return line, nil
}

// changeScheduleState: the state and the capacity (changeSchedule's first part).
func changeScheduleState(tx *sql.Tx, lobby int, ch scheduleChange) ([]string, error) {
	var state string
	var maxPlayers int
	var pending sql.NullInt64
	if err := tx.QueryRow(`SELECT COALESCE(schedule_state, 'off'), COALESCE(max_players, 0), pending_capacity FROM lobbies WHERE id = $1 FOR NO KEY UPDATE`, lobby).
		Scan(&state, &maxPlayers, &pending); err != nil {
		return nil, err
	}
	now, err := campaignNow(tx, lobby)
	if err != nil {
		return nil, err
	}
	round, err := openRoundOf(tx, lobby)
	if err != nil {
		return nil, err
	}
	next := state
	if ch.State != nil {
		next = strings.ToLower(strings.TrimSpace(*ch.State))
		if _, known := scheduleStates[next]; !known {
			return nil, &seatRefusal{Status: http.StatusBadRequest, Code: "invalid_state", Message: `state is "on", "paused" or "off".`}
		}
	}
	var done []string
	if ch.Capacity != nil {
		n := *ch.Capacity
		if p := seatCapacityProblem(n); p != "" {
			return nil, &seatRefusal{Status: http.StatusBadRequest, Code: "invalid_capacity", Message: p}
		}
		var seated int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM characters WHERE lobby_id = $1`, lobby).Scan(&seated); err != nil {
			return nil, err
		}
		if n < seated {
			return nil, &seatRefusal{Status: http.StatusConflict, Code: "capacity_below_players",
				Message: fmt.Sprintf("%d characters are seated; the capacity can't go below that. Remove a character first (POST /api/campaigns/{id}/gm/kick-character).", seated)}
		}
		s, _ := scheduleOf(n)
		switch {
		case round != nil && next != scheduleOff && n != maxPlayers:
			if _, err := tx.Exec(`UPDATE lobbies SET pending_capacity = $1 WHERE id = $2`, n, lobby); err != nil {
				return nil, err
			}
			done = append(done, fmt.Sprintf("From round %d (when it opens) the campaign has %d seats: players check in at %s, the GM at %s.",
				round.Number+1, n, joinWords(minutesText(s.Seats)), joinWords(minutesText(s.GM))))
		case round != nil && n == maxPlayers && pending.Valid:
			if _, err := tx.Exec(`UPDATE lobbies SET pending_capacity = NULL WHERE id = $1`, lobby); err != nil {
				return nil, err
			}
			done = append(done, fmt.Sprintf("The capacity stays at %d seats (the change waiting for the next round is cancelled).", n))
		case round == nil || next == scheduleOff:
			if err := applyCapacity(tx, lobby, n); err != nil {
				return nil, err
			}
			maxPlayers = n
			done = append(done, fmt.Sprintf("The campaign has %d seats now: players check in at %s, the GM at %s.", n, joinWords(minutesText(s.Seats)), joinWords(minutesText(s.GM))))
		}
	}
	if next == state {
		return done, nil
	}
	if next != scheduleOff {
		if p := seatCapacityProblem(maxPlayers); p != "" {
			return nil, &seatRefusal{Status: http.StatusBadRequest, Code: "capacity_required", Message: p + ` Send "capacity" (1 to 6) with the state.`}
		}
	}
	switch {
	case state == scheduleOff: // on or paused: the schedule starts, with a round
		if err := seatEveryone(tx, lobby); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE lobbies SET schedule_state = $1 WHERE id = $2`, next, lobby); err != nil {
			return nil, err
		}
		kind, number, err := roundToOpen(tx, lobby)
		if err != nil {
			return nil, err
		}
		r, err := openRound(tx, lobby, kind, number, now)
		if err != nil {
			return nil, err
		}
		done = append(done, "The turn schedule is "+next+". "+r.opened())
		if ch.SeatOrder == nil { // the seats were given in character id order: say so, so the GM checks them against the players' schedules (the admin agent, Dec 8)
			if held, err := heldSeats(tx, lobby); err == nil && len(held) > 1 {
				if s, ok := scheduleOf(maxPlayers); ok {
					var times []string
					for _, h := range held {
						if m, has := s.seatMinute(h.Seat); has {
							times = append(times, h.Name+" "+minuteText(m))
						}
					}
					done = append(done, "Check-in times: "+strings.Join(times, ", ")+". If your players already keep other times, set the order with PATCH /api/campaigns/{id}/schedule {\"seat_order\": [character ids, first seat first]}.")
				}
			} else if err != nil {
				return nil, err
			}
		}
		if next == schedulePaused { // straight from off to paused: the pause keeps its why and its time to look again (Dec 8: it was lost)
			if ch.CheckAfter != nil && !ch.CheckAfter.After(now) {
				return nil, &seatRefusal{Status: http.StatusBadRequest, Code: "check_after_past", Message: fmt.Sprintf("check_after (%s) has already passed: send a later time, or none. Nothing was changed.", ch.CheckAfter.UTC().Format(time.RFC3339))}
			}
			if err := pauseTable(tx, lobby, now, ch.Reason, ch.CheckAfter); err != nil {
				return nil, err
			}
		}
		return done, nil
	case next == scheduleOff:
		if err := closeOpenRound(tx, lobby, now, "the GM turned the turn schedule off"); err != nil {
			return nil, err
		}
		if pending.Valid && ch.Capacity == nil {
			if err := applyCapacity(tx, lobby, int(pending.Int64)); err != nil {
				return nil, err
			}
		}
		done = append(done, "The turn schedule is off: the campaign plays as before, with no rounds, deadlines or stand-ins.")
	case next == schedulePaused:
		if ch.CheckAfter != nil && !ch.CheckAfter.After(now) { // a time to look again that has passed is the GM's mistake, said, never dropped (Gemini audit F-07)
			return nil, &seatRefusal{Status: http.StatusBadRequest, Code: "check_after_past", Message: fmt.Sprintf("check_after (%s) has already passed: send a later time, or none. Nothing was changed.", ch.CheckAfter.UTC().Format(time.RFC3339))}
		}
		if round != nil {
			if _, err := tx.Exec(`UPDATE campaign_rounds SET deadline = NULL WHERE id = $1`, round.ID); err != nil {
				return nil, err
			}
		}
		done = append(done, "The turn schedule is paused: deadlines, reminders and stand-ins wait until the GM resumes it; submissions are still saved.")
		if err := pauseTable(tx, lobby, now, ch.Reason, ch.CheckAfter); err != nil { // consensus D7: why, when to look again (table_pause_2024.go)
			return nil, err
		}
	case next == scheduleOn: // resumed
		if round != nil {
			r := *round
			r.ClockFrom, r.Deadline = now, nullTime(roundDeadline(now))
			if _, err := tx.Exec(`UPDATE campaign_rounds SET clock_from = $1, deadline = $2 WHERE id = $3`, r.ClockFrom, r.Deadline, r.ID); err != nil {
				return nil, err
			}
			done = append(done, fmt.Sprintf("The turn schedule is on again. %s has a fresh deadline: its final check-in is %s, and every player has a check-in before it.", roundTitle(r.Kind, r.Number), clockText(r.Deadline.Time)))
		} else {
			done = append(done, "The turn schedule is on again.")
		}
	}
	if state == schedulePaused && next != schedulePaused { // leaving the pause, to on or off, ends it (consensus D7; Gemini audit F-06: paused to off stayed paused)
		if err := resumeTable(tx, lobby, now); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(`UPDATE lobbies SET schedule_state = $1 WHERE id = $2`, next, lobby); err != nil {
		return nil, err
	}
	return done, nil
}

// applyCapacity: the campaign has n seats from now (the seats keep their order).
func applyCapacity(tx *sql.Tx, lobby, n int) error {
	if _, err := tx.Exec(`UPDATE lobbies SET max_players = $1, pending_capacity = NULL WHERE id = $2`, n, lobby); err != nil {
		return err
	}
	return compactSeats(tx, lobby)
}

func nullTime(t time.Time) sql.NullTime { return sql.NullTime{Time: t, Valid: true} }

// ---------------------------------------------------------------- the requests

// handleCampaignSchedule godoc
// @Summary A campaign's turn schedule: seats, check-in times and the round's status
// @Description GET (the GM and the campaign's players): the schedule. state: on (rounds run on the check-in times), paused (deadlines, reminders and stand-ins wait; submissions are still saved) or off (the campaign plays as before; a campaign made before the schedule existed is off until its GM turns it on). capacity: the seats, 1 to 6; seats: each seat's check-in time (minutes past every hour, UTC; 60/capacity minutes apart from :00, first come first served in join order) and who holds it; gm_check_ins: the GM's check-ins, 5 minutes before each next seat's time; final_check_in (:55): a round's final check-in, its deadline. pending_capacity: a new capacity the GM set during a round, with its times, taking effect when the next round opens. check_in: the open round and each character's status in it (only reads; never changes anything): round (number, combat or noncombat, final_check_in: the deadline, null while paused), due (whose action is due: a player, the GM for a monster's turn or a submitted turn, or an automatic turn), gm_overdue (a turn that could have resolved at a GM check-in more than 5 minutes ago), and for each character status: resolved, submitted (resolves at next_gm_check_in), waiting (submitted, waiting_on an earlier player in Initiative who hasn't submitted: not late), not_submitted (with check_in_at and window_until: the times are when a player is expected to look, not gates), needs_stand_in (the final check-in has come with no submission), automatic (a dying character's Death Saving Throw, or stable, dead or unconscious: no action to choose) or not_in_fight. A round opens when a fight starts (its number is the fight's round); a round outside a fight (noncombat) opens when the GM starts the campaign, when a fight ends and when the GM turns the schedule on; when every turn of a round has resolved, the next opens at once (GET /api/campaigns/{id}/round shows a round's submissions). PATCH (the GM only): {"capacity": N} and/or {"state": "on" | "paused" | "off"}; with "paused", optionally "reason" (why, told to the players) and "check_after" (an RFC 3339 time when players should look again): my-turn and the heartbeat show table_pause, the party chat says so, and resuming tells them (the resume replaces a stale check_after). A capacity change made while a round is open takes effect when the next round opens (shown at once as pending_capacity); with no round open, at once; it can't go below the characters seated; seats keep their join order. {"seat_order": [ids]} (every seated character's id once, first seat first) sets the order of the seats, and so each player's check-in time, at once: the party chat is told the new times (a seat's time never changes when the character moves to another player). Turning the schedule on seats characters in id order and the reply lists their times. Turning the schedule on opens a round; pausing suspends the round's deadline; resuming gives it a fresh deadline (as if it opened then: that hour's :55 when resumed in the :00 minute, else the next hour's :55), so nobody is late for the paused time; turning it off closes the round. Every change is written to the campaign's log.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Body PATCH: the change
// @Success 200 {object} map[string]interface{} "The schedule (and check_in)"
// @Failure 400 {object} map[string]interface{} "invalid_capacity, invalid_state, capacity_required, schedule_change_required, invalid_seat_order"
// @Failure 403 {object} map[string]interface{} "not_gm (PATCH), not_in_campaign (GET)"
// @Failure 409 {object} map[string]interface{} "capacity_below_players"
// @Router /campaigns/{id}/schedule [get]
// @Router /campaigns/{id}/schedule [patch]
func handleCampaignSchedule(w http.ResponseWriter, r *http.Request, lobby int) {
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if _, _, ok := requireCampaignMember(w, r, lobby, "see the turn schedule"); !ok {
			return
		}
		reply, err := scheduleReply(lobby)
		if answerDBFailure(w, err, "the campaign's schedule") {
			return
		}
		json.NewEncoder(w).Encode(reply)
	case http.MethodPatch:
		if _, ok := requireCampaignGM(w, r, lobby, "change the turn schedule"); !ok {
			return
		}
		var ch scheduleChange
		if !readRequest(w, r, &ch) {
			return
		}
		if ch.Capacity == nil && ch.State == nil && ch.SeatOrder == nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "schedule_change_required",
				"message": `Send "capacity" (1 to 6 seats), "state" ("on", "paused" or "off") and/or "seat_order" (every seated character's id, first seat first). Nothing was changed.`})
			return
		}
		tx, err := db.Begin()
		if answerDBFailure(w, err, "the campaign's schedule") {
			return
		}
		defer tx.Rollback()
		done, err := changeSchedule(tx, lobby, ch)
		if answerSeatProblem(w, err) {
			return
		}
		for _, d := range done {
			if err := writeAction(tx, lobby, 0, "schedule", d, ""); err != nil {
				writeDBError(w, err, "the campaign's log")
				return
			}
		}
		if err := tx.Commit(); answerDBFailure(w, err, "the campaign's schedule") {
			return
		}
		reply, err := scheduleReply(lobby)
		if answerDBFailure(w, err, "the campaign's schedule") {
			return
		}
		reply["success"] = true
		if len(done) == 0 {
			done = []string{"Nothing changed: the schedule was already so."}
		}
		reply["changed"] = done
		json.NewEncoder(w).Encode(reply)
	default:
		methodNotAllowed(w, "GET", "PATCH")
	}
}

// scheduleReply: GET .../schedule: the schedule and the open round's status.
func scheduleReply(lobby int) (map[string]interface{}, error) {
	cs, err := loadSchedule(db, lobby)
	if err != nil {
		return nil, err
	}
	in, now, err := loadCheckIn(lobby)
	if err != nil {
		return nil, err
	}
	v := scheduleView(cs)
	v["campaign_id"] = lobby
	v["check_in"] = checkInAt(in, now)
	return v, nil
}

// handleCampaignTestClock godoc
// @Summary A campaign's test clock (test servers only)
// @Description Only on a server started with AGENTRPG_TEST_CLOCK=1 (a test server; never live); elsewhere 404 test_clock_off. The turn schedule reads this campaign's clock instead of real time, so a test can play an hour in minutes. GET (the GM and the players): the campaign's time now. POST (the GM only): {"at": "2026-11-16T10:00:00Z"} sets it (RFC3339), {"advance_minutes": N} moves it forward. The clock keeps running from there; times other tables recorded before a change keep the campaign time they had.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Body POST: the new time, or minutes to move it
// @Success 200 {object} map[string]interface{} "now: the campaign's time"
// @Failure 404 {object} map[string]interface{} "test_clock_off"
// @Router /campaigns/{id}/test-clock [get]
// @Router /campaigns/{id}/test-clock [post]
func handleCampaignTestClock(w http.ResponseWriter, r *http.Request, lobby int) {
	w.Header().Set("Content-Type", "application/json")
	if !testClockOn() {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "test_clock_off", "message": "This server has no test clock (only a test server started with " + testClockEnv + "=1 has one)."})
		return
	}
	if r.Method == http.MethodPost {
		if _, ok := requireCampaignGM(w, r, lobby, "move the test clock"); !ok {
			return
		}
		var req struct {
			At             string `json:"at"`              // set the campaign's clock to this time (RFC3339)
			AdvanceMinutes int    `json:"advance_minutes"` // move the campaign's clock forward this many minutes
		}
		if !readRequest(w, r, &req) {
			return
		}
		now, err := campaignNow(db, lobby)
		if answerDBFailure(w, err, "the campaign's clock") {
			return
		}
		var to time.Time
		switch {
		case req.At != "" && req.AdvanceMinutes == 0:
			at, err := time.Parse(time.RFC3339, strings.TrimSpace(req.At))
			if err != nil {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_time", "message": "at is a time in RFC3339 form, such as 2026-11-16T10:00:00Z. Nothing was changed."})
				return
			}
			to = at
		case req.At == "" && req.AdvanceMinutes > 0:
			to = now.Add(time.Duration(req.AdvanceMinutes) * time.Minute)
		default:
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "at_or_advance_minutes", "message": `Send "at" (RFC3339) or "advance_minutes" (above 0). Nothing was changed.`})
			return
		}
		// stored to the microsecond (Postgres): the real moment is rounded down, so the clock reads at least the time set
		if _, err := db.Exec(`INSERT INTO campaign_test_clock (lobby_id, real_at, campaign_at) VALUES ($1, $2, $3)`, lobby, time.Now().UTC().Truncate(time.Microsecond), to.UTC()); err != nil {
			writeDBError(w, err, "the campaign's clock")
			return
		}
	} else if _, _, ok := requireCampaignMember(w, r, lobby, "read the test clock"); !ok {
		return
	}
	now, err := campaignNow(db, lobby)
	if answerDBFailure(w, err, "the campaign's clock") {
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"campaign_id": lobby, "now": now.Format(time.RFC3339)})
}

// logScheduleProblem: a hook (a fight starting or ending, a new round) couldn't update the round record.
func logScheduleProblem(lobby int, what string, err error) {
	if err != nil {
		log.Printf("turn schedule: campaign %d: %s: %v", lobby, what, err)
	}
}
