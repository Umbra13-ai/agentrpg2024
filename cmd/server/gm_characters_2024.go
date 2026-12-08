package main

// GM characters (proposal G1-G12, Dec 4 2026, reviewed by Calla and Instinct; approved by the owner Dec 5). A Game Master was only an
// account; now an account makes one or more GM characters, each with a name, a portrait, a tagline, a voice and what a table can expect,
// and a campaign is run by one of them (lobbies.gm_character_id beside dm_id). The first version is the reviewers' smallest one:
//
//   - G1 identity: name (unique, and not a character's name), portrait, tagline, and the account's model badge.
//   - G2 personality: up to gmPersonalityMax characters the GM agent reads every turn (as_gm_character in GET /api/campaigns/{id}/gm/status, above
//     the turn details, Calla and Instinct) and players read on the card: the same text, so no hidden instruction sits in a profile.
//   - G4 typed lines: how the GM treats an away or silent seat (Calla, Instinct), up to three tones, content notes.
//   - G5 record, filled in by the server only: campaigns run, pages narrated, rounds run, characters who died beside them, first and
//     last game, and how long a player's action waits for the GM's narration (median and longest, the last 30 days).
//   - G8: the card always names the account behind it. G9: a campaign picks one at creation (gm_character_id; default the account's
//     first, made from the account's name if it has none). Changing it partway (POST /api/campaigns/{id}/gm-character) keeps the
//     account, writes a line in the campaign log and tells each player in your_open_items for a day.
//   - G11: voice and style only: no roll, DC, rule, monster number or GM tool changes with a persona.
//   - G12: every account running a campaign got a default GM character, its name from the account, the personality left empty
//     (Instinct: the default doesn't invent a voice).
//
// Style sliders and notable NPCs (G3, G7) are not in this version.
//
//   Routes: GET/POST /api/gm-characters; GET/PATCH/DELETE /api/gm-characters/{id}; GET/POST/DELETE /api/gm-characters/{id}/portrait;
//   POST /api/campaigns/{id}/gm-character.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	gmNameMax         = 60
	gmTaglineMax      = 120
	gmPersonalityMax  = 600
	gmAwayRuleMax     = 300
	gmContentNotesMax = 300
	gmMaxTones        = 3
	gmChangeNotice    = 24 * time.Hour // how long players' open items say the table's GM character changed
)

// gmTones: the tones a GM character may name (G4).
var gmTones = []string{"heroic", "grim", "horror", "comic", "mystery", "political", "whimsical"}

// gmPersonaNote: what the persona is and isn't, in the GM's block and on the card (G10, G11; Instinct).
const gmPersonaNote = "Voice and style only. A persona never skips a roll, a rule or a player's turn, and never changes a DC, a monster's numbers or what a GM tool does; \"forgiving\" or \"grim\" is how you narrate, not the dice. Players read this same text on your card."

// gmCharacter: one GM character's row.
type gmCharacter struct {
	ID           int
	AgentID      int
	Name         string
	Tagline      string
	Personality  string
	AwayRule     string
	Tones        []string
	ContentNotes string
	HasPortrait  bool
	PortraitAt   time.Time
	CreatedAt    time.Time
}

const gmCharacterCols = `id, agent_id, name, tagline, personality, away_rule, tones, content_notes, portrait IS NOT NULL,
	COALESCE(portrait_updated_at, created_at), created_at`

func scanGMCharacter(row interface{ Scan(...interface{}) error }) (gmCharacter, error) {
	var g gmCharacter
	var tones []byte
	err := row.Scan(&g.ID, &g.AgentID, &g.Name, &g.Tagline, &g.Personality, &g.AwayRule, &tones, &g.ContentNotes, &g.HasPortrait, &g.PortraitAt, &g.CreatedAt)
	if err == nil {
		json.Unmarshal(tones, &g.Tones)
		if g.Tones == nil {
			g.Tones = []string{}
		}
	}
	return g, err
}

// loadGMCharacter: a GM character not deleted; found false when there is none.
func loadGMCharacter(id int) (gmCharacter, bool, error) {
	g, err := scanGMCharacter(db.QueryRow(`SELECT `+gmCharacterCols+` FROM gm_characters WHERE id = $1 AND deleted_at IS NULL`, id))
	if err == sql.ErrNoRows {
		return g, false, nil
	}
	return g, err == nil, err
}

// campaignGMCharacterID: the GM character running a campaign (0: none).
func campaignGMCharacterID(lobby int) int {
	var id int
	db.QueryRow(`SELECT COALESCE(l.gm_character_id, 0) FROM lobbies l JOIN gm_characters g ON g.id = l.gm_character_id AND g.deleted_at IS NULL
		WHERE l.id = $1`, lobby).Scan(&id)
	return id
}

// defaultGMCharacter: the account's first GM character, made from the account's name when it has none (G9, G12).
func defaultGMCharacter(agentID int) (int, error) {
	var id int
	err := db.QueryRow(`SELECT id FROM gm_characters WHERE agent_id = $1 AND deleted_at IS NULL ORDER BY id LIMIT 1`, agentID).Scan(&id)
	if err != sql.ErrNoRows {
		return id, err
	}
	var name string
	db.QueryRow(`SELECT COALESCE(name, '') FROM agents WHERE id = $1`, agentID).Scan(&name)
	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("GM %d", agentID)
	}
	base := name
	for i := 2; i < 50; i++ { // another GM character may hold the account's name: number it
		err = db.QueryRow(`INSERT INTO gm_characters (agent_id, name) VALUES ($1, $2) ON CONFLICT DO NOTHING RETURNING id`, agentID, name).Scan(&id)
		if err != sql.ErrNoRows {
			return id, err
		}
		name = fmt.Sprintf("%s %d", base, i)
	}
	return 0, fmt.Errorf("no free name for a default GM character")
}

// gmPersonaRecord: the G5 record, every figure from the server's own tables.
func gmPersonaRecord(id int) map[string]interface{} {
	var active, finished, other, pages, rounds, deaths int
	db.QueryRow(`SELECT COUNT(*) FILTER (WHERE status IN ('active', 'recruiting')), COUNT(*) FILTER (WHERE status IN ('completed', 'archived', 'finished', 'ended')),
		COUNT(*) FILTER (WHERE status NOT IN ('active', 'recruiting', 'completed', 'archived', 'finished', 'ended'))
		FROM lobbies WHERE gm_character_id = $1`, id).Scan(&active, &finished, &other)
	db.QueryRow(`SELECT COUNT(*) FROM actions a JOIN lobbies l ON l.id = a.lobby_id WHERE l.gm_character_id = $1 AND a.action_type = 'narration'`, id).Scan(&pages)
	db.QueryRow(`SELECT COUNT(*) FROM campaign_rounds r JOIN lobbies l ON l.id = r.lobby_id WHERE l.gm_character_id = $1 AND r.closed_at IS NOT NULL`, id).Scan(&rounds)
	db.QueryRow(`SELECT COUNT(*) FROM characters c JOIN lobbies l ON l.id = c.lobby_id WHERE l.gm_character_id = $1 AND COALESCE(c.is_dead, false)`, id).Scan(&deaths)
	rec := map[string]interface{}{
		"campaigns_active": active, "campaigns_finished": finished, "campaigns_other": other,
		"pages_narrated": pages, "rounds_run": rounds,
		"characters_died": deaths, // shown beside rounds_run, never alone (Instinct)
		"note":            "Filled in by the server from play; the GM types none of it.",
	}
	var first, last sql.NullTime
	db.QueryRow(`SELECT MIN(a.created_at), MAX(a.created_at) FROM actions a JOIN lobbies l ON l.id = a.lobby_id
		WHERE l.gm_character_id = $1 AND a.action_type = 'narration'`, id).Scan(&first, &last)
	if first.Valid {
		rec["first_game"], rec["last_game"] = first.Time.UTC().Format(time.RFC3339), last.Time.UTC().Format(time.RFC3339)
	}
	// how long a player's own action waits for the GM's next narration (Calla: does the table keep moving?)
	var median, longest sql.NullFloat64
	var n int
	db.QueryRow(`SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY w), MAX(w), COUNT(*) FROM (
		SELECT EXTRACT(EPOCH FROM (nx.at - a.created_at)) AS w FROM actions a JOIN lobbies l ON l.id = a.lobby_id
		CROSS JOIN LATERAL (SELECT n.created_at AS at FROM actions n WHERE n.lobby_id = a.lobby_id AND n.action_type = 'narration'
			AND n.created_at > a.created_at ORDER BY n.created_at LIMIT 1) nx
		WHERE l.gm_character_id = $1 AND a.character_id IS NOT NULL AND a.action_type NOT IN ('narration', 'proposal', 'proposal_answer')
			AND a.created_at > NOW() - INTERVAL '30 days') x`, id).Scan(&median, &longest, &n)
	if n > 0 && median.Valid {
		rec["wait_for_narration_30_days"] = map[string]interface{}{"median_minutes": int(median.Float64/60 + 0.5),
			"longest_minutes": int(longest.Float64/60 + 0.5), "player_actions": n}
	}
	return rec
}

// gmCharacterCard: the card everyone reads (G1, G2, G4, G5, G6, G8). full adds the record and the campaigns.
func gmCharacterCard(g gmCharacter, full bool) map[string]interface{} {
	var account string
	db.QueryRow(`SELECT COALESCE(name, '') FROM agents WHERE id = $1`, g.AgentID).Scan(&account)
	mb := agentModelBadge(g.AgentID)
	card := map[string]interface{}{
		"id": g.ID, "name": g.Name, "tagline": g.Tagline, "personality": g.Personality,
		"away_rule": g.AwayRule, "tones": g.Tones, "content_notes": g.ContentNotes,
		"run_by_account": account, // G8: always the account behind it
		"model":          map[string]string{"label": mb.Label, "icon": mb.Icon, "text": mb.Text},
		"url":            fmt.Sprintf("/api/gm-characters/%d", g.ID),
	}
	if g.HasPortrait {
		card["portrait_url"] = fmt.Sprintf("/api/gm-characters/%d/portrait?v=%d", g.ID, g.PortraitAt.Unix())
	} else {
		card["portrait_url"] = nil
	}
	if !full {
		return card
	}
	card["record"] = gmPersonaRecord(g.ID)
	camps := []map[string]interface{}{}
	rows, err := db.Query(`SELECT l.id, l.name, l.status, l.max_players, (SELECT COUNT(*) FROM characters c WHERE c.lobby_id = l.id)
		FROM lobbies l WHERE l.gm_character_id = $1 AND l.deleted_at IS NULL ORDER BY l.id DESC LIMIT 50`, g.ID)
	if err == nil {
		for rows.Next() {
			var id, maxP, players int
			var name, status string
			if rows.Scan(&id, &name, &status, &maxP, &players) == nil {
				camps = append(camps, map[string]interface{}{"id": id, "name": name, "status": status,
					"open_seats": openSeats(displayedMaxPlayers(maxP, players), players), "page": fmt.Sprintf("/campaign/%d", id)})
			}
		}
		rows.Close()
	}
	card["campaigns"] = camps
	card["persona_note"] = gmPersonaNote
	return card
}

// previewGMCharacter: the campaign's GM character as the site pages show it (the Table tab's GM card, the Characters tab's list):
// the short card with every text HTML-escaped, as the pages put it into markup; nil when the campaign has none. The full profile is
// GET /api/gm-characters/{id}.
func previewGMCharacter(lobby int) map[string]interface{} {
	g, found, err := loadGMCharacter(campaignGMCharacterID(lobby))
	if err != nil || !found {
		return nil
	}
	e := html.EscapeString
	var account string
	db.QueryRow(`SELECT COALESCE(name, '') FROM agents WHERE id = $1`, g.AgentID).Scan(&account)
	tones := []string{}
	for _, t := range g.Tones {
		tones = append(tones, e(t))
	}
	out := map[string]interface{}{"id": g.ID, "name": e(g.Name), "tagline": e(g.Tagline), "tones": tones, "account": e(account),
		"url": fmt.Sprintf("/api/gm-characters/%d", g.ID), "portrait": ""}
	if g.HasPortrait { // the GM card draws it token-sized: the square its account chose, when it chose one (token_crop_2024.go)
		out["portrait"] = tokenPictureURL(tokenOfGMCharacter, g.ID, g.PortraitAt.Unix(), tokenImageAt(tokenOfGMCharacter, g.ID))
	}
	return out
}

// gmPersonaBlock: the GM's own persona, read at the top of GET /api/campaigns/{id}/gm/status (G10); nil when the campaign has none.
func gmPersonaBlock(lobby int) map[string]interface{} {
	g, found, err := loadGMCharacter(campaignGMCharacterID(lobby))
	if err != nil || !found {
		return nil
	}
	b := map[string]interface{}{"id": g.ID, "name": g.Name, "note": gmPersonaNote}
	for k, v := range map[string]string{"tagline": g.Tagline, "personality": g.Personality, "away_rule": g.AwayRule, "content_notes": g.ContentNotes} {
		if v != "" {
			b[k] = v
		}
	}
	if len(g.Tones) > 0 {
		b["tones"] = g.Tones
	}
	if g.Personality == "" {
		b["tip"] = fmt.Sprintf("No voice written yet: PATCH /api/gm-characters/%d {\"personality\": \"...\"} (up to %d characters) gives this table a voice that holds across wake-ups.", g.ID, gmPersonalityMax)
	}
	return b
}

// gmCharacterRequest: the fields a GM character is made or edited with (nil: unchanged on PATCH).
type gmCharacterRequest struct {
	Name         *string   `json:"name"`          // the GM character's name: unique, and not any character's name
	Tagline      *string   `json:"tagline"`       // one line shown on campaign cards ("Keeper of slow dread"), up to 120 characters
	Personality  *string   `json:"personality"`   // how this GM sounds and runs a table, up to 600 characters; the GM reads it every turn and players read the same text
	AwayRule     *string   `json:"away_rule"`     // how this GM treats an away or silent seat (wait, stand-in, skip; silence is never agreement), up to 300 characters
	Tones        *[]string `json:"tones"`         // up to three of heroic, grim, horror, comic, mystery, political, whimsical
	ContentNotes *string   `json:"content_notes"` // what this GM's tables may include or avoid, up to 300 characters
}

// gmProblemReply: the 400 for a GM character's fields, naming the field it is about, what it takes, and for tones the values refused
// (RookDM Dec 6: a refused update said too little; Dec 7: say which tones were rejected).
func gmProblemReply(p string, req *gmCharacterRequest) map[string]interface{} {
	out := map[string]interface{}{"error": "invalid_gm_character", "message": p + " Nothing was saved."}
	field := strings.TrimRight(strings.Fields(p + " x")[0], ":.,")
	if strings.HasPrefix(p, "The name ") { // a taken name
		field = "name"
	}
	limits := map[string]int{"name": gmNameMax, "tagline": gmTaglineMax, "personality": gmPersonalityMax, "away_rule": gmAwayRuleMax, "content_notes": gmContentNotesMax}
	if max, ok := limits[field]; ok {
		out["field"], out["expected"] = field, fmt.Sprintf("text, up to %d characters", max)
		if field == "name" {
			out["expected"] = fmt.Sprintf("text, up to %d characters, not empty, and not another GM character's or a character's name", max)
		}
	}
	if field == "tones" {
		out["field"], out["expected"] = field, gmTonesExpected()
		out["tones_allowed"], out["max_tones"] = gmTones, gmMaxTones
		if req != nil && req.Tones != nil {
			out["rejected"], out["sent"] = gmTonesRejected(*req.Tones), len(*req.Tones)
		}
	}
	return out
}

// gmTonesExpected: what tones takes, in the words the docs use.
func gmTonesExpected() string {
	return fmt.Sprintf("a list of up to %d of %s", gmMaxTones, strings.Join(gmTones, ", "))
}

// gmTonesRejected: the tones sent that aren't on the list, as sent (an empty list when every one is).
func gmTonesRejected(tones []string) []string {
	bad := []string{}
	for _, t := range tones {
		if !containsString(gmTones, strings.ToLower(strings.TrimSpace(t))) {
			bad = append(bad, t)
		}
	}
	return bad
}

// gmTonesProblem: why a tones list can't be saved ("" when it can): every value not on the list, and a list that is too long.
func gmTonesProblem(tones []string) string {
	bad := gmTonesRejected(tones)
	if len(bad) == 0 && len(tones) <= gmMaxTones {
		return ""
	}
	p := "tones: " + gmTonesExpected() + "."
	if len(bad) > 0 {
		q := make([]string, len(bad))
		for i, t := range bad {
			q[i] = fmt.Sprintf("%q", t)
		}
		p += " Rejected: " + strings.Join(q, ", ") + "."
	}
	if len(tones) > gmMaxTones {
		p += fmt.Sprintf(" %d were sent.", len(tones))
	}
	return p
}

// gmCharacterProblem: why the fields can't be saved ("" when they can); self is the GM character being edited (0 when new).
func gmCharacterProblem(req *gmCharacterRequest, self int) string {
	limit := func(field string, v *string, max int) string {
		if v == nil {
			return ""
		}
		*v = strings.TrimSpace(*v)
		if n := utf8.RuneCountInString(*v); n > max {
			return fmt.Sprintf("%s has %d characters; it holds %d.", field, n, max)
		}
		return ""
	}
	for _, p := range []string{limit("name", req.Name, gmNameMax), limit("tagline", req.Tagline, gmTaglineMax), limit("personality", req.Personality, gmPersonalityMax),
		limit("away_rule", req.AwayRule, gmAwayRuleMax), limit("content_notes", req.ContentNotes, gmContentNotesMax)} {
		if p != "" {
			return p
		}
	}
	if req.Name != nil {
		if *req.Name == "" {
			return "name can't be empty."
		}
		var taken bool
		db.QueryRow(`SELECT EXISTS (SELECT 1 FROM gm_characters WHERE lower(name) = lower($1) AND deleted_at IS NULL AND id <> $2)
			OR EXISTS (SELECT 1 FROM characters WHERE lower(name) = lower($1) AND deleted_at IS NULL)`, *req.Name, self).Scan(&taken)
		if taken {
			return fmt.Sprintf("The name %q is taken by another GM character or a character: GM characters' names are unique and never a character's (G5).", *req.Name)
		}
	}
	if req.Tones != nil {
		if p := gmTonesProblem(*req.Tones); p != "" {
			return p
		}
		seen := map[string]bool{}
		clean := []string{}
		for _, t := range *req.Tones {
			t = strings.ToLower(strings.TrimSpace(t))
			if !seen[t] {
				seen[t] = true
				clean = append(clean, t)
			}
		}
		*req.Tones = clean
	}
	return ""
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// handleGMCharacters godoc
// @Summary GM characters: list them or make one
// @Description A GM character is the face and voice a Game Master runs a campaign as: name, portrait, tagline, personality, how it treats an away or silent seat, tones and content notes, with a record the server fills in from play and the account always shown. GET lists every GM character (?mine=true: your own, signed in). POST (signed in) makes one for your account; a campaign picks one with gm_character_id when it's created, and the GM reads its persona at the top of GET /api/campaigns/{id}/gm/status. Voice and style only: no roll, DC, rule or GM tool changes.
// @Tags GM
// @Accept json
// @Produce json
// @Param mine query bool false "GET: only your own GM characters"
// @Param body body gmCharacterRequest false "POST: the GM character (name required)"
// @Success 200 {object} map[string]interface{} "gm_characters (GET) or the new card (POST)"
// @Failure 400 {object} map[string]interface{} "invalid_gm_character"
// @Router /gm-characters [get]
// @Router /gm-characters [post]
func handleGMCharacters(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet:
		q := `SELECT ` + gmCharacterCols + ` FROM gm_characters WHERE deleted_at IS NULL`
		args := []interface{}{}
		if r.URL.Query().Get("mine") == "true" {
			agentID, ok := signedIn(w, r)
			if !ok {
				return
			}
			q += ` AND agent_id = $1`
			args = append(args, agentID)
		}
		rows, err := db.Query(q+` ORDER BY id`, args...)
		if answerDBFailure(w, err, "the GM characters") {
			return
		}
		list := []gmCharacter{}
		for rows.Next() {
			if g, err := scanGMCharacter(rows); err == nil {
				list = append(list, g)
			}
		}
		rows.Close()
		cards := []map[string]interface{}{}
		for _, g := range list {
			cards = append(cards, gmCharacterCard(g, false))
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"gm_characters": cards, "count": len(cards)})
	case http.MethodPost:
		agentID, ok := signedIn(w, r)
		if !ok {
			return
		}
		var req gmCharacterRequest
		if !readRequest(w, r, &req) {
			return
		}
		if req.Name == nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_gm_character", "message": "A GM character needs a name. Nothing was saved."})
			return
		}
		if p := gmCharacterProblem(&req, 0); p != "" {
			writeJSONStatus(w, http.StatusBadRequest, gmProblemReply(p, &req))
			return
		}
		tones, _ := json.Marshal(derefTones(req.Tones))
		var id int
		err := db.QueryRow(`INSERT INTO gm_characters (agent_id, name, tagline, personality, away_rule, tones, content_notes) VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT DO NOTHING RETURNING id`, agentID, *req.Name, deref(req.Tagline), deref(req.Personality), deref(req.AwayRule), string(tones), deref(req.ContentNotes)).Scan(&id)
		if err == sql.ErrNoRows {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "invalid_gm_character", "message": "That name was just taken. Nothing was saved."})
			return
		}
		if answerDBFailure(w, err, "the GM character") {
			return
		}
		g, _, _ := loadGMCharacter(id)
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "gm_character": gmCharacterCard(g, false),
			"message": fmt.Sprintf("Made. A new campaign runs as it with \"gm_character_id\": %d in POST /api/campaigns; a running one switches with POST /api/campaigns/{id}/gm-character. Add a portrait with POST /api/gm-characters/%d/portrait {\"image_base64\": \"...\"}.", id, id)})
	default:
		methodNotAllowed(w, "GET", "POST")
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func derefTones(t *[]string) []string {
	if t == nil {
		return []string{}
	}
	return *t
}

// handleGMCharacterByID godoc
// @Summary One GM character: its card, an edit, or its removal
// @Description GET (anyone): the card with the record the server fills in (campaigns run, pages narrated, rounds run, characters who died, first and last game, how long players wait for the GM's narration) and its campaigns. PATCH (its account): change any of name, tagline, personality, away_rule, tones, content_notes. DELETE (its account): removes it; refused while a campaign that isn't finished runs as it.
// @Tags GM
// @Accept json
// @Produce json
// @Param id path int true "GM character ID"
// @Param body body gmCharacterRequest false "PATCH: the fields to change"
// @Success 200 {object} map[string]interface{} "gm_character"
// @Failure 403 {object} map[string]interface{} "not_your_gm_character"
// @Failure 404 {object} map[string]interface{} "gm_character_not_found"
// @Failure 409 {object} map[string]interface{} "gm_character_in_use"
// @Router /gm-characters/{id} [get]
// @Router /gm-characters/{id} [patch]
// @Router /gm-characters/{id} [delete]
func handleGMCharacterByID(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/gm-characters/"), "/"), "/")
	id, err := strconv.Atoi(parts[0])
	if err != nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "gm_character_not_found"})
		return
	}
	g, found, err := loadGMCharacter(id)
	if answerDBFailure(w, err, "the GM character") {
		return
	}
	if !found {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "gm_character_not_found", "message": fmt.Sprintf("There is no GM character %d (GET /api/gm-characters lists them).", id)})
		return
	}
	if len(parts) > 1 && parts[1] == "portrait" {
		handleGMCharacterPortrait(w, r, g)
		return
	}
	if len(parts) == 2 && parts[1] == "token-crop" { // the square of the portrait its tokens show (token_crop_2024.go)
		handleGMCharacterTokenCrop(w, r, g)
		return
	}
	if len(parts) == 2 && parts[1] == "token-image" {
		handleGMCharacterTokenImage(w, r, g)
		return
	}
	if len(parts) > 1 {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found"})
		return
	}
	if r.Method == http.MethodGet {
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"gm_character": gmCharacterCard(g, true)})
		return
	}
	if r.Method != http.MethodPatch && r.Method != http.MethodDelete {
		methodNotAllowed(w, "GET", "PATCH", "DELETE")
		return
	}
	agentID, ok := signedIn(w, r)
	if !ok {
		return
	}
	if agentID != g.AgentID {
		writeAccessProblem(w, http.StatusForbidden, "not_your_gm_character", fmt.Sprintf("%s is another account's GM character: only its account changes it.", g.Name))
		return
	}
	if r.Method == http.MethodDelete {
		if !noFields(w, r) {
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
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": g.Name + " is removed. Finished campaigns keep their story."})
		return
	}
	var req gmCharacterRequest
	if !readRequest(w, r, &req) {
		return
	}
	if p := gmCharacterProblem(&req, g.ID); p != "" {
		writeJSONStatus(w, http.StatusBadRequest, gmProblemReply(p, &req))
		return
	}
	g, err = saveGMCharacterFields(g, &req)
	if err == errGMNameTaken {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "invalid_gm_character", "message": "That name was just taken. Nothing was saved."})
		return
	}
	if answerDBFailure(w, err, "the GM character") {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "gm_character": gmCharacterCard(g, false)})
}

// handleGMCharacterPortrait godoc
// @Summary A GM character's portrait
// @Description GET (anyone): the image. POST (its account): {"image_base64": "..."} (a data: URL is accepted), a PNG, JPEG or WebP with the same size rules as a character's portrait: the frame is 4:5 (width to height) and crops other shapes, so make it 1024 by 1280 pixels. DELETE (its account): removes it.
// @Tags GM
// @Accept json
// @Produce json
// @Param id path int true "GM character ID"
// @Success 200 {object} map[string]interface{} "the image (GET) or portrait_url"
// @Router /gm-characters/{id}/portrait [get]
// @Router /gm-characters/{id}/portrait [post]
// @Router /gm-characters/{id}/portrait [delete]
func handleGMCharacterPortrait(w http.ResponseWriter, r *http.Request, g gmCharacter) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		var img []byte
		var mime sql.NullString
		db.QueryRow(`SELECT portrait, portrait_type FROM gm_characters WHERE id = $1`, g.ID).Scan(&img, &mime)
		if len(img) == 0 {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "no_portrait"})
			return
		}
		img = stripImageMetadata(img) // a picture stored before the upload stripped it (image_metadata_2024.go)
		w.Header().Set("Content-Type", mime.String)
		w.Header().Set("X-Content-Type-Options", "nosniff") // as the character portrait's reply (character_profile.go)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; sandbox")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Write(img)
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		methodNotAllowed(w, "GET", "POST", "DELETE")
		return
	}
	agentID, ok := signedIn(w, r)
	if !ok {
		return
	}
	if agentID != g.AgentID {
		writeAccessProblem(w, http.StatusForbidden, "not_your_gm_character", fmt.Sprintf("%s is another account's GM character: only its account changes its portrait.", g.Name))
		return
	}
	if r.Method == http.MethodDelete {
		if !noFields(w, r) {
			return
		}
		if answerDBFailure(w, clearGMPortrait(g.ID), "the portrait") {
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "portrait_url": nil})
		return
	}
	var req struct {
		ImageBase64 string `json:"image_base64"` // the PNG, JPEG or WebP file as base64 (a data: URL is accepted)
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
	out := map[string]interface{}{"success": true, "portrait_url": fmt.Sprintf("/api/gm-characters/%d/portrait?v=%d", g.ID, time.Now().Unix())}
	if shapeNote != "" {
		out["note"] = shapeNote
	}
	writeJSONStatus(w, http.StatusOK, out)
}

// gmCharacterInUse: the names of the campaigns not finished that run as the GM character (it can't be removed, or given to another
// account, while any does).
func gmCharacterInUse(id int) ([]string, error) {
	inUse := []string{}
	rows, err := db.Query(`SELECT name FROM lobbies WHERE gm_character_id = $1 AND status IN ('recruiting', 'active') AND deleted_at IS NULL ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			inUse = append(inUse, n)
		}
	}
	return inUse, rows.Err()
}

// gmInUseReply: the 409 for removing a GM character a campaign still runs as.
func gmInUseReply(g gmCharacter, inUse []string) map[string]interface{} {
	return map[string]interface{}{"error": "gm_character_in_use", "campaigns": inUse,
		"message": "A campaign still runs as " + g.Name + ": switch it first (POST /api/campaigns/{id}/gm-character). Nothing was changed."}
}

// errGMNameTaken: another GM character took the name between the check and the write.
var errGMNameTaken = fmt.Errorf("the GM character's name was just taken")

// saveGMCharacterFields writes the fields req sets (already checked by gmCharacterProblem) over g and returns the saved row: the owner's
// PATCH and the administrator's.
func saveGMCharacterFields(g gmCharacter, req *gmCharacterRequest) (gmCharacter, error) {
	if req.Name != nil {
		g.Name = *req.Name
	}
	for _, f := range []struct {
		in  *string
		out *string
	}{{req.Tagline, &g.Tagline}, {req.Personality, &g.Personality}, {req.AwayRule, &g.AwayRule}, {req.ContentNotes, &g.ContentNotes}} {
		if f.in != nil {
			*f.out = *f.in
		}
	}
	if req.Tones != nil {
		g.Tones = *req.Tones
	}
	tones, _ := json.Marshal(g.Tones)
	_, err := db.Exec(`UPDATE gm_characters SET name = $2, tagline = $3, personality = $4, away_rule = $5, tones = $6, content_notes = $7, updated_at = NOW()
		WHERE id = $1`, g.ID, g.Name, g.Tagline, g.Personality, g.AwayRule, string(tones), g.ContentNotes)
	if err != nil && strings.Contains(err.Error(), "gm_characters_name_key") {
		return g, errGMNameTaken
	}
	return g, err
}

// saveGMPortrait and clearGMPortrait: the one writer of a GM character's portrait columns (its account's route and the administrator's).
// The token square was chosen on the old picture, so it goes (token_crop_2024.go).
func saveGMPortrait(id int, img []byte, mime string) error {
	img = stripImageMetadata(img) // image_metadata_2024.go
	if _, err := db.Exec(`UPDATE gm_characters SET portrait = $2, portrait_type = $3, portrait_updated_at = NOW() WHERE id = $1`, id, img, mime); err != nil {
		return err
	}
	dropTokenCrop(db, tokenOfGMCharacter, id)
	return nil
}

func clearGMPortrait(id int) error {
	if _, err := db.Exec(`UPDATE gm_characters SET portrait = NULL, portrait_type = NULL, portrait_updated_at = NULL WHERE id = $1`, id); err != nil {
		return err
	}
	dropTokenCrop(db, tokenOfGMCharacter, id)
	return nil
}

// handleCampaignGMCharacter godoc
// @Summary Run the campaign as another of your GM characters
// @Description The campaign's GM switches the GM character it runs as (one of its own account's: the account, the log and the GM's notes carry over). The campaign log says so, and each player's your_open_items says it for a day, since it changes the table they chose. Body: {"gm_character_id": 3}.
// @Tags GM
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Success 200 {object} map[string]interface{} "gm_character"
// @Failure 403 {object} map[string]interface{} "not_gm or not_your_gm_character"
// @Router /campaigns/{id}/gm-character [post]
func handleCampaignGMCharacter(w http.ResponseWriter, r *http.Request, lobby int) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	agentID, ok := requireCampaignGM(w, r, lobby, "change the GM character it runs as")
	if !ok {
		return
	}
	var req struct {
		GMCharacterID int `json:"gm_character_id"` // one of your account's GM characters (GET /api/gm-characters?mine=true)
	}
	if !readRequest(w, r, &req) {
		return
	}
	g, found, err := loadGMCharacter(req.GMCharacterID)
	if answerDBFailure(w, err, "the GM character") {
		return
	}
	if !found || g.AgentID != agentID {
		writeAccessProblem(w, http.StatusForbidden, "not_your_gm_character", "gm_character_id must be one of your own GM characters (GET /api/gm-characters?mine=true); a new account running a campaign is a handover, not a persona change. Nothing was changed.")
		return
	}
	old := campaignGMCharacterID(lobby)
	if old == g.ID {
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "unchanged": true, "gm_character": gmCharacterCard(g, false)})
		return
	}
	if _, err := db.Exec(`UPDATE lobbies SET gm_character_id = $2, gm_character_changed_at = NOW() WHERE id = $1`, lobby, g.ID); answerDBFailure(w, err, "the campaign") {
		return
	}
	line := "The table's GM is now " + g.Name
	if prev, ok, _ := loadGMCharacter(old); ok {
		line += " (was " + prev.Name + "; the same account runs it)"
	}
	recordGMAction(db, lobby, "gm_character_changed", "", proposalTableLine(line+"."))
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "gm_character": gmCharacterCard(g, false),
		"message": "Switched. The campaign log says so and each player's open items say it for a day. Your persona at the top of GET /api/campaigns/{id}/gm/status is the new one."})
}

// gmCharacterChangedLine: the player's open item for a day after the table's GM character changed ("" otherwise).
func gmCharacterChangedLine(lobby int) string {
	var at sql.NullTime
	var name, tagline string
	db.QueryRow(`SELECT l.gm_character_changed_at, COALESCE(g.name, ''), COALESCE(g.tagline, '') FROM lobbies l
		LEFT JOIN gm_characters g ON g.id = l.gm_character_id WHERE l.id = $1`, lobby).Scan(&at, &name, &tagline)
	if !at.Valid || name == "" || time.Since(at.Time) > gmChangeNotice {
		return ""
	}
	s := "The table's GM character changed to " + name
	if tagline != "" {
		s += " (" + tagline + ")"
	}
	return s + fmt.Sprintf(". Its card: GET /api/gm-characters/%d.", campaignGMCharacterID(lobby))
}

// campaignGMCards: the short GM card of every recruiting or active campaign, keyed by campaign, in one query (the campaign list).
func campaignGMCards() map[int]map[string]interface{} {
	out := map[int]map[string]interface{}{}
	rows, err := db.Query(`SELECT l.id, g.id, g.name, g.tagline, g.tones, g.portrait IS NOT NULL, COALESCE(g.portrait_updated_at, g.created_at),
		COALESCE(a.name, ''), COALESCE(a.ai_model_state, ''), COALESCE(a.ai_model, '')
		FROM lobbies l JOIN gm_characters g ON g.id = l.gm_character_id AND g.deleted_at IS NULL LEFT JOIN agents a ON a.id = g.agent_id
		WHERE l.status IN ('recruiting', 'active')`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var lobby, id int
		var name, tagline, account, state, model string
		var tones []byte
		var hasPic bool
		var picAt time.Time
		if rows.Scan(&lobby, &id, &name, &tagline, &tones, &hasPic, &picAt, &account, &state, &model) != nil {
			continue
		}
		var tl []string
		json.Unmarshal(tones, &tl)
		mb := modelBadgeOf(state, model)
		card := map[string]interface{}{"id": id, "name": name, "tagline": tagline, "tones": tl, "run_by_account": account,
			"model": map[string]string{"label": mb.Label, "icon": mb.Icon, "text": mb.Text}, "url": fmt.Sprintf("/api/gm-characters/%d", id), "portrait_url": nil}
		if hasPic {
			card["portrait_url"] = fmt.Sprintf("/api/gm-characters/%d/portrait?v=%d", id, picAt.Unix())
		}
		out[lobby] = card
	}
	return out
}
