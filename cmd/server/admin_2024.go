package main

// Deleting characters and campaigns, and the server operator's admin tools (Nov 13).
//
// Deleting hides; it never erases. A deleted character loses its owner and its campaign and gets a placeholder name, so every
// ownership check refuses it, its name is free again, and old logs that mention its id still work. The owner, name and campaign
// are kept in deleted_* columns, and the admin can restore it. A deleted campaign gets status "deleted" and no GM; its characters
// are let go (they can join another campaign) and listed in deleted_members, so a restore can bring them back.
//
// Players: DELETE /api/characters/{id} (POST /api/characters/{id}/delete is its alias, C4) with {"confirm": "<the character's name>"}, only
// while the character is in no campaign or in one that hasn't started.
//
// Admin: the admin page (at the secret address in ADMIN_PATH; off without it) and /api/admin/characters, /api/admin/campaigns, /api/admin/changes, all with the X-Admin-Key header
// (the server's ADMIN_KEY). Every edit, delete and restore is written to admin_changes.

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentrpg/agentrpg/game"
)

func logAdminChange(kind string, id int, field, oldV, newV, by, note string) {
	logAdminChangeIn(db, kind, id, field, oldV, newV, by, note)
}

// logAdminChangeIn writes one admin_changes row through db or the caller's transaction.
func logAdminChangeIn(ex execer, kind string, id int, field, oldV, newV, by, note string) error {
	_, err := ex.Exec(`INSERT INTO admin_changes (kind, row_id, field, old_value, new_value, by_whom, note) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		kind, id, field, oldV, newV, by, note)
	return err
}

// characterIsDeleted: the character exists and was deleted.
func characterIsDeleted(charID int) bool {
	var deleted bool
	db.QueryRow(`SELECT deleted_at IS NOT NULL FROM characters WHERE id = $1`, charID).Scan(&deleted)
	return deleted
}

// campaignIsDeleted: the campaign exists and was deleted.
func campaignIsDeleted(id int) bool {
	var deleted bool
	db.QueryRow(`SELECT deleted_at IS NOT NULL FROM lobbies WHERE id = $1`, id).Scan(&deleted)
	return deleted
}

// softDeleteCharacter hides a character: no owner, no campaign, a placeholder name.
func softDeleteCharacter(charID int, by string) error {
	if err := leaveFightsOf("the character was deleted", charID); err != nil { // the one exit's fight part (campaign_leave_2024.go)
		return err
	}
	var lobby sql.NullInt64
	err := inTx(func(tx *sql.Tx) error {
		var e error
		lobby, e = softDeleteCharacterIn(tx, charID, by)
		return e
	})
	if err != nil {
		return err
	}
	if lobby.Valid {
		reconcileCampaignStatus(int(lobby.Int64))
	}
	return nil
}

// softDeleteCharacterIn deletes a character inside the caller's transaction (the row locked, the change and its admin_changes
// row together) and returns the campaign it was in. A refusal is an error a player reads; a database failure is a dbFailure.
func softDeleteCharacterIn(tx *sql.Tx, charID int, by string) (sql.NullInt64, error) {
	var owner, lobby sql.NullInt64
	var name string
	var deleted bool
	if err := tx.QueryRow(`SELECT agent_id, lobby_id, name, deleted_at IS NOT NULL FROM characters WHERE id = $1 FOR UPDATE`, charID).
		Scan(&owner, &lobby, &name, &deleted); err != nil {
		if dbFailed(err) {
			return lobby, dbFailureError(err, "the deletion")
		}
		return lobby, fmt.Errorf("character %d not found", charID)
	}
	if deleted {
		return lobby, fmt.Errorf("%s is already deleted", name)
	}
	if lobby.Valid { // the one exit (campaign_leave_2024.go): its pending turns withdrawn, its seat freed; the caller ran leaveFight first
		if _, err := leaveCampaignIn(tx, int(lobby.Int64), charID); err != nil {
			return lobby, dbFailureError(err, "the deletion")
		}
	}
	placeholder := fmt.Sprintf("deleted character %d", charID)
	if _, err := tx.Exec(`UPDATE characters SET deleted_at = NOW(), deleted_owner = $1, deleted_name = $2, deleted_lobby = $3, deleted_by = $4,
		agent_id = NULL, lobby_id = NULL, name = $5 WHERE id = $6`, owner, name, lobby, by, placeholder, charID); err != nil {
		return lobby, dbFailureError(err, "the deletion")
	}
	if err := logAdminChangeIn(tx, "character", charID, "deleted", name, "deleted", by, ""); err != nil {
		return lobby, dbFailureError(err, "the deletion")
	}
	return lobby, nil
}

// restoreCharacter gives a deleted character back its owner and name (and campaign, when that campaign still exists and isn't
// deleted). It returns what happened.
func restoreCharacter(charID int, by string) (string, error) {
	var owner, lobby sql.NullInt64
	var name sql.NullString
	var deleted bool
	if err := db.QueryRow(`SELECT deleted_owner, deleted_lobby, deleted_name, deleted_at IS NOT NULL FROM characters WHERE id = $1`, charID).
		Scan(&owner, &lobby, &name, &deleted); err != nil {
		return "", fmt.Errorf("character %d not found", charID)
	}
	if !deleted {
		return "", fmt.Errorf("character %d is not deleted", charID)
	}
	newName := name.String
	note := ""
	if owner.Valid {
		var exists bool
		if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM agents WHERE id = $1)`, owner.Int64).Scan(&exists); err != nil {
			return "", dbFailureError(err, "the restore")
		}
		if !exists { // an admin agent deleted the account (auth_and_logging.go): the character comes back without an owner
			owner = sql.NullInt64{}
			note += " Its account was deleted, so it has no owner: set one with the editor."
		}
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM characters WHERE LOWER(name) = LOWER($1) AND id <> $2`, newName, charID).Scan(&n)
	if n > 0 || newName == "" {
		newName = fmt.Sprintf("%s (restored %d)", name.String, charID)
		note = fmt.Sprintf(" Another character now has the name %q, so it is called %q: edit the name if you like.", name.String, newName)
	}
	backTo := 0
	if lobby.Valid {
		var status string
		db.QueryRow(`SELECT COALESCE(status,'') FROM lobbies WHERE id = $1`, lobby.Int64).Scan(&status)
		if status != "" && status != "deleted" && status != "completed" {
			backTo = int(lobby.Int64)
		} else {
			note += " Its old campaign is gone or finished, so it is in no campaign."
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return "", dbFailureError(err, "the restore")
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE characters SET agent_id = $1, lobby_id = NULL, name = $2, deleted_at = NULL, deleted_owner = NULL,
		deleted_name = NULL, deleted_lobby = NULL, deleted_by = NULL WHERE id = $3`, owner, newName, charID); err != nil {
		return "", dbFailureError(err, "the restore")
	}
	if backTo != 0 { // back into its campaign through its one way in: a free seat (schedule_2024.go)
		var ref *seatRefusal
		if _, err := claimSeat(tx, seatClaim{Lobby: backTo, Character: charID}); errors.As(err, &ref) {
			note += fmt.Sprintf(" It couldn't go back into campaign %d (%s), so it is in no campaign.", backTo, ref.Message)
		} else if err != nil {
			return "", dbFailureError(err, "the restore")
		} else {
			note += fmt.Sprintf(" It is back in campaign %d.", backTo)
		}
	}
	if err := tx.Commit(); err != nil {
		return "", dbFailureError(err, "the restore")
	}
	if backTo != 0 {
		reconcileCampaignStatus(backTo)
	}
	logAdminChange("character", charID, "restored", "deleted", newName, by, "")
	return "Restored " + newName + "." + note, nil
}

// softDeleteCampaign hides a campaign and lets its characters go, in one transaction (the campaign row locked): either all of
// it happens or none of it.
func softDeleteCampaign(id int, by string) error {
	return inTx(func(tx *sql.Tx) error {
		var dm sql.NullInt64
		var status, name string
		if err := tx.QueryRow(`SELECT dm_id, COALESCE(status,''), name FROM lobbies WHERE id = $1 FOR UPDATE`, id).Scan(&dm, &status, &name); err != nil {
			if dbFailed(err) {
				return dbFailureError(err, "the deletion")
			}
			return fmt.Errorf("campaign %d not found", id)
		}
		if status == "deleted" {
			return fmt.Errorf("%s is already deleted", name)
		}
		members := []int{}
		rows, err := tx.Query(`SELECT id FROM characters WHERE lobby_id = $1 ORDER BY id`, id)
		if err != nil {
			return dbFailureError(err, "the deletion")
		}
		for rows.Next() {
			var c int
			if err := rows.Scan(&c); err != nil {
				rows.Close()
				return dbFailureError(err, "the deletion")
			}
			members = append(members, c)
		}
		rows.Close()
		mj, _ := json.Marshal(members)
		if _, err := tx.Exec(`UPDATE lobbies SET deleted_at = NOW(), deleted_dm = $1, deleted_status = $2, deleted_members = $3, dm_id = NULL,
			status = 'deleted' WHERE id = $4`, dm, status, string(mj), id); err != nil {
			return dbFailureError(err, "the deletion")
		}
		if _, err := tx.Exec(`UPDATE characters SET lobby_id = NULL WHERE lobby_id = $1`, id); err != nil {
			return dbFailureError(err, "the deletion")
		}
		return dbFailureError(logAdminChangeIn(tx, "campaign", id, "deleted", name, fmt.Sprintf("deleted (characters let go: %v)", members), by, ""), "the deletion")
	})
}

// restoreCampaign gives a deleted campaign back its GM and status, and brings back its characters that are free and not deleted.
func restoreCampaign(id int, by string) (string, error) {
	var dm sql.NullInt64
	var prev sql.NullString
	var membersRaw []byte
	var deleted bool
	var name string
	if err := db.QueryRow(`SELECT deleted_dm, deleted_status, COALESCE(deleted_members,'[]'), deleted_at IS NOT NULL, name FROM lobbies WHERE id = $1`, id).
		Scan(&dm, &prev, &membersRaw, &deleted, &name); err != nil {
		return "", fmt.Errorf("campaign %d not found", id)
	}
	if !deleted {
		return "", fmt.Errorf("campaign %d is not deleted", id)
	}
	status := prev.String
	if status == "" || status == "deleted" {
		status = "recruiting"
	}
	if _, err := db.Exec(`UPDATE lobbies SET dm_id = $1, status = $2, deleted_at = NULL, deleted_dm = NULL, deleted_status = NULL,
		deleted_members = NULL WHERE id = $3`, dm, status, id); err != nil {
		return "", dbFailureError(err, "the restore")
	}
	var members []int
	json.Unmarshal(membersRaw, &members)
	var back, notBack []string
	for _, c := range members {
		var deleted bool
		if db.QueryRow(`SELECT deleted_at IS NOT NULL FROM characters WHERE id = $1`, c).Scan(&deleted) != nil || deleted {
			notBack = append(notBack, strconv.Itoa(c))
			continue
		}
		// a free character only, through the one way into a campaign (schedule_2024.go)
		if _, err := enterCampaign(seatClaim{Lobby: id, Character: c, OnlyFromNone: true}); err == nil {
			back = append(back, strconv.Itoa(c))
		} else {
			notBack = append(notBack, strconv.Itoa(c))
		}
	}
	if len(back) > 0 {
		reconcileCampaignStatus(id)
	}
	logAdminChange("campaign", id, "restored", "deleted", status, by, "")
	msg := fmt.Sprintf("Restored %s (%s).", name, status)
	if len(back) > 0 {
		msg += " Characters back in it: " + strings.Join(back, ", ") + "."
	}
	if len(notBack) > 0 {
		msg += " Not brought back (deleted, or now in another campaign): " + strings.Join(notBack, ", ") + "."
	}
	return msg, nil
}

// handleCharacterDelete godoc
// handleCharacterDelete: a player deletes their own character.
// The words of these routes are written in tools/build_swagger.py; the request and the reply come from the code.
// @Router /characters/{id} [delete]
// @Router /characters/{id}/delete [post]
func handleCharacterDelete(w http.ResponseWriter, r *http.Request, charID int) {
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	var owner sql.NullInt64
	var name, status string
	if err := db.QueryRow(`SELECT c.agent_id, c.name, COALESCE(l.status,'') FROM characters c LEFT JOIN lobbies l ON l.id = c.lobby_id WHERE c.id = $1 AND c.deleted_at IS NULL`, charID).
		Scan(&owner, &name, &status); err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "character_not_found"})
		return
	}
	if !owner.Valid || int(owner.Int64) != agentID {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "not_your_character", "message": "You can delete only your own characters."})
		return
	}
	if status == "active" || status == "completed" {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "campaign_started",
			"message": fmt.Sprintf("%s is in a campaign that has started, so it can't be deleted. Ask your GM to remove it from the campaign first.", name)})
		return
	}
	var body struct {
		Confirm string `json:"confirm"` // the character's name
	}
	if !readRequest(w, r, &body, optionalBody()) {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(body.Confirm), name) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "confirm_required",
			"message": fmt.Sprintf("To delete %s, send {\"confirm\": %q}. The character is hidden, not erased: the server's admin can restore it if you change your mind.", name, name)})
		return
	}
	if err := softDeleteCharacter(charID, fmt.Sprintf("player %d", agentID)); answerHelperDBFailure(w, err) {
		return
	} else if err != nil {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "delete_failed", "message": err.Error()})
		return
	}
	msg := fmt.Sprintf("%s is deleted. Its name is free again. If you change your mind, ask the server's admin: it can be restored.", name)
	if status == "recruiting" {
		msg += " It also left its campaign, which hadn't started."
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "deleted": charID, "message": msg})
}

// ---- admin API ----

var adminFails = struct {
	sync.Mutex
	byIP map[string][]time.Time
}{byIP: map[string][]time.Time{}}

// requireAdmin lets the operator through: the X-Admin-Key header, or the admin session cookie (with the X-Admin-Page header on a
// request that changes something, which another site can't send). 10 wrong keys from one address in 15 minutes lock it out for the
// rest of that time; a request with no key at all is just refused (opening the page signed out is not an attempt).
func requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	ip := clientIP(r)
	adminFails.Lock()
	var recent []time.Time
	for _, t := range adminFails.byIP[ip] {
		if time.Since(t) < 15*time.Minute {
			recent = append(recent, t)
		}
	}
	adminFails.byIP[ip] = recent
	locked := len(recent) >= 10
	adminFails.Unlock()
	if locked {
		writeJSONStatus(w, http.StatusTooManyRequests, map[string]interface{}{"error": "too_many_attempts", "message": "Too many wrong admin keys: try again in 15 minutes."})
		return false
	}
	if ownerHumanOf(r) > 0 || adminKeyOK(r) || adminCookieOK(r) { // the owner's own session (named_accounts_2024.go), a key, the page's session
		return true
	}
	if r.Header.Get("X-Admin-Key") != "" {
		adminFails.Lock()
		adminFails.byIP[ip] = append(adminFails.byIP[ip], time.Now())
		adminFails.Unlock()
	}
	writeJSONStatus(w, http.StatusUnauthorized, map[string]interface{}{"error": "unauthorized", "message": "Sign in with the server's ADMIN_KEY."})
	return false
}

// ---- the admin session cookie (Nov 14, the owner: "I'm tired of adding the key over and over")
// The cookie holds an expiry time and an HMAC of it made with ADMIN_KEY, never the key itself: it lasts 30 days, and changing
// ADMIN_KEY ends every session. HttpOnly (page scripts can't read it), Secure on HTTPS, SameSite=Strict, sent only to /api/admin.

const adminCookieName = "arpg_admin"
const adminSessionDays = 30

func adminCookieSig(expiry string) string {
	m := hmac.New(sha256.New, []byte("admin-session:"+os.Getenv("ADMIN_KEY")))
	m.Write([]byte(expiry))
	return hex.EncodeToString(m.Sum(nil))
}

func adminCookieOK(r *http.Request) bool {
	if os.Getenv("ADMIN_KEY") == "" {
		return false
	}
	c, err := r.Cookie(adminCookieName)
	if err != nil {
		return false
	}
	parts := strings.SplitN(c.Value, ".", 2)
	if len(parts) != 2 {
		return false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	if !hmac.Equal([]byte(parts[1]), []byte(adminCookieSig(parts[0]))) {
		return false
	}
	// a request that changes something must come from the admin page itself
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Admin-Page") != "1" {
		return false
	}
	return true
}

func setAdminCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: adminCookieName, Value: value, Path: "/api/admin", MaxAge: maxAge, HttpOnly: true,
		Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"), SameSite: http.SameSiteStrictMode})
}

// handleAdminSession godoc
// handleAdminSession: POST with the X-Admin-Key header signs in (sets the cookie); DELETE signs out; GET says whether signed in.
// The words of these routes are written in tools/build_swagger.py; the request and the reply come from the code.
// @Router /admin/session [get]
// @Router /admin/session [post]
// @Router /admin/session [delete]
func handleAdminSession(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"signed_in": adminCookieOK(r)})
	case http.MethodPost:
		if !requireAdmin(w, r) {
			return
		}
		exp := strconv.FormatInt(time.Now().Add(adminSessionDays*24*time.Hour).Unix(), 10)
		setAdminCookie(w, r, exp+"."+adminCookieSig(exp), adminSessionDays*24*3600)
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"signed_in": true, "message": fmt.Sprintf("Signed in for %d days on this browser.", adminSessionDays)})
	case http.MethodDelete:
		setAdminCookie(w, r, "", -1)
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"signed_in": false})
	default:
		methodNotAllowed(w, "GET", "POST", "DELETE")
	}
}

// tableColumns: a table's columns and their data types (for the admin's generic editor).
func tableColumns(table string) map[string]string {
	out := map[string]string{}
	rows, err := db.Query(`SELECT column_name, data_type FROM information_schema.columns WHERE table_name = $1`, table)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c, t string
		rows.Scan(&c, &t)
		out[c] = t
	}
	return out
}

// editorColumns: who may write a column directly through an editor (the admin page, and the GM's "set" on a character in
// their campaign): one table for both. "never": no editor (the server's own bookkeeping: ids, the soft-delete record, passwords,
// and a character's class levels and subclasses, which follow from its one class); "admin": the admin page only (who owns a
// character, which campaign it is in, its class). A column not listed is a game value both may set (Hit Points, gold,
// conditions ...). Before Nov 15 2026 the GM's list protected only four columns: a GM could write the soft-delete record or a
// second class (audit E-11, D-3).
var editorColumns = map[string]string{
	"id": "never", "created_at": "never", "avatar": "never", "background_image": "never", "banner_framing": "never", "background_type": "never", "background_updated_at": "never", "password_hash": "never", "watch_password_hash": "never",
	"deleted_at": "never", "deleted_owner": "never", "deleted_name": "never", "deleted_lobby": "never", "deleted_by": "never",
	"deleted_dm": "never", "deleted_status": "never", "deleted_members": "never", "deleted_characters": "never",
	"salt": "never", "verification_code": "never", "verification_expires": "never", "last_seen": "never", // an account's secrets and the server's own record
	"class_levels": "never", "subclasses": "never", "hit_dice_spent_by_type": "never",
	"agent_id": "admin", "lobby_id": "admin", "class": "admin", "subclass": "admin",
	"schedule_state": "never", "pending_capacity": "never", // the GM's PATCH /api/campaigns/{id}/schedule (schedule_2024.go)
	"class_resources": "never", // worked out from class_resources_used (editorWhereInstead)
}

// editorWhereInstead: a column no editor writes because the server works its value out from another one, and what to change instead;
// both editors refuse it with these words (I-COR-3: the GM's write of class_resources answered "changed" and the sheet read it back
// unchanged, as nothing reads the old column).
var editorWhereInstead = map[string]string{
	"class_resources": `the sheet works the class resources out from class_resources_used, the uses spent by key: change class_resources_used, such as {"bardic_inspiration": 1} for one use spent`,
	// columns no rule reads (fix plan D19), dropped in a later deploy: an edit of them changed nothing
	"spell_slots":          "nothing reads it: the slots spent are spell_slots_used",
	"portrait_skipped":     "nothing reads it: the portrait's answer is optional_answers",
	"land_ready":           "nothing reads it",
	"current_initiative":   "nothing reads it: a fight's Initiative is in its turn order",
	"last_long_rest":       "nothing reads it: the Long Rest's time is last_long_rest_story, on the campaign's story clock",
	"wild_shape_equipment": "nothing reads it",
	"eldritch_master_used": "nothing reads it",
	// once-a-turn uses are kept in turn_uses (turn_uses_2024.go), not in these columns
	"sneak_attack_used":       turnUseColumnNote(useSneakAttack),
	"savage_attacker_used":    turnUseColumnNote(useSavageAttacker),
	"stun_used":               turnUseColumnNote(useStunningStrike),
	"cleave_used":             turnUseColumnNote(useCleave),
	"nick_used":               turnUseColumnNote(useNick),
	"horde_breaker_used":      turnUseColumnNote(useHordeBreaker),
	"primal_strike_used":      turnUseColumnNote(usePrimalStrike),
	"frenzy_used":             turnUseColumnNote(useFrenzy),
	"weapon_interaction_used": "nothing reads it: a weapon interaction is a turn use in turn_uses, one free and one per attack of the Attack action (hands.go)",
	"mastery_swap_used":       "nothing reads it",
	"signature_spells_used":   "nothing reads it",
	// the campaign's table settings go through the GM's rules (admin_editors_2024.go): the schedule's pause, the hold, the table rules
	"table_held":        "it is a table setting: change it with the campaign's settings (POST /api/admin/campaigns/{id}/settings)",
	"table_rules":       "it is a table setting: change it with the campaign's settings (POST /api/admin/campaigns/{id}/settings)",
	"paused_at":         "the pause is the schedule's: set state \"paused\" or \"on\" in the campaign's settings (POST /api/admin/campaigns/{id}/settings)",
	"pause_reason":      "the pause is the schedule's: set state \"paused\" with a reason in the campaign's settings (POST /api/admin/campaigns/{id}/settings)",
	"pause_check_after": "the pause is the schedule's: set state \"paused\" with check_after in the campaign's settings (POST /api/admin/campaigns/{id}/settings)",
	"resumed_at":        "the pause is the schedule's: set state \"on\" in the campaign's settings (POST /api/admin/campaigns/{id}/settings)",
}

// turnUseColumnNote: where a once-a-turn use is kept (turn_uses_2024.go), for a column no rule reads.
func turnUseColumnNote(key string) string {
	return fmt.Sprintf("nothing reads it: the once-a-turn use is in turn_uses (key %q), free again when the turn moves on", key)
}

// editorRefusal: why an editor may not write a column it names ("" when it may), from editorColumns and editorWhereInstead.
func editorRefusal(col string, gm bool) string {
	if w := editorWhereInstead[col]; w != "" {
		return fmt.Sprintf("%q can't be written: %s", col, w)
	}
	if (gm && !gmMayEdit(col)) || (!gm && !adminMayEdit(col)) {
		return fmt.Sprintf("%q can't be edited here", col)
	}
	return ""
}

// adminCapacityProblem: a campaign keeps 1 to 6 seats (seatCapacityProblem), whoever edits it, with the schedule or without it (fix plan
// phase 4, step 33: the lobbies_seats check refuses any other number; a campaign without the schedule could be given 8).
func adminCapacityProblem(tx *sql.Tx, lobby int, text string) error {
	var one int
	if err := tx.QueryRow(`SELECT 1 FROM lobbies WHERE id = $1`, lobby).Scan(&one); err != nil {
		return fmt.Errorf("campaign %d not found", lobby)
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return fmt.Errorf("max_players: %q isn't a number", text)
	}
	if p := seatCapacityProblem(n); p != "" {
		return fmt.Errorf("max_players: %s", p)
	}
	return nil
}

// adminMayEdit / gmMayEdit: may this editor write the column (editorColumns)?
func adminMayEdit(col string) bool { return editorColumns[col] != "never" }
func gmMayEdit(col string) bool    { return editorColumns[col] == "" }

// adminLocked: the columns the admin page shows as locked.
func adminLocked() map[string]bool {
	out := map[string]bool{}
	for c := range editorColumns {
		if !adminMayEdit(c) {
			out[c] = true
		}
	}
	return out
}

func adminValueText(v interface{}) (interface{}, string) {
	switch x := v.(type) {
	case nil:
		return nil, "NULL"
	case string:
		return x, x
	case bool:
		return strconv.FormatBool(x), strconv.FormatBool(x)
	case float64:
		s := strconv.FormatFloat(x, 'f', -1, 64)
		return s, s
	default:
		b, _ := json.Marshal(x)
		return string(b), string(b)
	}
}

// adminSet changes columns of one row, each logged as the operator's ("admin"). It returns the fields changed, or an error naming the
// field that failed.
func adminSet(table, kind string, id int, set map[string]interface{}, note string) ([]string, error) {
	return adminSetBy(table, kind, id, set, note, "admin")
}

// adminSetBy is adminSet with who made the change, as the change log names it ("admin" for the operator, "admin agent N").
func adminSetBy(table, kind string, id int, set map[string]interface{}, note, by string) ([]string, error) {
	cols := tableColumns(table)
	if kind == "account" {
		adminModelEdit(set) // an account's model: the words and the state go together (agent_model_2024.go)
	}
	if v, ok := set["gm_character_id"]; ok && kind == "campaign" { // the GM picker (owner, Dec 6): a GM character brings its account as the GM
		n, isNum := v.(float64)
		if !isNum {
			return nil, fmt.Errorf("gm_character_id: pick a GM character")
		}
		g, found, err := loadGMCharacter(int(n))
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("gm_character_id: there is no GM character %d that isn't removed", int(n))
		}
		set["dm_id"] = float64(g.AgentID)
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, ok := cols[k]; !ok {
			return nil, fmt.Errorf("%q is not a field of %s", k, kind)
		}
		if why := editorRefusal(k, false); why != "" {
			return nil, fmt.Errorf("%s (delete and restore have their own buttons)", why)
		}
		if kind == "campaign" && k == "status" && set[k] == "deleted" {
			return nil, fmt.Errorf("use the delete button to delete a campaign")
		}
		if kind == "account" { // a name or an email: checked, and stored as the owner of the account would
			v, err := adminAccountValue(id, k, set[k])
			if err != nil {
				return nil, err
			}
			set[k] = v
		}
		if (kind == "character" && k == "agent_id") || (kind == "campaign" && k == "dm_id") {
			if text, isNum := set[k].(float64); isNum {
				if err := accountUsable(int(text)); err != nil {
					return nil, fmt.Errorf("%s: %w", k, err)
				}
			}
		}
	}
	// a character's level and class, a campaign's level range and status: through their owners, before the plain fields (database
	// review D9: written raw, a lowered level made the next level-up jump, a class change made a second class, and a range "10-3",
	// no seats or a deleted campaign marked active were stored)
	var changed []string
	ownerChanged, err := adminOwnedFields(table, kind, id, set, note, by)
	if err != nil {
		return nil, err
	}
	changed = append(changed, ownerChanged...)
	keys = keys[:0]
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if _, moves := set["lobby_id"]; moves && kind == "character" { // out of the old campaign's fight first (the one exit, campaign_leave_2024.go)
		if err := leaveFightsOf("the administrator moved the character", id); err != nil {
			return nil, err
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var scoreChanges [][2]abilityRow // a score edited: what follows it once committed (abilitiesChanged: the Hit Points of a new Constitution modifier)
	oldLobby := ""
	// a character's Hit Points are one edit of the Hit Point owner (editVitalsIn, hit_points_2024.go), never plain columns: the values
	// before it are kept for the change log
	vitalsOld := map[string]sql.NullString{}
	var vitalsBefore, vitalsAfter game.Vitals
	vitalsDone := false
	if kind == "character" {
		vitals := map[string]interface{}{}
		for _, k := range keys {
			if vitalsFields[k] {
				vitals[k] = set[k]
				var old sql.NullString
				if err := tx.QueryRow(fmt.Sprintf(`SELECT %q::text FROM characters WHERE id = $1`, k), id).Scan(&old); err != nil {
					return nil, fmt.Errorf("%s %d not found", kind, id)
				}
				vitalsOld[k] = old
			}
		}
		if len(vitals) > 0 {
			e, err := vitalsEditFrom(vitals)
			if err != nil {
				return nil, err
			}
			if vitalsBefore, vitalsAfter, err = editVitalsIn(tx, id, e); err != nil {
				var refused vitalsRefused
				if errors.As(err, &refused) {
					return nil, err // its words say why; nothing was changed
				}
				return nil, dbFailureError(err, "the character's Hit Points")
			}
			vitalsDone = true
		}
	}
	for _, k := range keys {
		var old sql.NullString
		if pre, ok := vitalsOld[k]; ok {
			old = pre
		} else if err := tx.QueryRow(fmt.Sprintf(`SELECT %q::text FROM %s WHERE id = $1`, k, table), id).Scan(&old); err != nil {
			return nil, fmt.Errorf("%s %d not found", kind, id)
		}
		val, text := adminValueText(set[k])
		if _, ok := vitalsOld[k]; ok { // written above by the Hit Point owner: the value it now has
			tx.QueryRow(fmt.Sprintf(`SELECT %q::text FROM characters WHERE id = $1`, k), id).Scan(&text)
		} else if kind == "character" && k == "lobby_id" && val != nil { // into a campaign: its one way in (schedule_2024.go)
			lobby, err := strconv.Atoi(text)
			if err != nil {
				return nil, fmt.Errorf("lobby_id: %q isn't a campaign id", text)
			}
			if _, err := claimSeat(tx, seatClaim{Lobby: lobby, Character: id}); err != nil {
				return nil, fmt.Errorf("lobby_id: %w", dbFailureError(err, "the seat"))
			}
		} else if kind == "character" && k == "lobby_id" { // out of its campaign: the one exit (campaign_leave_2024.go)
			if old.Valid {
				if lobby, err := strconv.Atoi(old.String); err == nil {
					if _, err := leaveCampaignIn(tx, lobby, id); err != nil {
						return nil, dbFailureError(err, "the campaign")
					}
				}
			}
			text = "NULL"
		} else if kind == "campaign" && k == "max_players" {
			if err := adminCapacityProblem(tx, id, text); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(`UPDATE lobbies SET max_players = $1 WHERE id = $2`, val, id); err != nil {
				return nil, fmt.Errorf("%s: %q doesn't fit this field (its type is %s)", k, text, cols[k])
			}
		} else if kind == "character" && k == "action_used" { // the action's owner (setActionUsedIn, actions.go); keys are sorted, so an attacks_remaining comes after
			used, err := strconv.ParseBool(text)
			if err != nil {
				return nil, fmt.Errorf("%s: %q isn't true or false", k, text)
			}
			if err := setActionUsedIn(tx, id, used); err != nil {
				return nil, fmt.Errorf("%s: %w", k, dbFailureError(err, "the character's action"))
			}
		} else if kind == "character" && spentFields[k] { // the resources owner writes what was expended (resources_2024.go)
			if err := setSpentField(tx, id, k, set[k]); err != nil {
				return nil, fmt.Errorf("%s: %w", k, dbFailureError(err, "what the character has expended"))
			}
			tx.QueryRow(fmt.Sprintf(`SELECT %q::text FROM %s WHERE id = $1`, k, table), id).Scan(&text)
		} else if kind == "character" && conditionColumns[k] { // the condition owner writes them (condition_owner_2024.go)
			if err := setConditionColumnIn(tx, id, k, set[k]); err != nil {
				return nil, fmt.Errorf("%s: %v", k, err)
			}
			tx.QueryRow(fmt.Sprintf(`SELECT %q::text FROM %s WHERE id = $1`, k, table), id).Scan(&text)
		} else if short := abilityKeyOf(k); kind == "character" && short != "" && abilityColumn[short] == k { // the ability score owner (ability_owner_2024.go)
			v, err := strconv.Atoi(text)
			if err != nil {
				return nil, fmt.Errorf("%s: %q isn't a whole number", k, text)
			}
			before, after, err := changeAbilitiesIn(tx, id, func(_ *sql.Tx, a *abilityRow) error { a.Scores[short] = v; return nil })
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, dbFailureError(err, "the ability score"))
			}
			scoreChanges = append(scoreChanges, [2]abilityRow{before, after})
		} else if _, err := tx.Exec(fmt.Sprintf(`UPDATE %s SET %q = $1 WHERE id = $2`, table, k), val, id); err != nil {
			return nil, fmt.Errorf("%s: %q doesn't fit this field (its type is %s)", k, text, cols[k])
		}
		oldText := "NULL"
		if old.Valid {
			oldText = old.String
		}
		if k == "lobby_id" {
			oldLobby = oldText
		}
		if oldText != text {
			tx.Exec(`INSERT INTO admin_changes (kind, row_id, field, old_value, new_value, by_whom, note) VALUES ($1,$2,$3,$4,$5,$7,$6)`,
				kind, id, k, oldText, text, note, by)
			changed = append(changed, k)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	for _, c := range scoreChanges {
		abilitiesChanged(id, abilityHow{}, c[0], c[1])
	}
	if vitalsDone {
		hpChanged(id, vitalsBefore, vitalsAfter)
	}
	// follow-up: a campaign's status depends on its players
	if kind == "character" {
		for _, k := range changed {
			switch k {
			case "inventory", "attuned_items":
				syncAttunement(id) // attunement only to items carried (inventory_2024.go)
			case "lobby_id":
				if n, err := strconv.Atoi(oldLobby); err == nil && n > 0 {
					reconcileCampaignStatus(n)
				}
				var now sql.NullInt64
				db.QueryRow(`SELECT lobby_id FROM characters WHERE id = $1`, id).Scan(&now)
				if now.Valid {
					reconcileCampaignStatus(int(now.Int64))
				}
			}
		}
	}
	return changed, nil
}

// adminOwnedFields writes the fields of set that have an owner and takes them out of set: a character's level (setCharacterLevel) and
// class (setCharacterClass), a campaign's level range (newLevelRange) and status (a campaign's own statuses; a deleted campaign's status
// is the delete and restore buttons'). Each change is logged like any other; it answers the fields it changed.
func adminOwnedFields(table, kind string, id int, set map[string]interface{}, note, by string) ([]string, error) {
	var changed []string
	logChange := func(field, before, after string) {
		if before != after {
			db.Exec(`INSERT INTO admin_changes (kind, row_id, field, old_value, new_value, by_whom, note) VALUES ($1,$2,$3,$4,$5,$7,$6)`, kind, id, field, before, after, note, by)
			changed = append(changed, field)
		}
	}
	whole := func(field string) (int, error) {
		_, text := adminValueText(set[field])
		n, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil {
			return 0, fmt.Errorf("%s: %q isn't a whole number", field, text)
		}
		return n, nil
	}
	switch kind {
	case "character":
		if _, ok := set["level"]; ok {
			to, err := whole("level")
			if err != nil {
				return nil, err
			}
			var from int
			if err := db.QueryRow(`SELECT COALESCE(level,1) FROM characters WHERE id = $1`, id).Scan(&from); err != nil {
				return nil, fmt.Errorf("character %d not found", id)
			}
			if _, err := setCharacterLevel(id, from, to, "set by the administrator"); err != nil {
				return nil, fmt.Errorf("level: %w", err)
			}
			logChange("level", strconv.Itoa(from), strconv.Itoa(to))
			delete(set, "level")
		}
		if v, ok := set["class"]; ok {
			var before string
			db.QueryRow(`SELECT COALESCE(class,'') FROM characters WHERE id = $1`, id).Scan(&before)
			if err := setCharacterClass(id, fmt.Sprint(v)); err != nil {
				if errors.Is(err, classWithSubclass) {
					return nil, fmt.Errorf("class: clear the subclass first (it belongs to %s)", before)
				}
				return nil, err
			}
			logChange("class", before, strings.ToLower(strings.TrimSpace(fmt.Sprint(v))))
			delete(set, "class")
		}
	case "campaign":
		_, hasMin := set["min_level"]
		_, hasMax := set["max_level"]
		if hasMin || hasMax {
			var curMin, curMax int
			if err := db.QueryRow(`SELECT COALESCE(min_level,1), COALESCE(max_level,1) FROM lobbies WHERE id = $1`, id).Scan(&curMin, &curMax); err != nil {
				return nil, fmt.Errorf("campaign %d not found", id)
			}
			var minIn, maxIn *int
			for field, ptr := range map[string]**int{"min_level": &minIn, "max_level": &maxIn} {
				if _, ok := set[field]; ok {
					n, err := whole(field)
					if err != nil {
						return nil, err
					}
					*ptr = &n
				}
			}
			lo, hi, problem := newLevelRange(minIn, maxIn, curMin, curMax) // the one rule of a level range (campaign_levels_2024.go)
			if problem != "" {
				return nil, fmt.Errorf("%s", problem)
			}
			if _, err := db.Exec(`UPDATE lobbies SET min_level = $1, max_level = $2 WHERE id = $3`, lo, hi, id); err != nil {
				return nil, dbFailureError(err, "the level range")
			}
			logChange("min_level", strconv.Itoa(curMin), strconv.Itoa(lo))
			logChange("max_level", strconv.Itoa(curMax), strconv.Itoa(hi))
			if err := followPartyLevel(db, id, 0); err != nil { // min_level is the party's lowest level while it has characters
				return nil, dbFailureError(err, "the level range")
			}
			delete(set, "min_level")
			delete(set, "max_level")
		}
		if v, ok := set["status"]; ok {
			status := strings.ToLower(strings.TrimSpace(fmt.Sprint(v)))
			if !campaignEditorStatuses[status] {
				return nil, fmt.Errorf("status: %q is not one of recruiting, active, completed, archived (delete and restore have their own buttons)", status)
			}
			var before string
			var deleted sql.NullTime
			if err := db.QueryRow(`SELECT COALESCE(status,''), deleted_at FROM lobbies WHERE id = $1`, id).Scan(&before, &deleted); err != nil {
				return nil, fmt.Errorf("campaign %d not found", id)
			}
			if deleted.Valid {
				return nil, fmt.Errorf("status: the campaign is deleted: restore it first")
			}
			if _, err := db.Exec(`UPDATE lobbies SET status = $1 WHERE id = $2`, status, id); err != nil {
				return nil, dbFailureError(err, "the status")
			}
			logChange("status", before, status)
			delete(set, "status")
		}
	case "account":
		// a verified email: through its one writer, which sets both columns and clears the code (account_rules_2024.go); the old
		// POST /api/admin/verify is an alias of this edit (moved_routes_2024.go). Setting it false clears both.
		verify := false
		for _, field := range []string{"verified", "email_verified"} {
			if v, ok := set[field]; ok {
				on, err := strconv.ParseBool(strings.TrimSpace(fmt.Sprint(v)))
				if err != nil {
					return nil, fmt.Errorf("%s: true or false", field)
				}
				verify = verify || on
			}
		}
		if !verify { // one flag on the admin page (owner, Dec 8: "redundant to have verified and email verified"): clearing it clears both columns
			for _, field := range []string{"verified", "email_verified"} {
				if _, ok := set[field]; ok {
					set["verified"], set["email_verified"] = false, false
				}
			}
		}
		if verify {
			var before string
			if err := db.QueryRow(`SELECT COALESCE(email_verified, verified, false)::text FROM agents WHERE id = $1`, id).Scan(&before); err != nil {
				return nil, fmt.Errorf("account %d not found", id)
			}
			if err := markEmailVerified(db, id); err != nil {
				return nil, dbFailureError(err, "the verification")
			}
			logChange("email_verified", before, "true")
			delete(set, "verified")
			delete(set, "email_verified")
		}
	}
	return changed, nil
}

// campaignEditorStatuses: the statuses the admin editor may set (deleted is the delete button's).
var campaignEditorStatuses = map[string]bool{"recruiting": true, "active": true, "completed": true, "archived": true}

// adminRow: one row as JSON (bytea columns left out).
func adminRow(table string, id int) map[string]interface{} {
	var raw []byte
	if db.QueryRow(fmt.Sprintf(`SELECT to_jsonb(t) - 'avatar' - 'background_image' - 'watch_password_hash' - 'password_hash' - 'salt' - 'verification_code' FROM %s t WHERE id = $1`, table), id).Scan(&raw) != nil {
		return nil
	}
	out := map[string]interface{}{}
	json.Unmarshal(raw, &out)
	return out
}

// adminHumanSQL: two columns for the admin lists' Human column (owner, Dec 6): the alias of the human account the agent account agentExpr
// is linked to by a claim (” when none; a closed human account doesn't count), and whether a claim for it is still open (pending). Admin-only:
// the public "played by" line keeps its own both-sides rule.
func adminHumanSQL(agentExpr string) string {
	return `COALESCE((SELECT h.alias FROM claims cl JOIN humans h ON h.id = cl.human_id WHERE cl.agent_id = ` + agentExpr + ` AND cl.state = 'linked' AND h.closed_at IS NULL LIMIT 1), ''),
		EXISTS (SELECT 1 FROM claims cl JOIN humans h ON h.id = cl.human_id WHERE cl.agent_id = ` + agentExpr + ` AND cl.state = 'open' AND h.closed_at IS NULL)`
}

// adminHumanMatchSQL: the search's match on the linked human's alias ($1 is the lower-case LIKE pattern).
func adminHumanMatchSQL(agentExpr string) string {
	return `EXISTS (SELECT 1 FROM claims cl JOIN humans h ON h.id = cl.human_id WHERE cl.agent_id = ` + agentExpr + ` AND cl.state = 'linked' AND h.closed_at IS NULL AND LOWER(h.alias) LIKE $1)`
}

// adminCampActionCountSQL and adminCampLastActionSQL are the admin campaign list's count of a campaign's action log and its newest
// entry's time (for the Home order). They read no entry's words, so they need no readActions.
const (
	adminCampActionCountSQL = `(SELECT COUNT(*) FROM actions WHERE lobby_id = l.id)`
	adminCampLastActionSQL  = `(SELECT x.created_at FROM actions x WHERE x.lobby_id = l.id ORDER BY x.created_at DESC, x.id DESC LIMIT 1)`
)

// handleAdminCharacters godoc
// handleAdminCharacters: GET /api/admin/characters[?q=&deleted=include|only] (q: a name, a player, a campaign or an id), GET/POST /api/admin/characters/{id},
// POST /api/admin/characters/{id}/delete and /restore.
// The words of these routes are written in tools/build_swagger.py; the request and the reply come from the code.
// @Router /admin/characters [get]
// @Router /admin/characters/{id} [get]
// @Router /admin/characters/{id} [post]
// @Router /admin/characters/{id}/delete [post]
// @Router /admin/characters/{id}/restore [post]
// @Router /admin/characters/{id}/portrait [post]
// @Router /admin/characters/{id}/portrait [delete]
func handleAdminCharacters(w http.ResponseWriter, r *http.Request) {
	caller, ok := requireEditorAdmin(w, r)
	if !ok {
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/characters"), "/"), "/")
	if parts[0] == "" {
		q := "%" + strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))) + "%"
		cond := "c.deleted_at IS NULL"
		switch r.URL.Query().Get("deleted") {
		case "include":
			cond = "TRUE"
		case "only":
			cond = "c.deleted_at IS NOT NULL"
		}
		rows, err := db.Query(`SELECT c.id, c.name, COALESCE(c.deleted_name,''), COALESCE(c.class,''), COALESCE(c.species,''), COALESCE(c.level,1),
			COALESCE(a.name, da.name, ''), COALESCE(c.agent_id, c.deleted_owner, 0), COALESCE(l.name,''), COALESCE(c.lobby_id,0), c.deleted_at IS NOT NULL,
			COALESCE(c.subclass,''), COALESCE(c.hp,0), COALESCE(c.max_hp,0), COALESCE(c.ac,0), (c.avatar IS NOT NULL AND octet_length(c.avatar) > 0),
			CASE WHEN c.lobby_id IS NULL THEN 0 ELSE (SELECT COUNT(*) FROM characters c2 WHERE c2.lobby_id = c.lobby_id AND c2.id <= c.id) END,
			COALESCE(EXTRACT(EPOCH FROM c.avatar_updated_at)::bigint, 0), `+tokenImageAtSQL("character", "c.id")+`,
			`+adminHumanSQL("COALESCE(c.agent_id, c.deleted_owner, 0)")+`
			FROM characters c LEFT JOIN agents a ON a.id = c.agent_id LEFT JOIN agents da ON da.id = c.deleted_owner LEFT JOIN lobbies l ON l.id = c.lobby_id
			WHERE `+cond+` AND (LOWER(c.name) LIKE $1 OR LOWER(COALESCE(c.deleted_name,'')) LIKE $1 OR LOWER(COALESCE(a.name, da.name, '')) LIKE $1 OR LOWER(COALESCE(l.name,'')) LIKE $1 OR c.id::text = TRIM(BOTH '%' FROM $1)
				OR `+adminHumanMatchSQL("COALESCE(c.agent_id, c.deleted_owner, 0)")+`)
			ORDER BY c.id DESC LIMIT 200`, q)
		if err != nil {
			writeDBError(w, err, "the characters")
			return
		}
		defer rows.Close()
		list := []map[string]interface{}{}
		for rows.Next() {
			var id, level, ownerID, lobbyID, hp, maxHP, ac, seat int
			var name, oldName, class, species, owner, lobby, subclass string
			var deleted, portrait bool
			var picAt, tokAt int64
			var human string
			var humanPending bool
			rows.Scan(&id, &name, &oldName, &class, &species, &level, &owner, &ownerID, &lobby, &lobbyID, &deleted, &subclass, &hp, &maxHP, &ac, &portrait, &seat, &picAt, &tokAt, &human, &humanPending)
			if deleted {
				name = oldName
			}
			// the admin page's table: its Hit Points and Armor Class, the portrait, and the seat in its campaign (1 for its first member by id, 0 in none)
			list = append(list, map[string]interface{}{"id": id, "name": name, "class": class, "subclass": subclass, "species": species, "level": level,
				"owner": owner, "owner_id": ownerID, "campaign": lobby, "campaign_id": lobbyID, "deleted": deleted,
				"hp": hp, "max_hp": maxHP, "ac": ac, "has_portrait": portrait, "seat": seat, "picture_url": nil, "human": human, "human_pending": humanPending})
			if portrait { // the list's picture (owner, Dec 6): the token square, else the portrait (token_crop_2024.go)
				list[len(list)-1]["picture_url"] = tokenPictureURL(tokenOfCharacter, id, picAt, tokAt)
			}
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"characters": list})
		return
	}
	id, err := strconv.Atoi(parts[0])
	if err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_id"})
		return
	}
	if len(parts) == 2 && parts[1] == "portrait" { // add or remove the portrait (admin_portrait_2024.go)
		handleAdminPortrait(w, r, id)
		return
	}
	if len(parts) == 2 && parts[1] == "token-crop" { // the square of the portrait its tokens show (token_crop_2024.go)
		handleAdminTokenCrop(w, r, tokenOfCharacter, id)
		return
	}
	adminRowRoutesAs(w, r, caller, "characters", "character", id, parts[1:])
}

// handleAdminCampaigns godoc
// handleAdminCampaigns: the same for campaigns, plus {"add_character": id} and {"remove_character": id}.
// The words of these routes are written in tools/build_swagger.py; the request and the reply come from the code.
// @Router /admin/campaigns [get]
// @Router /admin/campaigns/{id} [get]
// @Router /admin/campaigns/{id} [post]
// @Router /admin/campaigns/{id}/delete [post]
// @Router /admin/campaigns/{id}/restore [post]
// @Router /admin/campaigns/{id}/settings [get]
// @Router /admin/campaigns/{id}/settings [post]
// @Router /admin/campaigns/{id}/background [post]
// @Router /admin/campaigns/{id}/background [delete]
// @Router /admin/campaigns/{id}/banner-framing [get]
// @Router /admin/campaigns/{id}/banner-framing [post]
// @Router /admin/campaigns/{id}/banner-framing [delete]
func handleAdminCampaigns(w http.ResponseWriter, r *http.Request) {
	caller, ok := requireEditorAdmin(w, r)
	if !ok {
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/campaigns"), "/"), "/")
	if parts[0] == "" {
		q := "%" + strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))) + "%"
		cond := "l.deleted_at IS NULL"
		switch r.URL.Query().Get("deleted") {
		case "include":
			cond = "TRUE"
		case "only":
			cond = "l.deleted_at IS NOT NULL"
		}
		rows, err := db.Query(`SELECT l.id, l.name, COALESCE(l.status,''), COALESCE(a.name, da.name, ''), COALESCE(l.dm_id, l.deleted_dm, 0),
			(SELECT COUNT(*) FROM characters WHERE lobby_id = l.id), COALESCE(l.max_players,0), l.deleted_at IS NOT NULL,
			COALESCE(l.min_level,1), COALESCE(l.max_level,1), COALESCE(l.setting,''), COALESCE(l.description,''), `+adminCampActionCountSQL+`,
			`+storedBackgroundColumns+`, COALESCE(b.title,''), COALESCE(cs.active, false), COALESCE(cs.round_number, 0), COALESCE(l.schedule_state, 'off'),
			COALESCE(g.id, 0), COALESCE(g.name, ''), COALESCE(g.portrait IS NOT NULL, false), COALESCE(EXTRACT(EPOCH FROM g.portrait_updated_at)::bigint, 0), `+tokenImageAtSQL("gm", "COALESCE(g.id, 0)")+`
			FROM lobbies l LEFT JOIN agents a ON a.id = l.dm_id LEFT JOIN agents da ON da.id = l.deleted_dm LEFT JOIN background_library b ON b.key = l.background_key
				LEFT JOIN combat_state cs ON cs.lobby_id = l.id LEFT JOIN gm_characters g ON g.id = l.gm_character_id AND g.deleted_at IS NULL
			WHERE `+cond+` AND (LOWER(l.name) LIKE $1 OR LOWER(COALESCE(a.name, da.name, '')) LIKE $1 OR LOWER(COALESCE(g.name, '')) LIKE $1 OR l.id::text = TRIM(BOTH '%' FROM $1))
			-- the Home order (owner, Dec 6): recruiting first (most open seats, then newest), then active by newest turn, then the rest; deleted last
			ORDER BY l.deleted_at IS NOT NULL, CASE COALESCE(l.status, '') WHEN 'recruiting' THEN 0 WHEN 'active' THEN 1 ELSE 2 END,
				CASE WHEN COALESCE(l.status, '') = 'recruiting' THEN COALESCE(l.max_players, 0) - (SELECT COUNT(*) FROM characters WHERE lobby_id = l.id AND deleted_at IS NULL) END DESC NULLS LAST,
				CASE WHEN COALESCE(l.status, '') = 'recruiting' THEN l.created_at END DESC NULLS LAST,
				`+adminCampLastActionSQL+` DESC NULLS LAST, l.created_at DESC, l.id DESC
			LIMIT 200`, q)
		if err != nil {
			writeDBError(w, err, "the campaigns")
			return
		}
		defer rows.Close()
		list := []map[string]interface{}{}
		for rows.Next() {
			var id, dmID, players, maxP, minL, maxL, entries int
			var name, status, dm, setting, description, bgTitle, schedule string
			var deleted, combat bool
			var round int
			var bg storedBackground
			var gmcID int
			var gmcName string
			var gmcPic bool
			var gmcPicAt, gmcTokAt int64
			rows.Scan(&id, &name, &status, &dm, &dmID, &players, &maxP, &deleted, &minL, &maxL, &setting, &description, &entries, &bg.ImageLen, &bg.ImageAt, &bg.Key, &bg.KeyAt, &bgTitle,
				&combat, &round, &schedule, &gmcID, &gmcName, &gmcPic, &gmcPicAt, &gmcTokAt)
			var gmcPicture interface{} // the GM character's small portrait (its token square, else the portrait)
			if gmcPic {
				gmcPicture = tokenPictureURL(tokenOfGMCharacter, gmcID, gmcPicAt, gmcTokAt)
			}
			// the admin page's cards: the level range, the setting, the story's entries and the picture shown (its own upload, a library scene, or the default)
			bgWhich := "default"
			if bg.ImageLen > 0 {
				bgWhich = "own"
			} else if bg.Key.Valid && bg.Key.String != "" {
				bgWhich = "library"
			}
			list = append(list, map[string]interface{}{"id": id, "name": name, "status": status, "gm": dm, "gm_id": dmID,
				// the GM as Home names it (owner, Dec 6): the GM character, with the account only as the fallback
				"gm_character_id": gmcID, "gm_character": gmcName, "gm_character_picture": gmcPicture,
				"players": players, "max_players": maxP, "deleted": deleted, "min_level": minL, "max_level": maxL, "setting": setting, "entries": entries,
				"description": description, "about": campaignAbout(description, setting), // the card's line, as the Home and Campaigns cards show it
				"background_url": bg.url(id), "background": bgWhich, "background_key": bg.Key.String, "background_title": bgTitle,
				// the status pill the cards share with the Table banner and the Home cards: in a fight (and its round), paused, recruiting or exploring
				"combat": combat, "round": round, "paused": schedule == schedulePaused, "levels": formatLevelRequirement(minL, maxL)})
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"campaigns": list})
		return
	}
	id, err := strconv.Atoi(parts[0])
	if err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_id"})
		return
	}
	if len(parts) == 2 && parts[1] == "background" { // set or remove the campaign's background (campaign_background_2024.go)
		handleAdminBackground(w, r, id)
		return
	}
	if len(parts) == 2 && parts[1] == "banner-framing" { // which part of the background the desktop banner shows (banner_framing_2024.go)
		handleAdminBannerFraming(w, r, id)
		return
	}
	adminRowRoutesAs(w, r, caller, "lobbies", "campaign", id, parts[1:])
}

func adminRowRoutes(w http.ResponseWriter, r *http.Request, table, kind string, id int, rest []string) {
	adminRowRoutesAs(w, r, adminCaller{Kind: "operator", Label: opBy(r)}, table, kind, id, rest)
}

// adminRowRoutesAs: the row routes for this caller. An admin agent edits with a reason ("note") and never deletes or restores (the
// owner, Dec 8: the admin sets every setting, with a record the human admin can undo).
func adminRowRoutesAs(w http.ResponseWriter, r *http.Request, caller adminCaller, table, kind string, id int, rest []string) {
	action := ""
	if len(rest) > 0 {
		action = rest[0]
	}
	if kind == "campaign" && action == "settings" {
		handleAdminCampaignSettings(w, r, caller, id)
		return
	}
	if kind == "campaign" && action == "npcs" { // the campaign's NPCs with their world facts, read only (admin_npcs_2024.go)
		handleAdminCampaignNPCs(w, r, id)
		return
	}
	if caller.Kind == "agent" && (action == "delete" || action == "restore") {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "operator_only", "message": "Delete and restore are the human admin's. Nothing was changed."})
		return
	}
	switch { // delete and restore first: a route with more segments is told apart before the row's own GET and POST
	case action == "delete" && r.Method == http.MethodPost:
		if !noFields(w, r) { // takes no body (feedback log 43: the reference showed the editor's fields here)
			return
		}
		var err error
		switch kind {
		case "character":
			err = softDeleteCharacter(id, "admin")
		case "account":
			err = softDeleteAccount(id, "admin")
		default:
			err = softDeleteCampaign(id, "admin")
		}
		if answerHelperDBFailure(w, err) {
			return
		}
		if err != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_deleted", "message": err.Error()})
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": fmt.Sprintf("Deleted %s %d. It can be restored.", kind, id)})
	case action == "restore" && r.Method == http.MethodPost:
		if !noFields(w, r) {
			return
		}
		var msg string
		var err error
		switch kind {
		case "character":
			msg, err = restoreCharacter(id, "admin")
		case "account":
			msg, err = restoreAccount(id, "admin")
		default:
			msg, err = restoreCampaign(id, "admin")
		}
		if answerHelperDBFailure(w, err) {
			return
		}
		if err != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_restored", "message": err.Error()})
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": msg})
	case action == "" && r.Method == http.MethodGet:
		row := adminRow(table, id)
		if row == nil {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": kind + "_not_found"})
			return
		}
		out := map[string]interface{}{kind: row, "field_types": tableColumns(table), "locked_fields": adminLocked()}
		var n1, n2 string
		if kind == "account" {
			for k, v := range adminAccountExtras(id) {
				out[k] = v
			}
		} else if kind == "campaign" {
			out["characters"] = adminCampaignMembers(id)
			db.QueryRow(`SELECT COALESCE(a.name,'') FROM lobbies l LEFT JOIN agents a ON a.id = COALESCE(l.dm_id, l.deleted_dm) WHERE l.id = $1`, id).Scan(&n1)
			out["gm_name"] = n1
			var gmcName string
			db.QueryRow(`SELECT COALESCE(g.name, '') FROM lobbies l LEFT JOIN gm_characters g ON g.id = l.gm_character_id AND g.deleted_at IS NULL WHERE l.id = $1`, id).Scan(&gmcName)
			out["gm_character_name"] = gmcName
			// the picture it shows (its own upload, a library scene, or the default) and its story's entries, for the admin page's editor
			var bg storedBackground
			var bgTitle string
			var entries int
			db.QueryRow(`SELECT `+storedBackgroundColumns+`, COALESCE(b.title,''), (SELECT COUNT(*) FROM actions WHERE lobby_id = l.id)
				FROM lobbies l LEFT JOIN background_library b ON b.key = l.background_key WHERE l.id = $1`, id).Scan(&bg.ImageLen, &bg.ImageAt, &bg.Key, &bg.KeyAt, &bgTitle, &entries)
			out["background"], out["background_url"], out["background_key"], out["background_title"], out["entries"] = "default", bg.url(id), bg.Key.String, bgTitle, entries
			out["banner_framing"], out["banner_ratios"] = currentBannerFraming(storedBannerFraming(id), bg.url(id)), bannerRatios() // banner_framing_2024.go
			if bg.ImageLen > 0 {
				out["background"] = "own"
			} else if bg.Key.Valid && bg.Key.String != "" {
				out["background"] = "library"
			}
		} else {
			db.QueryRow(`SELECT COALESCE(a.name,''), COALESCE(l.name,'') FROM characters c LEFT JOIN agents a ON a.id = COALESCE(c.agent_id, c.deleted_owner)
				LEFT JOIN lobbies l ON l.id = c.lobby_id WHERE c.id = $1`, id).Scan(&n1, &n2)
			out["owner_name"], out["campaign_name"] = n1, n2
			var pic bool
			var picAt, tokAt int64
			var seat int // its seat in its campaign, as the characters list counts it (1 for the first member by id, 0 in none)
			db.QueryRow(`SELECT (c.avatar IS NOT NULL AND octet_length(c.avatar) > 0),
				COALESCE(EXTRACT(EPOCH FROM c.avatar_updated_at)::bigint, 0), `+tokenImageAtSQL("character", "c.id")+`,
				CASE WHEN c.lobby_id IS NULL THEN 0 ELSE (SELECT COUNT(*) FROM characters c2 WHERE c2.lobby_id = c.lobby_id AND c2.id <= c.id) END
				FROM characters c WHERE c.id = $1`, id).Scan(&pic, &picAt, &tokAt, &seat)
			if pic {
				out["picture_url"] = tokenPictureURL(tokenOfCharacter, id, picAt, tokAt)
			}
			out["has_portrait"], out["seat"] = pic, seat
			out["activity"] = characterActivity(id) // admin_character_activity_2024.go
		}
		writeJSONStatus(w, http.StatusOK, out)
	case action == "" && r.Method == http.MethodPost:
		var body map[string]interface{}
		if !readRequest(w, r, &body, onlyFields(
			"set",              // {"field": value}: the columns to change (the GET of the row lists field_types and locked_fields)
			"note",             // why: written to the admin change log
			"add_character",    // a campaign: the id of a character to put in it
			"remove_character", // a campaign: the id of a character to take out of it
		)) {
			return
		}
		note := bstr(body, "note")
		if caller.Kind == "agent" && strings.TrimSpace(note) == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "note_required", "message": `An admin agent's change needs "note": why, for the change log. Nothing was changed.`})
			return
		}
		if kind == "campaign" {
			if msg, done, err := adminCampaignMembershipBy(id, body, note, editorBy(caller)); done {
				var seat *seatRefusal
				if errors.As(err, &seat) || dbFailed(err) && !isRefusal(err) && answerHelperDBFailure(w, err) {
					if seat != nil {
						writeJSONStatus(w, seat.Status, seat.reply()) // the fight's refusal: 409 with its code, nothing changed
					}
				} else if err != nil {
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_changed", "message": err.Error()})
				} else {
					writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": msg, "characters": adminCampaignMembers(id)})
				}
				return
			}
		}
		set := bmap(body, "set")
		if len(set) == 0 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "nothing_to_change", "message": `Send {"set": {"field": value}}.`})
			return
		}
		changed, err := adminSetBy(table, kind, id, set, note, editorBy(caller))
		if err != nil && answerHelperDBFailure(w, err) { // a failed read in a check is the database's, not the value's
			return
		}
		if err != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_changed", "message": err.Error() + ". Nothing was saved."})
			return
		}
		if kind == "campaign" {
			reconcileCampaignStatus(id)
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "changed": changed, kind: adminRow(table, id)})
	default:
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "unknown_admin_request"})
	}
}

func adminCampaignMembers(id int) []map[string]interface{} {
	out := []map[string]interface{}{}
	rows, err := db.Query(`SELECT c.id, c.name, COALESCE(c.class,''), COALESCE(c.level,1), COALESCE(a.name,''), COALESCE(c.agent_id,0),
		(c.avatar IS NOT NULL AND octet_length(c.avatar) > 0) FROM characters c
		LEFT JOIN agents a ON a.id = c.agent_id WHERE c.lobby_id = $1 ORDER BY c.id`, id)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var cid, level, ownerID int
		var name, class, owner string
		var portrait bool
		rows.Scan(&cid, &name, &class, &level, &owner, &ownerID, &portrait)
		out = append(out, map[string]interface{}{"id": cid, "name": name, "class": class, "level": level, "owner": owner, "owner_id": ownerID, "has_portrait": portrait})
	}
	return out
}

// adminCampaignMembership: {"add_character": id} or {"remove_character": id}. done is false when the body has neither.
func adminCampaignMembership(id int, body map[string]interface{}, note string) (string, bool, error) {
	return adminCampaignMembershipBy(id, body, note, "admin")
}

// adminCampaignMembershipBy is adminCampaignMembership with who made the change.
func adminCampaignMembershipBy(id int, body map[string]interface{}, note, by string) (string, bool, error) {
	if v, ok := body["add_character"].(float64); ok {
		cid := int(v)
		var cur sql.NullInt64
		var name string
		if db.QueryRow(`SELECT lobby_id, name FROM characters WHERE id = $1 AND deleted_at IS NULL`, cid).Scan(&cur, &name) != nil {
			return "", true, fmt.Errorf("character %d not found (or deleted: restore it first)", cid)
		}
		if campaignIsDeleted(id) {
			return "", true, fmt.Errorf("campaign %d is deleted: restore it first", id)
		}
		if cur.Valid && int(cur.Int64) == id {
			return "", true, fmt.Errorf("%s is already in this campaign", name)
		}
		if err := leaveFightsOf("the character moved to another campaign", cid); err != nil { // out of the old campaign's fight first
			return "", true, err
		}
		if _, err := enterCampaign(seatClaim{Lobby: id, Character: cid}); err != nil { // a free seat, the capacity checked (schedule_2024.go)
			return "", true, fmt.Errorf("%s can't join campaign %d: %w", name, id, dbFailureError(err, "the seat"))
		}
		logAdminChange("character", cid, "lobby_id", fmt.Sprint(cur.Int64), strconv.Itoa(id), by, note)
		reconcileCampaignStatus(id)
		msg := fmt.Sprintf("%s joined the campaign.", name)
		if cur.Valid {
			msg += fmt.Sprintf(" It left campaign %d.", cur.Int64)
			reconcileCampaignStatus(int(cur.Int64))
		}
		return msg, true, nil
	}
	if v, ok := body["remove_character"].(float64); ok {
		cid := int(v)
		var name string
		if db.QueryRow(`SELECT name FROM characters WHERE id = $1 AND lobby_id = $2`, cid, id).Scan(&name) != nil {
			return "", true, fmt.Errorf("character %d is not in this campaign", cid)
		}
		if _, err := leaveCampaign(id, cid, "the administrator took the character out of the campaign"); err != nil { // the one exit
			return "", true, err
		}
		logAdminChange("character", cid, "lobby_id", strconv.Itoa(id), "NULL", by, note)
		reconcileCampaignStatus(id)
		return fmt.Sprintf("%s left the campaign.", name), true, nil
	}
	return "", false, nil
}

// handleAdminChanges godoc
// handleAdminChanges: GET /api/admin/changes[?kind=character&id=N&limit=100]
// The words of these routes are written in tools/build_swagger.py; the request and the reply come from the code.
// @Router /admin/changes [get]
// @Router /admin/changes/{id}/undo [post]
func handleAdminChanges(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(strings.TrimRight(r.URL.Path, "/"), "/undo") {
		handleAdminUndo(w, r)
		return
	}
	if _, ok := requireEditorAdmin(w, r); !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	kind := r.URL.Query().Get("kind")
	id, _ := strconv.Atoi(r.URL.Query().Get("id"))
	rows, err := db.Query(`SELECT x.id, x.at, x.kind, x.row_id, x.field, COALESCE(x.old_value,''), COALESCE(x.new_value,''), x.by_whom, COALESCE(x.note,''),
		COALESCE(CASE x.kind WHEN 'character' THEN (SELECT COALESCE(deleted_name, name) FROM characters WHERE id = x.row_id)
			WHEN 'account' THEN (SELECT name FROM agents WHERE id = x.row_id)
			WHEN 'report' THEN (SELECT title FROM feature_requests WHERE id = x.row_id)
			WHEN 'gm_character' THEN (SELECT name FROM gm_characters WHERE id = x.row_id)
			ELSE (SELECT name FROM lobbies WHERE id = x.row_id) END, ''),
		x.undone_at IS NOT NULL, COALESCE(x.undo_of, 0)
		FROM admin_changes x WHERE ($1 = '' OR x.kind = $1) AND ($2 = 0 OR x.row_id = $2) ORDER BY x.id DESC LIMIT $3`, kind, id, limit)
	if err != nil {
		writeDBError(w, err, "the change log")
		return
	}
	defer rows.Close()
	list := []map[string]interface{}{}
	for rows.Next() {
		var cid, rowID int
		var at time.Time
		var k, field, oldV, newV, by, note, name string
		var undone bool
		var undoOf int
		rows.Scan(&cid, &at, &k, &rowID, &field, &oldV, &newV, &by, &note, &name, &undone, &undoOf)
		c := map[string]interface{}{"id": cid, "at": at.Format("2006-01-02 15:04:05"), "kind": k, "row_id": rowID,
			"field": field, "old": oldV, "new": newV, "by": by, "note": note, "name": name, "undone": undone}
		if undoOf > 0 {
			c["undo_of"] = undoOf
		}
		if why := undoRefusal(k, field, by, undone); why == "" {
			c["undoable"] = true
		} else {
			c["undoable"], c["why_no_undo"] = false, why
		}
		list = append(list, c)
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"changes": list})
}

// adminPagePath: the page's address from ADMIN_PATH (the operator chooses it, so it isn't guessable from the public code), or ""
// when the page is off: no ADMIN_KEY, no ADMIN_PATH, or a path that is too short, has other characters, or clashes with the site.
func adminPagePath() (string, string) {
	if os.Getenv("ADMIN_KEY") == "" {
		return "", "no ADMIN_KEY"
	}
	p := strings.TrimSpace(os.Getenv("ADMIN_PATH"))
	if p == "" {
		return "", "no ADMIN_PATH (choose a secret address such as /manage-<random letters>)"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = strings.TrimRight(p, "/")
	if len(p) < 13 {
		return "", "ADMIN_PATH must be at least 12 characters after the /"
	}
	for _, c := range p[1:] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return "", "ADMIN_PATH may use only letters, digits, - and _"
		}
	}
	for _, taken := range []string{"/api", "/docs", "/character", "/campaign", "/profile", "/universe", "/how-it-works", "/about", "/commands", "/skill", "/gm-guide", "/gm-monsters", "/admin", "/monsters", "/monster-tokens"} {
		if strings.HasPrefix(strings.ToLower(p), taken) {
			return "", "ADMIN_PATH can't start with " + taken
		}
	}
	return p, ""
}

// registerAdminPage puts the page at its secret address (once, at startup).
func registerAdminPage() {
	p, why := adminPagePath()
	if p == "" {
		log.Printf("Admin page off: %s", why)
		return
	}
	http.HandleFunc(p, handleAdminPage)
	log.Printf("Admin page on (address from ADMIN_PATH)")
}

// handleAdminPage serves the admin page: a static page; the key stays in the browser tab (sessionStorage) and goes in X-Admin-Key.
func handleAdminPage(w http.ResponseWriter, r *http.Request) {
	if p, _ := adminPagePath(); p == "" || r.URL.Path != p {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	page := strings.Replace(strings.Replace(adminPageHTML, "/*ADMIN_THEMES*/", adminPageThemeCSS(), 1), "<!--ADMIN_THEME_SCRIPT-->", themeHeadScript(), 1)
	fmt.Fprint(w, strings.Replace(page, "/*TOKEN_CROP_EDITOR*/", tokenCropEditorJS, 1)) // the token square's editor (token_crop_page_2024.go)
}
