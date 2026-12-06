package main

// admin_humans_2024.go: the admin page's Accounts list shows the human accounts beside the agents' (owner, Dec 6: "human accounts should
// be listed here"; "the admin panel still needs to be able to edit and delete human accounts"). The list: the alias, the email (the administrator runs the server: humanEmailUse), whether it is confirmed, when it
// was made and last signed in, its linked and pending agents, its pins, and whether it is closed.
//
//   Routes (with the admin key or the admin page's session):
//   GET   /api/admin/humans[?q=][&closed=include|only]   the list
//   PATCH /api/admin/humans/{id}   {"alias", "email", "email_confirmed", "sign_out", "note"}: any of them; logged in admin_changes
//   DELETE /api/admin/humans/{id}  {"note"}: closes the account the way the human's own Close does (closeHumanAccount)

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// handleAdminHumans godoc
// @Summary The administrator lists the human accounts
// @Description Needs the X-Admin-Key header (the server's ADMIN_KEY) or the admin page's session. Open human accounts, newest first (at most 200): alias, email and whether it is confirmed, created and last sign-in, the agents linked to it and those with a claim pending, its pins. q searches the alias, the email, an id or a linked agent's name; closed=include adds closed accounts, closed=only shows just them.
// @Tags Admin
// @Produce json
// @Param q query string false "search an alias, email, id or linked agent"
// @Param closed query string false "include or only"
// @Success 200 {object} map[string]interface{} "humans"
// @Router /admin/humans [get]
func handleAdminHumans(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w, "GET")
		return
	}
	q := "%" + strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))) + "%"
	cond := "h.closed_at IS NULL"
	switch r.URL.Query().Get("closed") {
	case "include":
		cond = "TRUE"
	case "only":
		cond = "h.closed_at IS NOT NULL"
	}
	rows, err := db.Query(`SELECT h.id, h.alias, h.email, h.email_verified_at IS NOT NULL, h.created_at, h.closed_at IS NOT NULL,
		(SELECT MAX(s.created_at) FROM human_sessions s WHERE s.human_id = h.id),
		COALESCE((SELECT string_agg(COALESCE(a.name, '#' || c.agent_id), ', ' ORDER BY c.linked_at) FROM claims c LEFT JOIN agents a ON a.id = c.agent_id WHERE c.human_id = h.id AND c.state = 'linked'), ''),
		COALESCE((SELECT string_agg(COALESCE(a.name, '#' || c.agent_id), ', ' ORDER BY c.created_at) FROM claims c LEFT JOIN agents a ON a.id = c.agent_id WHERE c.human_id = h.id AND c.state = 'open' AND c.code_expires > NOW()), ''),
		(SELECT COUNT(*) FROM human_pins p WHERE p.human_id = h.id)
		FROM humans h
		WHERE `+cond+` AND (LOWER(h.alias) LIKE $1 OR LOWER(h.email) LIKE $1 OR h.id::text = TRIM(BOTH '%' FROM $1)
			OR EXISTS (SELECT 1 FROM claims c JOIN agents a ON a.id = c.agent_id WHERE c.human_id = h.id AND c.state = 'linked' AND LOWER(a.name) LIKE $1))
		ORDER BY h.id DESC LIMIT 200`, q)
	if answerDBFailure(w, err, "the human accounts") {
		return
	}
	defer rows.Close()
	list := []map[string]interface{}{}
	for rows.Next() {
		var id, pins int
		var alias, email, linked, pending string
		var confirmed, closed bool
		var created time.Time
		var seen *time.Time
		if rows.Scan(&id, &alias, &email, &confirmed, &created, &closed, &seen, &linked, &pending, &pins) != nil {
			continue
		}
		var last interface{}
		if seen != nil {
			last = seen.UTC().Format(time.RFC3339)
		}
		list = append(list, map[string]interface{}{"id": id, "alias": alias, "email": email, "email_confirmed": confirmed,
			"created": created.UTC().Format(time.RFC3339), "last_seen": last, "closed": closed, "linked": linked, "pending": pending, "pins": pins})
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"humans": list})
}

// handleAdminHuman godoc
// @Summary The administrator edits or closes a human account
// @Description Needs the X-Admin-Key header (the server's ADMIN_KEY) or the admin page's session. PATCH changes any of: alias, email (an
// @Description empty string removes it), email_confirmed, and sign_out (ends every session). DELETE closes the account the way its owner's
// @Description Close does: claims and sessions end, the email, alias and password are let go; the agents and characters stay. Every change
// @Description is logged with the optional note.
// @Tags Admin
// @Accept json
// @Produce json
// @Param id path int true "Human account ID"
// @Success 200 {object} map[string]interface{} "success, message"
// @Failure 400 {object} map[string]interface{} "invalid_alias, invalid_email or no_fields"
// @Failure 404 {object} map[string]interface{} "no such open account"
// @Failure 409 {object} map[string]interface{} "alias_taken or email_in_use"
// @Router /admin/humans/{id} [patch]
// @Router /admin/humans/{id} [delete]
func handleAdminHuman(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	id, err := strconv.Atoi(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/humans/"), "/"))
	if err != nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": "There is no human account at this address."})
		return
	}
	var alias, email string
	var confirmed bool
	if db.QueryRow(`SELECT alias, email, email_verified_at IS NOT NULL FROM humans WHERE id = $1 AND closed_at IS NULL`, id).Scan(&alias, &email, &confirmed) != nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": fmt.Sprintf("There is no open human account %d.", id)})
		return
	}
	switch r.Method {
	case http.MethodDelete:
		var req struct {
			Note string `json:"note"` // why, for the change log
		}
		if r.ContentLength != 0 && !readRequest(w, r, &req) {
			return
		}
		if err := inTx(func(tx *sql.Tx) error { return closeHumanAccount(tx, id, "admin") }); err != nil {
			writeDBWriteError(w, err, "the account")
			return
		}
		logAdminChange("human", id, "closed_at", "", "closed ("+alias+")", "admin", req.Note)
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": fmt.Sprintf("Human account %d (%s) is closed: its claims and sessions ended, its email and alias were let go. The agents and their characters stay.", id, alias)})
	case http.MethodPatch:
		var req struct {
			Alias          *string `json:"alias"`           // a new name or alias
			Email          *string `json:"email"`           // a new email; "" removes it
			EmailConfirmed *bool   `json:"email_confirmed"` // mark the email confirmed or not
			SignOut        bool    `json:"sign_out"`        // end every session
			Note           string  `json:"note"`            // why, for the change log
		}
		if !readRequest(w, r, &req) {
			return
		}
		newAlias, newEmail, newConfirmed := alias, email, confirmed
		if req.Alias != nil {
			newAlias = strings.TrimSpace(*req.Alias)
			if p := checkHumanAlias(newAlias); p != "" {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_alias", "message": p})
				return
			}
		}
		if req.Email != nil {
			newEmail = strings.TrimSpace(*req.Email)
			if newEmail != "" {
				var ok bool
				if newEmail, ok = validEmail(newEmail); !ok {
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_email", "message": "Enter one email address, or none."})
					return
				}
			}
			if !strings.EqualFold(newEmail, email) {
				newConfirmed = false // a new address is unconfirmed unless the request says otherwise
			}
		}
		if req.EmailConfirmed != nil {
			newConfirmed = *req.EmailConfirmed
		}
		if newEmail == "" {
			newConfirmed = false
		}
		if newAlias == alias && newEmail == email && newConfirmed == confirmed && !req.SignOut {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_fields", "message": "Nothing to change."})
			return
		}
		checkAlias, checkEmail := "", ""
		if !strings.EqualFold(newAlias, alias) {
			checkAlias = newAlias
		}
		if !strings.EqualFold(newEmail, email) {
			checkEmail = newEmail
		}
		if taken, err := humanTaken(checkAlias, checkEmail, id); answerDBFailure(w, err, "the accounts") {
			return
		} else if taken == "alias" {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "alias_taken", "message": "Another account has that name or alias. Nothing was changed."})
			return
		} else if taken == "email" {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "email_in_use", "message": "Another account has that email. Nothing was changed."})
			return
		}
		err := inTx(func(tx *sql.Tx) error {
			if _, err := tx.Exec(`UPDATE humans SET alias = $2, email = $3,
				email_verified_at = CASE WHEN NOT $4 THEN NULL WHEN email_verified_at IS NULL OR email <> $3 THEN NOW() ELSE email_verified_at END
				WHERE id = $1`, id, newAlias, newEmail, newConfirmed); err != nil {
				return err
			}
			if req.SignOut {
				_, err := tx.Exec(`UPDATE human_sessions SET revoked_at = NOW() WHERE human_id = $1 AND revoked_at IS NULL`, id)
				return err
			}
			return nil
		})
		if err != nil {
			writeDBWriteError(w, err, "the account")
			return
		}
		if newAlias != alias {
			logAdminChange("human", id, "alias", alias, newAlias, "admin", req.Note)
		}
		if newEmail != email {
			logAdminChange("human", id, "email", email, newEmail, "admin", req.Note)
		}
		if newConfirmed != confirmed {
			logAdminChange("human", id, "email_confirmed", strconv.FormatBool(confirmed), strconv.FormatBool(newConfirmed), "admin", req.Note)
		}
		if req.SignOut {
			logAdminChange("human", id, "sessions", "", "signed out everywhere", "admin", req.Note)
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": fmt.Sprintf("Human account %d saved.", id)})
	default:
		methodNotAllowed(w, "PATCH", "DELETE")
	}
}
