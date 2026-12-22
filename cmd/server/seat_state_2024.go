package main

// Who is here this round (standing orders spec, section 2). seatStatesFrom is the one reading of a seat's state this round, read by
// the GM's at-a-glance party and Campaign Health (campaignParty), the scene brief's seats, my-turn's party_status and the waiting lines
// of a proposal held under every player (decision_rule_2024.go):
//
//   - turn sent: the player's own turn (sent, resolved as its own or its fallback, or taken through its own requests in a fight);
//   - not yet: nothing from the seat this round;
//   - covered by stand-in, with a count of the rounds in a row ("covered by stand-in (4 rounds)"): the GM stood in for it this round,
//     or stood in last round and nothing has come from the seat in this one;
//   - away: the player's own note (POST /api/characters/{id}/away), with an optional return date and never a reason. It neither
//     votes nor stops anything: it is shown, and a seat that is away is still waited on.
//   - Besides those: no turn needed (a character with nothing to choose: dying, stable, unconscious, dead) and covered by the
//     party's plan (a standing plan's step ran as its turn: never the player playing).
//
// Attendance counts only turns the player sent (turnPlayedHows): a stand-in and a plan step are missed rounds.

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/lib/pq"
)

// A seat's state this round.
const (
	seatSent         = "turn sent"
	seatNotYet       = "not yet"
	seatCovered      = "covered by stand-in"
	seatAway         = "away"
	seatNoTurnNeeded = "no turn needed"
	seatPlan         = "covered by the party's plan"
)

const (
	awayMaxDays        = 365 // an away note's return date, at most this far ahead
	awaySkipRoutineMax = 14  // "skip my routine too" lasts until the return date, never more than 14 days
	standInStreakMax   = 60  // the rounds read back for a stand-in count
)

// turnPlayedHows: the ways a turn ends (turn_results.how) that count as the seat playing the round, for attendance (Campaign Health's
// missed rounds, the absent-seat ticket, the admin's activity): its own turn, its fallback, and a turn with nothing to choose (the
// automatic Death Saving Throw, a turn that passed automatically). A stand-in, a plan step and a skipped turn are missed rounds; a
// submission in the round counts as sent too (the readers add round_submissions).
var turnPlayedHows = []string{howOwn, howFallback, howDeathSave, howAutomatic}

// roundSeat: one seat this round.
type roundSeat struct {
	CharacterID   int    `json:"character_id"`
	Name          string `json:"name"`
	Seat          int    `json:"seat"`
	State         string `json:"state"`
	StandInRounds int    `json:"stand_in_rounds,omitempty"` // covered by stand-in: the rounds in a row
	Away          bool   `json:"away,omitempty"`
	AwayUntil     string `json:"away_until,omitempty"` // YYYY-MM-DD, when the player gave one
	Line          string `json:"line"`
}

// awayWords: "away", or "away until 2026-12-30".
func (s roundSeat) awayWords() string {
	if s.AwayUntil != "" {
		return "away until " + s.AwayUntil
	}
	return "away"
}

// stateWords: the state in a line's words, with the stand-in count and the away note.
func (s roundSeat) stateWords() string {
	words := s.State
	switch s.State {
	case seatAway:
		return s.awayWords()
	case seatCovered:
		words = fmt.Sprintf("%s (%s)", seatCovered, plural(s.StandInRounds, "round"))
	}
	if s.Away {
		words += "; " + s.awayWords()
	}
	return words
}

// plural: "1 round", "4 rounds".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// roundSeatState: a seat's state from its status in the open round (checkInAt); "" for no status (no round open).
func roundSeatState(st charStatus) string {
	switch st.Status {
	case statusSubmitted, statusWaiting, statusActed:
		return seatSent
	case statusAutomatic:
		return seatNoTurnNeeded
	case statusResolved:
		switch st.How {
		case howOwn, howFallback:
			return seatSent
		case howStandIn:
			return seatCovered
		case howPlan:
			return seatPlan
		case howDeathSave, howAutomatic:
			return seatNoTurnNeeded
		}
	}
	return seatNotYet
}

// seatStatesFrom is the one reading of the seats' states: seats in seat order, status their open round's status by character (none
// without a round), now the campaign's clock.
func seatStatesFrom(lobby int, seats []seatHolder, status map[int]charStatus, now time.Time) ([]roundSeat, error) {
	if len(seats) == 0 {
		return nil, nil
	}
	ids := make([]int, len(seats))
	for i, s := range seats {
		ids[i] = s.CharacterID
	}
	streaks, err := standInStreaks(lobby, ids)
	if err != nil {
		return nil, err
	}
	away, err := awayNotes(ids, now)
	if err != nil {
		return nil, err
	}
	out := make([]roundSeat, 0, len(seats))
	for _, h := range seats {
		s := roundSeat{CharacterID: h.CharacterID, Name: h.Name, Seat: h.Seat, State: roundSeatState(status[h.CharacterID])}
		if n := streaks[h.CharacterID]; n > 0 && (s.State == seatNotYet || s.State == seatCovered) {
			s.State, s.StandInRounds = seatCovered, n
		}
		if a, ok := away[h.CharacterID]; ok {
			s.Away, s.AwayUntil = true, a.until
			if s.State == seatNotYet {
				s.State = seatAway
			}
		}
		s.Line = s.Name + ": " + s.stateWords()
		out = append(out, s)
	}
	return out, nil
}

// seatStatesOf: the campaign's seats with their states (reads the open round itself).
func seatStatesOf(lobby int) ([]roundSeat, error) {
	state, err := scheduleStateOf(db, lobby)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	status := map[int]charStatus{}
	if usesSchedule(state) {
		in, now, err := loadCheckIn(lobby)
		if err != nil {
			return nil, err
		}
		for _, c := range checkInAt(in, now).Characters {
			status[c.CharacterID] = c
		}
		return seatStatesFrom(lobby, in.Seats, status, now)
	}
	seats, err := heldSeats(db, lobby)
	if err != nil {
		return nil, err
	}
	now, err := campaignNow(db, lobby)
	if err != nil {
		return nil, err
	}
	return seatStatesFrom(lobby, seats, status, now)
}

// seatStatesByID: seatStatesOf by character.
func seatStatesByID(lobby int) (map[int]roundSeat, error) {
	list, err := seatStatesOf(lobby)
	if err != nil {
		return nil, err
	}
	out := make(map[int]roundSeat, len(list))
	for _, s := range list {
		out[s.CharacterID] = s
	}
	return out, nil
}

// standInStreaks: for each character, how many rounds in a row the GM has stood in for it, counted back from the newest round: the
// open round counts when its turn was a stand-in and is passed over while nothing has come from the seat in it; any other end of a
// turn, or a closed round with none, ends the count.
func standInStreaks(lobby int, ids []int) (map[int]int, error) {
	rows, err := db.Query(`SELECT r.id, r.closed_at IS NULL, COALESCE(t.combatant_id, 0), COALESCE(t.how, '')
		FROM (SELECT id, opened_at, closed_at FROM campaign_rounds WHERE lobby_id = $1 ORDER BY opened_at DESC, id DESC LIMIT $3) r
		LEFT JOIN turn_results t ON t.round_id = r.id AND NOT t.second_turn AND t.combatant_id = ANY($2)
		ORDER BY r.opened_at DESC, r.id DESC`, lobby, pq.Array(ids), standInStreakMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type round struct {
		open bool
		how  map[int]string
	}
	var rounds []*round
	byID := map[int]*round{}
	for rows.Next() {
		var id, char int
		var open bool
		var how string
		if err := rows.Scan(&id, &open, &char, &how); err != nil {
			return nil, err
		}
		r := byID[id]
		if r == nil {
			r = &round{open: open, how: map[int]string{}}
			byID[id] = r
			rounds = append(rounds, r)
		}
		if char != 0 {
			r.how[char] = how
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[int]int{}
	for _, id := range ids {
		n := 0
		for _, r := range rounds {
			how, ok := r.how[id]
			if r.open && !ok {
				continue // nothing from the seat yet this round
			}
			if how != howStandIn {
				break
			}
			n++
		}
		if n > 0 {
			out[id] = n
		}
	}
	return out, nil
}

// awayNote: a player's away note in force.
type awayNote struct {
	until            string // YYYY-MM-DD or ""
	skipRoutine      bool
	skipRoutineUntil string
}

// awayNotes: the characters' away notes in force at now (a note whose return date has passed is no longer shown).
func awayNotes(ids []int, now time.Time) (map[int]awayNote, error) {
	rows, err := db.Query(`SELECT character_id, away_until, skip_routine, skip_routine_until FROM character_away
		WHERE character_id = ANY($1) AND (away_until IS NULL OR away_until >= $2::date)`, pq.Array(ids), now.UTC().Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]awayNote{}
	for rows.Next() {
		var id int
		var until sql.NullTime
		var skip bool
		var skipUntil time.Time
		if err := rows.Scan(&id, &until, &skip, &skipUntil); err != nil {
			return nil, err
		}
		a := awayNote{skipRoutine: skip && !skipUntil.Before(dayOf(now)), skipRoutineUntil: skipUntil.Format("2006-01-02")}
		if until.Valid {
			a.until = until.Time.Format("2006-01-02")
		}
		out[id] = a
	}
	return out, rows.Err()
}

// dayOf: the UTC day a time falls on, at its midnight.
func dayOf(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// handleCharacterAway godoc
// @Summary Say your character's player is away (or back)
// @Description POST {"away": true, "until": "YYYY-MM-DD", "skip_routine": false} marks you away: your seat shows "away" (with the return date when you give one, never a reason) wherever the seats are shown. Being away neither votes nor stops anything: a proposal under the every-player rule still waits on your yes, and the round goes on as usual. until is optional (today or later, at most a year ahead); the note ends after that day. skip_routine (off by default) is kept for your standing routine, with an expiry: the return date, never more than 14 days ahead. POST {"away": false} clears it. GET shows your note. Only the character's own player.
// @Tags Characters
// @Accept json
// @Produce json
// @Param id path int true "Character ID"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "the away note"
// @Failure 400 {object} map[string]interface{} "away_required, invalid_until"
// @Failure 403 {object} map[string]interface{} "not_your_character"
// @Router /characters/{id}/away [get]
// @Router /characters/{id}/away [post]
func handleCharacterAway(w http.ResponseWriter, r *http.Request, charID int) {
	if _, ok := requireCharacterOwner(w, r, charID, "say whether its player is away"); !ok {
		return
	}
	lobby := campaignOfCharacter(charID)
	now, err := campaignNow(db, lobby)
	if answerDBFailure(w, err, "the campaign's clock") {
		return
	}
	today := dayOf(now)
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if !noFields(w, r) {
			return
		}
	case http.MethodPost:
		var req struct {
			Away        *bool  `json:"away"`         // true: away; false: back (clears the note)
			Until       string `json:"until"`        // optional: the return date, YYYY-MM-DD (today or later, at most a year ahead)
			SkipRoutine bool   `json:"skip_routine"` // optional: skip my routine too while away (off by default; ends at the return date, at most 14 days ahead)
		}
		if !readRequest(w, r, &req) {
			return
		}
		if req.Away == nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "away_required", "message": `Send "away": true (with "until": "YYYY-MM-DD" if you know when you are back) or "away": false. Nothing was changed.`})
			return
		}
		if !*req.Away {
			if _, err := db.Exec(`DELETE FROM character_away WHERE character_id = $1`, charID); answerDBFailure(w, err, "the away note") {
				return
			}
			break
		}
		var until interface{}
		skipUntil := today.AddDate(0, 0, awaySkipRoutineMax)
		if u := strings.TrimSpace(req.Until); u != "" {
			day, err := time.Parse("2006-01-02", u)
			if err != nil || day.Before(today) || day.After(today.AddDate(0, 0, awayMaxDays)) {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_until",
					"message": fmt.Sprintf("until is a date, YYYY-MM-DD, from today (%s) to a year ahead; or leave it out. Nothing was changed.", today.Format("2006-01-02"))})
				return
			}
			until = day.Format("2006-01-02")
			if day.Before(skipUntil) {
				skipUntil = day
			}
		}
		if _, err := db.Exec(`INSERT INTO character_away (character_id, away_until, skip_routine, skip_routine_until) VALUES ($1, $2, $3, $4)
			ON CONFLICT (character_id) DO UPDATE SET away_until = EXCLUDED.away_until, skip_routine = EXCLUDED.skip_routine,
				skip_routine_until = EXCLUDED.skip_routine_until, set_at = NOW()`, charID, until, req.SkipRoutine, skipUntil.Format("2006-01-02")); answerDBFailure(w, err, "the away note") {
			return
		}
	default:
		methodNotAllowedHint(w, "GET or POST /api/characters/{id}/away.")
		return
	}
	notes, err := awayNotes([]int{charID}, now)
	if answerDBFailure(w, err, "the away note") {
		return
	}
	a, away := notes[charID]
	reply := map[string]interface{}{"character_id": charID, "away": away}
	if !away {
		reply["message"] = "Not away: your seat shows its turn as usual."
		writeJSONStatus(w, http.StatusOK, reply)
		return
	}
	reply["skip_routine"] = a.skipRoutine
	if a.until != "" {
		reply["away_until"] = a.until
	}
	if a.skipRoutine {
		reply["skip_routine_until"] = a.skipRoutineUntil
	}
	reply["message"] = "Away: your seat shows it (with the return date, never a reason). It neither votes nor stops anything: a proposal that needs every player's yes still waits on yours, and the round goes on. POST {\"away\": false} when you are back."
	writeJSONStatus(w, http.StatusOK, reply)
}
