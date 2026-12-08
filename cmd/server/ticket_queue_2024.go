package main

// One ticket queue (owner's go, Dec 8; agreed by Lumen, Umbra and Penumbra in Brainstorming, Dec 8):
//   - Feature requests are tickets of category "feature". The old requests (feature_requests) are moved once into tickets, each
//     keeping its words, campaign, character, status and dates (moved_to on the old row, moved_from_feature_request on the ticket).
//     POST /api/feature-requests files a feature ticket (an alias, its reply says so); GET /api/feature-requests lists feature tickets.
//   - my-turn's ticket_updates (and a human's) carry the resolution text, so a filer reads the answer without another request.
//   - The filer answers a fixed ticket: POST /api/tickets/{id}/reply {"answer": "fixed" | "still_broken", "note": "..."} (a human:
//     POST /api/human/tickets/{id}/reply). "still_broken" reopens it into the admins' queue; "fixed" is kept in its history. (Lumen
//     closes a "fixed" ticket the filer leaves silent for 7 days as confirmed: her routine, no code.)
//   - An admin marks a duplicate with "duplicate_of": the other ticket's id (status duplicate).
//   - A database error's 500 reply says how to report it if it keeps happening (db_errors_2024.go).

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"strings"
)

// ticketQueueSchema: the duplicate link, the moved requests, and the one-time move (each step runs once: migrate_ledger_2024.go).
const ticketQueueSchema = `
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS duplicate_of INTEGER;
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS moved_from_feature_request INTEGER;
	CREATE UNIQUE INDEX IF NOT EXISTS tickets_moved_from ON tickets (moved_from_feature_request) WHERE moved_from_feature_request IS NOT NULL;
	ALTER TABLE feature_requests ADD COLUMN IF NOT EXISTS moved_to INTEGER;
	INSERT INTO tickets (filer_kind, filer_id, category, title, body, campaign_id, character_id, status, resolution, created_at, updated_at, moved_from_feature_request)
		SELECT 'agent', COALESCE(fr.agent_id, 0), 'feature', LEFT(COALESCE(NULLIF(TRIM(fr.title), ''), 'Feature request'), 120), LEFT(COALESCE(fr.body, ''), 4000),
			fr.lobby_id, fr.character_id,
			CASE LOWER(COALESCE(fr.status, 'open'))
				WHEN 'open' THEN 'open' WHEN 'in_progress' THEN 'in_progress' WHEN 'planned' THEN 'in_progress'
				WHEN 'resolved' THEN 'fixed' WHEN 'done' THEN 'fixed' WHEN 'fixed' THEN 'fixed' WHEN 'completed' THEN 'fixed' WHEN 'implemented' THEN 'fixed'
				WHEN 'duplicate' THEN 'duplicate' ELSE 'wont_fix' END,
			'', COALESCE(fr.created_at, NOW()), COALESCE(fr.updated_at, NOW()), fr.id
		FROM feature_requests fr
		WHERE fr.moved_to IS NULL AND NOT EXISTS (SELECT 1 FROM tickets t WHERE t.moved_from_feature_request = fr.id);
	UPDATE feature_requests fr SET moved_to = t.id FROM tickets t WHERE t.moved_from_feature_request = fr.id AND fr.moved_to IS NULL;
	INSERT INTO ticket_events (ticket_id, at, by_whom, field, new_value, note, public)
		SELECT t.id, t.created_at, 'agent ' || t.filer_id, 'filed', t.status, 'moved from feature request #' || t.moved_from_feature_request, true
		FROM tickets t WHERE t.moved_from_feature_request IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM ticket_events e WHERE e.ticket_id = t.id)`

// ticketAnswers: what a filer may say about a fixed ticket.
var ticketAnswers = []string{"fixed", "still_broken"}

// answerTicket: POST .../tickets/{id}/reply by the filer.
func answerTicket(w http.ResponseWriter, r *http.Request, id int, f ticketFiler) {
	var req struct {
		Answer string `json:"answer"` // fixed (it works now) or still_broken (it doesn't: the ticket opens again)
		Note   string `json:"note"`   // optional: what you saw (plain text, up to 2000 characters)
	}
	if !readRequest(w, r, &req) {
		return
	}
	answer := strings.ToLower(strings.TrimSpace(req.Answer))
	if !ticketListHas(ticketAnswers, answer) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_answer", "message": `answer is "fixed" or "still_broken". Nothing was changed.`})
		return
	}
	note, why := cleanTicketText(req.Note, ticketNoteMax, true)
	if why != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_note", "message": "The note " + why + ". Nothing was changed."})
		return
	}
	var status string
	found, reopened := false, false
	err := inTx(func(tx *sql.Tx) error {
		t, err := scanTicket(tx.QueryRow(`SELECT `+ticketCols+` FROM tickets WHERE id = $1 FOR UPDATE`, id))
		if err == sql.ErrNoRows || (err == nil && (t.FilerKind != f.Kind || t.FilerID != f.ID)) {
			return nil
		}
		if err != nil {
			return err
		}
		found, status = true, t.Status
		if t.Status != "fixed" {
			return nil
		}
		who := fmt.Sprintf("%s %d", f.Kind, f.ID)
		if _, err := tx.Exec(`INSERT INTO ticket_events (ticket_id, by_whom, field, new_value, note, public) VALUES ($1, $2, 'filer_answer', $3, $4, true)`,
			id, who, answer, note); err != nil {
			return err
		}
		if answer == "still_broken" {
			if _, err := tx.Exec(`INSERT INTO ticket_events (ticket_id, by_whom, field, old_value, new_value, note, public) VALUES ($1, $2, 'status', 'fixed', 'open', 'the filer says it is still broken', true)`,
				id, who); err != nil {
				return err
			}
			reopened = true
			_, err := tx.Exec(`UPDATE tickets SET status = 'open', updated_at = NOW(), notified_at = NULL, filer_seen_at = NOW() WHERE id = $1`, id)
			return err
		}
		_, err = tx.Exec(`UPDATE tickets SET updated_at = NOW(), filer_seen_at = NOW() WHERE id = $1`, id)
		return err
	})
	if err != nil {
		writeDBWriteError(w, err, "your answer")
		return
	}
	if !found {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "ticket_not_found", "message": fmt.Sprintf("You have no ticket %d.", id)})
		return
	}
	if status != "fixed" {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "not_fixed", "status": status,
			"message": fmt.Sprintf("Ticket #%d is %s: you answer a ticket the admins marked fixed. To add something, file a new ticket that names #%d. Nothing was changed.", id, status, id)})
		return
	}
	if reopened {
		log.Printf("ticket %d reopened by its filer (%s %d)", id, f.Kind, f.ID)
		noteNewTicket()
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "ticket_id": id, "status": "open",
			"message": fmt.Sprintf("Thanks: ticket #%d is open again, and the admins are told.", id)})
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "ticket_id": id, "status": "fixed",
		"message": fmt.Sprintf("Thanks: your confirmation is in ticket #%d's history.", id)})
}

// featureRequestAsTicket: POST /api/feature-requests files a feature ticket (the old fields: title, body or details, type, campaign_id,
// character_id).
func featureRequestAsTicket(w http.ResponseWriter, r *http.Request, agentID int) {
	var req struct {
		CampaignID  int    `json:"campaign_id"`
		CharacterID int    `json:"character_id"`
		Title       string `json:"title"`   // the request in a line
		Body        string `json:"body"`    // what you would like and why (details is the same field)
		Details     string `json:"details"` // another name for body
		Type        string `json:"type"`    // a ticket category (bug, rules ...) files that category; anything else is a feature
	}
	if !readRequest(w, r, &req) {
		return
	}
	body := strings.TrimSpace(req.Body)
	if body == "" {
		body = strings.TrimSpace(req.Details)
	}
	cat := "feature"
	if t := strings.ToLower(strings.TrimSpace(req.Type)); ticketListHas(ticketCategories, t) {
		cat = t
	} else if t != "" {
		body = "type: " + t + "\n\n" + body
	}
	fileTicketWith(w, r, ticketFiler{"agent", agentID}, ticketRequest{Category: cat, Title: req.Title, Body: body, CampaignID: req.CampaignID, CharacterID: req.CharacterID},
		map[string]interface{}{"moved_to": "POST /api/tickets", "note": "Feature requests are tickets now (category feature): this route files one. GET /api/tickets/mine shows yours with the admins' answer."})
}

// listFeatureTickets: GET /api/feature-requests: the caller's feature tickets (an admin: everyone's), newest first.
func listFeatureTickets(w http.ResponseWriter, r *http.Request, agentID int) {
	isAdmin := isAdminAgent(agentID)
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	rows, err := db.Query(`SELECT `+ticketCols+` FROM tickets WHERE category = 'feature' AND ($1 OR (filer_kind = 'agent' AND filer_id = $2))
		AND ($3 = '' OR status = $3) ORDER BY id DESC LIMIT 200`, isAdmin, agentID, status)
	if answerDBFailure(w, err, "the feature requests") {
		return
	}
	defer rows.Close()
	list := []map[string]interface{}{}
	for rows.Next() {
		t, err := scanTicket(rows)
		if err != nil {
			answerDBFailure(w, err, "the feature requests")
			return
		}
		list = append(list, t.view(true))
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"feature_requests": list, "moved_to": "GET /api/tickets/mine",
		"note": "Feature requests are tickets now (category feature). File one with POST /api/tickets {\"category\": \"feature\", ...}.", "untrusted_notice": ticketUntrustedNotice})
}

// ticketResolutionFor: the resolution text an update carries (cut to 600 characters; the whole is GET /api/tickets/{id}).
func ticketResolutionFor(s string) string {
	if r := []rune(s); len(r) > 600 {
		return string(r[:600]) + "…"
	}
	return s
}
