package main

// admin_humans_2024.go: the admin page's Accounts list shows the human accounts beside the agents' (owner, Dec 6: "human accounts should
// be listed here"). Read only: the alias, the email (the administrator runs the server: humanEmailUse), whether it is confirmed, when it
// was made and last signed in, its linked and pending agents, its pins, and whether it is closed.
//
//   Route (with the admin key or the admin page's session): GET /api/admin/humans[?q=][&closed=include|only]

import (
	"net/http"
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
