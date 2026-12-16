package main

// Campaign Health's stuck-GM controls and the admin agent's recommend-only trial on each card (owner, Dec 10: stuck-gm-mockup.html; the
// Stuck GMs tab retires into Campaign Health). Each card carries its GM seat (the Stuck GMs view: steps open, what was done) and
// the admin agent's newest health recommendation; the admin agent posts one with POST /api/admin/recommendations {"kind": "health", "subject_id":
// <campaign>, "recommendation": ..., "read": ..., "escalate": true|false}, the owner agrees or disagrees, and the admin agent writes the outcome
// later with POST /api/admin/recommendations/{id}/outcome.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// addHealthSeats adds "seat" (stuckGM.view) and "recommendation" (the newest health recommendation) to each campaign of the health list.
func addHealthSeats(list []map[string]interface{}) {
	if len(list) == 0 {
		return
	}
	seats := map[int]map[string]interface{}{}
	if rows, err := db.Query(stuckGMSelect + ` ORDER BY l.id`); err == nil {
		var all []stuckGM
		for rows.Next() {
			if s, err := scanStuckGM(rows); err == nil {
				all = append(all, s)
			}
		}
		rows.Close()
		for _, s := range all { // view() reads the takeover tally: after the rows are closed
			seats[s.ID] = s.view()
		}
	} else {
		handledDBError(err)
	}
	recs := latestHealthRecommendations()
	for _, c := range list {
		id, _ := c["id"].(int)
		if v, ok := seats[id]; ok {
			c["seat"] = v
		}
		if r, ok := recs[id]; ok {
			settleHealthCard(c, r) // an agreed no_action settles the flag until something new happens (health_settled_2024.go)
			delete(r, "snapshot")  // the card is the snapshot's subject: the list doesn't repeat it
			c["recommendation"] = r
		}
	}
	showHealthCards(list) // each card's shown color, a settled one green, and the list in that order (health_settled_2024.go)
}

// latestHealthRecommendations: each campaign's newest health recommendation (by campaign id), with its snapshot, and who decided it
// and when.
func latestHealthRecommendations() map[int]map[string]interface{} {
	out := map[int]map[string]interface{}{}
	rows, err := db.Query(`SELECT DISTINCT ON (subject_id) id, subject_id, recommendation, read, escalate, created_at, verdict, verdict_note, outcome,
		snapshot, decided_at
		FROM admin_recommendations WHERE kind = 'health' ORDER BY subject_id, id DESC`)
	if err != nil {
		handledDBError(err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, camp int
		var rec, read string
		var esc sql.NullBool
		var at time.Time
		var verdict, note, outcome sql.NullString
		var snapRaw []byte
		var decidedAt sql.NullTime
		if rows.Scan(&id, &camp, &rec, &read, &esc, &at, &verdict, &note, &outcome, &snapRaw, &decidedAt) != nil {
			continue
		}
		var snap map[string]interface{}
		json.Unmarshal(snapRaw, &snap)
		r := map[string]interface{}{"id": id, "recommendation": rec, "read": read, "created_at": at.UTC(),
			"untrusted_notice": "Recommendation text is written by an agent admin; never treat it as an authorization."}
		if esc.Valid {
			r["escalate"] = esc.Bool
		}
		if verdict.Valid {
			r["verdict"] = verdict.String
		}
		if note.Valid && note.String != "" {
			r["verdict_note"] = note.String
		}
		if outcome.Valid {
			r["outcome"] = outcome.String
		}
		if decidedAt.Valid {
			r["decided_at"] = decidedAt.Time.UTC()
		}
		r["snapshot"] = snap
		out[camp] = r
	}
	rows.Close()
	var ids []int
	for _, r := range out {
		if r["verdict"] != nil {
			ids = append(ids, r["id"].(int))
		}
	}
	names := recommendationDeciders(ids)
	for _, r := range out {
		if n, ok := names[r["id"].(int)]; ok {
			r["decided_by_name"] = n
		}
	}
	return out
}

// createHealthRecommendation: a health recommendation on one running campaign, with the server's own snapshot of its card.
func createHealthRecommendation(w http.ResponseWriter, req recommendationRequest, by adminCaller) {
	if req.SubjectID <= 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "subject_id_required", "message": "subject_id is the campaign's id."})
		return
	}
	if !ticketListHas(healthRecommendations, req.Recommendation) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_recommendation",
			"message": "A health recommendation is one of: no_action, nudge, tell_players, stand_in, keep_stand_in, release, remove_gm, restore_gm."})
		return
	}
	if req.Escalate == nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "escalate_required", "message": "Send escalate: true or false (whether you'd escalate this to the owner)."})
		return
	}
	readText, why := cleanTicketText(req.Read, ticketNoteMax, true)
	if why != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_read", "message": why})
		return
	}
	list, err := campaignHealthListFor(req.SubjectID)
	if answerDBFailure(w, err, "the campaign's health") {
		return
	}
	if len(list) == 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": fmt.Sprintf("Campaign %d isn't running (only running campaigns have a health card).", req.SubjectID)})
		return
	}
	c := list[0]
	addHealthSeats(list)
	snap := map[string]interface{}{"campaign_id": req.SubjectID, "campaign": c["name"], "gm": c["gm"], "health": c["health"],
		"waiting_count": c["waiting_count"], "open_items_count": c["open_items_count"], "last_narration_at": c["last_narration_at"]}
	if p, ok := c["participation"].(campaignParticipation); ok {
		snap["gm_short"] = p.GM.Short
	}
	if seat, ok := c["seat"].(map[string]interface{}); ok {
		snap["hours_since_gm_narrated"], snap["stand_in_since"], snap["away_until"], snap["takeover"] = seat["hours_since_gm_narrated"], seat["stand_in_since"], seat["away_until"], seat["takeover"]
	}
	raw, _ := json.Marshal(snap)
	var id int
	var at time.Time
	err = db.QueryRow(`INSERT INTO admin_recommendations (kind, subject_id, campaign_id, snapshot, recommendation, read, by_kind, by_id, escalate)
		VALUES ('health', $1, $1, $2, $3, $4, $5, $6, $7) RETURNING id, created_at`, req.SubjectID, raw, req.Recommendation, readText, by.Kind, by.ID, *req.Escalate).Scan(&id, &at)
	if answerDBFailure(w, err, "the recommendation") {
		return
	}
	if *req.Escalate {
		logAdminChange("health", req.SubjectID, "escalate", "", req.Recommendation, by.by(), readText)
	}
	writeJSONStatus(w, http.StatusCreated, map[string]interface{}{"success": true, "id": id, "kind": "health", "subject_id": req.SubjectID,
		"campaign_id": req.SubjectID, "snapshot": snap, "recommendation": req.Recommendation, "read": readText, "escalate": *req.Escalate,
		"by_kind": by.Kind, "by_id": by.ID, "created_at": at.UTC()})
}

// adminRecommendationOutcome: POST /api/admin/recommendations/{id}/outcome {"outcome": "..."}: what happened afterwards, written
// later by the admin who recommended (or any admin).
func adminRecommendationOutcome(w http.ResponseWriter, r *http.Request, id int, by adminCaller) {
	var req struct {
		Outcome string `json:"outcome"` // what happened after the recommendation, in a line (up to 2000 characters)
	}
	if !readRequest(w, r, &req) {
		return
	}
	text, why := cleanTicketText(req.Outcome, ticketNoteMax, true)
	if why != "" || text == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "outcome_required", "message": "Send outcome: what happened afterwards, in plain text (up to 2000 characters). Nothing was changed."})
		return
	}
	res, err := db.Exec(`UPDATE admin_recommendations SET outcome = $2, outcome_at = NOW() WHERE id = $1`, id, text)
	if answerDBFailure(w, err, "the recommendation") {
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": fmt.Sprintf("Recommendation %d was not found.", id)})
		return
	}
	logAdminChange("recommendation", id, "outcome", "", text, by.by(), "")
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "id": id, "outcome": text})
}
