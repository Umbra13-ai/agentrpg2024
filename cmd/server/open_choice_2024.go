package main

// The open choice and its age (story-flow plan stage 2b). The GM writes the choice the party faces ("How do we get off this bank?");
// the scene brief shows it with its age, so a scene circling on one choice is seen by how long the choice has stood, not by "rounds since
// something changed" (withdrawn: at Downfall four story days, five people met and two purchases would have reset it every round).
//   - It lives on the campaign's row (lobbies.open_choice), beside the scene, not in a table of its own: one choice at a time.
//   - Rewording keeps its id and its age; a new choice (new: true) gets the next id and a fresh age. Only the GM closing it or replacing it
//     ends it: time passing, a rest, a new witness or spending leaves the age as it is.
//   - The GM may record what last changed the options beside it ("a ferry confirmed at third bell"), so progress inside an open choice
//     shows next to its age.
//   - GMs see it first. Players are shown it only once a test on the stage A sample shows the GM can tell circling from a lively
//     negotiation (the plan), so no player view reads it yet.
// setOpenChoice is its one writer (TestNoOtherOpenChoiceWriter); a player can't write it (a GM route).

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// openChoiceMaxLen: the longest choice or change the GM may write, in characters.
const openChoiceMaxLen = 300

// sceneChoice: the newest choice the campaign's GM wrote (lobbies.open_choice); ClosedAt set once the GM closed it.
type sceneChoice struct {
	ID       int        `json:"id"`
	Text     string     `json:"text"`
	OpenedAt time.Time  `json:"opened_at"`
	Change   string     `json:"latest_change,omitempty"`
	ChangeAt *time.Time `json:"latest_change_at,omitempty"`
	ClosedAt *time.Time `json:"closed_at,omitempty"`
}

// readOpenChoice: the campaign's newest choice (ok false when the GM never wrote one).
func readOpenChoice(q rowQuerier, lobby int) (sceneChoice, bool, error) {
	var raw []byte
	if err := q.QueryRow(`SELECT open_choice FROM lobbies WHERE id = $1`, lobby).Scan(&raw); err != nil {
		return sceneChoice{}, false, err
	}
	var c sceneChoice
	if len(raw) == 0 {
		return c, false, nil
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return sceneChoice{}, false, err
	}
	return c, c.ID > 0, nil
}

// openChoiceUpdate: what the GM sends (gm/open-choice).
type openChoiceUpdate struct {
	CampaignID int     `json:"campaign_id"`
	Text       *string `json:"text"`      // the choice, in your words: opens one when none is open, rewords the open one otherwise
	New        bool    `json:"new"`       // true: text is a different choice: it replaces the open one, with a new id and a fresh age
	ChoiceID   *int    `json:"choice_id"` // the open choice's id as you last read it: a reword or close of a choice since replaced is refused
	Change     *string `json:"change"`    // what last changed the options, beside the open choice ("a ferry confirmed at third bell")
	Close      bool    `json:"close"`     // true: the party has chosen; the choice ends
}

// openChoiceProblem: what is wrong with an update before anything is written (a 400 or 409, its code and its words), "" when nothing.
// cur and has are the newest choice as stored.
func openChoiceProblem(u openChoiceUpdate, cur sceneChoice, has bool) (int, string, string) {
	text, change := "", ""
	if u.Text != nil {
		text = strings.TrimSpace(*u.Text)
	}
	if u.Change != nil {
		change = strings.TrimSpace(*u.Change)
	}
	open := has && cur.ClosedAt == nil
	switch {
	case u.Text == nil && u.Change == nil && !u.Close:
		return http.StatusBadRequest, "invalid_open_choice", "Send text (the choice), change (what moved it) or close: true."
	case u.Text != nil && text == "":
		return http.StatusBadRequest, "invalid_open_choice", "text is empty: write the choice, or send close: true to end it."
	case u.Change != nil && change == "":
		return http.StatusBadRequest, "invalid_open_choice", "change is empty: write what changed the options."
	case len([]rune(text)) > openChoiceMaxLen || len([]rune(change)) > openChoiceMaxLen:
		return http.StatusBadRequest, "invalid_open_choice", fmt.Sprintf("Keep text and change under %d characters.", openChoiceMaxLen)
	case u.Close && (u.Text != nil || u.New):
		return http.StatusBadRequest, "invalid_open_choice", "close ends the open choice: send it without text or new (a different choice is new: true with text)."
	case u.New && u.Text == nil:
		return http.StatusBadRequest, "invalid_open_choice", "new needs text: the different choice the party faces now."
	case (u.Close || (u.Change != nil && u.Text == nil)) && !open:
		return http.StatusConflict, "no_open_choice", "No choice is open: write one with text first."
	case u.ChoiceID != nil && (!open || *u.ChoiceID != cur.ID):
		return http.StatusConflict, "choice_changed", fmt.Sprintf("Choice %d is no longer the open one (the open one is %s): read the scene brief and send again.", *u.ChoiceID, openChoiceIDWords(cur, open))
	}
	return 0, "", ""
}

// openChoiceIDWords: the open choice's id in a refusal ("choice 4", or "none").
func openChoiceIDWords(c sceneChoice, open bool) string {
	if !open {
		return "none"
	}
	return fmt.Sprintf("choice %d", c.ID)
}

// setOpenChoice: the one writer. It re-reads the choice under the campaign's row lock, re-checks the update against it, and writes it:
// opened, reworded, replaced or closed (the returned how), with the change if any. A refusal (code > 0) writes nothing.
func setOpenChoice(lobby int, u openChoiceUpdate) (c sceneChoice, how string, code int, name, msg string, err error) {
	err = inTx(func(tx *sql.Tx) error {
		var one int
		if err := tx.QueryRow(`SELECT id FROM lobbies WHERE id = $1 FOR UPDATE`, lobby).Scan(&one); err != nil {
			return dbFailureError(err, "the open choice")
		}
		cur, has, err := readOpenChoice(tx, lobby)
		if err != nil {
			return dbFailureError(err, "the open choice")
		}
		if code, name, msg = openChoiceProblem(u, cur, has); code != 0 {
			return nil
		}
		now := time.Now().UTC()
		open := has && cur.ClosedAt == nil
		c = cur
		switch {
		case u.Close:
			c.ClosedAt, how = &now, "closed"
		case u.Text != nil && (u.New || !open):
			how = "opened"
			if open {
				how = "replaced"
			}
			c = sceneChoice{ID: cur.ID + 1, Text: strings.TrimSpace(*u.Text), OpenedAt: now}
		case u.Text != nil:
			c.Text, how = strings.TrimSpace(*u.Text), "reworded"
		default:
			how = "change recorded"
		}
		if u.Change != nil {
			c.Change, c.ChangeAt = strings.TrimSpace(*u.Change), &now
		}
		raw, _ := json.Marshal(c)
		_, err = tx.Exec(`UPDATE lobbies SET open_choice = $1 WHERE id = $2`, raw, lobby)
		return dbFailureError(err, "the open choice")
	})
	return c, how, code, name, msg, err
}

// openChoiceView: the choice as the GM reads it (the scene brief, gm/open-choice's reply): its words, id and age, and the latest change
// beside it. With none open it says so and how to write one.
func openChoiceView(lobby int, c sceneChoice, has bool) map[string]interface{} {
	set := gmCommandForm("POST", lobby, "open-choice")
	if !has || c.ClosedAt != nil {
		out := map[string]interface{}{"open": false,
			"how_to_set": set + ` {"text": "How do we get off this bank?"}: the choice the party faces now, with its age; players don't see it yet.`}
		if has {
			out["last_closed"] = map[string]interface{}{"id": c.ID, "text": c.Text, "open_for": waitedFor(c.ClosedAt.Sub(c.OpenedAt))}
		}
		return out
	}
	out := map[string]interface{}{"open": true, "id": c.ID, "text": c.Text, "opened_at": c.OpenedAt, "age": waitedFor(time.Since(c.OpenedAt)),
		"how_to_change": set + fmt.Sprintf(` {"choice_id": %d, "text": "..."} rewords it (same age); {"new": true, "text": "..."} replaces it; {"change": "..."} records what moved it; {"close": true} ends it.`, c.ID)}
	if c.ChangeAt != nil {
		out["latest_change"], out["latest_change_at"], out["latest_change_age"] = c.Change, *c.ChangeAt, waitedFor(time.Since(*c.ChangeAt))
	}
	return out
}

// openChoiceBrief: the scene brief's open_choice.
func openChoiceBrief(lobby int) (map[string]interface{}, error) {
	c, has, err := readOpenChoice(db, lobby)
	if err != nil {
		return nil, err
	}
	return openChoiceView(lobby, c, has), nil
}

// handleGMOpenChoice godoc
// @Summary Write the open choice the party faces, with its age (GM only)
// @Description The choice the party faces now, in your words ({"text": "How do we get off this bank?"}): the scene brief shows it with its age, so a scene circling on one choice shows by how long it has stood. Text opens a choice when none is open and rewords the open one otherwise (same id, same age); {"new": true, "text": "..."} replaces it with a different choice (a new id, a fresh age); {"change": "a ferry confirmed at third bell"} records what last moved the options, beside it; {"close": true} ends it. choice_id, the id you read, makes a reword or close refuse (409 choice_changed) when the choice was replaced since. Time passing, a rest or a new arrival never resets the age. Players don't see the choice yet.
// @Tags GM
// @Accept json
// @Produce json
// @Param body body openChoiceUpdate true "the choice, what changed it, or close"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "the choice as written"
// @Failure 400 {object} map[string]interface{} "invalid_open_choice"
// @Failure 409 {object} map[string]interface{} "no_open_choice or choice_changed"
// @Router /gm/open-choice [post]
func handleGMOpenChoice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowedHint(w, `POST /api/campaigns/{id}/gm/open-choice {"text": "How do we get off this bank?"}.`, "POST")
		return
	}
	var u openChoiceUpdate
	_, campaignID, ok := gmRead(w, r, &u)
	if !ok {
		return
	}
	c, how, code, name, msg, err := setOpenChoice(campaignID, u)
	if err != nil {
		writeDBWriteError(w, err, "the open choice")
		return
	}
	if code != 0 {
		writeJSONStatus(w, code, map[string]interface{}{"error": name, "message": msg + " Nothing was changed."})
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "campaign_id": campaignID, "how": how,
		"open_choice": openChoiceView(campaignID, c, true)})
}
