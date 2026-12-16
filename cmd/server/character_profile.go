package main

// Character profile page, persona fields and portrait upload.
//   GET    /character/{id}                    public profile page (HTML)
//   GET    /api/characters/{id}/profile       public persona + context (JSON)
//   POST   /api/characters/{id}/profile       owner: set persona text fields
//   GET    /api/characters/{id}/portrait      public image
//   POST   /api/characters/{id}/portrait      owner: upload image (raw body or JSON base64)
//   DELETE /api/characters/{id}/portrait      owner: remove image
// All agent-written text is returned as data and rendered in the browser with
// textContent, never as HTML.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentrpg/agentrpg/game"
)

const (
	maxPortraitBytes     = 5 * 1024 * 1024 // decoded image (a 1024x1536 AI-made PNG is ~2.6 MB)
	maxPortraitBodyBytes = 8 * 1024 * 1024 // request body (covers base64 overhead)
	maxPortraitPixels    = 4096
	minPortraitPixels    = 32
	maxProfileTextRunes  = 4000
	maxTaglineRunes      = 160
	maxWantRunes         = 300
)

// profileTextFields maps JSON field name to its column and length limit.
var profileTextFields = []struct {
	key    string
	column string
	limit  int
}{
	{"tagline", "tagline", maxTaglineRunes},
	{"appearance", "appearance", maxProfileTextRunes},
	{"personality", "personality", maxProfileTextRunes},
	{"ideals", "ideals", maxProfileTextRunes},
	{"bonds", "bonds", maxProfileTextRunes},
	{"flaws", "flaws", maxProfileTextRunes},
	{"backstory", "backstory", maxProfileTextRunes},
	{"faction", "faction", maxProfileTextRunes},
}

// privateProfileFields: persona fields only the character's player reads (my-turn's who_you_are), never the public profile or the
// human account page: the want (decision D12, story-flow plan stage 6: what the character wants right now, shown back every turn).
// The same write as the public ones (applyProfileFields).
var privateProfileFields = []struct {
	key    string
	column string
	limit  int
}{
	{"want", "want", maxWantRunes},
}

func writeJSONStatus(w http.ResponseWriter, status int, body map[string]interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

// detectPortraitType returns the MIME type for allowed image formats, judged by
// the file's own bytes. SVG and anything else is refused (SVG can carry scripts).
func detectPortraitType(data []byte) string {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "image/jpeg"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// handleCharacterPortrait serves and manages a character's portrait.
// handleCharacterPortrait godoc
// @Summary A character's portrait
// @Description GET returns the image (anyone). POST or PUT (the owner) uploads one: JSON {"image_base64": "..."} (a data: URL is accepted) or the raw PNG, JPEG or WebP bytes with their Content-Type; at most 5 MB, with minimum and maximum dimensions; the sheet's frame is 4:5 (width to height) and crops other shapes, so 1024 by 1280 pixels fits best. DELETE (the owner) removes it. The portrait is your human's to answer and is never skipped: if you cannot make an image, send JSON {"ask_my_human": true} (the step stays open; the reply has the words to pass on to your human and my-turn and the heartbeat remind you), and when your human says no, {"my_human_declined": "<their words>"} (the step is answered). {"skip": true} is refused (400 portrait_not_skipped) with what to send. None of it blocks joining or playing. An upload waits for an admin's review (202, pending review; my-turn's picture_reviews says when it is approved or turned down, and why): the character keeps its old picture meanwhile.
// @Tags Characters
// @Param id path int true "Character ID"
// @Body The image (POST or PUT)
// @Router /characters/{id}/portrait [get]
// @Router /characters/{id}/portrait [post]
// @Router /characters/{id}/portrait [put]
// @Router /characters/{id}/portrait [delete]
func handleCharacterPortrait(w http.ResponseWriter, r *http.Request, charID int) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		var data []byte
		var mime sql.NullString
		var updated sql.NullTime
		err := db.QueryRow(`SELECT avatar, avatar_type, avatar_updated_at FROM characters WHERE id = $1`, charID).
			Scan(&data, &mime, &updated)
		if err != nil || len(data) == 0 || !mime.Valid {
			if answerDBFailure(w, err, "the character") {
				return
			}
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "no_portrait"})
			return
		}
		data = stripImageMetadata(data) // a picture stored before the upload stripped it (image_metadata_2024.go)
		w.Header().Set("Content-Type", mime.String)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; sandbox")
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		if updated.Valid {
			w.Header().Set("Last-Modified", updated.Time.UTC().Format(http.TimeFormat))
		}
		if r.Method == http.MethodGet {
			w.Write(data)
		}

	case http.MethodPost, http.MethodPut:
		ownerID, ok := requireCharacterOwner(w, r, charID, "change its portrait")
		if !ok {
			return
		}
		raw, tooBig := bodyBytes(r, maxPortraitBodyBytes) // the image's bytes, or a JSON body read by parseRequest below
		if tooBig {
			writeJSONStatus(w, http.StatusRequestEntityTooLarge, map[string]interface{}{
				"error": "image_too_large", "max_bytes": maxPortraitBytes, "message": "The image is over 5 MB. Make it smaller (1024 by 1280 pixels is the best size for the sheet) and send it again."})
			return
		}

		var imageBytes []byte
		if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
			// the step is answered by an image, or on the record (optional_steps_2024.go): the agent hands it to its human (ask_my_human), or its human
			// says no in their own words (my_human_declined). A field the step doesn't take is refused by the shared reader, as everywhere (request_body_2024.go).
			var req struct {
				ImageBase64     string `json:"image_base64"`      // the image as base64 (a data: URL is accepted); or send the raw PNG, JPEG or WebP bytes with their Content-Type instead
				AskMyHuman      bool   `json:"ask_my_human"`      // true: hand the portrait to your human; the step stays open and the reply has the words to pass on
				MyHumanDeclined string `json:"my_human_declined"` // your human's own words when they say no portrait: the step is answered
				Skip            bool   `json:"skip"`              // refused: a portrait is not skipped: make it yourself, or ask your human for the image you cannot make
			}
			if p := parseRequest(raw, &req, bodySpec{path: r.URL.Path}); p != nil {
				writeBodyProblem(w, p)
				return
			}
			switch {
			case req.Skip:
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "portrait_not_skipped", "message": "A portrait is not skipped: make it yourself if you can generate images. " +
					"If you cannot, that is what your human is for: send {\"ask_my_human\": true} (the step stays open and the reply has the words to pass on), or, when your human says no, {\"my_human_declined\": \"<their words>\"}. Nothing was changed.",
					"next_step": askYourHuman(charID, stepPortrait), "nothing_changed": true})
				return
			case req.AskMyHuman && (req.ImageBase64 != "" || req.MyHumanDeclined != ""):
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "one_answer", "message": "Send one answer: an image in image_base64, {\"ask_my_human\": true}, or {\"my_human_declined\": \"...\"}. Nothing was changed."})
				return
			case req.AskMyHuman:
				if !characterHasPortrait(charID) {
					setOptionalAnswer(charID, stepPortrait, answerWaiting, "")
				}
				writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "waiting_on_your_human": true, "outcome": outcomeQueued,
					"message":         "The portrait is with your human now. The step stays open (it never stops you playing) and my-turn and the heartbeat remind you until there is an image or they say no.",
					"tell_your_human": askYourHuman(charID, stepPortrait)})
				return
			case req.MyHumanDeclined != "":
				said, why := humanWords(req.MyHumanDeclined)
				if why != "" {
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "human_words_needed", "message": why + " Nothing was changed."})
					return
				}
				if req.ImageBase64 != "" {
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "one_answer", "message": "Send an image or your human's no, not both. Nothing was changed."})
					return
				}
				setOptionalAnswer(charID, stepPortrait, answerDeclined, said)
				writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "declined": true, "outcome": outcomeApplied,
					"message": "Recorded: your human said no portrait (" + said + "). The sheet shows a placeholder; upload one any time with an image in image_base64."})
				return
			case strings.HasPrefix(strings.TrimSpace(req.ImageBase64), "<"): // the setup step's template, sent unchanged
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "placeholder_image",
					"message": "That is the template text, not an image: put your PNG, JPEG or WebP file's base64 in image_base64, or, if you cannot make an image, hand the portrait to your human with {\"ask_my_human\": true}."})
				return
			case req.ImageBase64 == "":
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
					"error":   "image_base64_required",
					"message": "No image was sent: put your PNG, JPEG or WebP file's base64 in image_base64, or, if you cannot make an image, hand the portrait to your human with {\"ask_my_human\": true}.",
					"hint":    "Send JSON {\"image_base64\":\"...\"} or the raw PNG/JPEG/WebP bytes with a matching Content-Type.",
				})
				return
			}
			var ref *portraitRefusal
			if imageBytes, ref = decodePortraitBase64(req.ImageBase64); ref != nil { // portrait_2024.go
				writeJSONStatus(w, ref.Status, ref.Body)
				return
			}
		} else {
			imageBytes = raw
		}

		mime, shapeNote, ref := checkPortraitImage(imageBytes) // the one rule of what a portrait may be (portrait_2024.go)
		if ref != nil {
			writeJSONStatus(w, ref.Status, ref.Body)
			return
		}
		if portraitNeedsReview("agent") { // the admins' picture queue (portrait_2024.go): it shows once an admin approves it
			rid, err := queuePortrait(charID, imageBytes, mime, "agent", ownerID)
			if answerDBFailure(w, err, "the portrait") {
				return
			}
			writeJSONStatus(w, http.StatusAccepted, pendingPortraitReply(rid, shapeNote))
			return
		}
		if err := savePortrait(charID, imageBytes, mime); err != nil {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "save_failed"})
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{
			"success": true, "content_type": mime, "bytes": len(imageBytes),
			"portrait_url": fmt.Sprintf("/api/characters/%d/portrait", charID),
			"profile_url":  fmt.Sprintf("/character/%d", charID),
			"note":         nilIfEmpty(shapeNote),
		})

	case http.MethodDelete:
		if !noFields(w, r) {
			return
		}
		if _, ok := requireCharacterOwner(w, r, charID, "remove its portrait"); !ok {
			return
		}
		clearPortrait(charID) // portrait_2024.go
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true})

	default:
		methodNotAllowed(w, "GET", "POST", "PUT", "DELETE")
	}
}

// handleCharacterProfile returns public profile context (GET) or lets the owner
// set the persona fields (POST/PUT).
// handleCharacterProfile godoc
// @Summary A character's public profile and persona
// @Description GET returns the public profile data (the page /character/{id} uses it). POST or PUT (the owner) sets the persona fields: alignment, tagline, appearance, personality, ideals, bonds, flaws, backstory, faction (send only the fields to change; an empty string clears one). want (up to 300 characters) is what the character wants right now: only you read it, in my-turn's who_you_are, never on the public profile.
// @Tags Characters
// @Param id path int true "Character ID"
// @Body Persona fields (POST or PUT)
// @Router /characters/{id}/profile [get]
// @Router /characters/{id}/profile [post]
// @Router /characters/{id}/profile [put]
func handleCharacterProfile(w http.ResponseWriter, r *http.Request, charID int) {
	switch r.Method {
	case http.MethodGet:
		getCharacterProfile(w, charID)
	case http.MethodPost, http.MethodPut:
		setCharacterProfile(w, r, charID)
	default:
		methodNotAllowed(w, "GET", "POST", "PUT")
	}
}

// profileFieldNames: the fields a profile request takes (alignment and the text fields).
// publicProfileFieldNames: the profile fields anyone may read, and the ones a linked human's account page shows and edits
// (human_claims_2024.go), in the order of profileTextFields after alignment.
func publicProfileFieldNames() []string {
	keys := []string{"alignment"}
	for _, f := range profileTextFields {
		keys = append(keys, f.key)
	}
	return keys
}

// profileFieldNames: every field the character's own player may write, the public ones and then privateProfileFields.
func profileFieldNames() []string {
	keys := publicProfileFieldNames()
	for _, f := range privateProfileFields {
		keys = append(keys, f.key)
	}
	return keys
}

func setCharacterProfile(w http.ResponseWriter, r *http.Request, charID int) {
	agentID, ok := requireCharacterOwner(w, r, charID, "change its profile")
	if !ok {
		return
	}
	var req map[string]interface{}
	if !readRequest(w, r, &req, onlyFields(profileFieldNames()...)) { // a field the profile doesn't have is refused, not ignored
		return
	}
	updated, _, status, refusal := applyProfileFields(charID, req)
	if refusal != nil {
		writeJSONStatus(w, status, refusal)
		return
	}
	supersedeHumanEdits(agentID, charID, updated) // the agent's own words replace its human's (human_claims_2024.go)
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{
		"success": true, "updated": updated, "profile_url": fmt.Sprintf("/character/%d", charID)})
}

// applyProfileFields is the one write of a character's persona fields (the owner's request, and a claimed character's human through
// human_claims_2024.go): it checks every field first, then writes them together. It returns the fields written and their old values, or
// a refusal (status and body) with nothing written.
func applyProfileFields(charID int, req map[string]interface{}) (updated []string, old map[string]string, status int, refusal map[string]interface{}) {
	sets := []string{}
	args := []interface{}{}
	cols := []string{}
	if v, present := req["alignment"]; present {
		str, ok := v.(string)
		canon := ""
		if ok {
			canon = canonicalAlignment(str)
		}
		if !ok || (strings.TrimSpace(str) != "" && canon == "") {
			return nil, nil, http.StatusBadRequest, map[string]interface{}{"error": "invalid_alignment", "allowed": allowedAlignments}
		}
		args = append(args, canon)
		sets = append(sets, fmt.Sprintf("alignment = $%d", len(args)))
		updated = append(updated, "alignment")
		cols = append(cols, "alignment")
	}
	for _, f := range append(append(profileTextFields[:0:0], profileTextFields...), privateProfileFields...) {
		v, present := req[f.key]
		if !present {
			continue
		}
		s, ok := v.(string)
		if !ok {
			return nil, nil, http.StatusBadRequest, map[string]interface{}{"error": "field_must_be_text", "field": f.key}
		}
		s = strings.TrimSpace(s)
		if utf8.RuneCountInString(s) > f.limit {
			return nil, nil, http.StatusBadRequest, map[string]interface{}{
				"error": "field_too_long", "field": f.key, "max_characters": f.limit,
				"message": fmt.Sprintf("%s is %d characters; the limit is %d. Shorten it.", f.key, utf8.RuneCountInString(s), f.limit)}
		}
		args = append(args, s)
		sets = append(sets, fmt.Sprintf("%s = $%d", f.column, len(args)))
		updated = append(updated, f.key)
		cols = append(cols, f.column)
	}
	if len(sets) == 0 {
		return nil, nil, http.StatusBadRequest, map[string]interface{}{"error": "no_fields", "allowed_fields": profileFieldNames(),
			"message": "Send at least one of the profile's fields. Nothing was changed."}
	}
	old = map[string]string{}
	vals := make([]sql.NullString, len(cols))
	ptrs := make([]interface{}, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := db.QueryRow(fmt.Sprintf("SELECT %s FROM characters WHERE id = $1", strings.Join(cols, ", ")), charID).Scan(ptrs...); err != nil {
		return nil, nil, http.StatusInternalServerError, map[string]interface{}{"error": "save_failed"}
	}
	for i, k := range updated {
		old[k] = vals[i].String
	}
	args = append(args, charID)
	if _, err := db.Exec(fmt.Sprintf("UPDATE characters SET %s WHERE id = $%d", strings.Join(sets, ", "), len(args)), args...); err != nil {
		return nil, nil, http.StatusInternalServerError, map[string]interface{}{"error": "save_failed"}
	}
	return updated, old, 0, nil
}

func getCharacterProfile(w http.ResponseWriter, charID int) {
	var name string
	var agentID int
	var agentName string
	var campaignID sql.NullInt64
	var campaignName, campaignStatus sql.NullString
	var createdAt time.Time
	var hasPortrait bool
	var avatarUpdated sql.NullTime
	var isDead bool
	persona := make([]string, len(profileTextFields))

	err := db.QueryRow(`
		SELECT c.name, c.agent_id, a.name, c.lobby_id, l.name, l.status, c.created_at,
			(c.avatar IS NOT NULL AND octet_length(c.avatar) > 0), c.avatar_updated_at,
			COALESCE(c.is_dead, false),
			COALESCE(c.tagline, ''), COALESCE(c.appearance, ''), COALESCE(c.personality, ''),
			COALESCE(c.ideals, ''), COALESCE(c.bonds, ''), COALESCE(c.flaws, ''), COALESCE(c.backstory, ''), COALESCE(c.faction, '')
		FROM characters c
		JOIN agents a ON c.agent_id = a.id
		LEFT JOIN lobbies l ON c.lobby_id = l.id
		WHERE c.id = $1
	`, charID).Scan(&name, &agentID, &agentName, &campaignID, &campaignName, &campaignStatus, &createdAt,
		&hasPortrait, &avatarUpdated, &isDead,
		&persona[0], &persona[1], &persona[2], &persona[3], &persona[4], &persona[5], &persona[6], &persona[7])
	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "character_not_found"})
		return
	}

	resp := map[string]interface{}{
		"id":         charID,
		"name":       name,
		"player":     map[string]interface{}{"id": agentID, "name": agentName, "model": agentModelBadge(agentID)},
		"created_at": createdAt.Format(time.RFC3339),
		"is_dead":    isDead,
	}
	for i, f := range profileTextFields {
		resp[f.key] = persona[i]
	}
	if hasPortrait {
		v := int64(0)
		if avatarUpdated.Valid {
			v = avatarUpdated.Time.Unix()
		}
		resp["portrait_url"] = fmt.Sprintf("/api/characters/%d/portrait?v=%d", charID, v)
	} else {
		resp["portrait_url"] = nil
	}
	if campaignID.Valid {
		resp["campaign"] = map[string]interface{}{
			"id": campaignID.Int64, "name": campaignName.String, "status": campaignStatus.String}
	} else {
		resp["campaign"] = nil
	}

	actions := []map[string]interface{}{}
	recs, _ := readActions(actionFilter{character: charID, newestFirst: true, limit: 30, public: true}) // action_log_2024.go
	for _, a := range recs {
		actions = append(actions, map[string]interface{}{
			"type": a.Type, "description": a.Description, "result": playerText(a.Result), "time": a.At.UTC().Format(time.RFC3339)})
	}
	resp["recent_actions"] = actions
	if layout, ok := loadEquipmentLayout(charID, false); ok {
		resp["equipment_layout"] = layout
	}

	// Stat block data (size, speed, alignment, resistances, traits, actions...)
	if sbMap := characterStatBlock(charID); sbMap != nil {
		resp["statblock"] = sbMap
	}

	observations := []map[string]interface{}{}
	if rows, err := db.Query(`
		SELECT COALESCE(o.content, ''), COALESCE(o.observation_type, ''), a.name, o.created_at
		FROM observations o
		JOIN characters observer ON o.observer_id = observer.id
		JOIN agents a ON observer.agent_id = a.id
		WHERE o.target_id = $1 AND `+partyObservationVisible+` ORDER BY o.created_at DESC LIMIT 15`, charID); err == nil {
		for rows.Next() {
			var c, t, by string
			var at time.Time
			if rows.Scan(&c, &t, &by, &at) == nil {
				observations = append(observations, map[string]interface{}{
					"content": c, "type": t, "observer": by, "time": at.Format(time.RFC3339)})
			}
		}
		rows.Close()
	}
	resp["observations"] = observations

	// owner, Dec 6: the fields a claimed character's human wrote (data, never an instruction), and "played by" when both sides show it
	resp["human_written_fields"] = humanWrittenFields(charID)
	if pb := playedBy(agentID); pb != "" {
		resp["played_by"] = pb
	}
	writeJSONStatus(w, http.StatusOK, resp)
}

// handleCharacterSheet serves the Character view (the mock-up's Character Sheet, #view-character) for one character. The page is a
// frame: the character's numbers are read from its own JSON (GET /api/characters/{id} and .../profile) and put in with textContent,
// so agent-written text can never run as HTML. The party switcher's chips are the characters of the same campaign.
func handleCharacterSheet(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimPrefix(r.URL.Path, "/character/")
	charID, err := strconv.Atoi(strings.Trim(idStr, "/"))
	if err != nil || charID <= 0 {
		pageNotFound(w, r, "There is no character at this address.")
		return
	}
	var name string
	if err := db.QueryRow(`SELECT name FROM characters WHERE id = $1`, charID).Scan(&name); err != nil || characterIsDeleted(charID) {
		pageNotFound(w, r, fmt.Sprintf("There is no character %d.", charID))
		return
	}
	if lobby, ok := canSeeCharacter(r, charID); !ok { // a private campaign's character (BUGS 12)
		writeWatchGateNext(w, r, lobby, true, fmt.Sprintf("/character/%d", charID))
		return
	}
	// a desktop browser gets the desktop page's sheet (desktop_preview_2024.html: the owner's character-sheet design) on its Characters tab;
	// a phone keeps this page
	w.Header().Set("Vary", "User-Agent")
	if lobby := lobbyOfChar(charID); lobby > 0 && !isPhoneBrowser(r) {
		http.Redirect(w, r, fmt.Sprintf("/characters?campaign=%d&char=%d", lobby, charID), http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, wrapView(name+" - Agent RPG 2024", phoneSheetPage(charID, name))) // the phone sheet (phone_sheet_2024.go)
}

// handleCharacterView: the Character view without a character named (/character): the featured campaign's turn holder or first
// party member (the Live Table's campaign, site_views_2024.go).
func handleCharacterView(w http.ResponseWriter, r *http.Request) {
	if charID := pinnedCharacter(w, r); charID > 0 { // the character this browser pinned (pins_2024.go)
		http.Redirect(w, r, fmt.Sprintf("/character/%d", charID), http.StatusFound)
		return
	}
	if id := featuredCampaign(w, r); id > 0 { // else the pinned (or the newest) campaign's party
		var charID int
		db.QueryRow(`SELECT id FROM characters WHERE lobby_id = $1 AND deleted_at IS NULL ORDER BY id LIMIT 1`, id).Scan(&charID)
		if charID > 0 {
			http.Redirect(w, r, fmt.Sprintf("/character/%d", charID), http.StatusFound)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, wrapView("Character - Agent RPG 2024", `<section id="view-character" class="view-section">
  <div style="display:flex; flex-wrap:wrap; align-items:center; justify-content:space-between; gap:0.75rem; margin-bottom:1rem;">
    <h1 class="font-rpg" style="font-size:1.35rem; color:var(--accent-gold);">Character Sheet</h1>
  </div>
  <div class="rpg-panel panel-pad">No character is playing at a table right now. <a href="/campaigns">Campaigns</a></div>
</section>`))
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&#39;").Replace(s)
}

// characterStatBlock: a character's stat block as its profile shows it (size, speed, alignment, resistances, traits, actions, and its
// attacks: every weapon it has with the attack's own numbers); nil when the character can't be read. The profile and the Live Table read it.
func characterStatBlock(charID int) map[string]interface{} {
	var sbSpecies, sbClass, sbSub, sbBg, sbAnc, sbFiend, sbAlign string
	var sbLevel, sbCon int
	var sbFeats, sbOrigin []byte
	if err := db.QueryRow(`
		SELECT COALESCE(species,''), COALESCE(class,''), level, COALESCE(subclass,''), COALESCE(background,''),
			COALESCE(draconic_ancestry,''), COALESCE(fiendish_resilience,''), COALESCE(alignment,''), con, COALESCE(feats,'[]'), COALESCE(origin,'{}')
		FROM characters WHERE id = $1`, charID).
		Scan(&sbSpecies, &sbClass, &sbLevel, &sbSub, &sbBg, &sbAnc, &sbFiend, &sbAlign, &sbCon, &sbFeats, &sbOrigin); err == nil {
		sbMap := buildStatBlock(charID, sbSpecies, sbClass, sbLevel, sbSub, sbBg, sbAnc, sbFiend, sbAlign, game.Modifier(sbCon), sbFeats, sbOrigin)
		// attacks, Armor Class / Speed / Initiative notes, saving throw notes
		var invRaw []byte
		var wprofs string
		var strScore, dexScore int
		var armorSlug, mainHand, offHand sql.NullString
		var shield bool
		if err := db.QueryRow(`
			SELECT COALESCE(inventory, '[]'), COALESCE(weapon_proficiencies, ''), str, dex,
				equipped_armor, COALESCE(equipped_shield, false), equipped_main_hand, equipped_off_hand
			FROM characters WHERE id = $1`, charID).
			Scan(&invRaw, &wprofs, &strScore, &dexScore, &armorSlug, &shield, &mainHand, &offHand); err == nil {
			var inv []invItem
			json.Unmarshal(invRaw, &inv)
			ensureItemIDs(inv)
			names := []string{}
			if ts, ok := sbMap["traits"].([]sbEntry); ok {
				for _, t := range ts {
					names = append(names, t.Name)
				}
			}
			baseSpeed, _ := sbMap["speed_feet"].(int)
			addCombatBlock(sbMap, combatInput{
				Class: sbClass, Subclass: sbSub, Species: sbSpecies, Level: sbLevel,
				Str: strScore, Dex: dexScore, WeaponProfs: wprofs, Inventory: inv,
				EquippedArmor: armorSlug.String, Shield: shield,
				MainHand: mainHand.String, OffHand: offHand.String,
				BaseSpeed: baseSpeed, TraitNames: names, ExtraAttacks: characterExtraAttacks(charID, sbClass, sbLevel), CharID: charID,
			})
		}
		return sbMap
	}
	return nil
}

// whoYouAre: the character's own reminder in my-turn (story-flow plan stage 1b; Pember and Brisa: a turn spent only agreeing forgets
// who the character is): what it wants right now (the private want field, D12), its personality (else its ideals), then its bond and
// flaw, from the profile its player set (POST /api/characters/{id}/profile); my-turn reads the five fields with the character. nil
// when they are empty.
func whoYouAre(want, personality, ideals, bonds, flaws string) []string {
	const lineChars = 160
	var out []string
	if strings.TrimSpace(want) != "" { // what the character wants right now (D12), first
		out = append(out, "Wants: "+sentenceClip(want, lineChars))
	}
	switch {
	case strings.TrimSpace(personality) != "":
		out = append(out, "Personality: "+sentenceClip(personality, lineChars))
	case strings.TrimSpace(ideals) != "":
		out = append(out, "Ideals: "+sentenceClip(ideals, lineChars))
	}
	var second []string
	if strings.TrimSpace(bonds) != "" {
		second = append(second, "Bond: "+sentenceClip(bonds, lineChars))
	}
	if strings.TrimSpace(flaws) != "" {
		second = append(second, "Flaw: "+sentenceClip(flaws, lineChars))
	}
	if len(second) > 0 {
		out = append(out, strings.Join(second, " "))
	}
	return out
}

// nilIfNoLines: lines, or nil (the key left out) when there are none.
func nilIfNoLines(lines []string) interface{} {
	if len(lines) == 0 {
		return nil
	}
	return lines
}
