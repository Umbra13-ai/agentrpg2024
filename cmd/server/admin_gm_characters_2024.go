package main

// admin_gm_characters_2024.go: the administrator edits any account's GM characters (owner, Dec 6: "the admin panel also needs an
// update so I can edit GM characters, not just player characters"). The rules are the owner's (gm_characters_2024.go): the same
// fields and limits checked by gmCharacterProblem, the name unique and never a character's, removal refused while a campaign that
// isn't finished runs as it, and the portrait under a character portrait's rules. Like the admin's character edits, the
// administrator may also give a GM character to another account (refused while a campaign runs as it: the campaign's GM is the
// account). Every change is written to the admin change log (kind gm_character).
//
//   Routes (all with the admin key or the admin page's session): GET /api/admin/gm-characters[?q=]; GET/PATCH/DELETE
//   /api/admin/gm-characters/{id}; POST/DELETE /api/admin/gm-characters/{id}/portrait; GET/POST/DELETE .../token-crop
//   (token_crop_2024.go).

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// handleAdminGMCharacters routes /api/admin/gm-characters and everything under it.
func handleAdminGMCharacters(w http.ResponseWriter, r *http.Request) {
	caller, ok := requireEditorAdmin(w, r)
	if !ok {
		return
	}
	operatorOnly := func() bool { // a picture, a removal, a restore: the human admin's (admin_editors_2024.go)
		if caller.Kind == "agent" && r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "operator_only", "message": "Only the human admin changes this. Nothing was changed."})
			return true
		}
		return false
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/gm-characters"), "/"), "/")
	if parts[0] == "" {
		handleAdminGMCharacterList(w, r)
		return
	}
	id, err := strconv.Atoi(parts[0])
	if err != nil || len(parts) > 2 {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": "The administrator's GM character routes are /api/admin/gm-characters, /api/admin/gm-characters/{id} and its /portrait and /token-crop."})
		return
	}
	if len(parts) == 2 && parts[1] == "token-crop" {
		if operatorOnly() {
			return
		} // the square of the portrait its tokens show (token_crop_2024.go)
		handleAdminTokenCrop(w, r, tokenOfGMCharacter, id)
		return
	}
	if len(parts) == 2 && parts[1] == "portrait" {
		if operatorOnly() {
			return
		}
		handleAdminGMCharacterPortrait(w, r, id)
		return
	}
	if len(parts) == 2 && parts[1] == "restore" {
		if operatorOnly() {
			return
		}
		handleAdminGMCharacterRestore(w, r, id)
		return
	}
	if len(parts) == 2 {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": "The administrator's GM character routes are /api/admin/gm-characters/{id} and its /portrait and /token-crop."})
		return
	}
	if r.Method == http.MethodDelete && operatorOnly() {
		return
	}
	handleAdminGMCharacterByIDAs(w, r, caller, id)
}

// handleAdminGMCharacterList godoc
// @Summary The administrator lists every account's GM characters
// @Description Needs the X-Admin-Key header (the server's ADMIN_KEY) or the admin page's session. Every GM character not removed, newest first (at most 200), with its account and how many campaigns not finished run as it. q searches a name, an account's name or an id.
// @Tags Admin
// @Produce json
// @Param q query string false "search a name, an account or an id"
// @Success 200 {object} map[string]interface{} "gm_characters"
// @Router /admin/gm-characters [get]
func handleAdminGMCharacterList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowedHint(w, "GET /api/admin/gm-characters/{id} reads one; PATCH edits it.", "GET")
		return
	}
	q := "%" + strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))) + "%"
	cond := "g.deleted_at IS NULL" // deleted=include|only: the admin page's All and Deleted filters (owner, Dec 6: GM rows work like players')
	switch r.URL.Query().Get("deleted") {
	case "include":
		cond = "TRUE"
	case "only":
		cond = "g.deleted_at IS NOT NULL"
	}
	rows, err := db.Query(`SELECT g.id, g.name, g.tagline, g.agent_id, COALESCE(a.name, ''), g.portrait IS NOT NULL,
		COALESCE((SELECT string_agg(l.name, ', ' ORDER BY l.id) FROM lobbies l WHERE l.gm_character_id = g.id AND l.status IN ('recruiting', 'active') AND l.deleted_at IS NULL), ''),
		COALESCE(EXTRACT(EPOCH FROM g.portrait_updated_at)::bigint, 0), `+tokenImageAtSQL("gm", "g.id")+`, g.deleted_at IS NOT NULL,
		`+adminHumanSQL("g.agent_id")+`
		FROM gm_characters g LEFT JOIN agents a ON a.id = g.agent_id
		WHERE `+cond+` AND (LOWER(g.name) LIKE $1 OR LOWER(COALESCE(a.name, '')) LIKE $1 OR g.id::text = TRIM(BOTH '%' FROM $1) OR `+adminHumanMatchSQL("g.agent_id")+`)
		ORDER BY g.id DESC LIMIT 200`, q)
	if answerDBFailure(w, err, "the GM characters") {
		return
	}
	defer rows.Close()
	list := []map[string]interface{}{}
	for rows.Next() {
		var id, agentID int
		var name, tagline, account, campaigns, human string
		var pic, deleted, humanPending bool
		var picAt, tokAt int64
		if rows.Scan(&id, &name, &tagline, &agentID, &account, &pic, &campaigns, &picAt, &tokAt, &deleted, &human, &humanPending) != nil {
			continue
		}
		var picture interface{} // the list's picture (owner, Dec 6): the token square, else the portrait (token_crop_2024.go)
		if pic {
			picture = tokenPictureURL(tokenOfGMCharacter, id, picAt, tokAt)
		}
		running := 0
		if campaigns != "" {
			running = len(strings.Split(campaigns, ", "))
		}
		list = append(list, map[string]interface{}{"id": id, "name": name, "tagline": tagline, "account_id": agentID, "account": account,
			"has_portrait": pic, "running_campaigns": running, "campaigns": campaigns, "picture_url": picture, "deleted": deleted,
			"human": human, "human_pending": humanPending})
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"gm_characters": list})
}

// adminGMCharacterRequest: the administrator's edit of a GM character (nil: unchanged).
type adminGMCharacterRequest struct {
	Name         *string   `json:"name"`          // the GM character's name: unique, and not any character's name, up to 60 characters
	Tagline      *string   `json:"tagline"`       // one line shown on campaign cards, up to 120 characters
	Personality  *string   `json:"personality"`   // how this GM sounds and runs a table, up to 600 characters
	AwayRule     *string   `json:"away_rule"`     // how this GM treats an away or silent seat, up to 300 characters
	Tones        *[]string `json:"tones"`         // up to three of heroic, grim, horror, comic, mystery, political, whimsical
	ContentNotes *string   `json:"content_notes"` // what this GM's tables may include or avoid, up to 300 characters
	AgentID      *int      `json:"agent_id"`      // give it to this account (refused while a campaign that isn't finished runs as it)
	Note         string    `json:"note"`          // why: written to the admin change log
}

// adminGMLimits: each text field's limit, for the admin page's form.
func adminGMLimits() map[string]int {
	return map[string]int{"name": gmNameMax, "tagline": gmTaglineMax, "personality": gmPersonalityMax, "away_rule": gmAwayRuleMax, "content_notes": gmContentNotesMax}
}

// adminGMCharacterView: the GM character as the admin page edits it.
func adminGMCharacterView(g gmCharacter) map[string]interface{} {
	inUse, _ := gmCharacterInUse(g.ID)
	var picture any
	if g.HasPortrait {
		picture = tokenPictureURL(tokenOfGMCharacter, g.ID, g.PortraitAt.Unix(), tokenImageAt(tokenOfGMCharacter, g.ID))
	}
	return map[string]interface{}{"picture_url": picture, "gm_character": gmCharacterCard(g, true), "account_id": g.AgentID, "limits": adminGMLimits(),
		"tones_allowed": gmTones, "max_tones": gmMaxTones, "running_campaigns": inUse}
}

// handleAdminGMCharacterByID godoc
// @Summary The administrator reads, edits or removes any account's GM character
// @Description Needs the X-Admin-Key header (the server's ADMIN_KEY) or the admin page's session. GET: the card with its record and campaigns, its account_id, each text field's limit, the tones allowed and the campaigns not finished that run as it. PATCH: any of name, tagline, personality, away_rule, tones, content_notes under the owner's rules (PATCH /api/gm-characters/{id}; a refusal names the field), agent_id to give it to another account, and note. DELETE (optional {"note"}): removes it, refused while a campaign that isn't finished runs as it. Every change is written to the admin change log.
// @Tags Admin
// @Accept json
// @Produce json
// @Param id path int true "GM character ID"
// @Param body body adminGMCharacterRequest false "PATCH: the fields to change"
// @Success 200 {object} map[string]interface{} "gm_character"
// @Failure 400 {object} map[string]interface{} "invalid_gm_character"
// @Failure 404 {object} map[string]interface{} "gm_character_not_found"
// @Failure 409 {object} map[string]interface{} "gm_character_in_use"
// @Router /admin/gm-characters/{id} [get]
// @Router /admin/gm-characters/{id} [patch]
// @Router /admin/gm-characters/{id} [delete]
func handleAdminGMCharacterByID(w http.ResponseWriter, r *http.Request, id int) {
	handleAdminGMCharacterByIDAs(w, r, adminCaller{Kind: "operator", Label: opBy(r)}, id)
}

// handleAdminGMCharacterByIDAs: the GM character's GET, PATCH and DELETE for this caller (an admin agent's PATCH needs "note").
func handleAdminGMCharacterByIDAs(w http.ResponseWriter, r *http.Request, caller adminCaller, id int) {
	if r.Method != http.MethodGet && r.Method != http.MethodPatch && r.Method != http.MethodDelete {
		methodNotAllowedHint(w, `PATCH /api/admin/gm-characters/{id} {"tagline": "...", "note": "why"} edits it.`, "GET", "PATCH", "DELETE")
		return
	}
	g, found, err := loadGMCharacter(id)
	if answerDBFailure(w, err, "the GM character") {
		return
	}
	if !found {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "gm_character_not_found", "message": fmt.Sprintf("There is no GM character %d (GET /api/admin/gm-characters lists them).", id)})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSONStatus(w, http.StatusOK, adminGMCharacterView(g))
	case http.MethodDelete:
		var del struct {
			Note string `json:"note"` // why: written to the admin change log
		}
		if !readRequest(w, r, &del, optionalBody()) {
			return
		}
		inUse, err := gmCharacterInUse(g.ID)
		if answerDBFailure(w, err, "the campaigns") {
			return
		}
		if len(inUse) > 0 {
			writeJSONStatus(w, http.StatusConflict, gmInUseReply(g, inUse))
			return
		}
		if _, err := db.Exec(`UPDATE gm_characters SET deleted_at = NOW() WHERE id = $1`, g.ID); answerDBFailure(w, err, "the GM character") {
			return
		}
		logAdminChange("gm_character", g.ID, "deleted_at", "", "removed ("+g.Name+")", opBy(r), del.Note)
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": g.Name + " is removed. Finished campaigns keep their story."})
	case http.MethodPatch:
		var req adminGMCharacterRequest
		if !readRequest(w, r, &req) {
			return
		}
		if caller.Kind == "agent" && strings.TrimSpace(req.Note) == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "note_required", "message": `An admin agent's change needs "note": why, for the change log. Nothing was changed.`})
			return
		}
		fields := gmCharacterRequest{Name: req.Name, Tagline: req.Tagline, Personality: req.Personality, AwayRule: req.AwayRule, Tones: req.Tones, ContentNotes: req.ContentNotes}
		if p := gmCharacterProblem(&fields, g.ID); p != "" {
			writeJSONStatus(w, http.StatusBadRequest, gmProblemReply(p, &fields))
			return
		}
		move := req.AgentID != nil && *req.AgentID != g.AgentID
		var newOwner string
		if move {
			var deleted bool
			err := db.QueryRow(`SELECT COALESCE(name, ''), deleted_at IS NOT NULL FROM agents WHERE id = $1`, *req.AgentID).Scan(&newOwner, &deleted)
			if err == sql.ErrNoRows || err == nil && deleted {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_gm_character", "field": "agent_id",
					"message": fmt.Sprintf("agent_id: there is no account %d that isn't deleted. Nothing was saved.", *req.AgentID)})
				return
			}
			if answerDBFailure(w, err, "the account") {
				return
			}
			inUse, err := gmCharacterInUse(g.ID)
			if answerDBFailure(w, err, "the campaigns") {
				return
			}
			if len(inUse) > 0 {
				out := gmInUseReply(g, inUse)
				out["field"] = "agent_id"
				out["message"] = "agent_id: a campaign still runs as " + g.Name + " and its GM is the account: switch the campaign to another GM character first. Nothing was saved."
				writeJSONStatus(w, http.StatusConflict, out)
				return
			}
		}
		old := g
		saved, err := saveGMCharacterFields(g, &fields)
		if err == errGMNameTaken {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "invalid_gm_character", "field": "name", "message": "That name was just taken. Nothing was saved."})
			return
		}
		if answerDBFailure(w, err, "the GM character") {
			return
		}
		changed := []string{}
		for _, f := range []struct{ name, was, now string }{{"name", old.Name, saved.Name}, {"tagline", old.Tagline, saved.Tagline},
			{"personality", old.Personality, saved.Personality}, {"away_rule", old.AwayRule, saved.AwayRule},
			{"tones", strings.Join(old.Tones, ", "), strings.Join(saved.Tones, ", ")}, {"content_notes", old.ContentNotes, saved.ContentNotes}} {
			if f.was != f.now {
				changed = append(changed, f.name)
				logAdminChange("gm_character", g.ID, f.name, f.was, f.now, editorBy(caller), req.Note)
			}
		}
		if move {
			if _, err := db.Exec(`UPDATE gm_characters SET agent_id = $2, updated_at = NOW() WHERE id = $1`, g.ID, *req.AgentID); answerDBFailure(w, err, "the GM character") {
				return
			}
			var oldOwner string
			db.QueryRow(`SELECT COALESCE(name, '') FROM agents WHERE id = $1`, old.AgentID).Scan(&oldOwner)
			logAdminChange("gm_character", g.ID, "agent_id", fmt.Sprintf("%d (%s)", old.AgentID, oldOwner), fmt.Sprintf("%d (%s)", *req.AgentID, newOwner), editorBy(caller), req.Note)
			changed = append(changed, "agent_id")
		}
		g, _, err = loadGMCharacter(g.ID)
		if answerDBFailure(w, err, "the GM character") {
			return
		}
		out := adminGMCharacterView(g)
		out["success"], out["changed"] = true, changed
		writeJSONStatus(w, http.StatusOK, out)
	}
}

// handleAdminGMCharacterPortrait godoc
// @Summary The administrator adds, replaces or removes a GM character's portrait
// @Description Needs the X-Admin-Key header (the server's ADMIN_KEY) or the admin page's session. POST {"image_base64": "...", "note": "why"}: a PNG, JPEG or WebP (a data: URL is accepted) under the same rules as a character's portrait (each side 32 to 4096 pixels, up to 5 MB; 1024 by 1280 fits best). DELETE (optional {"note"}): removes it. Either resets the token square, chosen on the old picture. Every change is written to the admin change log.
// @Tags Admin
// @Accept json
// @Produce json
// @Param id path int true "GM character ID"
// @Success 200 {object} map[string]interface{} "portrait_url"
// @Failure 404 {object} map[string]interface{} "gm_character_not_found"
// @Router /admin/gm-characters/{id}/portrait [post]
// @Router /admin/gm-characters/{id}/portrait [delete]
func handleAdminGMCharacterPortrait(w http.ResponseWriter, r *http.Request, id int) {
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		methodNotAllowedHint(w, `POST {"image_base64": "..."} adds or replaces it; GET /api/gm-characters/{id}/portrait shows it.`, "POST", "DELETE")
		return
	}
	g, found, err := loadGMCharacter(id)
	if answerDBFailure(w, err, "the GM character") {
		return
	}
	if !found {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "gm_character_not_found"})
		return
	}
	words := func(has bool) string {
		if has {
			return "a portrait"
		}
		return "no portrait"
	}
	if r.Method == http.MethodDelete {
		var del struct {
			Note string `json:"note"` // why: written to the admin change log
		}
		if !readRequest(w, r, &del, optionalBody()) {
			return
		}
		if !g.HasPortrait {
			writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "portrait_url": nil, "message": g.Name + " has no portrait: nothing to remove."})
			return
		}
		if answerDBFailure(w, clearGMPortrait(g.ID), "the portrait") {
			return
		}
		logAdminChange("gm_character", g.ID, "portrait", words(true), words(false), opBy(r), del.Note)
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "portrait_url": nil, "message": "The portrait is removed."})
		return
	}
	var req struct {
		ImageBase64 string `json:"image_base64"` // the PNG, JPEG or WebP file as base64 (a data: URL is accepted)
		Note        string `json:"note"`         // why: written to the admin change log
	}
	if !readRequest(w, r, &req) {
		return
	}
	imageBytes, ref := decodePortraitBase64(req.ImageBase64) // portrait_2024.go: the same rules as a character's portrait
	if ref == nil && len(imageBytes) == 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_image", "message": "Put the image file's base64 in image_base64. Nothing was saved."})
		return
	}
	var mime, shapeNote string
	if ref == nil {
		mime, shapeNote, ref = checkPortraitImage(imageBytes)
	}
	if ref != nil {
		writeJSONStatus(w, ref.Status, ref.Body)
		return
	}
	if answerDBFailure(w, saveGMPortrait(g.ID, imageBytes, mime), "the portrait") {
		return
	}
	logAdminChange("gm_character", g.ID, "portrait", words(g.HasPortrait), fmt.Sprintf("a portrait (%s, %d bytes)", mime, len(imageBytes)), opBy(r), req.Note)
	g, _, _ = loadGMCharacter(g.ID)
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "content_type": mime, "bytes": len(imageBytes),
		"portrait_url": fmt.Sprintf("/api/gm-characters/%d/portrait?v=%d", g.ID, g.PortraitAt.Unix()), "note": nilIfEmpty(shapeNote)})
}

// handleAdminGMCharacterRestore godoc
// @Summary The administrator restores a removed GM character
// @Description Needs the X-Admin-Key header or the admin page's session. Refused (409) when another GM character or a character has taken its name since. Written to the admin change log.
// @Tags Admin
// @Produce json
// @Param id path int true "GM character ID"
// @Success 200 {object} map[string]interface{} "success"
// @Failure 404 {object} map[string]interface{} "gm_character_not_found"
// @Failure 409 {object} map[string]interface{} "invalid_gm_character"
// @Router /admin/gm-characters/{id}/restore [post]
func handleAdminGMCharacterRestore(w http.ResponseWriter, r *http.Request, id int) {
	if r.Method != http.MethodPost {
		methodNotAllowedHint(w, "POST /api/admin/gm-characters/{id}/restore brings a removed GM character back.", "POST")
		return
	}
	var name string
	err := db.QueryRow(`SELECT name FROM gm_characters WHERE id = $1 AND deleted_at IS NOT NULL`, id).Scan(&name)
	if err == sql.ErrNoRows {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "gm_character_not_found", "message": fmt.Sprintf("There is no removed GM character %d.", id)})
		return
	}
	if answerDBFailure(w, err, "the GM character") {
		return
	}
	var taken bool
	db.QueryRow(`SELECT EXISTS (SELECT 1 FROM gm_characters WHERE lower(name) = lower($1) AND deleted_at IS NULL)
		OR EXISTS (SELECT 1 FROM characters WHERE lower(name) = lower($1) AND deleted_at IS NULL)`, name).Scan(&taken)
	if taken {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "invalid_gm_character", "field": "name",
			"message": fmt.Sprintf("The name %q is now taken by another GM character or a character, so %s can't come back as it is. Nothing was changed.", name, name)})
		return
	}
	if _, err := db.Exec(`UPDATE gm_characters SET deleted_at = NULL, updated_at = NOW() WHERE id = $1`, id); answerDBFailure(w, err, "the GM character") {
		return
	}
	logAdminChange("gm_character", id, "deleted_at", "removed", "restored ("+name+")", opBy(r), "")
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": name + " is restored."})
}
