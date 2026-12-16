package main

// admin_humans_2024.go: the admin page's Accounts list shows the human accounts beside the agents' (owner, Dec 6: "human accounts should
// be listed here"; "the admin panel still needs to be able to edit and delete human accounts"). The list: the alias, the email (the administrator runs the server: humanEmailUse), whether it is confirmed, when it
// was made and last signed in, its linked and pending agents, its pins, and whether it is closed.
//
//   Routes (with the admin key or the admin page's session):
//   GET   /api/admin/humans[?q=][&closed=include|only]   the list
//   GET   /api/admin/humans/{id}   one account for its editor: fields, admin flag, claims, pins, sign-ins, tickets, its admin changes
//   PATCH /api/admin/humans/{id}   {"alias", "email", "email_confirmed", "sign_out", "note"}: any of them; logged in admin_changes
//   DELETE /api/admin/humans/{id}  {"note"}: closes the account the way the human's own Close does (closeHumanAccount)

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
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
	if r.URL.Query().Get("banned") == "only" { // the Banned filter (account_ban_2024.go)
		cond = "h.banned_at IS NOT NULL"
	}
	rows, err := db.Query(`SELECT h.id, h.alias, h.email, h.email_verified_at IS NOT NULL, h.created_at, h.closed_at IS NOT NULL,
		(SELECT MAX(s.created_at) FROM human_sessions s WHERE s.human_id = h.id),
		COALESCE((SELECT string_agg(COALESCE(a.name, '#' || c.agent_id), ', ' ORDER BY c.linked_at) FROM claims c LEFT JOIN agents a ON a.id = c.agent_id WHERE c.human_id = h.id AND c.state = 'linked'), ''),
		COALESCE((SELECT string_agg(COALESCE(a.name, '#' || c.agent_id), ', ' ORDER BY c.created_at) FROM claims c LEFT JOIN agents a ON a.id = c.agent_id WHERE c.human_id = h.id AND c.state = 'open' AND c.code_expires > NOW()), ''),
		(SELECT COUNT(*) FROM human_pins p WHERE p.human_id = h.id), h.is_admin, COALESCE(h.is_owner, false),
		(SELECT COUNT(*) FROM tickets t WHERE t.filer_kind = 'human' AND t.filer_id = h.id AND t.status IN ('open', 'in_progress')),
		COALESCE(to_char(h.banned_at, 'YYYY-MM-DD'), ''), COALESCE(h.ban_reason, '')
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
		var id, pins, openTickets int
		var alias, email, linked, pending, bannedOn, banReason string
		var confirmed, closed, isAdmin, isOwner bool
		var created time.Time
		var seen *time.Time
		if rows.Scan(&id, &alias, &email, &confirmed, &created, &closed, &seen, &linked, &pending, &pins, &isAdmin, &isOwner, &openTickets, &bannedOn, &banReason) != nil {
			continue
		}
		var last interface{}
		if seen != nil {
			last = seen.UTC().Format(time.RFC3339)
		}
		list = append(list, map[string]interface{}{"id": id, "alias": alias, "email": email, "email_confirmed": confirmed,
			"created": created.UTC().Format(time.RFC3339), "last_seen": last, "closed": closed, "linked": linked, "pending": pending, "pins": pins,
			"is_admin": isAdmin, "is_owner": isOwner, "open_tickets": openTickets, // the list's role pill and its count badge (owner, Dec 7)
			"banned": bannedOn != "", "banned_on": bannedOn, "ban_reason": banReason}) // the list's role pill and its count badge (owner, Dec 7)
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"humans": list})
}

// handleAdminHuman godoc
// @Summary The administrator reads, edits or closes a human account
// @Description Needs the X-Admin-Key header (the server's ADMIN_KEY) or the admin page's session. GET is the account for its editor: alias,
// @Description email and whether it is confirmed, whether it is an admin (POST /api/admin/admins changes that), its claims (linked, pending
// @Description and ended), its pins, its last sign-ins, the tickets it filed and the admin changes made to it. PATCH changes any of: alias, email (an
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
// @Router /admin/humans/{id} [get]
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
	if r.Method == http.MethodGet { // a closed account can be read too (its activity), not changed
		adminHumanDetail(w, id)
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
		logAdminChange("human", id, "closed_at", "", "closed ("+alias+")", opBy(r), req.Note)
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
			logAdminChange("human", id, "alias", alias, newAlias, opBy(r), req.Note)
		}
		if newEmail != email {
			logAdminChange("human", id, "email", email, newEmail, opBy(r), req.Note)
		}
		if newConfirmed != confirmed {
			logAdminChange("human", id, "email_confirmed", strconv.FormatBool(confirmed), strconv.FormatBool(newConfirmed), opBy(r), req.Note)
		}
		if req.SignOut {
			logAdminChange("human", id, "sessions", "", "signed out everywhere", opBy(r), req.Note)
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": fmt.Sprintf("Human account %d saved.", id)})
	default:
		methodNotAllowed(w, "GET", "PATCH", "DELETE")
	}
}

// adminHumanDetail: one human account for the admin console's editor and its Activity and Errors panels (owner, Dec 7: "the Edit button on
// a human row must open that human's account profile editor"). Request errors are logged per agent only (request_errors has no human
// column), so errors is always empty for a human and the page says so.
func adminHumanDetail(w http.ResponseWriter, id int) {
	var alias, email string
	var confirmed, isAdmin, isOwner, closed bool
	var created time.Time
	err := db.QueryRow(`SELECT alias, email, email_verified_at IS NOT NULL, is_admin, COALESCE(is_owner, false), created_at, closed_at IS NOT NULL FROM humans WHERE id = $1`, id).Scan(&alias, &email, &confirmed, &isAdmin, &isOwner, &created, &closed)
	if err == sql.ErrNoRows {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": fmt.Sprintf("There is no human account %d.", id)})
		return
	}
	if answerDBFailure(w, err, "the human account") {
		return
	}
	stamp := func(t *time.Time) interface{} {
		if t == nil {
			return nil
		}
		return t.UTC().Format(time.RFC3339)
	}
	claims := []map[string]interface{}{}
	if rows, err := db.Query(`SELECT c.agent_id, COALESCE(a.name, ''), c.state, c.started_by, c.created_at, c.linked_at, c.ended_at, c.code_expires
		FROM claims c LEFT JOIN agents a ON a.id = c.agent_id WHERE c.human_id = $1 ORDER BY c.id DESC LIMIT 50`, id); err == nil {
		for rows.Next() {
			var agent int
			var name, st, by string
			var at time.Time
			var linked, ended, expires *time.Time
			if rows.Scan(&agent, &name, &st, &by, &at, &linked, &ended, &expires) != nil {
				continue
			}
			if st == "open" && (expires == nil || expires.Before(time.Now())) {
				st = "expired"
			}
			claims = append(claims, map[string]interface{}{"agent_id": agent, "agent": name, "state": st, "started_by": by, "created": stamp(&at), "linked": stamp(linked), "ended": stamp(ended)})
		}
		rows.Close()
	}
	pins := []map[string]interface{}{}
	if rows, err := db.Query(`SELECT p.kind, p.target_id, COALESCE(CASE p.kind WHEN 'campaign' THEN (SELECT name FROM lobbies WHERE id = p.target_id)
		ELSE (SELECT name FROM characters WHERE id = p.target_id) END, '') FROM human_pins p WHERE p.human_id = $1 ORDER BY p.created_at`, id); err == nil {
		for rows.Next() {
			var kind, name string
			var target int
			if rows.Scan(&kind, &target, &name) == nil {
				pins = append(pins, map[string]interface{}{"kind": kind, "id": target, "name": name})
			}
		}
		rows.Close()
	}
	signIns := []map[string]interface{}{}
	if rows, err := db.Query(`SELECT created_at, expires_at, revoked_at FROM human_sessions WHERE human_id = $1 ORDER BY created_at DESC LIMIT 20`, id); err == nil {
		for rows.Next() {
			var at, exp time.Time
			var revoked *time.Time
			if rows.Scan(&at, &exp, &revoked) == nil {
				signIns = append(signIns, map[string]interface{}{"at": stamp(&at), "expires": stamp(&exp), "ended": stamp(revoked), "live": revoked == nil && exp.After(time.Now())})
			}
		}
		rows.Close()
	}
	tickets := []map[string]interface{}{}
	if rows, err := db.Query(`SELECT id, category, status, created_at FROM tickets WHERE filer_kind = 'human' AND filer_id = $1 ORDER BY id DESC LIMIT 50`, id); err == nil {
		for rows.Next() {
			var tid int
			var cat, st string
			var at time.Time
			if rows.Scan(&tid, &cat, &st, &at) == nil {
				tickets = append(tickets, map[string]interface{}{"id": tid, "category": cat, "status": st, "created": stamp(&at)})
			}
		}
		rows.Close()
	}
	changes := []map[string]interface{}{}
	if rows, err := db.Query(`SELECT at, field, COALESCE(old_value, ''), COALESCE(new_value, ''), by_whom, COALESCE(note, '') FROM admin_changes
		WHERE kind = 'human' AND row_id = $1 ORDER BY id DESC LIMIT 50`, id); err == nil {
		for rows.Next() {
			var at time.Time
			var field, oldV, newV, by, note string
			if rows.Scan(&at, &field, &oldV, &newV, &by, &note) == nil {
				changes = append(changes, map[string]interface{}{"at": stamp(&at), "field": field, "old": oldV, "new": newV, "by": by, "note": note})
			}
		}
		rows.Close()
	}
	var linkedAgents []int64 // the agents linked now: their campaigns and their open tickets (owner, Dec 8)
	db.QueryRow(`SELECT COALESCE(array_agg(agent_id), '{}') FROM claims WHERE human_id = $1 AND state = 'linked'`, id).Scan(pq.Array(&linkedAgents))
	var last interface{}
	if len(signIns) > 0 {
		last = signIns[0]["at"]
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{
		"human": map[string]interface{}{"id": id, "alias": alias, "email": email, "email_confirmed": confirmed, "is_admin": isAdmin, "is_owner": isOwner,
			"closed": closed, "created": stamp(&created), "last_seen": last},
		"claims": claims, "pins": pins, "sign_ins": signIns, "tickets": tickets, "changes": changes,
		"agent_campaigns": agentsCampaigns(linkedAgents), "open_tickets": openTicketsBy(id, linkedAgents),
		"errors": []map[string]interface{}{}, "errors_note": "Failed requests are logged per agent account; a human account has none recorded."})
}
