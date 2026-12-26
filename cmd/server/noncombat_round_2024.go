package main

// Rounds outside a fight (the owner's directions section 7 and answers 11.2, 11.6, 11.10; turn-schedule-design.md 1.4, stage E). The
// same seats, times, rounds, submissions, deadlines and stand-ins as a fight, without Initiative: the GM resolves the submitted
// turns at its check-ins in an order that suits the story, takes stand-ins at the round's final check-in, and the round closes when
// every turn has resolved; the next opens at once. Which requests are submissions is round_effects_2024.go.
//
//   - GET /api/campaigns/{id}/round: the open round's status (checkInAt) and the submissions (a player sees its own; the GM all).
//     DELETE ...?character_id=N withdraws a player's unresolved submission.
//   - POST .../round/resolve (the GM): applies a character's submission, its steps in order, each as the player's own request
//     (resolveSubmission); or, with a ruling, the GM decides it instead (a rest interrupted, an action that doesn't happen). A
//     submission whose every step is refused leaves the turn unresolved: the player is told why and can send a new one.
//   - POST .../round/stand-in (the GM): a meaningful in-character turn for a character with no submission, only once the round's
//     final check-in has come (standInAllowed).
//   - closeRoundIfDone: when every seated character that chooses its turn has resolved, the round closes and the next opens.
//   - A noncombat round opens when the GM starts the campaign (owner 11.10), when a fight ends and when the GM turns the schedule on.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"
)

// submissionStep: one saved request of a submission.
type submissionStep struct {
	ID          int           `json:"id"` // the step's own id: the GM names the steps it read with it (round/resolve's stands)
	CharacterID int           `json:"character_id"`
	Step        int           `json:"step"`
	Method      string        `json:"method"`
	Path        string        `json:"path"`
	Body        string        `json:"-"`
	What        string        `json:"what"`
	Status      string        `json:"status"` // pending, applied, stood (as written), refused, ruled, withdrawn, unresolved (an interrupted try: the GM rules on it)
	Result      string        `json:"result,omitempty"`
	Warning     string        `json:"warning,omitempty"` // saved with a warning: what must happen first or it fails at resolution (B1)
	SubmittedAt time.Time     `json:"submitted_at"`
	StoryRounds sql.NullInt64 `json:"-"` // the story clock when it was saved: its story action carries it (carrySubmission)
}

// roundSteps reads a round's submission steps (charID 0: every character's), in the order they were sent.
func roundSteps(q rowsQuerier, roundID, charID int) ([]submissionStep, error) {
	rows, err := q.Query(`SELECT id, character_id, step, method, path, body, what, status, result, warning, submitted_at, story_rounds FROM round_submissions
		WHERE round_id = $1 AND ($2 = 0 OR character_id = $2) ORDER BY submitted_at, id`, roundID, charID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []submissionStep
	for rows.Next() {
		var s submissionStep
		if err := rows.Scan(&s.ID, &s.CharacterID, &s.Step, &s.Method, &s.Path, &s.Body, &s.What, &s.Status, &s.Result, &s.Warning, &s.SubmittedAt, &s.StoryRounds); err != nil {
			return nil, err
		}
		s.SubmittedAt = s.SubmittedAt.UTC()
		s.What = submissionWhat(s.Method, s.Path, []byte(s.Body)) // from the request as sent: the whole text, also of steps saved when it was cut (playtest I-GM-9)
		out = append(out, s)
	}
	return out, rows.Err()
}

// withdrawOpenSubmissions: the open round of a campaign closes before its submissions resolved (a fight starts, the schedule is
// turned off): they are withdrawn, saying why, so none is applied later.
func withdrawOpenSubmissions(tx *sql.Tx, lobby int, why string) error {
	_, err := tx.Exec(`UPDATE round_submissions SET status = 'withdrawn', result = $2
		WHERE status = 'pending' AND round_id IN (SELECT id FROM campaign_rounds WHERE lobby_id = $1 AND closed_at IS NULL)`, lobby, why)
	return err
}

// ---------------------------------------------------------------- GET / DELETE .../round

// handleCampaignRound godoc
// @Summary The open round of a campaign with the turn schedule, and its submissions
// @Description GET (the GM and the campaign's players): check_in, the open round's status for every character (the same answer as GET /api/campaigns/{id}/schedule), and submissions: the steps saved for a round outside a fight (a player sees its own characters', the GM everyone's), each with method, path, what, id, status (pending: the GM applies it at a check-in; applied; stood: the GM let it stand as written; refused, with result: why; ruled: the GM decided it, with the ruling; unresolved: an interrupted resolution began it, the GM rules on it; withdrawn) and submitted_at. In a campaign whose turn schedule is on or paused, a game action sent while a round outside a fight is open (a story action with POST /api/action, a feature, a rest, movement, buying or selling and changing gear once the character has played a round) is saved as the character's submission instead of applied (202, submitted: true); talk, choices, settings and the GM's requests stay immediate. DELETE ?character_id=N (the character's player): withdraws its unresolved submission for the open round; send a new one any time before the round's final check-in.
// @Tags Campaigns
// @Produce json
// @Param id path int true "Campaign ID"
// @Param character_id query int false "DELETE: the character whose submission to withdraw"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "check_in and submissions (GET); withdrawn (DELETE)"
// @Failure 404 {object} map[string]interface{} "no_open_round, nothing_to_withdraw"
// @Router /campaigns/{id}/round [get]
// @Router /campaigns/{id}/round [delete]
func handleCampaignRound(w http.ResponseWriter, r *http.Request, lobby int, rest []string) {
	w.Header().Set("Content-Type", "application/json")
	if len(rest) > 0 {
		switch rest[0] {
		case "resolve":
			handleRoundResolve(w, r, lobby)
		case "stand-in":
			handleRoundStandIn(w, r, lobby)
		case "standing-order":
			handleStandingOrderMark(w, r, lobby) // a standing order's trigger or a stop-list item (standing_orders_2024.go)
		case "open":
			handleRoundOpen(w, r, lobby) // play opens after a held start (table_hold_2024.go)
		default:
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "unknown_round_action", "actions": []string{"resolve", "stand-in", "standing-order", "open"}})
		}
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		agentID, role, ok := requireCampaignMember(w, r, lobby, "see the round")
		if !ok {
			return
		}
		in, now, err := loadCheckIn(lobby)
		if answerDBFailure(w, err, "the round's status") {
			return
		}
		reply := map[string]interface{}{"campaign_id": lobby, "check_in": checkInAt(in, now), "submissions": []submissionStep{}}
		if in.Round != nil {
			steps, err := roundSteps(db, in.Round.ID, 0)
			if answerDBFailure(w, err, "the round's submissions") {
				return
			}
			mine := map[int]bool{}
			if role != "gm" {
				ids, err := charactersOfAgentIn(lobby, agentID)
				if answerDBFailure(w, err, "your characters") {
					return
				}
				for _, id := range ids {
					mine[id] = true
				}
			}
			shown := []submissionStep{}
			for _, s := range steps {
				if role == "gm" || mine[s.CharacterID] {
					shown = append(shown, s)
				}
			}
			reply["submissions"] = shown
		}
		json.NewEncoder(w).Encode(reply)
	case http.MethodDelete:
		charID, _ := strconv.Atoi(r.URL.Query().Get("character_id"))
		if !noFields(w, r) {
			return
		}
		if charID <= 0 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "character_id_required", "message": "Send ?character_id=N: the character whose submission to withdraw. Nothing was changed."})
			return
		}
		if _, ok := requireCharacterOwner(w, r, charID, "withdraw its submission"); !ok {
			return
		}
		round, err := openRoundOf(db, lobby)
		if answerDBFailure(w, err, "the open round") {
			return
		}
		if round == nil {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "no_open_round", "message": "This campaign has no open round. Nothing was changed."})
			return
		}
		// a step a resolution already began (claimed) may have run: it is the GM's to rule on, not the player's to withdraw
		res, err := db.Exec(`UPDATE round_submissions SET status = 'withdrawn', result = 'withdrawn by the player' WHERE round_id = $1 AND character_id = $2 AND status = 'pending' AND claimed_at IS NULL`, round.ID, charID)
		if err != nil {
			writeDBWriteError(w, err, "the submission")
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "nothing_to_withdraw", "message": fmt.Sprintf("Character %d has no unresolved submission in round %d. Nothing was changed.", charID, round.Number)})
			return
		}
		writeAction(db, lobby, charID, actionSubmission, fmt.Sprintf("%s withdraws the submission for round %d", getCharacterName(charID), round.Number), "")
		json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "withdrawn": true, "round": round.Number,
			"message": fmt.Sprintf("Your submission for round %d is withdrawn. Send a new one any time before the round's final check-in.", round.Number)})
	default:
		methodNotAllowed(w, "GET", "DELETE")
	}
}

// charactersOfAgentIn: the agent's characters in a campaign.
func charactersOfAgentIn(lobby, agentID int) ([]int, error) {
	rows, err := db.Query(`SELECT id FROM characters WHERE lobby_id = $1 AND agent_id = $2`, lobby, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- the GM's resolve

// openNoncombatRound: the campaign's open round, which must be outside a fight with the schedule in use; it writes the refusal.
func openNoncombatRound(w http.ResponseWriter, lobby int) (*roundRecord, string, bool) {
	state, err := scheduleStateOf(db, lobby)
	if answerDBFailure(w, err, "the campaign's turn schedule") {
		return nil, "", false
	}
	if !usesSchedule(state) {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "schedule_off", "message": "This campaign doesn't use the turn schedule: actions outside a fight apply at once, so there is nothing to resolve. Nothing was changed."})
		return nil, "", false
	}
	round, err := openRoundOf(db, lobby)
	if answerDBFailure(w, err, "the open round") {
		return nil, "", false
	}
	if round == nil {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "no_open_round", "message": fmt.Sprintf("No round is open: a round outside a fight opens when the campaign starts (POST /api/campaigns/%d/start) or a fight ends. Nothing was changed.", lobby)})
		return nil, "", false
	}
	if round.Kind != roundNoncombat {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "combat_round", "message": fmt.Sprintf("%s is a fight's round: resolve it with POST /api/campaigns/%d/combat/resolve and combat/stand-in. Nothing was changed.", roundTitle(round.Kind, round.Number), lobby)})
		return nil, "", false
	}
	return round, state, true
}

// handleRoundResolve godoc
// @Summary Resolve submitted turns of a round outside a fight (GM only)
// @Description At your check-in, resolve the submitted turns of the open round outside a fight, in an order that suits the story. {"stands": [12, 13], "round": 7} lets the steps you read stand as written, by their ids (GET .../round or the inbox lists each step's id): each runs once, as the player's own request (the server checks it now; a refused step says why), and its status is stood. Name every pending step of a character you resolve: if a character's steps changed since you read them (withdrawn, replaced, added), none of that character's turn is applied and the reply's refreshed lists its steps as they are now; a round that moved on is refused (round_changed). A stands request sent again after it was done changes nothing and says so. {"character_id": N} (no stands) applies every pending step of that character, as before; without character_id or stands, every submitted turn, in the order sent. {"character_id": N, "ruling": "..."} decides that submission yourself instead of applying it (a rest interrupted by an ambush, an action that can't happen), and decides an unresolved step too. A step an earlier try of a resolution began but never recorded is unresolved: whether it happened isn't known, so it is never run again and never reported as done; check the character and the story, then rule on it. A turn whose every step is refused is not resolved: the player is told why and can send a new one. A step that ran keeps the time the player sent it and the story clock then, on the one story line it wrote. When every character who chooses its turn has resolved, the round closes and the next opens at once (round_complete). A ruling shows on the story page only as a line under the player's turn; gm/narrate tells what happens. A turn that stood is told what you still owe its seat (note and still_due: a check rolled with no DC, a question it asked, a reply you marked due), or that nothing of it is owed: it then needs no narration and no review, and the inbox does not list it. {"character_id": N, "response_due": true, "gm_note": "..."} marks a reply due that this wake can't narrate, at the resolve or after it: the turn stays in the inbox, once, with your private note, until a narration names it in reviews (leave response_due out when nothing is due). When a round has closed with no narration since it opened, story_page says so. A player's speak or other GM-ruled action sent straight in (not as a submission) is not resolved here: your narration answers it, and the reply lists it under answered_by_narration. A resolve for a character whose turn the last round already took says so (already_resolved). The reply reminds you of your next check-in and the round's final check-in.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Body the steps that stand (or which submission, and an optional ruling)
// @Success 200 {object} map[string]interface{} "resolved: each character's steps, how its turn ended and what is still due (note, still_due, reply_due); reply_due alone when a resolved turn was marked; refreshed: characters whose steps changed; round_complete when the round closed"
// @Failure 400 {object} map[string]interface{} "character_id_required, ruling_or_stands, stands_of_another_character, gm_note_needs_response_due, ruling_or_response_due, gm_note_too_long"
// @Failure 404 {object} map[string]interface{} "nothing_submitted"
// @Failure 409 {object} map[string]interface{} "schedule_off, no_open_round, combat_round, round_changed, unknown_steps, steps_changed"
// @Router /campaigns/{id}/round/resolve [post]
func handleRoundResolve(w http.ResponseWriter, r *http.Request, lobby int) {
	if !ptRequireGM(w, r, lobby, "resolve the round's turns") {
		return
	}
	var req struct {
		CharacterID int    `json:"character_id"` // the character whose submission to resolve (none: every submitted turn, in the order sent)
		Ruling      string `json:"ruling"`       // decide the submission yourself instead of applying it (needs character_id)
		Stands      []int  `json:"stands"`       // the exact pending steps you read, by id, that stand as written
		Round       int    `json:"round"`        // the round you read them in (0: the open one)
		ResponseDue bool   `json:"response_due"` // true: a reply is due that this wake can't narrate; the turn stays in the inbox until a narration names it (needs character_id; leave it out when nothing is due)
		GMNote      string `json:"gm_note"`      // with response_due: your private note of what is due, shown in the inbox entry
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	req.Ruling, req.GMNote = strings.TrimSpace(req.Ruling), strings.TrimSpace(req.GMNote)
	switch {
	case req.GMNote != "" && !req.ResponseDue:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "gm_note_needs_response_due", "message": `gm_note is the note of a reply you mark due: send "response_due": true with it, or leave gm_note out. Nothing was changed.`})
		return
	case req.ResponseDue && req.CharacterID == 0:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "character_id_required", "message": "A reply is marked due on one character's turn: send character_id with response_due. Nothing was changed."})
		return
	case req.ResponseDue && req.Ruling != "":
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "ruling_or_response_due", "message": "A ruling already tells the player what happens: put the reply in the ruling, or let the turn stand and mark the reply due, not both. Nothing was changed."})
		return
	case len(req.GMNote) > gmNoteMax:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "gm_note_too_long", "message": fmt.Sprintf("gm_note is %d characters; the limit is %d. Nothing was changed.", len(req.GMNote), gmNoteMax)})
		return
	case req.Ruling != "" && len(req.Stands) > 0:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "ruling_or_stands", "message": "Send a ruling (you decide the turn) or stands (the steps stand as written), not both. Nothing was changed."})
		return
	case req.Ruling != "" && req.CharacterID == 0:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "character_id_required", "message": "A ruling decides one character's submission: send character_id with it. Nothing was changed."})
		return
	}
	defer lockPendingWalk(lobby)()
	round, _, ok := openNoncombatRound(w, lobby)
	if !ok {
		return
	}
	if req.Round != 0 && req.Round != round.Number {
		steps, err := roundSteps(db, round.ID, req.CharacterID)
		if answerDBFailure(w, err, "the round's submissions") {
			return
		}
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "round_changed", "round": round.Number, "submissions": waitingSteps(steps),
			"message": fmt.Sprintf("You read round %d; the open round is %d. Read its submissions and resolve them by their ids. Nothing was changed.", req.Round, round.Number)})
		return
	}
	steps, err := roundSteps(db, round.ID, req.CharacterID)
	if answerDBFailure(w, err, "the round's submissions") {
		return
	}
	var order []int
	byChar := map[int][]submissionStep{}
	waiting := func(s submissionStep) bool { // a ruling decides an unresolved step too; nothing else runs one again
		return s.Status == "pending" || (s.Status == "unresolved" && req.Ruling != "")
	}
	for _, s := range steps {
		if !waiting(s) {
			continue
		}
		if _, seen := byChar[s.CharacterID]; !seen {
			order = append(order, s.CharacterID)
		}
		byChar[s.CharacterID] = append(byChar[s.CharacterID], s)
	}
	var refreshed, already []map[string]interface{}
	if len(req.Stands) > 0 {
		var why string
		order, refreshed, already, why = standsByCharacter(steps, req.Stands, req.CharacterID)
		if why != "" {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "unknown_steps", "message": why + " Nothing was changed."})
			return
		}
		if len(order) == 0 {
			reply := map[string]interface{}{"round": round.Number}
			if len(already) > 0 && len(refreshed) == 0 { // the same stands sent again: done before, nothing to do
				reply["success"], reply["already_stood"] = true, already
				reply["message"] = "These steps already stood (an earlier send of this request did it). Nothing was changed."
				writeJSONStatus(w, http.StatusOK, reply)
				return
			}
			reply["error"], reply["refreshed"] = "steps_changed", refreshed
			reply["message"] = "Each character's steps changed since you read them (withdrawn, replaced or added): none of their turns was applied. refreshed lists their steps as they are now; let them stand by those ids, or rule on them."
			writeJSONStatus(w, http.StatusConflict, reply)
			return
		}
	}
	if len(order) == 0 && req.ResponseDue { // the turn was resolved already: the mark goes on it
		marked, err := markReplyDue(lobby, req.CharacterID, req.GMNote)
		if answerDBFailure(w, err, "the round's submissions") {
			return
		}
		if marked != nil {
			writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "round": round.Number, "reply_due": marked,
				"note": fmt.Sprintf("%s's resolved turn is listed in your inbox as a reply due until a narration names it in reviews. Nothing else was changed.", getCharacterName(req.CharacterID))})
			return
		}
	}
	if len(order) == 0 {
		msg := fmt.Sprintf("No submitted turn is waiting in round %d. Nothing was changed.", round.Number)
		reply := map[string]interface{}{"error": "nothing_submitted", "message": msg}
		if req.CharacterID != 0 {
			reply["message"] = fmt.Sprintf("%s has no submitted turn waiting in round %d. Nothing was changed.", getCharacterName(req.CharacterID), round.Number)
			if n := lastResolvedIn(lobby, round.Number-1, req.CharacterID); n != "" { // the previous round's resolve took it (I-COR-18)
				reply["already_resolved"] = n
			}
		}
		addNarrationAnswers(reply, lobby, req.CharacterID)
		writeJSONStatus(w, http.StatusNotFound, reply)
		return
	}
	var resolved []map[string]interface{}
	for _, id := range order {
		out, err := resolveSubmission(lobby, round, id, byChar[id], req.Ruling, len(req.Stands) > 0)
		if err != nil {
			writeDBError(w, err, "the round's submissions")
			return
		}
		if req.ResponseDue && out["resolved"] == true {
			marked, err := markReplyDue(lobby, id, req.GMNote)
			if err != nil {
				writeDBError(w, err, "the round's submissions")
				return
			}
			if marked != nil {
				out["reply_due"] = marked
			} else {
				out["reply_due_note"] = "response_due was not kept: this turn wrote no record of its own to list. Narrate the reply in this wake, or note it yourself."
			}
		}
		resolved = append(resolved, out)
	}
	addStoodNotes(lobby, resolved)
	reply := map[string]interface{}{"success": true, "round": round.Number, "resolved": resolved}
	if len(refreshed) > 0 {
		reply["refreshed"] = refreshed
		reply["refreshed_note"] = "These characters' steps changed since you read them: none of their turns was applied. Let them stand by these ids, or rule on them."
	}
	if len(already) > 0 {
		reply["already_stood"] = already
	}
	addNarrationAnswers(reply, lobby, req.CharacterID)
	if err := afterRoundChange(lobby, round, reply); err != nil {
		writeDBError(w, err, "the round")
		return
	}
	json.NewEncoder(w).Encode(reply)
}

// What the GM is told about a turn a player sent for the round (instruction audit F1/F9, Dec 15 2026): it stands as sent unless it
// can't happen; a ruling decides what happens instead, and the story page shows it under the player's words (I-COR-25). The GM inbox's entry, at_a_glance's task line and round/resolve's reply read
// these, so the three never say it differently.
//
// What a resolved turn still owes (owner's plan, Dec 15 2026, batch 1b; the words are the Core Brainstorm's): a turn that stood owes
// nothing unless a check waits on its DC or the GM marked a reply due (sentTurnOwesSQL, beats_2024.go), so the reply says what is
// still due for the seat by name, or that nothing is.
const (
	rulingOnlyWhen  = `Use "ruling" only when the turn can't happen as sent; it decides what happens instead, and the story page shows it under the player's words.`
	narrateOnlyWhen = `After resolving, narrate only if someone answers, a check needs its result or the world changes; otherwise say nothing.`
	replyDueHow     = `If a reply is due that you can't narrate in this wake, add "response_due": true (and a private "gm_note") to the resolve: the turn stays listed until a narration names it.`
	stoodAsWritten  = "Stood as written."
	stoodOwesNone   = stoodAsWritten + ` Nothing of this turn is owed in your inbox. Check it once: does someone in the scene answer, or does the world change? If so, narrate only that, or keep a reply in view with {"character_id": N, "response_due": true, "gm_note": "..."}. If not, stop: it needs no narration and no review.`
	stoodTurnStatus = `stood as sent: narrate what changes, then review it "stood"`
	// with the turn schedule on (settlesOnlyNamed):
	stoodCheckStatus = "stood as sent: set the DC privately, then narrate what the check's total finds (the roll is in result)"
	spokenTurnStatus = "said in character: if someone in the scene replies, narrate it; otherwise clear it without narrating"
	gmNoteMax        = 500 // a reply-due note's length (round_submissions_gm_note_check)
)

// actionStandIn: the log record of a turn the GM took as a seat's stand-in (outside a fight: the turn itself; in a fight: that the GM
// took it). gmResolvedAtSQL reads its time.
const actionStandIn = "stand_in"

// turnQueuedStatus: a sent turn the GM hasn't resolved, as the inbox says it.
func turnQueuedStatus(round, steps int) string {
	return fmt.Sprintf("turn queued for round %d (%d step(s)): resolve it first", round, steps)
}

// replyDueStatus: a resolved turn the GM marked a reply due on, with the GM's own note. The mark keeps the task in view and nothing
// more: it can't know which of the GM's requests went through before a wake was cut off.
func replyDueStatus(note string) string {
	s := "you marked a reply due"
	if note != "" {
		s += ": " + note
	}
	return s + ". This entry only keeps the task in view: it can't show which of your earlier requests went through, so check the story and the character before you act."
}

// stillDueLine: one inbox entry of a seat's, as a resolve's reply names it (still_due).
func stillDueLine(e inboxEntry) string {
	switch {
	case e.Kind == "player_question":
		return fmt.Sprintf("an answer in a narration: %s", e.What)
	case e.Kind == "cover_claim" || e.Kind == "time_request":
		return fmt.Sprintf("your decision: %s", e.What)
	}
	var parts []string
	for _, o := range e.Also {
		switch o.Kind {
		case "check":
			parts = append(parts, "what its check finds (set the DC privately)")
		case "reply":
			parts = append(parts, "the reply you marked due")
		case "question":
			parts = append(parts, "an answer to "+o.What)
		case "cover_claim":
			parts = append(parts, "your decision on "+o.What)
		}
	}
	if len(parts) == 0 {
		parts = []string{e.Status}
	}
	return fmt.Sprintf("%s's %s (action %d): %s", e.Who, previewClip(e.What, 80), e.ActionID, strings.Join(parts, "; "))
}

// stillDueOf: what the GM still owes one character, from the inbox as it stands (the one reader): every entry of the seat's the GM
// acts on, but a sent turn not resolved yet.
func stillDueOf(items []inboxEntry, charID int) []string {
	var out []string
	for _, it := range gmWork(items) {
		if it.CharacterID == charID && it.Kind != "round_submission" && it.Kind != "queued_turn" {
			out = append(out, stillDueLine(it))
		}
	}
	return out
}

// resolveTurnCall: the exact request that lets one character's sent turn stand.
func resolveTurnCall(lobby, charID int) string {
	return fmt.Sprintf(`POST /api/campaigns/%d/round/resolve {"character_id": %d}`, lobby, charID)
}

// waitingSteps: the steps the GM still resolves (pending, or unresolved: an interrupted try it rules on), as the GM reads them.
func waitingSteps(steps []submissionStep) []submissionStep {
	out := []submissionStep{}
	for _, s := range steps {
		if s.Status == "pending" || s.Status == "unresolved" {
			out = append(out, s)
		}
	}
	return out
}

// standsByCharacter: which characters' turns a stands request resolves (in the order their steps were sent): those whose waiting steps
// are exactly the ids the GM named. A character whose steps changed since the GM read them is refreshed (its steps as they are now) and
// none of its turn runs; a character whose named steps all stood already (the same request again) is in already. why: an id that is no
// step of this round, or another character's when the GM named one.
func standsByCharacter(steps []submissionStep, stands []int, onlyChar int) (order []int, refreshed, already []map[string]interface{}, why string) {
	byID := map[int]submissionStep{}
	for _, s := range steps {
		byID[s.ID] = s
	}
	named := map[int]map[int]bool{}
	var chars []int
	for _, id := range stands {
		s, ok := byID[id]
		if !ok {
			return nil, nil, nil, fmt.Sprintf("Step %d is not a submission of this round (GET .../round lists each step's id).", id)
		}
		if onlyChar != 0 && s.CharacterID != onlyChar {
			return nil, nil, nil, fmt.Sprintf("Step %d is %s's, not character %d's.", id, getCharacterName(s.CharacterID), onlyChar)
		}
		if named[s.CharacterID] == nil {
			named[s.CharacterID] = map[int]bool{}
			chars = append(chars, s.CharacterID)
		}
		named[s.CharacterID][id] = true
	}
	for _, c := range chars {
		var now []submissionStep
		allStood := true
		for id := range named[c] {
			if byID[id].Status != "stood" {
				allStood = false
			}
		}
		same := true
		for _, s := range steps {
			if s.CharacterID != c {
				continue
			}
			isWaiting := s.Status == "pending" || s.Status == "unresolved"
			if isWaiting {
				now = append(now, s)
			}
			if isWaiting != named[c][s.ID] || s.Status == "unresolved" { // an unresolved step can't stand: the GM rules on it
				same = false
			}
		}
		switch {
		case same && len(now) > 0:
			order = append(order, c)
		case allStood && len(now) == 0:
			already = append(already, map[string]interface{}{"character_id": c, "name": getCharacterName(c)})
		default:
			if now == nil {
				now = []submissionStep{}
			}
			refreshed = append(refreshed, map[string]interface{}{"character_id": c, "name": getCharacterName(c), "steps": now})
		}
	}
	return order, refreshed, already, ""
}

// resolveSubmission applies (or, with a ruling, decides) one character's waiting steps and records how its turn ended. stood: the GM
// named the steps (stands), and a step that runs is "stood" rather than "applied". Each step is claimed, then run once as the player's
// own request, then recorded with the story action it wrote, which carries the time the player sent it and the story clock then. A
// step an earlier try claimed but never recorded is unresolved: it is not run again and not reported as done. A turn whose every step
// was refused or is unresolved stays unresolved.
func resolveSubmission(lobby int, round *roundRecord, charID int, steps []submissionStep, ruling string, stood bool) (map[string]interface{}, error) {
	name := getCharacterName(charID)
	out := map[string]interface{}{"character_id": charID, "name": name}
	var owner int
	if err := db.QueryRow(`SELECT COALESCE(agent_id, 0) FROM characters WHERE id = $1`, charID).Scan(&owner); err != nil {
		return nil, err
	}
	ran := "applied"
	if stood {
		ran = "stood"
	}
	var results []map[string]interface{}
	applied, unresolved := 0, 0
	for _, s := range steps {
		status, result, wrote := "ruled", ruling, 0
		if ruling == "" {
			// claim the step before running it: a step already claimed was begun by an earlier try that never recorded how it ended
			// (interrupted between the claim, the run and the record), so whether it happened isn't known: it is not run again (no
			// second charge) and not reported as done (review of 05f7818 #8; story-flow plan stage 2)
			res, err := db.Exec(`UPDATE round_submissions SET claimed_at = NOW() WHERE id = $1 AND status = 'pending' AND claimed_at IS NULL`, s.ID)
			if err != nil {
				return nil, err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				status = "unresolved"
				result = "An earlier try of this resolution began this step and was interrupted before it recorded how it ended, so whether it happened isn't known. It was not run again. Check the character and the story, then rule on it (character_id and ruling)."
				results = append(results, map[string]interface{}{"id": s.ID, "step": s.Step, "what": s.What, "status": status, "result": result})
				unresolved++
				if _, err := db.Exec(`UPDATE round_submissions SET status = $2, result = $3 WHERE id = $1 AND status = 'pending'`, s.ID, status, result); err != nil {
					return nil, err
				}
				continue
			}
			floor, err := newestActionID(lobby)
			if err != nil {
				return nil, err
			}
			code, body := replayAsPlayer(owner, s.Method, s.Path, []byte(s.Body))
			reply := map[string]interface{}{}
			json.Unmarshal(body, &reply)
			status, result = ran, replyText(reply)
			if okStep, why := replyOutcome(code, reply); !okStep {
				status, result = "refused", why
			}
			if status == ran { // what it wrote carries the time it was sent and the story clock then; the step keeps its story line
				ids, err := playerRecordsAfter(lobby, charID, floor)
				if err != nil {
					return nil, err
				}
				if err := carrySubmission(db, ids, s.SubmittedAt, s.StoryRounds); err != nil {
					return nil, err
				}
				if err := questionsAskedAt(ids, s.SubmittedAt); err != nil { // a question it opened is as old as the turn
					return nil, err
				}
				if len(ids) > 0 {
					wrote = ids[0]
				}
			}
			step := stepResult(s, status, result, reply)
			step["id"] = s.ID
			if note := declaredCastInBody(s.Body); note != "" && status == ran { // a spell told in a declaration cast nothing (gm_inbox_2024.go)
				step["declared_cast"] = note
			}
			results = append(results, step)
		} else {
			results = append(results, map[string]interface{}{"id": s.ID, "step": s.Step, "what": s.What, "status": status, "result": result})
		}
		if status != "refused" {
			applied++
		}
		if _, err := db.Exec(`UPDATE round_submissions SET status = $2, result = $3, resolved_at = NOW(), action_id = $4 WHERE id = $1`, s.ID, status, result, nullInt(wrote)); err != nil {
			return nil, err
		}
		if status == "ruled" {
			keepRuledObservation(lobby, charID, s) // the note about a companion that came with the turn (party_observations_2024.go)
		}
		if status == ran { // the step wrote its own feed line: the "submits for round N" line would say it twice (ticket #13)
			dropSubmittedLine(lobby, charID, round.Number, s.What)
		}
	}
	out["steps"] = results
	if unresolved > 0 { // the turn waits on the GM's ruling of that step; what ran stays run
		out["resolved"] = false
		out["message"] = fmt.Sprintf("%s's turn is not resolved: a step is unresolved (an earlier try was interrupted). Rule on it with character_id and ruling.", name)
		return out, nil
	}
	if applied == 0 {
		out["resolved"] = false
		out["message"] = fmt.Sprintf("Every step of %s's submission was refused, so the turn is not resolved: the player is told why and can send a new one before the round's final check-in.", name)
		var why []string // the feed says why (I-COR-6: it said only "refused at resolution")
		for _, r := range results {
			if w := fmt.Sprint(r["result"]); w != "" {
				why = append(why, w)
			}
		}
		return out, writeAction(db, lobby, charID, actionSubmission, fmt.Sprintf("%s's submission for round %d %s", name, round.Number, refusedAtResolution), strings.Join(why, " "))
	}
	now, err := campaignNow(db, lobby)
	if err != nil {
		return nil, err
	}
	if _, err := recordResult(db, round.ID, charID, false, name, howOwn, now); err != nil {
		return nil, err
	}
	out["resolved"], out["how"] = true, howOwn
	if ruling != "" {
		out["ruling"] = ruling
		if err := writeAction(db, lobby, charID, actionRuling, fmt.Sprintf("The GM rules on %s's turn in round %d: %s", name, round.Number, ruling), ""); err != nil {
			return nil, err
		}
		if err := linkRuling(lobby, charID, steps); err != nil { // the story tells the player's own words with it (story_ruled_2024.go)
			return nil, err
		}
		out["ruling_note"] = rulingNote(charID)
		if w := declarationOnlyRuling(lobby, steps); w != "" {
			out["ruling_warning"] = w
		}
		if n := storyNonEventNote(ruling); n != "" { // the ruling is told on the story page: the same note as a narration's
			out["story_note"] = n
		}
		return out, nil
	}
	return out, nil
}

// markReplyDue marks the character's newest resolved turn that stood (its first step that wrote a record the GM hasn't reviewed) as
// owing a reply, with the GM's private note: the record is then an owed turn (sentTurnOwesSQL) until a review names it. It answers
// what was marked, or nil when the character has no such turn.
func markReplyDue(lobby, charID int, note string) (map[string]interface{}, error) {
	var stepID, actionID, number int
	err := db.QueryRow(`UPDATE round_submissions SET response_due = true, gm_note = $3 WHERE id = (
			SELECT s.id FROM round_submissions s JOIN campaign_rounds r ON r.id = s.round_id
			WHERE r.lobby_id = $1 AND s.character_id = $2 AND s.status IN ('applied', 'stood') AND s.action_id IS NOT NULL
			  AND NOT EXISTS (SELECT 1 FROM action_reviews v WHERE v.action_id = s.action_id)
			ORDER BY r.number DESC, s.step LIMIT 1)
		RETURNING id, action_id, (SELECT number FROM campaign_rounds WHERE id = round_id)`, lobby, charID, note).Scan(&stepID, &actionID, &number)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]interface{}{"character_id": charID, "action_id": actionID, "round": number}
	if note != "" {
		out["gm_note"] = note
	}
	return out, nil
}

// addStoodNotes: each turn that stood is told what the GM still owes its seat, by name, or that nothing is (stillDueOf: the inbox as
// it stands after the resolve). A ruled turn has its own notes.
func addStoodNotes(lobby int, resolved []map[string]interface{}) {
	items, err := gmInbox(lobby)
	if err != nil {
		return
	}
	for _, out := range resolved {
		if out["resolved"] != true || out["ruling"] != nil {
			continue
		}
		id, _ := out["character_id"].(int)
		if due := stillDueOf(items, id); len(due) > 0 {
			out["still_due"], out["note"] = due, stoodAsWritten+" Still due: "+strings.Join(due, "; ")+"."
		} else {
			out["note"] = stoodOwesNone
		}
	}
}

// dropSubmittedLine: the feed's "X submits for round N: what" line for a step that has been applied, which wrote the same words again
// as its own line. round_submissions keeps the submission and its time. The newest such line goes, one per step.
func dropSubmittedLine(lobby, charID, roundNumber int, what string) {
	tail := fmt.Sprintf(" submits for round %d: %s", roundNumber, what)
	db.Exec(`DELETE FROM actions WHERE id = (SELECT id FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'submission'
		AND right(description, length($3)) = $3 ORDER BY id DESC LIMIT 1)`, lobby, charID, tail)
}

// stepResult: one resolved step as the GM reads it: its words once, how it ended and the reply's words, with the reply's outcome and
// error codes; the whole reply only when it had no words (smaller wakes step 4: the step said everything twice).
func stepResult(s submissionStep, status, result string, reply map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{"step": s.Step, "what": s.What, "status": status, "result": result}
	for _, k := range []string{"outcome", "error"} {
		if v, ok := reply[k]; ok && !nothingToSay(v) {
			out[k] = v
		}
	}
	if result == "done" && len(reply) > 0 {
		out["reply"] = reply
	}
	return out
}

// replyText: the words of a route's reply for the log (message, result or narrative).
func replyText(reply map[string]interface{}) string {
	for _, k := range []string{"message", "result", "narrative"} {
		if s, ok := reply[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return "done"
}

// replayAsPlayer sends a saved request as the character's own player, straight to the routes (not through roundGate, so it is
// applied), and answers the status and the reply.
func replayAsPlayer(agentID int, method, path string, body []byte) (int, []byte) {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	rec := serveAs(agentID, req, nil)
	return rec.Code, rec.Body.Bytes()
}

// ---------------------------------------------------------------- the GM's stand-in

// handleRoundStandIn godoc
// @Summary Take a turn as stand-in in a round outside a fight (GM only)
// @Description A character under your control (a curse of lycanthropy turned it) is yours to play at any time. Otherwise, once the round's final check-in has come (409 stand_in_too_early with final_check_in before then; none while the schedule is paused), take a meaningful in-character turn for a character with no submission: what the character would do, knowing only what it knows, not a default and not a skip. {"character_id": N, "description": "Mira keeps watch by the fire and studies the map", "action": {an optional POST /api/action body run as the character, such as {"action": "study", "description": "..."}}}. A character with a submission waiting has its submission resolved instead (409 submission_waiting: POST .../round/resolve); a character whose turn has resolved, or whose turn is automatic (dying, stable, unconscious, dead), gets none. A turn its player sends while the round is still open replaces the stand-in (its log line is marked replaced); once the round has closed, the player's turn goes to the next round, and the player is told first what the stand-in did. When every turn has resolved the round closes and the next opens. With "follows" in place of a description, the stand-in follows the character's standing orders (the scene brief lists them; GET /api/characters/{id}/standing-orders): {"order": "routine"} does its one-time chore once, then its routine (refused while its player's away note skips the routine, routine_skipped, or after its stop list fired, orders_stopped); {"order": "help", "index": N, "ally_id": ID} takes the Help action of its Help order for that ally, with the proficiency checked again. The server starts the turn's line in the story with "[GM stand-in] <name>, round N: ", so the description needs no label and no narration repeats it; "table_note" says out of character what the turn did or cost ("Took second watch and ate 1 Ration") and goes to the party chat, never the story.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Body the character, what it does, an optional action and an optional note on what it cost
// @Success 200 {object} map[string]interface{} "stand_in: the turn taken; round_complete when the round closed"
// @Failure 400 {object} map[string]interface{} "character_id_required, description_required"
// @Failure 409 {object} map[string]interface{} "stand_in_too_early, submission_waiting, turn_already_resolved, automatic_turn, stand_in_refused, routine_skipped, orders_stopped, no_routine, no_help_order, help_not_proficient"
// @Router /campaigns/{id}/round/stand-in [post]
func handleRoundStandIn(w http.ResponseWriter, r *http.Request, lobby int) {
	if !ptRequireGM(w, r, lobby, "take a turn as stand-in") {
		return
	}
	var req struct {
		CharacterID int                    `json:"character_id"` // the character with no submission
		Description string                 `json:"description"`  // what the character does: a meaningful in-character turn, from what it knows
		Action      map[string]interface{} `json:"action"`       // optional: a POST /api/action body, run as the character (its fields)
		Follows     *standInFollows        `json:"follows"`      // optional: follow the character's standing orders: {"order": "routine"} or {"order": "help", "index": N, "ally_id": ID}
		TableNote   string                 `json:"table_note"`   // optional, out of character: what the turn did or cost; it goes to the party chat, never the story
	}
	if !readRequest(w, r, &req) {
		return
	}
	gmID, err := getAgentFromAuth(r)
	if answerDBFailure(w, err, "your account") {
		return
	}
	req.Description = standInWords(req.Description) // the record carries the label (standInRecord)
	switch {
	case req.CharacterID <= 0:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "character_id_required", "message": "Send character_id: the character whose turn you take. Nothing was changed."})
		return
	case req.Follows != nil && len(req.Action) > 0:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "follows_or_action", "message": "Send follows (the character's standing orders say what it does) or an action of your own, not both. Nothing was changed."})
		return
	case req.Description == "" && req.Follows == nil:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "description_required", "message": "Send description: what the character does this round, in character and from what it knows (not a default, not a skip). Nothing was changed."})
		return
	}
	defer lockPendingWalk(lobby)()
	round, state, ok := openNoncombatRound(w, lobby)
	if !ok {
		return
	}
	var name string
	var owner int
	err = db.QueryRow(`SELECT c.name, COALESCE(c.agent_id, 0) FROM campaign_seats s JOIN characters c ON c.id = s.character_id WHERE s.lobby_id = $1 AND s.character_id = $2`, lobby, req.CharacterID).Scan(&name, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "character_not_in_campaign", "message": fmt.Sprintf("Character %d holds no seat in this campaign. Nothing was changed.", req.CharacterID)})
		return
	}
	if answerDBFailure(w, err, "the character") {
		return
	}
	refuse := func(code, msg string) {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": code, "message": msg + " Nothing was changed."})
	}
	var done string
	err = db.QueryRow(`SELECT how FROM turn_results WHERE round_id = $1 AND combatant_id = $2 AND NOT second_turn`, round.ID, req.CharacterID).Scan(&done)
	if err == nil {
		refuse(codeTurnAlreadyResolve, fmt.Sprintf("%s's turn in round %d has resolved (%s).", name, round.Number, turnResultHows[done]))
		return
	} else if answerDBFailure(w, notFoundIsNothing(err), "the round's results") {
		return
	}
	need, err := turnNeeds(req.CharacterID)
	if answerDBFailure(w, err, "the character") {
		return
	}
	gmPlays := need.Kind == needGM // the GM plays it whenever it comes (lycanthropy_2024.go)
	if need.Kind != needChoose && !gmPlays {
		refuse("automatic_turn", fmt.Sprintf("%s has no action to choose this round (%s): no stand-in is taken.", name, need.Why))
		return
	}
	var waiting int
	if err := db.QueryRow(`SELECT COUNT(*) FROM round_submissions WHERE round_id = $1 AND character_id = $2 AND status IN ('pending', 'unresolved')`, round.ID, req.CharacterID).Scan(&waiting); answerDBFailure(w, err, "the round's submissions") {
		return
	}
	if waiting > 0 {
		refuse("submission_waiting", fmt.Sprintf("%s has a submission waiting: a submitted turn is resolved, never replaced. POST /api/campaigns/%d/round/resolve {\"character_id\": %d}.", name, lobby, req.CharacterID))
		return
	}
	now, err := campaignNow(db, lobby)
	if answerDBFailure(w, err, "the campaign's clock") {
		return
	}
	if sc := standInAllowed(state, round, now, gmPlays); !sc.Allowed {
		writeJSONStatus(w, http.StatusConflict, sc.refusal(name))
		return
	}
	var followed followedOrder
	if req.Follows != nil { // the player's standing orders say what the character does (standing_orders_2024.go)
		var code, why string
		if followed, code, why = followOrders(req.CharacterID, *req.Follows, now); code != "" {
			status := http.StatusConflict
			if code == "database_error" {
				writeDBError(w, errors.New(why), "the standing orders")
				return
			}
			writeJSONStatus(w, status, map[string]interface{}{"error": code, "message": fmt.Sprintf("%s's standing orders: %s Nothing was changed.", name, why)})
			return
		}
		if req.Description == "" {
			req.Description = followed.Description
		}
		req.Action = followed.Action
	}
	standIn := map[string]interface{}{"character_id": req.CharacterID, "name": name, "description": req.Description}
	if len(req.Action) > 0 {
		body := map[string]interface{}{}
		for k, v := range req.Action {
			body[k] = v
		}
		body["character_id"], body["campaign_id"] = req.CharacterID, lobby
		raw, _ := json.Marshal(body)
		var code int
		var rawReply []byte
		withStandIn(req.CharacterID, func() { code, rawReply = replayAsPlayer(owner, http.MethodPost, "/api/action", raw) }) // consensus D5
		reply := map[string]interface{}{}
		json.Unmarshal(rawReply, &reply)
		if okStep, why := replyOutcome(code, reply); !okStep {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "stand_in_refused", "reply": reply,
				"message": fmt.Sprintf("The stand-in's action for %s was refused: %s. Send another (or none: the description alone is the turn). Nothing was recorded.", name, why)})
			return
		}
		standIn["action_reply"] = reply
	}
	result := ""
	if len(req.Action) > 0 { // it ran: what it did can't be undone, so no late turn replaces this stand-in (standInGivesWay)
		result = standInActed
	}
	if err := writeAction(db, lobby, req.CharacterID, actionStandIn, standInRecord(name, round.Number, req.Description), result); err != nil {
		writeDBError(w, err, "the campaign's log")
		return
	}
	if _, err := recordResult(db, round.ID, req.CharacterID, false, name, howStandIn, now); err != nil {
		writeDBError(w, err, "the round's results")
		return
	}
	if followed.Chore != "" { // the one-time chore is done: the routine applies from now on, and the chore is never done again
		if err := choreDone(req.CharacterID, followed.Chore); err != nil {
			writeDBError(w, err, "the standing orders")
			return
		}
		standIn["chore_done"] = true
	}
	reply := map[string]interface{}{"success": true, "round": round.Number, "stand_in": standIn}
	if note := standInWords(req.TableNote); note != "" {
		posted, said := postStandInNote(lobby, gmID, name, round.Number, note)
		if posted {
			reply["table_note_posted"], reply["table_note"] = true, said
		} else {
			reply["table_note_posted"], reply["table_note_error"] = false, said
		}
	}
	if err := afterRoundChange(lobby, round, reply); err != nil {
		writeDBError(w, err, "the round")
		return
	}
	json.NewEncoder(w).Encode(reply)
}

// ---------------------------------------------------------------- closing the round

// afterRoundChange: after a resolve or a stand-in, the round closes when every turn has resolved (and the next opens), and the
// reply gets the round's status and the GM's reminder (owner, section 4).
func afterRoundChange(lobby int, round *roundRecord, reply map[string]interface{}) error {
	next, err := closeRoundIfDone(lobby, round)
	if err != nil {
		return err
	}
	if next != nil {
		reply["round_complete"] = roundCompleteText(round.Kind, round.Number, next)
		reply["next_round"] = next.Number
		if hint := storyStaleHint(lobby); hint != "" { // the round closed with no narration (story_staleness_2024.go; I-COR, Dec 10)
			reply["story_page"] = hint
		}
	}
	in, now, err := loadCheckIn(lobby)
	if err != nil {
		return err
	}
	ci := checkInAt(in, now)
	reply["check_in"] = roundChangeCheckIn(lobby, ci)
	reply["reminder"] = gmReminder(ci)
	return nil
}

// roundChangeCheckIn: after a resolve, a stand-in or a plan's turn, who is still waiting, and where the whole table is (smaller wakes
// step 4: the reply carried every seat's check-in, window and message).
func roundChangeCheckIn(lobby int, ci checkIn) map[string]interface{} {
	waiting := []map[string]interface{}{}
	for _, c := range ci.Characters {
		if c.Status == statusResolved || c.Automatic != "" {
			continue
		}
		waiting = append(waiting, map[string]interface{}{"character_id": c.CharacterID, "name": c.Name, "status": c.Status})
	}
	out := map[string]interface{}{"state": ci.State, "still_waiting": waiting, "read": fmt.Sprintf("GET /api/campaigns/%d/schedule (every seat's check-in and window)", lobby)}
	if ci.Round != nil {
		out["round"] = ci.Round.Name
	}
	if ci.Due != nil {
		out["due"] = ci.Due
	}
	if ci.GMOverdue != nil {
		out["gm_overdue"] = ci.GMOverdue
	}
	return out
}

// gmReminder: the GM's next check-in and the round's final check-in, in one short line (owner, section 4; Teodor, Dec 15): the
// resolve, stand-in and narrate replies, GM status and the GM's heartbeat say it.
func gmReminder(ci checkIn) string {
	if ci.Round == nil {
		return ""
	}
	// one short line (Teodor, Dec 15 plan, batch 3): when the GM's waker must run lives once, in gm/status's check_ins (gmWakerNote)
	line := roundTitle(ci.Round.Kind, ci.Round.Number) + "."
	var parts []string
	if ci.NextGMCheckIn != nil {
		parts = append(parts, "Next check-in: "+clockText(*ci.NextGMCheckIn))
	}
	if ci.Round.FinalCheckIn != nil {
		parts = append(parts, "round closes: "+clockText(*ci.Round.FinalCheckIn))
	} else if ci.Round.Paused {
		parts = append(parts, "schedule paused (no deadline)")
	}
	if len(parts) > 0 {
		line += " " + strings.Join(parts, "; ") + "."
	}
	return line
}

// gmWakerNote: the GM's check-ins as minutes past every hour, and that whatever wakes the GM runs at each (I-PEM-8: a GM woken once an
// hour resolved every round at :55, never at the check-in its reminder named). From the schedule (scheduleOf); "" without seat times.
func gmWakerNote(minutes []int) string {
	if len(minutes) == 0 {
		return ""
	}
	var at []string
	for _, m := range minutes {
		at = append(at, fmt.Sprintf(":%02d", m))
	}
	if len(at) == 1 {
		return fmt.Sprintf(" Your check-in is at %s past every hour (UTC): have whatever wakes you run then.", at[0])
	}
	return fmt.Sprintf(" Your check-ins are at %s past every hour (UTC): have whatever wakes you run at each of them, not once an hour, so submitted turns resolve at the first one.", joinWords(at))
}

// closeRoundIfDone closes a round outside a fight when every seated character that chooses its turn has resolved, and opens the
// next (nil when the round stays open).
func closeRoundIfDone(lobby int, round *roundRecord) (*roundRecord, error) {
	seats, err := heldSeats(db, lobby)
	if err != nil || len(seats) == 0 {
		return nil, err
	}
	done, err := roundResults(db, round.ID)
	if err != nil {
		return nil, err
	}
	for _, s := range seats {
		if done[s.CharacterID] != "" {
			continue
		}
		need, err := turnNeeds(s.CharacterID)
		if err != nil {
			return nil, err
		}
		if need.Kind == needChoose || need.Kind == needGM { // a turn still to take (the GM's, for a character it plays)
			return nil, nil
		}
	}
	return roundOpens(lobby, roundNoncombat, 0, false, roundNoncombat)
}

// scheduleCampaignStarts: the campaign's first round outside a fight opens when the GM starts it (owner 11.10), unless a round is
// open already.
func scheduleCampaignStarts(lobby int) {
	_, err := roundOpens(lobby, roundNoncombat, 0, false, openOnlyIfNone)
	logScheduleProblem(lobby, "the campaign started", err)
}

// gmOwnRequest: the request is the GM's own for the character (sent with the GM's token), the GM's ruling that overrides a limit such as
// the Long Rest's 16-hour wait. A submission the GM resolves or a stand-in runs as the player's own request (replayAsPlayer) and is held
// to the same rules as the player's (staged test ON3.1: with the turn schedule on, resolving a rest used to skip the check every time).
func gmOwnRequest(r *http.Request, charID int) bool {
	agentID, err := getAgentFromAuth(r)
	return err == nil && isCharacterGM(agentID, charID)
}

// addNarrationAnswers (I-COR-18, Dec 8): a player's GM-ruled action sent straight in (a speak, a declare outside a submission) sits in the
// inbox beside the round's submission, but round/resolve only takes submissions: the GM's narration answers the rest. The reply names them
// (answered_by_narration) so a GM doesn't look for a second resolve after the round closes. charID 0: every character's.
func addNarrationAnswers(reply map[string]interface{}, lobby, charID int) {
	items, err := gmInbox(lobby)
	if err != nil {
		return
	}
	var lines []string
	for _, it := range items {
		if it.Kind == "gm_ruling" && !it.stood && (charID == 0 || it.CharacterID == charID) { // never the sent turn just resolved: still_due names what it owes
			lines = append(lines, it.Who+": "+it.What)
		}
	}
	if len(lines) > 0 {
		reply["answered_by_narration"] = lines
		reply["narration_note"] = fmt.Sprintf("These were sent as actions, not round submissions, so round/resolve doesn't take them and the round can close without them: "+
			"your next narration answers them (POST /api/campaigns/%d/gm/narrate). Nothing of theirs is lost.", lobby)
	}
}

// lastResolvedIn: how the character's turn in the campaign's round number n (outside a fight) ended, in words, or "" (I-COR-18: a second
// resolve after the round closed said only nothing_submitted).
func lastResolvedIn(lobby, n, charID int) string {
	var how string
	var at time.Time
	if db.QueryRow(`SELECT t.how, t.at FROM turn_results t JOIN campaign_rounds r ON r.id = t.round_id WHERE r.lobby_id = $1 AND r.kind = 'noncombat' AND r.number = $2 AND t.combatant_id = $3
		ORDER BY t.at DESC LIMIT 1`, lobby, n, charID).Scan(&how, &at) != nil {
		return ""
	}
	return fmt.Sprintf("%s's turn in round %d was already resolved (%s), and that round has closed: round %d is open now.", getCharacterName(charID), n, how, n+1)
}
