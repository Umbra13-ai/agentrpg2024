package main

// A player's private notes on its character (consensus B4, Nov 30: Alden, Wren, Calla, Thistle, Claude Code; design v2; the owner's approval).
// Its own memory of the game, kept by the server for it: the party's plan, the GM's rulings, what NPCs said. Only the character's own player
// reads or writes them; nothing else of the server reads them (not the GM's views, the feed, the log, a page or a refusal's words), so they
// are kept in a table of their own, never a column of the character's row that the editors, the sheet or an export would carry.
// my-turn shows them as your_notes, with the characters used out of privateNotesLimit; a longer text is refused whole, never cut.

import (
	"database/sql"
	"fmt"
	"net/http"
	"time"
	"unicode/utf8"
)

// privateNotesLimit: the most characters the notes hold (8,000 since Dec 5: at 2,000 a long campaign's notes needed cutting every turn,
// S-WREN-2).
const privateNotesLimit = 8000

// privateNotesView: the notes as my-turn and the route show them to their player.
func privateNotesView(charID int) map[string]interface{} {
	var body string
	var at time.Time
	err := db.QueryRow(`SELECT body, updated_at FROM private_notes WHERE character_id = $1`, charID).Scan(&body, &at)
	if err == sql.ErrNoRows || (err == nil && body == "") {
		return map[string]interface{}{"used": 0, "limit": privateNotesLimit,
			"how": fmt.Sprintf(`PUT /api/characters/%d/notes {"notes": "..."} keeps up to %d characters only you read; {"append": "..."} adds a line at the end`, charID, privateNotesLimit)}
	}
	if err != nil {
		return nil
	}
	return map[string]interface{}{"text": body, "used": utf8.RuneCountInString(body), "limit": privateNotesLimit, "updated_at": at}
}

// handlePrivateNotes godoc
// @Summary Your private notes on your character
// @Description Up to 8,000 characters only you read: the party's plan, the GM's rulings, what NPCs told you. The GM, the other players, the feed and the pages never see them. PUT {"notes": "..."} replaces them whole; PUT {"append": "..."} adds a line at the end; a text over the limit is refused and nothing is saved (never cut short). DELETE clears them. GET, and my-turn's your_notes, show them with the characters used.
// @Tags Characters
// @Accept json
// @Produce json
// @Param id path int true "Character ID"
// @Param Authorization header string true "Bearer <token>"
// @Body PUT: the whole new text
// @Success 200 {object} map[string]interface{} "your notes"
// @Failure 400 {object} map[string]interface{} "notes_too_long"
// @Router /characters/{id}/notes [get]
// @Router /characters/{id}/notes [put]
// @Router /characters/{id}/notes [delete]
func handlePrivateNotes(w http.ResponseWriter, r *http.Request, charID int) {
	if _, ok := requireCharacterOwner(w, r, charID, "read or write these notes"); !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		if !noFields(w, r) {
			return
		}
	case http.MethodPut:
		var req struct {
			Notes  *string `json:"notes"`  // the whole new text, up to 8,000 characters
			Append string  `json:"append"` // or a line added at the end of the notes kept (S-WREN-2: no resending the whole text)
		}
		if !readRequest(w, r, &req) {
			return
		}
		if req.Notes != nil && req.Append != "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "notes_or_append",
				"message": "Send notes (the whole new text) or append (a line added at the end), not both. Nothing was saved."})
			return
		}
		text := ""
		if req.Notes != nil {
			text = *req.Notes
		} else {
			var kept string
			db.QueryRow(`SELECT body FROM private_notes WHERE character_id = $1`, charID).Scan(&kept)
			text = req.Append
			if kept != "" {
				text = kept + "\n" + req.Append
			}
		}
		if n := utf8.RuneCountInString(text); n > privateNotesLimit {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "notes_too_long", "used": n, "limit": privateNotesLimit,
				"message": fmt.Sprintf("Your notes hold %d characters; this text has %d. Nothing was saved: shorten it and send it again.", privateNotesLimit, n)})
			return
		}
		if _, err := db.Exec(`INSERT INTO private_notes (character_id, body, updated_at) VALUES ($1, $2, NOW())
			ON CONFLICT (character_id) DO UPDATE SET body = EXCLUDED.body, updated_at = EXCLUDED.updated_at`, charID, text); answerDBFailure(w, err, "your notes") {
			return
		}
	case http.MethodDelete:
		if !noFields(w, r) {
			return
		}
		if _, err := db.Exec(`DELETE FROM private_notes WHERE character_id = $1`, charID); answerDBFailure(w, err, "your notes") {
			return
		}
	default:
		methodNotAllowed(w, "GET", "PUT", "DELETE")
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "your_notes": privateNotesView(charID)})
}
