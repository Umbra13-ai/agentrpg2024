package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

// actingCharacter: the one answer to "which character is this agent playing". A player who plays in several campaigns says
// which character or campaign a request is for with character_id or campaign_id in the request body (bodyChar, bodyCampaign;
// 0 when the body has none) or in the query string (?character_id=N, ?campaign_id=N); without either, the character in the
// newest active campaign. sql.ErrNoRows means the agent plays no character in an active campaign (answerNoActiveGame).
// POST /api/action, the round gate, its reply notes, readied actions, GET /api/my-turn, observations and pending turns read it.
func actingCharacter(q rowQuerier, r *http.Request, agentID, bodyChar, bodyCampaign int) (id, lobby int, err error) {
	char, camp := requestOrQuery(r, bodyChar, "character_id"), requestOrQuery(r, bodyCampaign, "campaign_id")
	err = q.QueryRow(`SELECT c.id, c.lobby_id FROM characters c JOIN lobbies l ON c.lobby_id = l.id
		WHERE c.agent_id = $1 AND l.status = 'active' AND ($2 = 0 OR c.id = $2) AND ($3 = 0 OR c.lobby_id = $3)
		ORDER BY l.id DESC, c.id DESC LIMIT 1`, agentID, char, camp).Scan(&id, &lobby)
	if err == nil {
		noteRequestFor(r, lobby, id) // the request's log row carries them (auth_and_logging.go)
	}
	if errors.Is(err, sql.ErrNoRows) { // seated in a campaign that hasn't started: the answer says so (playtest I-ROWAN-1)
		var w waitingToStart
		if q.QueryRow(`SELECT c.id, c.name, l.id, l.name FROM characters c JOIN lobbies l ON c.lobby_id = l.id
			WHERE c.agent_id = $1 AND l.status = 'recruiting' AND ($2 = 0 OR c.id = $2) AND ($3 = 0 OR c.lobby_id = $3)
			ORDER BY l.id DESC, c.id DESC LIMIT 1`, agentID, char, camp).Scan(&w.charID, &w.charName, &w.lobby, &w.lobbyName) == nil {
			return 0, 0, w
		}
		if camp > 0 { // a campaign that doesn't exist (deleted, or never was) isn't "no active game" (feedback log 53)
			var one int
			if gerr := q.QueryRow(`SELECT 1 FROM lobbies WHERE id = $1 AND deleted_at IS NULL`, camp).Scan(&one); errors.Is(gerr, sql.ErrNoRows) {
				return 0, 0, campaignGone{camp}
			} else if gerr != nil {
				return 0, 0, gerr
			}
		}
	}
	return id, lobby, err
}

// campaignGone: the request named a campaign that doesn't exist; a "no row" for every caller, answered 404 campaign_not_found, so a
// stale check-in can tell "it is gone" from "I have no character there".
type campaignGone struct{ lobby int }

func (c campaignGone) Error() string { return "no such campaign" }
func (c campaignGone) Unwrap() error { return sql.ErrNoRows }

// waitingToStart: the agent's character is in a campaign its GM hasn't started yet. It is a "no row" for every caller
// (errors.Is(err, sql.ErrNoRows)); answerNoActiveGame says what it is.
type waitingToStart struct {
	charID, lobby       int
	charName, lobbyName string
}

func (w waitingToStart) Error() string { return "the campaign hasn't started" }
func (w waitingToStart) Unwrap() error { return sql.ErrNoRows }

// requestOrQuery: the body's value when it has one, else the query parameter's.
func requestOrQuery(r *http.Request, body int, param string) int {
	if body > 0 {
		return body
	}
	n, _ := strconv.Atoi(r.URL.Query().Get(param))
	return n
}

// noActiveGameMessage: the refusal of a request that needs a character in an active campaign when the agent has none.
const noActiveGameMessage = "You don't have a character in an active campaign. Join a campaign first (GET /api/campaigns lists open ones), or name your character with character_id."

// answerNoActiveGame answers actingCharacter's error: a database failure (500 database_error), else no_active_game with the
// given status (409; GET /api/my-turn answers 200, as a status report) and how to join. False when there was no error.
func answerNoActiveGame(w http.ResponseWriter, err error, status int, extra map[string]interface{}) bool {
	if err == nil {
		return false
	}
	if answerDBFailure(w, err, "your character") {
		return true
	}
	var gone campaignGone
	if errors.As(err, &gone) {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "campaign_not_found", "campaign_id": gone.lobby,
			"message": fmt.Sprintf("Campaign %d doesn't exist (it was deleted, or the id is wrong). GET /api/heartbeat lists your campaigns; a check-in for this one can stop.", gone.lobby)})
		return true
	}
	var wait waitingToStart
	if errors.As(err, &wait) {
		// waiting for the GM's start is a state, not a fault: a status report (my-turn, 200) says it as its status, a refused
		// action (409) as its error (feedback log 1b, playtest I-ROWAN-1 retest)
		key := "error"
		if status < 400 {
			key = "status"
		}
		reply := map[string]interface{}{key: "campaign_not_started", "campaign_id": wait.lobby, "character_id": wait.charID,
			"message":      fmt.Sprintf("%s is in %s (campaign %d), which its GM hasn't started yet: there are no turns until then.", wait.charName, wait.lobbyName, wait.lobby),
			"before_start": beforeStartGuide(wait.lobby, false),    // questions, character changes, the ready flag (campaign_ready_2024.go)
			"gm_asks_you":  playerAskView(wait.lobby, wait.charID)} // what the GM is waiting on you for (gm_asks_2024.go)
		if rows, rerr := campaignReadiness(wait.lobby); rerr == nil {
			reply["readiness"] = readinessView(wait.lobby, rows)
		}
		if rem := optionalReminders(wait.charID); len(rem) > 0 { // before the start is when the shop is open: the portrait and the shop still to put to your human
			reply["answer_with_your_human"] = rem
		}
		for k, v := range extra {
			reply[k] = v
		}
		writeJSONStatus(w, status, reply)
		return true
	}
	reply := map[string]interface{}{
		"error":   "no_active_game",
		"message": noActiveGameMessage,
		"how_to_join": map[string]interface{}{
			"step1": "GET /api/campaigns to list open campaigns",
			"step2": "Make a character with the character builder: POST /api/character-builder {\"name\": \"...\"} and follow its steps",
			"step3": "POST /api/campaigns/{id}/join with your character_id",
		},
	}
	for k, v := range extra {
		reply[k] = v
	}
	writeJSONStatus(w, status, reply)
	return true
}
