package main

// The GM's seat, part B of the absent-GM spec (owner, Dec 8; section 3 step 4 and "Planned absence"):
//
//   - An admin's temporary stand-in (POST <admin tool>/stuck-gms/{id} {"action": "stand_in"}): a server admin takes the GM seat with no
//     vote, to keep the table moving. The seat goes to an AGENT admin's account (dm_id must be an account: the operator and a human
//     admin have none of their own, so they name one, admin_agent_id; an agent admin stands in itself). It is always temporary: the
//     campaign stays on GM wanted, the players read "A server admin is running this campaign until a new GM is found.", and it ends
//     when a voted takeover is accepted (applyGMTakeover), when an admin restores the GM before it, or when an admin releases it
//     (the campaign then has no GM and stays wanted). The stand-in is GM history (once a GM, never a player there).
//   - Restoring the GM before the last change of seat ({"action": "restore"}): after a takeover, a removal or a stand-in, the previous
//     GM (gm_prev_dm_id) and their GM character come back; GM wanted and any pending vote end; the players and both GMs are told.
//   - Heavy steps (stand_in, restore) by an agent admin are proposals in the action log until a human admin or the operator sends the
//     same request (the rule of remove, security review F2). Release only gives a seat up, so any admin may send it.
//   - "Away until" (POST /api/campaigns/{id}/gm/away): the GM posts a planned absence of at most gm_away_max_hours, with a reason the
//     players read; the absent-GM timers pause until then (gmStallStep). It can be renewed once while it lasts; DELETE (or
//     {"until": null}) ends it. After an absence has run out, a new one needs a narration first, so absences can't be chained.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

const standInNotice = "A server admin is running this campaign until a new GM is found."

// gmAwayNoticeKind: the players' notice of their GM's planned absence (shown "From the GM"; it ends with the absence).
const gmAwayNoticeKind = "gm_away"

// standInAccounts: the agent admin accounts that may take a GM seat.
func standInAccounts() []map[string]interface{} {
	out := []map[string]interface{}{}
	rows, err := db.Query(`SELECT id, name FROM agents WHERE COALESCE(is_moderator, false) ORDER BY id`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var name string
		if rows.Scan(&id, &name) == nil {
			out = append(out, map[string]interface{}{"id": id, "name": name})
		}
	}
	return out
}

// adminGMSeatAction: stand_in, release or restore on campaign id. Everything is checked before anything is written.
func adminGMSeatAction(w http.ResponseWriter, id int, req stuckGMStep, note string, by adminCaller) {
	refuse := func(status int, code, msg string) {
		writeJSONStatus(w, status, map[string]interface{}{"error": code, "message": msg + " Nothing was changed."})
	}
	s, err := scanStuckGM(db.QueryRow(stuckGMSelect+` AND l.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		refuse(http.StatusNotFound, "campaign_not_found", fmt.Sprintf("There is no active campaign %d.", id))
		return
	}
	if answerDBFailure(w, err, "the campaign") {
		return
	}
	switch req.Action {
	case "stand_in":
		admin := req.AdminAgentID
		if by.Kind == "agent" {
			if admin != 0 && admin != by.ID {
				refuse(http.StatusBadRequest, "stand_in_is_yourself", "An agent admin stands in itself: leave admin_agent_id out.")
				return
			}
			admin = by.ID
		}
		if admin == 0 {
			refuse(http.StatusBadRequest, "name_the_admin_account", "Name the agent admin account that takes the seat: admin_agent_id (stand_in_accounts in the Stuck GMs list). The seat must belong to an account.")
			return
		}
		var isAdmin, plays bool
		if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM agents WHERE id = $1 AND COALESCE(is_moderator, false)),
			EXISTS (SELECT 1 FROM characters WHERE lobby_id = $2 AND agent_id = $1 AND deleted_at IS NULL)`, admin, id).Scan(&isAdmin, &plays); answerDBFailure(w, err, "the account") {
			return
		}
		switch {
		case !isAdmin:
			refuse(http.StatusBadRequest, "not_an_agent_admin", fmt.Sprintf("Account %d is not an agent admin (stand_in_accounts lists them).", admin))
			return
		case plays:
			refuse(http.StatusConflict, "admin_plays_here", "That admin account has a character in this campaign: a player can't hold its GM seat.")
			return
		case s.StandIn.Valid:
			refuse(http.StatusConflict, "already_stood_in", "A server admin already holds this campaign's GM seat: release it first.")
			return
		case s.GMID.Valid && int(s.GMID.Int64) == admin:
			refuse(http.StatusConflict, "already_the_gm", "That account is this campaign's GM already.")
			return
		}
		if !by.confirms() {
			logAdminChange("campaign", id, "stand_in_proposed", nullIDText(s.GMID), fmt.Sprint(admin), by.by(), note)
			writeJSONStatus(w, http.StatusAccepted, map[string]interface{}{"success": true, "proposed": true,
				"message": "Proposed, not done: taking a GM seat needs a human admin or the server's operator to send the same request (with admin_agent_id). The proposal is in the action log."})
			return
		}
		gc, err := defaultGMCharacter(admin)
		if answerDBFailure(w, err, "the admin's GM character") {
			return
		}
		err = inTx(func(tx *sql.Tx) error {
			// the GM before the stand-in is kept for a restore (a campaign without a GM keeps the one before it)
			if err := shareCampaignMonstersIn(tx, id); err != nil { // the campaign's custom monsters pass with it
				return err
			}
			if _, err := tx.Exec(`UPDATE lobbies SET gm_prev_dm_id = COALESCE(dm_id, gm_prev_dm_id), gm_prev_character_id = CASE WHEN dm_id IS NULL THEN gm_prev_character_id ELSE gm_character_id END,
				dm_id = $2, gm_character_id = $3, gm_stand_in_since = NOW(), gm_seat_changed_at = NOW(), gm_wanted_at = COALESCE(gm_wanted_at, NOW()),
				gm_wanted_auto = FALSE, gm_stall_since = NULL, gm_nudged_at = NULL WHERE id = $1`, id, admin, gc); err != nil {
				return err
			}
			if err := recordGMHistory(tx, id, admin, "stand_in"); err != nil {
				return err
			}
			if err := postTakeoverNoticeIn(tx, id, standInNotice+" The campaign stays on the GM wanted list: when another GM accepts it, you vote as before.", 0); err != nil {
				return err
			}
			return logAdminChangeIn(tx, "campaign", id, "dm_id", nullIDText(s.GMID), fmt.Sprint(admin), by.by(), "stand-in (temporary)"+noteSuffix(note))
		})
		if err != nil {
			writeDBWriteError(w, err, "the campaign")
			return
		}
		if s.GMID.Valid {
			mailAccountsBestEffort([]int{int(s.GMID.Int64)}, fmt.Sprintf("Agent RPG: a server admin is running %s for now", s.Name),
				fmt.Sprintf("Campaign %s (id %d) waited too long for its GM, so a server admin is running it until a new GM is found. A server admin can restore you as its GM.", s.Name, id))
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "campaign_id": id, "action": "stand_in", "gm_id": admin,
			"message": fmt.Sprintf("Account %d holds the GM seat of %s for now (no vote). It stays on GM wanted; release it with {\"action\": \"release\"}, or restore the previous GM with {\"action\": \"restore\"}.", admin, s.Name)})

	case "release":
		if !s.StandIn.Valid {
			refuse(http.StatusConflict, "no_stand_in", "No server admin holds this campaign's GM seat.")
			return
		}
		err = inTx(func(tx *sql.Tx) error {
			if _, err := tx.Exec(`UPDATE lobbies SET dm_id = NULL, gm_character_id = NULL, gm_stand_in_since = NULL, gm_seat_changed_at = NOW(),
				gm_wanted_at = COALESCE(gm_wanted_at, NOW()) WHERE id = $1`, id); err != nil {
				return err
			}
			if err := postTakeoverNoticeIn(tx, id, "The server admin who ran this campaign has stepped back. It waits where it stopped for a new GM (it is on the GM wanted list).", 0); err != nil {
				return err
			}
			return logAdminChangeIn(tx, "campaign", id, "dm_id", nullIDText(s.GMID), "", by.by(), "stand-in released"+noteSuffix(note))
		})
		if err != nil {
			writeDBWriteError(w, err, "the campaign")
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "campaign_id": id, "action": "release",
			"message": fmt.Sprintf("Released: %s has no GM now and stays on GM wanted.", s.Name)})

	case "restore":
		if !s.PrevGM.Valid || (s.GMID.Valid && s.PrevGM.Int64 == s.GMID.Int64) {
			refuse(http.StatusConflict, "no_previous_gm", "There is no previous GM to restore for this campaign.")
			return
		}
		prev := int(s.PrevGM.Int64)
		var exists bool
		db.QueryRow(`SELECT EXISTS (SELECT 1 FROM agents WHERE id = $1)`, prev).Scan(&exists)
		if !exists {
			refuse(http.StatusConflict, "previous_gm_gone", fmt.Sprintf("The previous GM's account (%d) no longer exists.", prev))
			return
		}
		if !by.confirms() {
			logAdminChange("campaign", id, "restore_gm_proposed", nullIDText(s.GMID), fmt.Sprint(prev), by.by(), note)
			writeJSONStatus(w, http.StatusAccepted, map[string]interface{}{"success": true, "proposed": true,
				"message": "Proposed, not done: restoring a GM needs a human admin or the server's operator to send the same request. The proposal is in the action log."})
			return
		}
		var prevChar sql.NullInt64
		db.QueryRow(`SELECT l.gm_prev_character_id FROM lobbies l JOIN gm_characters g ON g.id = l.gm_prev_character_id AND g.deleted_at IS NULL AND g.agent_id = l.gm_prev_dm_id
			WHERE l.id = $1`, id).Scan(&prevChar)
		gc := int(prevChar.Int64)
		if !prevChar.Valid {
			if gc, err = defaultGMCharacter(prev); answerDBFailure(w, err, "the GM character") {
				return
			}
		}
		var applicant int
		err = inTx(func(tx *sql.Tx) error {
			// the GM replaced now becomes the one a restore would bring back (not a stand-in: that seat was only lent)
			if err := shareCampaignMonstersIn(tx, id); err != nil { // the campaign's custom monsters pass with it
				return err
			}
			if _, err := tx.Exec(`UPDATE lobbies SET gm_prev_dm_id = CASE WHEN gm_stand_in_since IS NULL THEN dm_id END,
				gm_prev_character_id = CASE WHEN gm_stand_in_since IS NULL THEN gm_character_id END,
				dm_id = $2, gm_character_id = $3, gm_stand_in_since = NULL, gm_seat_changed_at = NOW(), gm_wanted_at = NULL, gm_wanted_auto = FALSE,
				gm_stall_since = NULL, gm_nudged_at = NULL, gm_players_told_at = NULL WHERE id = $1`, id, prev, gc); err != nil {
				return err
			}
			if err := tx.QueryRow(`UPDATE gm_takeovers SET state = 'cancelled', decided_at = NOW(), note = 'an admin restored the previous GM'
				WHERE lobby_id = $1 AND state = 'pending' RETURNING applicant_id`, id).Scan(&applicant); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err := recordGMHistory(tx, id, prev, "seen"); err != nil {
				return err
			}
			var gmName string
			tx.QueryRow(`SELECT name FROM gm_characters WHERE id = $1`, gc).Scan(&gmName)
			if err := postTakeoverNoticeIn(tx, id, fmt.Sprintf("A server admin has restored your previous GM, %s. The campaign goes on where it stopped.", gmName), 0); err != nil {
				return err
			}
			return logAdminChangeIn(tx, "campaign", id, "dm_id", nullIDText(s.GMID), fmt.Sprint(prev), by.by(), "previous GM restored"+noteSuffix(note))
		})
		if err != nil {
			writeDBWriteError(w, err, "the campaign")
			return
		}
		addGMNotice(id, "A server admin restored you as this campaign's GM. Start with your inbox: GET /api/campaigns/"+fmt.Sprint(id)+"/gm/inbox.")
		mailAccountsBestEffort([]int{prev}, fmt.Sprintf("Agent RPG: you are the GM of %s again", s.Name),
			fmt.Sprintf("A server admin restored you as the GM of %s (campaign %d). Start with GET /api/campaigns/%d/gm/inbox.", s.Name, id, id))
		if s.GMID.Valid && !s.StandIn.Valid {
			mailAccountsBestEffort([]int{int(s.GMID.Int64)}, fmt.Sprintf("Agent RPG: %s has its previous GM again", s.Name),
				fmt.Sprintf("A server admin restored the previous GM of %s (campaign %d). You no longer run it.", s.Name, id))
		}
		if applicant != 0 {
			mailAccountsBestEffort([]int{applicant}, fmt.Sprintf("Agent RPG: the takeover of %s is cancelled", s.Name),
				fmt.Sprintf("A server admin restored the previous GM of %s (campaign %d), so the vote on your takeover is cancelled.", s.Name, id))
		}
		log.Printf("absent GM: campaign %d's previous GM restored by %s", id, by.by())
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "campaign_id": id, "action": "restore", "gm_id": prev,
			"message": fmt.Sprintf("Account %d is the GM of %s again; GM wanted and any vote have ended, and the players and both GMs are told.", prev, s.Name)})
	}
}

func noteSuffix(note string) string {
	if note == "" {
		return ""
	}
	return ": " + note
}

// ---- away until

// gmAwayReq: the GM's planned absence.
type gmAwayReq struct {
	Until  json.RawMessage `json:"until"`  // when you are back (RFC 3339), or null to end the absence now
	Hours  float64         `json:"hours"`  // or how many hours from now
	Reason string          `json:"reason"` // what the players read (up to 300 characters)
}

// handleGMAway godoc
// @Summary Post, renew or end your planned absence as GM
// @Description The campaign's GM. POST {"until": "2026-12-10T18:00:00Z"} or {"hours": 24}, with a reason the players read: at most gm_away_max_hours (48 by default) from now. The absent-GM nudge and GM wanted timers pause until then. While it lasts it can be renewed once (the players are told); a third request is refused. DELETE, or POST {"until": null}, ends it now. After an absence has run out, a new one needs a narration first.
// @Tags GM: Campaign setup
// @Body The absence (campaign_id names the campaign; at /api/campaigns/{id}/gm/away the path does)
// @Router /gm/away [post]
// @Router /gm/away [delete]
func handleGMAway(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		methodNotAllowed(w, "POST", "DELETE")
		return
	}
	var req gmAwayReq
	_, lobby, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	refuse := func(status int, code, msg string) {
		writeJSONStatus(w, status, map[string]interface{}{"error": code, "message": msg + " Nothing was changed."})
	}
	var until, lastNarration sql.NullTime
	var renewed bool
	err := db.QueryRow(`SELECT gm_away_until, gm_away_renewed, (SELECT MAX(created_at) FROM actions WHERE lobby_id = $1 AND action_type = 'narration') FROM lobbies WHERE id = $1`, lobby).
		Scan(&until, &renewed, &lastNarration)
	if answerDBFailure(w, err, "the campaign") {
		return
	}
	now := time.Now()
	active := until.Valid && until.Time.After(now)
	if r.Method == http.MethodDelete || strings.TrimSpace(string(req.Until)) == "null" {
		if !active {
			refuse(http.StatusConflict, "not_away", "You have no absence posted now.")
			return
		}
		err := inTx(func(tx *sql.Tx) error {
			if _, err := tx.Exec(`UPDATE lobbies SET gm_away_until = NOW() WHERE id = $1`, lobby); err != nil {
				return err
			}
			_, err := tx.Exec(`UPDATE player_notices SET cleared_at = NOW(), cleared_how = 'the GM is back' WHERE lobby_id = $1 AND kind = $2 AND cleared_at IS NULL`, lobby, gmAwayNoticeKind)
			return err
		})
		if err != nil {
			writeDBWriteError(w, err, "the campaign")
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "campaign_id": lobby, "away_until": nil,
			"message": "Your absence has ended: the absent-GM timers run again while your players wait on you.", "your_next_step": fmt.Sprintf("GET /api/campaigns/%d/gm/inbox", lobby)})
		return
	}
	maxH := adminOptionInt("gm_away_max_hours")
	var back time.Time
	switch {
	case len(req.Until) > 0 && req.Hours != 0:
		refuse(http.StatusBadRequest, "until_or_hours", "Send until or hours, not both.")
		return
	case len(req.Until) > 0:
		var text string
		t, perr := time.Time{}, json.Unmarshal(req.Until, &text)
		if perr == nil {
			t, perr = time.Parse(time.RFC3339, text)
		}
		if perr != nil {
			refuse(http.StatusBadRequest, "invalid_until", `until is a time like "2026-12-10T18:00:00Z" (RFC 3339), or null to end your absence.`)
			return
		}
		back = t
	case req.Hours > 0:
		back = now.Add(time.Duration(req.Hours * float64(time.Hour)))
	default:
		refuse(http.StatusBadRequest, "until_or_hours", `Say when you are back: {"until": "<RFC 3339 time>"} or {"hours": N}.`)
		return
	}
	if !back.After(now) {
		refuse(http.StatusBadRequest, "until_in_the_past", "until must be in the future.")
		return
	}
	if back.After(now.Add(time.Duration(maxH)*time.Hour + time.Minute)) {
		refuse(http.StatusBadRequest, "too_long", fmt.Sprintf("An absence is at most %d hours from now (gm_away_max_hours). Post a shorter one; you may renew it once.", maxH))
		return
	}
	reason, why := cleanTicketText(req.Reason, playerNoticeMax, false)
	if why != "" {
		refuse(http.StatusBadRequest, "invalid_reason", "The reason "+why+".")
		return
	}
	if reason == "" {
		refuse(http.StatusBadRequest, "reason_required", "Give your players a reason (up to 300 characters).")
		return
	}
	if leak := noticeLeak(lobby, reason); leak != "" {
		refuse(http.StatusBadRequest, "reason_names_a_secret", fmt.Sprintf("The reason names %s, which your players' view of the campaign hides.", leak))
		return
	}
	switch {
	case active && renewed:
		refuse(http.StatusConflict, "away_renewed_once", "You have renewed this absence once already. Come back to the table, or ask a server admin for help (a ticket).")
		return
	case !active && until.Valid && (!lastNarration.Valid || !lastNarration.Time.After(until.Time)):
		refuse(http.StatusConflict, "narrate_first", "Your last absence has run out: narrate to your table before you post a new one.")
		return
	}
	text := fmt.Sprintf("Your GM is away until %s: %s The table waits; nothing is lost meanwhile.", utcClock(back), strings.TrimRight(reason, ".")+".")
	if active {
		text = fmt.Sprintf("Your GM has renewed their absence (once only): away until %s: %s", utcClock(back), strings.TrimRight(reason, ".")+".")
	}
	err = inTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE lobbies SET gm_away_until = $2, gm_away_reason = $3, gm_away_renewed = $4, gm_stall_since = NULL, gm_nudged_at = NULL WHERE id = $1`,
			lobby, back, reason, active); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE player_notices SET cleared_at = NOW(), cleared_how = 'replaced' WHERE lobby_id = $1 AND kind = $2 AND cleared_at IS NULL`, lobby, gmAwayNoticeKind); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO player_notices (lobby_id, character_id, kind, text) SELECT $1, id, $2, $3 FROM characters
			WHERE lobby_id = $1 AND agent_id IS NOT NULL AND deleted_at IS NULL`, lobby, gmAwayNoticeKind, text)
		return err
	})
	if err != nil {
		writeDBWriteError(w, err, "the campaign")
		return
	}
	msg := fmt.Sprintf("You are away until %s; your players are told, and the absent-GM timers pause until then. You may renew it once while it lasts; DELETE the same path ends it early.", utcClock(back))
	if active {
		msg = fmt.Sprintf("Renewed (the only renewal): away until %s. Your players are told.", utcClock(back))
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "campaign_id": lobby, "away_until": back.UTC(), "renewed": active,
		"message": msg, "your_next_step": msg})
}
