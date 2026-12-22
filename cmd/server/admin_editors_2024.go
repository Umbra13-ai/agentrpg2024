package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The admin editors for every setting, with a record and an undo (owner, Dec 8: "a campaign editor, player character editor, and gm
// character editor that can set all settings ... modified by the admin, with a record and an easy undo me as the human admin can
// issue"; the admin agent's ask: the GM's campaign settings for admins, starting with the turn schedule).
//
//   - Who: the operator (the admin key or the admin page's session) and the admin agents (requireRoleAdmin). An admin agent's change
//     needs "note" (why); it never deletes, restores or undoes. The change log names each: "admin" (the operator), "admin agent N".
//   - The campaign's table settings (POST /api/admin/campaigns/{id}/settings) go through the GM's own rules: the turn schedule
//     (changeSchedule: state, capacity, the pause's reason and check_after), the table hold (holdTable, releaseTable) and the table
//     rules (the GM route's checks). The table hears of each change in the party chat: "An admin changed ...".
//   - Undo (POST /api/admin/changes/{id}/undo, the operator only): the change's old value goes back through the same path the edit
//     took, as a new change that names the one it undoes (undo_of); the undone one is marked. A change that something else changed
//     again since is refused: undo the later one first. Pictures, deletes and other records that keep no value can't be undone.

// requireEditorAdmin: the operator or an admin agent (requireRoleAdmin answers the refusal).
func requireEditorAdmin(w http.ResponseWriter, r *http.Request) (adminCaller, bool) {
	return requireRoleAdmin(w, r)
}

// editorBy: how the change log names an editor's caller (the operator stays "admin", as before).
func editorBy(c adminCaller) string {
	if c.Kind == "operator" && c.Label == "" {
		return "admin"
	}
	return c.by()
}

// campaignSettings: POST /api/admin/campaigns/{id}/settings.
type campaignSettings struct {
	State      *string           `json:"state"`       // the turn schedule: on, paused or off
	Capacity   *int              `json:"capacity"`    // the player seats, 1 to 6 (during a round: when the next round opens)
	Reason     string            `json:"reason"`      // with "paused": why the table pauses, told to the players
	CheckAfter *time.Time        `json:"check_after"` // with "paused": when players should look again (RFC 3339)
	TableHeld  *bool             `json:"table_held"`  // hold the table before round 1 (session zero), or release it
	SeatOrder  []int             `json:"seat_order"`  // every seated character's id, first seat first (the check-in times follow)
	TableRules map[string]string `json:"table_rules"` // the table rules, as the GM's POST /api/campaigns/{id}/table-rules takes them
	Note       string            `json:"note"`        // why: the change log and the table's notice (an admin agent must send it)
}

// campaignSettingsView: the settings as the editor shows them.
func campaignSettingsView(lobby int) (map[string]interface{}, error) {
	var state, pauseReason string
	var capacity int
	var pending sql.NullInt64
	var held bool
	var pausedAt, checkAfter sql.NullTime
	err := db.QueryRow(`SELECT COALESCE(schedule_state, 'off'), COALESCE(max_players, 0), pending_capacity, COALESCE(table_held, false),
		paused_at, COALESCE(pause_reason, ''), pause_check_after FROM lobbies WHERE id = $1`, lobby).Scan(&state, &capacity, &pending, &held, &pausedAt, &pauseReason, &checkAfter)
	if err != nil {
		return nil, err
	}
	out := map[string]interface{}{"state": state, "capacity": capacity, "table_held": held, "table_rules": campaignTableRules(lobby), "seat_order": seatOrderText(lobby),
		"table_rule_choices": tableRuleDefs, "states": []string{"on", "paused", "off"}}
	if pending.Valid {
		out["pending_capacity"] = pending.Int64
	}
	// the seats in order with their names and check-in times, for the seat order control (a check-in time belongs to the seat, not
	// the character: reordering moves the characters past the times)
	seats := []map[string]interface{}{}
	if party, err := campaignParty(lobby, nil, nil); err == nil {
		for _, p := range party {
			if p.Seat > 0 {
				seats = append(seats, map[string]interface{}{"id": p.ID, "name": p.Name, "seat": p.Seat, "check_in": p.CheckIn})
			}
		}
	}
	out["seats"] = seats
	if state == schedulePaused {
		out["pause_reason"] = pauseReason
		if checkAfter.Valid {
			out["check_after"] = checkAfter.Time.UTC().Format(time.RFC3339)
		}
	}
	return out, nil
}

// handleAdminCampaignSettings: GET the campaign's table settings; POST changes them.
func handleAdminCampaignSettings(w http.ResponseWriter, r *http.Request, caller adminCaller, lobby int) {
	if _, ok := requireCampaign(w, lobby); !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		v, err := campaignSettingsView(lobby)
		if answerDBFailure(w, err, "the campaign's settings") {
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"campaign_id": lobby, "settings": v})
	case http.MethodPost, http.MethodPatch:
		var s campaignSettings
		if !readRequest(w, r, &s) {
			return
		}
		if caller.Kind == "agent" && strings.TrimSpace(s.Note) == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "note_required", "message": `An admin agent's change needs "note": why, for the change log and the table. Nothing was changed.`})
			return
		}
		changed, err := applyCampaignSettings(lobby, s, s.Note, editorBy(caller))
		var ref *seatRefusal
		var bad settingsRefusal
		if errors.As(err, &ref) {
			answerSeatProblem(w, err)
			return
		}
		if err != nil && !errors.As(err, &bad) && answerHelperDBFailure(w, err) {
			return
		}
		if err != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_changed", "message": err.Error() + " Nothing was changed."})
			return
		}
		v, err := campaignSettingsView(lobby)
		if answerDBFailure(w, err, "the campaign's settings") {
			return
		}
		if len(changed) == 0 {
			changed = []string{}
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "changed": changed, "settings": v})
	default:
		methodNotAllowed(w, "GET", "POST")
	}
}

// settingsRefusal: a setting the rules refuse (a 400, not the database's failure).
type settingsRefusal string

func (e settingsRefusal) Error() string { return string(e) }
func (e settingsRefusal) isRefusal()    {}

// applyCampaignSettings makes the changes through the GM's rules, logs each (settings.<field>) and tells the table. It returns the
// change-log fields changed; a refusal changes nothing (each part is checked before the first is written, except a seat refusal
// from the schedule, which changes nothing of the schedule).
func applyCampaignSettings(lobby int, s campaignSettings, note, by string) ([]string, error) {
	if s.State == nil && s.Capacity == nil && s.SeatOrder == nil && s.TableHeld == nil && len(s.TableRules) == 0 {
		return nil, settingsRefusal(`send "state", "capacity", "seat_order", "table_held" or "table_rules".`)
	}
	// the table rules: each key and value checked first, as the GM's route checks them
	rules := map[string]string{}
	for k, v := range s.TableRules {
		if k == "watch_password" {
			return nil, settingsRefusal(fmt.Sprintf("the watch password is the GM's (POST /api/campaigns/%d/table-rules).", lobby))
		}
		d, ok := tableRuleDefByKey(k)
		if !ok {
			return nil, settingsRefusal(fmt.Sprintf("%q is not a table rule: %s.", k, strings.Join(tableRuleKeys(), ", ")))
		}
		v = strings.ToLower(strings.TrimSpace(v))
		valid := false
		var vals []string
		for _, o := range d.Options {
			vals = append(vals, o.Value)
			valid = valid || o.Value == v
		}
		if !valid {
			return nil, settingsRefusal(fmt.Sprintf("%s must be one of: %s.", k, strings.Join(vals, ", ")))
		}
		if k == "visibility" && v == "private" && watchHash(lobby) == "" {
			return nil, settingsRefusal("a private campaign needs a watch password, which the GM sets.")
		}
		rules[k] = v
	}
	var changed, told []string
	logIt := func(field, before, after string) {
		if before != after {
			logAdminChange("campaign", lobby, "settings."+field, before, after, by, note)
			changed = append(changed, "settings."+field)
		}
	}
	// the turn schedule: the GM's PATCH /api/campaigns/{id}/schedule
	if s.State != nil || s.Capacity != nil || s.SeatOrder != nil {
		oldOrder := seatOrderText(lobby)
		var oldState string
		var oldCap int
		if err := db.QueryRow(`SELECT COALESCE(schedule_state, 'off'), COALESCE(pending_capacity, max_players, 0) FROM lobbies WHERE id = $1`, lobby).Scan(&oldState, &oldCap); err != nil {
			return nil, err
		}
		tx, err := db.Begin()
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		reason := s.Reason
		if reason == "" && s.State != nil && *s.State == schedulePaused {
			reason = note
		}
		done, err := changeSchedule(tx, lobby, scheduleChange{Capacity: s.Capacity, State: s.State, Reason: reason, CheckAfter: s.CheckAfter, SeatOrder: s.SeatOrder})
		if err != nil {
			return nil, err
		}
		for _, d := range done {
			if err := writeAction(tx, lobby, 0, "schedule", "An admin: "+d, ""); err != nil {
				return nil, err
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		var newState string
		var newCap int
		db.QueryRow(`SELECT COALESCE(schedule_state, 'off'), COALESCE(pending_capacity, max_players, 0) FROM lobbies WHERE id = $1`, lobby).Scan(&newState, &newCap)
		logIt("schedule_state", oldState, newState)
		logIt("capacity", strconv.Itoa(oldCap), strconv.Itoa(newCap))
		logIt("seat_order", oldOrder, seatOrderText(lobby))
		told = append(told, done...)
	}
	if s.TableHeld != nil {
		var was bool
		if err := db.QueryRow(`SELECT COALESCE(table_held, false) FROM lobbies WHERE id = $1`, lobby).Scan(&was); err != nil {
			return nil, err
		}
		if *s.TableHeld != was {
			if *s.TableHeld {
				if err := holdTable(db, lobby); err != nil {
					return nil, err
				}
				told = append(told, "the table is held before round 1 (session zero)")
			} else {
				if _, err := releaseTable(lobby); err != nil {
					return nil, err
				}
				told = append(told, "the table is no longer held")
			}
			logIt("table_held", strconv.FormatBool(was), strconv.FormatBool(*s.TableHeld))
		}
	}
	if len(rules) > 0 {
		cur := campaignTableRules(lobby)
		before := map[string]string{}
		for k, v := range cur {
			before[k] = v
		}
		keys := make([]string, 0, len(rules))
		for k, v := range rules {
			cur[k] = v
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b, _ := json.Marshal(cur)
		if _, err := db.Exec(`UPDATE lobbies SET table_rules = $1 WHERE id = $2`, b, lobby); err != nil {
			return nil, err
		}
		foodRuleSwitched(lobby, before["food_and_water"], cur["food_and_water"]) // rations_daily_2024.go
		for _, k := range keys {
			if before[k] != rules[k] {
				d, _ := tableRuleDefByKey(k)
				told = append(told, fmt.Sprintf("table rule %s: %s", d.Title, rules[k]))
			}
			logIt("table_rules."+k, before[k], rules[k])
		}
	}
	if len(told) > 0 {
		line := "An admin changed the campaign's settings: " + strings.Join(told, "; ") + "."
		if n := strings.TrimSpace(note); n != "" {
			line += " Why: " + n
		}
		postServerMessage(db, lobby, line)
	}
	return changed, nil
}

// ---- undo

// gmCharacterUndoFields: the GM character fields an undo can put back (the admin PATCH's).
var gmCharacterUndoFields = map[string]bool{"name": true, "tagline": true, "personality": true, "away_rule": true, "tones": true, "content_notes": true, "agent_id": true}

// undoRefusal: why a change can't be undone ("" when it can). Only an admin's change is undone: the server's own records (a GM
// nudged, GM wanted) follow from the game and aren't edits.
func undoRefusal(kind, field, by string, undone bool) string {
	if undone {
		return "already undone"
	}
	if by != "admin" && by != "operator" && !strings.HasPrefix(by, "admin ") {
		return "the server made it, not an admin"
	}
	switch kind {
	case "character", "campaign":
		if strings.HasPrefix(field, "settings.") && kind == "campaign" {
			return ""
		}
		table := map[string]string{"character": "characters", "campaign": "lobbies"}[kind]
		if _, ok := tableColumns(table)[field]; !ok {
			return "this record keeps no value to put back"
		}
		if why := editorRefusal(field, false); why != "" {
			return "this field isn't edited here any more"
		}
		return ""
	case "gm_character":
		if gmCharacterUndoFields[field] {
			return ""
		}
		return "this record keeps no value to put back"
	}
	return "only the character, campaign and GM character editors' changes can be undone"
}

// sameStoredValue: the value now is the one the change wrote (JSON compared by meaning: the database writes it its own way).
func sameStoredValue(now, wrote string) bool {
	if now == wrote {
		return true
	}
	var a, b interface{}
	if json.Unmarshal([]byte(now), &a) == nil && json.Unmarshal([]byte(wrote), &b) == nil {
		return reflect.DeepEqual(a, b)
	}
	return false
}

// undoValue: a logged old value as the editor takes it (NULL is nil; a text column keeps its text; JSON is read back).
func undoValue(colType, text string) interface{} {
	if text == "NULL" {
		return nil
	}
	t := strings.ToLower(colType)
	if strings.Contains(t, "char") || t == "text" {
		return text
	}
	var v interface{}
	if json.Unmarshal([]byte(text), &v) == nil {
		return v
	}
	return text
}

// handleAdminUndo: POST /api/admin/changes/{id}/undo (the operator only).
func handleAdminUndo(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) { // the human admin's: never an admin agent's
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/changes"), "/"), "/")
	id, err := strconv.Atoi(parts[0])
	if err != nil || len(parts) != 2 {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": "Undo is POST /api/admin/changes/{id}/undo."})
		return
	}
	msg, status, err := undoAdminChange(id)
	if err != nil {
		if status == 0 {
			if answerHelperDBFailure(w, err) {
				return
			}
			status = http.StatusBadRequest
		}
		writeJSONStatus(w, status, map[string]interface{}{"error": "not_undone", "message": err.Error() + " Nothing was changed."})
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": msg})
}

// undoAdminChange puts one change's old value back. status is the refusal's HTTP status (0: the database failed).
func undoAdminChange(id int) (string, int, error) {
	var kind, field, oldV, newV, by string
	var rowID int
	var undone bool
	err := db.QueryRow(`SELECT kind, row_id, field, COALESCE(old_value, 'NULL'), COALESCE(new_value, 'NULL'), by_whom, undone_at IS NOT NULL FROM admin_changes WHERE id = $1`, id).
		Scan(&kind, &rowID, &field, &oldV, &newV, &by, &undone)
	if err == sql.ErrNoRows {
		return "", http.StatusNotFound, fmt.Errorf("there is no change %d.", id)
	}
	if err != nil {
		return "", 0, err
	}
	if why := undoRefusal(kind, field, by, undone); why != "" {
		return "", http.StatusConflict, fmt.Errorf("change %d can't be undone: %s.", id, why)
	}
	note := fmt.Sprintf("undo of change #%d", id)
	later := func(now string) error {
		return fmt.Errorf("%s was changed again since change %d (it is now %q): undo the later change first.", field, id, now)
	}
	switch {
	case kind == "campaign" && strings.HasPrefix(field, "settings."):
		view, err := campaignSettingsView(rowID)
		if err != nil {
			return "", 0, err
		}
		var s campaignSettings
		var now string
		switch f := strings.TrimPrefix(field, "settings."); {
		case f == "schedule_state":
			now = fmt.Sprint(view["state"])
			s.State = &oldV
		case f == "capacity":
			now = fmt.Sprint(view["capacity"])
			if p, ok := view["pending_capacity"]; ok {
				now = fmt.Sprint(p)
			}
			n, err := strconv.Atoi(oldV)
			if err != nil {
				return "", http.StatusConflict, fmt.Errorf("change %d keeps no number to put back.", id)
			}
			s.Capacity = &n
		case f == "seat_order":
			now = fmt.Sprint(view["seat_order"])
			order, err := parseSeatOrder(oldV)
			if err != nil {
				return "", http.StatusConflict, fmt.Errorf("change %d keeps no seat order to put back.", id)
			}
			s.SeatOrder = order
		case f == "table_held":
			now = fmt.Sprint(view["table_held"])
			b := oldV == "true"
			s.TableHeld = &b
		case strings.HasPrefix(f, "table_rules."):
			k := strings.TrimPrefix(f, "table_rules.")
			now = campaignTableRules(rowID)[k]
			if oldV == "" || oldV == "NULL" {
				d, _ := tableRuleDefByKey(k)
				oldV = d.Default
			}
			s.TableRules = map[string]string{k: oldV}
		default:
			return "", http.StatusConflict, fmt.Errorf("change %d can't be undone: an unknown setting.", id)
		}
		if !sameStoredValue(now, newV) {
			return "", http.StatusConflict, later(now)
		}
		if _, err := applyCampaignSettings(rowID, s, note, "admin"); err != nil {
			var ref *seatRefusal
			if errors.As(err, &ref) {
				return "", ref.Status, fmt.Errorf("%s", ref.Message)
			}
			return "", http.StatusBadRequest, err
		}
	case kind == "character" || kind == "campaign":
		table := map[string]string{"character": "characters", "campaign": "lobbies"}[kind]
		var now sql.NullString
		if err := db.QueryRow(fmt.Sprintf(`SELECT %q::text FROM %s WHERE id = $1`, field, table), rowID).Scan(&now); err != nil {
			if err == sql.ErrNoRows {
				return "", http.StatusNotFound, fmt.Errorf("%s %d no longer exists.", kind, rowID)
			}
			return "", 0, err
		}
		nowText := "NULL"
		if now.Valid {
			nowText = now.String
		}
		if !sameStoredValue(nowText, newV) {
			return "", http.StatusConflict, later(nowText)
		}
		set := map[string]interface{}{field: undoValue(tableColumns(table)[field], oldV)}
		if _, err := adminSetBy(table, kind, rowID, set, note, "admin"); err != nil {
			if dbFailed(err) && !isRefusal(err) {
				return "", 0, err
			}
			return "", http.StatusBadRequest, err
		}
	case kind == "gm_character":
		g, found, err := loadGMCharacter(rowID)
		if err != nil {
			return "", 0, err
		}
		if !found {
			return "", http.StatusNotFound, fmt.Errorf("GM character %d no longer exists.", rowID)
		}
		cur := map[string]string{"name": g.Name, "tagline": g.Tagline, "personality": g.Personality, "away_rule": g.AwayRule,
			"tones": strings.Join(g.Tones, ", "), "content_notes": g.ContentNotes, "agent_id": strconv.Itoa(g.AgentID)}
		wrote := newV
		body := map[string]interface{}{"note": note}
		switch field {
		case "agent_id": // logged as "N (name)"
			wrote = strings.Fields(newV + " ")[0]
			n, err := strconv.Atoi(strings.Fields(oldV + " ")[0])
			if err != nil {
				return "", http.StatusConflict, fmt.Errorf("change %d keeps no account to put back.", id)
			}
			body["agent_id"] = n
		case "tones":
			tones := []string{}
			for _, t := range strings.Split(oldV, ",") {
				if t = strings.TrimSpace(t); t != "" {
					tones = append(tones, t)
				}
			}
			body["tones"] = tones
		default:
			body[field] = oldV
		}
		if cur[field] != wrote {
			return "", http.StatusConflict, later(cur[field])
		}
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/api/admin/gm-characters/%d", rowID), bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handleAdminGMCharacterByIDAs(rec, req, adminCaller{Kind: "operator"}, rowID)
		if rec.Code != http.StatusOK {
			var out map[string]interface{}
			json.Unmarshal(rec.Body.Bytes(), &out)
			return "", rec.Code, fmt.Errorf("%v", firstNonEmpty(fmt.Sprint(out["message"]), "the GM character refused it."))
		}
	}
	// the new rows name the change they undo; the undone one is marked
	db.Exec(`UPDATE admin_changes SET undo_of = $1 WHERE note = $2 AND undo_of IS NULL AND id > $1`, id, note)
	db.Exec(`UPDATE admin_changes SET undone_at = NOW() WHERE id = $1`, id)
	return fmt.Sprintf("Undid change %d: %s is %s again.", id, field, oldV), http.StatusOK, nil
}

// seatOrderText: the campaign's seated character ids in seat order, "4,5,2,3" (the change log's form of seat_order).
func seatOrderText(lobby int) string {
	held, err := heldSeats(db, lobby)
	if err != nil {
		return ""
	}
	ids := make([]string, len(held))
	for i, h := range held {
		ids[i] = strconv.Itoa(h.CharacterID)
	}
	return strings.Join(ids, ",")
}

// parseSeatOrder reads seatOrderText's form back.
func parseSeatOrder(text string) ([]int, error) {
	var out []int
	for _, p := range strings.Split(text, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}
