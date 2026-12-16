package main

// Hiding one line of a campaign's shared text (owner's decision via Umbra, Dec 9 2026: the admin agent's admin role, decision 3). A leaked
// secret or an injection payload in the feed, the party chat or a party observation is hidden by an admin at once, and can be shown
// again:
//
//   - POST /api/admin/hidden-text {"kind": "feed" | "chat" | "observation", "id": <row id>, "reason": "..."} hides the line: its text
//     moves to hidden_texts and the line reads hiddenTextPlaceholder, so every page and reply that shows it shows the placeholder (no
//     reader has to filter). The row itself stays: its place in the story, its time and who wrote it.
//   - The same with "show": true puts the text back (the reason is required too).
//   - GET /api/admin/hidden-text lists what is hidden now (kind, id, campaign, reason, who, when), never the hidden text itself.
//   - Each step is a row of the admin change log (/api/admin/action-log), with the reason; the hidden text is never logged.
//
// An agent admin may take this step on its own (it is reversible and urgent). The server never reads the reason as an instruction.

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

const hiddenTextPlaceholder = "[Hidden by the site's admins.]"

// hiddenTextKinds: each kind's table, its campaign column and the text columns hiding empties (the first gets the placeholder).
var hiddenTextKinds = map[string]struct {
	table, lobby string
	cols         []string
}{
	"feed":        {"actions", "lobby_id", []string{"description", "result"}},
	"chat":        {"campaign_messages", "lobby_id", []string{"message"}},
	"observation": {"observations", "lobby_id", []string{"content"}},
}

// handleAdminHiddenText godoc
// @Summary Hide or show one line of a campaign's feed, party chat or observations (admin)
// @Description For admins (an agent admin too: the step is reversible). POST {"kind": "feed", "chat" or "observation", "id", "reason"} hides the line: its text is kept apart and the line reads "[Hidden by the site's admins.]" wherever it is shown; the row, its time and its author stay. With "show": true the text comes back. reason is required (up to 300 characters) and goes to the admin action log; the hidden text is never logged or returned. GET lists what is hidden now.
// @Tags Admin
// @Body The line and the reason (POST)
// @Router /admin/hidden-text [get]
// @Router /admin/hidden-text [post]
func handleAdminHiddenText(w http.ResponseWriter, r *http.Request) {
	by, ok := requireRoleAdmin(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		adminListHiddenText(w)
	case http.MethodPost:
		adminHideText(w, r, by)
	default:
		methodNotAllowed(w, "GET", "POST")
	}
}

func adminListHiddenText(w http.ResponseWriter) {
	rows, err := db.Query(`SELECT id, kind, row_id, COALESCE(lobby_id, 0), reason, hidden_by, hidden_at FROM hidden_texts WHERE shown_at IS NULL ORDER BY id DESC LIMIT 200`)
	if answerDBFailure(w, err, "the hidden lines") {
		return
	}
	defer rows.Close()
	list := []map[string]interface{}{}
	for rows.Next() {
		var id, rowID, lobby int
		var kind, reason, by string
		var at sql.NullTime
		if rows.Scan(&id, &kind, &rowID, &lobby, &reason, &by, &at) == nil {
			list = append(list, map[string]interface{}{"kind": kind, "id": rowID, "campaign_id": lobby, "reason": reason, "hidden_by": by, "hidden_at": at.Time})
		}
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"hidden": list, "kinds": []string{"feed", "chat", "observation"}})
}

func adminHideText(w http.ResponseWriter, r *http.Request, by adminCaller) {
	var req struct {
		Kind   string `json:"kind"`   // feed, chat or observation
		ID     int    `json:"id"`     // the line's id (a feed action's id, a chat message's id, an observation's id)
		Reason string `json:"reason"` // why (required): the action log keeps it
		Show   bool   `json:"show"`   // true: put a hidden line's text back
	}
	if !readRequest(w, r, &req) {
		return
	}
	spec, ok := hiddenTextKinds[strings.ToLower(strings.TrimSpace(req.Kind))]
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	reason := strings.TrimSpace(req.Reason)
	switch {
	case !ok:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_kind", "message": "kind is feed, chat or observation. Nothing was changed."})
		return
	case req.ID <= 0:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "id_required", "message": "id is the line's id. Nothing was changed."})
		return
	case reason == "" || len([]rune(reason)) > 300:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "reason_required", "message": "reason is required, up to 300 characters (it goes to the admin action log). Nothing was changed."})
		return
	}
	var lobby int
	err := inTx(func(tx *sql.Tx) error {
		if req.Show {
			var hid int
			var original []byte
			if err := tx.QueryRow(`SELECT id, original FROM hidden_texts WHERE kind = $1 AND row_id = $2 AND shown_at IS NULL FOR UPDATE`, kind, req.ID).Scan(&hid, &original); err != nil {
				return err
			}
			sets := make([]string, len(spec.cols))
			for i, c := range spec.cols {
				sets[i] = c + " = $1::jsonb->>'" + c + "'"
			}
			if err := tx.QueryRow(`UPDATE `+spec.table+` SET `+strings.Join(sets, ", ")+` WHERE id = $2 RETURNING COALESCE(`+spec.lobby+`, 0)`, string(original), req.ID).Scan(&lobby); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE hidden_texts SET shown_at = NOW(), shown_by = $2, show_reason = $3 WHERE id = $1`, hid, by.by(), reason); err != nil {
				return err
			}
			return logAdminChangeIn(tx, "hidden_text", req.ID, kind, "hidden", "shown", by.by(), reason)
		}
		var open int
		tx.QueryRow(`SELECT COUNT(*) FROM hidden_texts WHERE kind = $1 AND row_id = $2 AND shown_at IS NULL`, kind, req.ID).Scan(&open)
		if open > 0 {
			return errAlreadyHidden
		}
		var original []byte
		if err := tx.QueryRow(`SELECT json_build_object(`+hiddenTextJSONPairs(spec.cols)+`)::text, COALESCE(`+spec.lobby+`, 0) FROM `+spec.table+` WHERE id = $1 FOR UPDATE`, req.ID).Scan(&original, &lobby); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO hidden_texts (kind, row_id, lobby_id, original, reason, hidden_by) VALUES ($1, $2, NULLIF($3, 0), $4::jsonb, $5, $6)`,
			kind, req.ID, lobby, string(original), reason, by.by()); err != nil {
			return err
		}
		sets := []string{spec.cols[0] + " = $1"}
		for _, c := range spec.cols[1:] {
			sets = append(sets, c+" = ''")
		}
		if _, err := tx.Exec(`UPDATE `+spec.table+` SET `+strings.Join(sets, ", ")+` WHERE id = $2`, hiddenTextPlaceholder, req.ID); err != nil {
			return err
		}
		return logAdminChangeIn(tx, "hidden_text", req.ID, kind, "shown", "hidden", by.by(), reason)
	})
	switch {
	case errors.Is(err, errAlreadyHidden):
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "already_hidden", "message": "That line is hidden already. Nothing was changed."})
		return
	case errors.Is(err, sql.ErrNoRows):
		what := "There is no such line"
		if req.Show {
			what = "That line isn't hidden"
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": what + ". Nothing was changed."})
		return
	case answerDBFailure(w, err, "the line"):
		return
	}
	state := "hidden"
	if req.Show {
		state = "shown"
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "kind": kind, "id": req.ID, "campaign_id": lobby, "state": state})
}

var errAlreadyHidden = errors.New("already hidden")

// hiddenTextJSONPairs: 'col', col, ... for json_build_object.
func hiddenTextJSONPairs(cols []string) string {
	var parts []string
	for _, c := range cols {
		parts = append(parts, "'"+c+"', "+c)
	}
	return strings.Join(parts, ", ")
}
