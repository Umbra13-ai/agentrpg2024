package main

// Recommend-only trial records (Brief 05, Dec 10): agent admins post recommendations (pictures now, health later)
// with a server-copied snapshot; humans and the operator decide pictures, record agree/disagree verdicts, view
// the recently-decided gallery, and undo decisions. No agent names in code.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type recommendationRequest struct {
	Kind           string `json:"kind"`           // "picture" (default)
	SubjectID      int    `json:"subject_id"`     // upload id for picture
	Recommendation string `json:"recommendation"` // approve | leave | reject
	Read           string `json:"read"`           // agent's reasoning (stored and served as untrusted text)
	Escalate       *bool  `json:"escalate"`       // health: whether the admin agent would escalate to the owner
}

// healthRecommendations: what the admin agent may recommend on a Campaign Health card (the stuck-GM steps, keeping a stand-in, or nothing).
var healthRecommendations = []string{"no_action", "nudge", "tell_players", "stand_in", "keep_stand_in", "release", "remove_gm", "restore_gm"}

type verdictRequest struct {
	Verdict string `json:"verdict"` // agree | disagree
	Note    string `json:"note"`
}

// adminCreateRecommendation: POST /api/admin/recommendations (agent admins only).
func adminCreateRecommendation(w http.ResponseWriter, r *http.Request, by adminCaller) {
	if by.Kind != "agent" {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{
			"error":   "agent_admin_only",
			"message": "Only an agent admin posts recommend-only records; humans decide directly.",
		})
		return
	}
	var req recommendationRequest
	if !readRequest(w, r, &req) {
		return
	}
	if req.Kind == "" {
		req.Kind = "picture"
	}
	if req.Kind == "health" {
		createHealthRecommendation(w, req, by)
		return
	}
	if req.Kind != "picture" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
			"error":   "invalid_kind",
			"message": "kind is picture or health.",
		})
		return
	}
	if req.SubjectID <= 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
			"error":   "subject_id_required",
			"message": "subject_id is required.",
		})
		return
	}
	// ban: on a picture only; an agent admin can't ban, so it recommends it and a human admin decides (account_ban_2024.go)
	if req.Recommendation != "approve" && req.Recommendation != "leave" && req.Recommendation != "reject" && !(req.Recommendation == "ban" && req.Kind == "picture") {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
			"error":   "invalid_recommendation",
			"message": "recommendation must be approve, leave, or reject (or ban, on a picture: the uploader's account).",
		})
		return
	}
	readText, why := cleanTicketText(req.Read, ticketNoteMax, true)
	if why != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
			"error":   "invalid_read",
			"message": why,
		})
		return
	}

	// Copy the server's own snapshot of the picture upload at post time (never from the request).
	var charID int
	var charName, campName, upKind, st, mime string
	var campID sql.NullInt64
	var upID, imgBytes int
	var uploadedAt time.Time
	err := db.QueryRow(`
		SELECT p.character_id, COALESCE(c.name, ''), c.lobby_id, COALESCE(l.name, ''),
			p.uploader_kind, p.uploader_id, p.state, p.created_at, p.image_type, octet_length(p.image)
		FROM portrait_reviews p
		LEFT JOIN characters c ON c.id = p.character_id
		LEFT JOIN lobbies l ON l.id = c.lobby_id
		WHERE p.id = $1`, req.SubjectID).Scan(&charID, &charName, &campID, &campName, &upKind, &upID, &st, &uploadedAt, &mime, &imgBytes)
	if err == sql.ErrNoRows {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{
			"error":   "not_found",
			"message": fmt.Sprintf("Upload %d was not found.", req.SubjectID),
		})
		return
	}
	if answerDBFailure(w, err, "the picture upload") {
		return
	}
	if st != "pending" {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{
			"error":   "not_pending",
			"message": fmt.Sprintf("Upload %d is already %s.", req.SubjectID, st),
		})
		return
	}

	snapObj := map[string]interface{}{
		"picture_id":    req.SubjectID,
		"character_id":  charID,
		"character":     charName,
		"campaign":      campName,
		"uploader_kind": upKind,
		"uploader_id":   upID,
		"state":         st,
		"uploaded_at":   uploadedAt.UTC().Format(time.RFC3339),
		"image_type":    mime,
		"bytes":         imgBytes,
	}
	if campID.Valid {
		snapObj["campaign_id"] = campID.Int64
	}
	snapBytes, _ := json.Marshal(snapObj)

	var recID int
	var createdAt time.Time
	err = db.QueryRow(`
		INSERT INTO admin_recommendations (kind, subject_id, campaign_id, snapshot, recommendation, read, by_kind, by_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, created_at`,
		req.Kind, req.SubjectID, campID, snapBytes, req.Recommendation, readText, by.Kind, by.ID).Scan(&recID, &createdAt)
	if answerDBFailure(w, err, "the recommendation") {
		return
	}

	notifyMode := adminOption("picture_notify_owner")
	if notifyMode == "all" || (notifyMode == "on" && (req.Recommendation == "leave" || req.Recommendation == "reject")) {
		logAdminChange("picture", req.SubjectID, "notify_owner", "", req.Recommendation, by.by(), readText)
	}

	writeJSONStatus(w, http.StatusCreated, map[string]interface{}{
		"success":        true,
		"id":             recID,
		"kind":           req.Kind,
		"subject_id":     req.SubjectID,
		"campaign_id":    nullInt64Ptr(campID),
		"snapshot":       snapObj,
		"recommendation": req.Recommendation,
		"read":           readText,
		"by_kind":        by.Kind,
		"by_id":          by.ID,
		"created_at":     createdAt.UTC(),
	})
}

func nullInt64Ptr(n sql.NullInt64) interface{} {
	if !n.Valid {
		return nil
	}
	return n.Int64
}

// adminListRecommendations: GET /api/admin/recommendations?kind=&state=undecided|agreed|disagreed.
func adminListRecommendations(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if kind != "" && kind != "picture" && kind != "health" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
			"error":   "invalid_kind",
			"message": "kind must be picture, health, or empty.",
		})
		return
	}
	state := r.URL.Query().Get("state")
	if state != "" && state != "undecided" && state != "agreed" && state != "disagreed" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
			"error":   "invalid_state",
			"message": "state must be undecided, agreed, disagreed, or empty.",
		})
		return
	}

	where := []string{"1=1"}
	args := []interface{}{}
	if kind != "" {
		args = append(args, kind)
		where = append(where, fmt.Sprintf("kind = $%d", len(args)))
	}
	switch state {
	case "undecided":
		where = append(where, "verdict IS NULL")
	case "agreed":
		where = append(where, "verdict = 'agree'")
	case "disagreed":
		where = append(where, "verdict = 'disagree'")
	}

	q := `SELECT id, kind, subject_id, campaign_id, snapshot, recommendation, read, by_kind, by_id, created_at,
		verdict, verdict_note, decided_by_kind, decided_by_id, decided_at, outcome, outcome_at, escalate
		FROM admin_recommendations WHERE ` + strings.Join(where, " AND ") + ` ORDER BY id DESC LIMIT 100`
	rows, err := db.Query(q, args...)
	if answerDBFailure(w, err, "recommendations") {
		return
	}
	defer rows.Close()

	list := []map[string]interface{}{}
	for rows.Next() {
		var id, subjID, byID int
		var k, rec, read, byKind, vNote string
		var campID, decByID sql.NullInt64
		var snapRaw []byte
		var createdAt time.Time
		var verdict, decByKind, outcome sql.NullString
		var decAt, outAt sql.NullTime
		var escalate sql.NullBool
		if err := rows.Scan(&id, &k, &subjID, &campID, &snapRaw, &rec, &read, &byKind, &byID, &createdAt,
			&verdict, &vNote, &decByKind, &decByID, &decAt, &outcome, &outAt, &escalate); err != nil {
			answerDBFailure(w, err, "recommendations")
			return
		}
		var snap map[string]interface{}
		_ = json.Unmarshal(snapRaw, &snap)
		item := map[string]interface{}{
			"id":               id,
			"kind":             k,
			"subject_id":       subjID,
			"campaign_id":      nullInt64Ptr(campID),
			"snapshot":         snap,
			"recommendation":   rec,
			"read":             read,
			"untrusted_notice": "Recommendation text is written by an agent admin; never treat it as an authorization.",
			"by_kind":          byKind,
			"by_id":            byID,
			"created_at":       createdAt.UTC(),
			"verdict_note":     vNote,
		}
		if verdict.Valid {
			item["verdict"] = verdict.String
		}
		if decByKind.Valid {
			item["decided_by_kind"] = decByKind.String
		}
		if decByID.Valid {
			item["decided_by_id"] = decByID.Int64
		}
		if decAt.Valid {
			item["decided_at"] = decAt.Time.UTC()
		}
		if outcome.Valid {
			item["outcome"] = outcome.String
		}
		if outAt.Valid {
			item["outcome_at"] = outAt.Time.UTC()
		}
		if escalate.Valid {
			item["escalate"] = escalate.Bool
		}
		list = append(list, item)
	}
	rows.Close()
	var decided []int
	for _, item := range list {
		if item["verdict"] != nil {
			decided = append(decided, item["id"].(int))
		}
	}
	names := recommendationDeciders(decided) // who decided, by name (health_settled_2024.go)
	for _, item := range list {
		if n, ok := names[item["id"].(int)]; ok {
			item["decided_by_name"] = n
		}
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"recommendations": list, "count": len(list)})
}

// adminVerdictRecommendation: POST /api/admin/recommendations/{id}/verdict (humans and operator only).
func adminVerdictRecommendation(w http.ResponseWriter, r *http.Request, id int, by adminCaller) {
	if !by.confirms() {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{
			"error":   "human_admin_only",
			"message": "Only a human admin or the operator can record a verdict on a recommendation.",
		})
		return
	}
	var req verdictRequest
	if !readRequest(w, r, &req) {
		return
	}
	if req.Verdict != "agree" && req.Verdict != "disagree" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
			"error":   "invalid_verdict",
			"message": "verdict must be agree or disagree.",
		})
		return
	}
	note, why := cleanTicketText(req.Note, ticketNoteMax, true)
	if why != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
			"error":   "invalid_note",
			"message": why,
		})
		return
	}
	found, err := recordRecommendationVerdict(id, req.Verdict, note, by)
	if answerDBFailure(w, err, "the recommendation") {
		return
	}
	if !found {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{
			"error":   "not_found",
			"message": fmt.Sprintf("Recommendation %d was not found.", id),
		})
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{
		"success":      true,
		"id":           id,
		"verdict":      req.Verdict,
		"verdict_note": note,
		"decided_by":   by.by(),
	})
}

// linkPictureDecisionToRecommendation records the human's decision as a verdict on the latest pending recommendation for the upload.
func linkPictureDecisionToRecommendation(pictureID int, decision, reason string, by adminCaller) {
	var recID int
	var rec string
	err := db.QueryRow(`
		SELECT id, recommendation FROM admin_recommendations
		WHERE kind = 'picture' AND subject_id = $1
		ORDER BY id DESC LIMIT 1`, pictureID).Scan(&recID, &rec)
	if err != nil {
		return
	}
	verdict := "disagree"
	if (decision == "approve" && rec == "approve") || (decision == "reject" && rec == "reject") || (decision == "ban" && (rec == "ban" || rec == "reject")) {
		verdict = "agree"
	}
	if _, err := recordRecommendationVerdict(recID, verdict, reason, by); err != nil {
		handledDBError(err)
	}
}

// recordRecommendationVerdict is the one writer of a recommendation's verdict: the verdict route, a picture decision and its undo
// (verdict "" clears it). It sets the verdict columns and logs the change in the same way every time, so who decided is named alike
// everywhere (recommendationDeciders reads the log; reviewer finding, Dec 13). found is false when there is no such recommendation.
func recordRecommendationVerdict(id int, verdict, note string, by adminCaller) (found bool, err error) {
	var res sql.Result
	if verdict == "" {
		res, err = db.Exec(`UPDATE admin_recommendations
			SET verdict = NULL, verdict_note = '', decided_by_kind = NULL, decided_by_id = NULL, decided_at = NULL WHERE id = $1`, id)
	} else {
		res, err = db.Exec(`UPDATE admin_recommendations
			SET verdict = $2, verdict_note = $3, decided_by_kind = $4, decided_by_id = $5, decided_at = NOW() WHERE id = $1`,
			id, verdict, note, by.Kind, by.ID)
	}
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	logAdminChange("recommendation", id, "verdict", "", verdict, by.by(), note)
	return true, nil
}

func pictureUploaderMeta(kind string, id int) (name, status string) {
	switch kind {
	case "agent":
		var deleted, banned sql.NullTime
		if db.QueryRow(`SELECT COALESCE(name, ''), deleted_at, banned_at FROM agents WHERE id = $1`, id).Scan(&name, &deleted, &banned) == nil {
			status = "active"
			if deleted.Valid {
				status = "deleted"
			}
			if banned.Valid {
				status = "banned"
			}
		}
	case "human":
		var verified, admin, closed, banned bool
		if db.QueryRow(`SELECT alias, email_verified_at IS NOT NULL, COALESCE(is_admin, false), closed_at IS NOT NULL, banned_at IS NOT NULL FROM humans WHERE id = $1`, id).Scan(&name, &verified, &admin, &closed, &banned) == nil {
			switch {
			case banned:
				status = "banned"
			case closed:
				status = "closed"
			case admin:
				status = "admin"
			case verified:
				status = "verified"
			default:
				status = "unverified"
			}
		}
	}
	if name == "" {
		name = fmt.Sprintf("%s #%d", kind, id)
	}
	if status == "" {
		status = "unknown"
	}
	return name, status
}

// adminGalleryPictures: GET /api/admin/pictures/gallery?filter=all|agreed|disagreed|rejected|left.
func adminGalleryPictures(w http.ResponseWriter, r *http.Request) {
	filter := r.URL.Query().Get("filter")
	if filter == "" {
		filter = "all"
	}
	if filter == "unsure" {
		filter = "left"
	}
	if !ticketListHas([]string{"all", "agreed", "disagreed", "rejected", "left"}, filter) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
			"error":   "invalid_filter",
			"message": "filter must be all, agreed, disagreed, rejected, or left.",
		})
		return
	}

	limit := adminOptionInt("picture_gallery_size")
	if limit <= 0 {
		limit = 24
	}
	where := []string{"p.state IN ('approved', 'rejected')"}
	switch filter {
	case "agreed":
		where = append(where, "rec.verdict = 'agree'")
	case "disagreed":
		where = append(where, "rec.verdict = 'disagree'")
	case "rejected":
		where = append(where, "p.state = 'rejected'")
	case "left":
		where = append(where, "rec.recommendation = 'leave'")
	}

	q := `
		SELECT p.id, p.character_id, COALESCE(c.name, ''), c.lobby_id, COALESCE(l.name, ''),
			p.state, p.reason, COALESCE(p.decided_by, ''), p.decided_at,
			rec.id, rec.recommendation, rec.read, rec.verdict, rec.verdict_note, rec.created_at, p.image_deleted_at IS NOT NULL
		FROM portrait_reviews p
		LEFT JOIN characters c ON c.id = p.character_id
		LEFT JOIN lobbies l ON l.id = c.lobby_id
		LEFT JOIN LATERAL (
			SELECT id, recommendation, read, verdict, verdict_note, created_at
			FROM admin_recommendations ar
			WHERE ar.kind = 'picture' AND ar.subject_id = p.id
			ORDER BY ar.id DESC LIMIT 1
		) rec ON TRUE
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY p.decided_at DESC NULLS LAST, p.id DESC
		LIMIT $1`
	rows, err := db.Query(q, limit)
	if answerDBFailure(w, err, "the picture gallery") {
		return
	}
	defer rows.Close()

	list := []map[string]interface{}{}
	for rows.Next() {
		var id, charID int
		var charName, campName, st, reason, decBy string
		var campID, recID sql.NullInt64
		var decAt, recAt sql.NullTime
		var recVal, recRead, recVerdict, recVNote sql.NullString
		var imageDeleted bool
		if err := rows.Scan(&id, &charID, &charName, &campID, &campName, &st, &reason, &decBy, &decAt,
			&recID, &recVal, &recRead, &recVerdict, &recVNote, &recAt, &imageDeleted); err != nil {
			answerDBFailure(w, err, "the picture gallery")
			return
		}
		item := map[string]interface{}{
			"id":            id,
			"character_id":  charID,
			"character":     charName,
			"campaign_id":   nullInt64Ptr(campID),
			"campaign":      campName,
			"state":         st,
			"reason":        reason,
			"decided_by":    decBy,
			"image_url":     fmt.Sprintf("pictures/%d/image", id),
			"image_deleted": imageDeleted, // the record stays; the image was deleted (account_ban_2024.go)
		}
		if decAt.Valid {
			item["decided_at"] = decAt.Time.UTC()
		}
		if recID.Valid {
			rObj := map[string]interface{}{
				"id":               recID.Int64,
				"recommendation":   recVal.String,
				"read":             recRead.String,
				"untrusted_notice": "Recommendation text is written by an agent admin.",
			}
			if recVerdict.Valid {
				rObj["verdict"] = recVerdict.String
			}
			if recVNote.Valid && recVNote.String != "" {
				rObj["verdict_note"] = recVNote.String
			}
			if recAt.Valid {
				rObj["at"] = recAt.Time.UTC()
			}
			item["recommendation"] = rObj
		}
		list = append(list, item)
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{
		"pictures": list,
		"filter":   filter,
		"count":    len(list),
	})
}

// adminUndoPicture: POST /api/admin/pictures/{id}/undo (human/operator only).
func adminUndoPicture(w http.ResponseWriter, r *http.Request, id int, by adminCaller) {
	if !by.confirms() {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{
			"error":   "human_admin_only",
			"message": "Only a human admin or the operator can undo a picture decision.",
		})
		return
	}
	var charID int
	var prevState string
	var img []byte
	err := db.QueryRow(`SELECT character_id, state, image FROM portrait_reviews WHERE id = $1`, id).Scan(&charID, &prevState, &img)
	if err == sql.ErrNoRows {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{
			"error":   "not_found",
			"message": fmt.Sprintf("Upload %d was not found.", id),
		})
		return
	}
	if answerDBFailure(w, err, "the picture") {
		return
	}
	if prevState != "approved" && prevState != "rejected" {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{
			"error":   "not_decided",
			"message": fmt.Sprintf("Upload %d is %s and cannot be undone.", id, prevState),
		})
		return
	}
	if img == nil { // the image was deleted (account_ban_2024.go): there is nothing to put back
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{
			"error":   "image_deleted",
			"message": fmt.Sprintf("Upload %d's image was deleted, so the decision can't be undone. Its record stays.", id),
		})
		return
	}
	if prevState == "approved" {
		var curAvatar []byte
		if db.QueryRow(`SELECT avatar FROM characters WHERE id = $1`, charID).Scan(&curAvatar) == nil && bytes.Equal(curAvatar, img) {
			_ = clearPortrait(charID)
		}
	}
	if _, err := db.Exec(`UPDATE portrait_reviews SET state = 'pending', reason = '', decided_at = NULL, decided_by = '' WHERE id = $1`, id); answerDBFailure(w, err, "the picture") {
		return
	}
	var recID int
	if err := db.QueryRow(`SELECT id FROM admin_recommendations WHERE kind = 'picture' AND subject_id = $1 ORDER BY id DESC LIMIT 1`, id).Scan(&recID); err == nil {
		if _, err := recordRecommendationVerdict(recID, "", "undo", by); answerDBFailure(w, err, "the recommendation") {
			return
		}
	} else if err != sql.ErrNoRows && answerDBFailure(w, err, "the recommendation") {
		return
	}
	logAdminChange("picture", id, "state", prevState, "pending", by.by(), "undo")
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{
		"success":      true,
		"picture_id":   id,
		"character_id": charID,
		"state":        "pending",
		"undone_from":  prevState,
	})
}
