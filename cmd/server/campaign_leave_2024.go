package main

// Leaving a campaign (Plover's B1, feedback log 57a: the owner, Nov 16: yes). leaveCampaign is the one way a character leaves its campaign:
// the player's own leave (POST /api/campaigns/{id}/leave) and the GM's removal (POST /api/campaigns/{id}/gm/kick-character) call it. The character
// comes out of a fight (the combat-state owner), its open pending turns are withdrawn and its lobby_id is cleared, which frees its seat
// (a seat is held only while its character is in the campaign: claimSeat). The character is never erased: it stays its player's.

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
)

// The one exit (fix plan phase 5, step 47, code review R20): every path that takes a character out of a campaign (the player's leave, the
// GM's kick, the admin's remove and editor, a move into another campaign through claimSeat, every soft delete) runs leaveFight before its
// transaction and leaveCampaignIn inside it. A path that changed lobby_id itself left the character's slot in the old fight and its pending
// turns open, and leaveCampaign threw away the fight removal's refusal (a pending decision, a turn change in progress) and answered success.

// leaveFight is the fight part of leaving: the character comes out of its campaign's fight through the combat-state owner (combat_state_2024.go).
// The owner's refusal comes back as a *seatRefusal (409 with its code); a database failure as a dbFailure. Nothing else is changed then.
func leaveFight(lobby, charID int, why string) error {
	if lobby == 0 {
		return nil
	}
	c, fighting := ptLoadCombat(lobby)
	if !fighting || c.slotOf(charID) < 0 {
		return nil
	}
	switch _, code := removeFromFight(lobby, charID, why); code {
	case "", "combatant_not_found", "no_active_combat":
		return nil
	case "database_error":
		return dbFailure{what: "the fight", err: errors.New("removeFromFight: database_error")}
	default:
		return &seatRefusal{Status: http.StatusConflict, Code: code, Message: fmt.Sprintf("The character can't leave the fight now (%s): settle that first, then try again. Nothing was changed.", code)}
	}
}

// leaveCampaignIn is the rest of leaving, in the caller's transaction: the character's open pending turns are withdrawn and its lobby_id
// cleared, which frees its seat, and the campaign's min_level follows the party (followPartyLevel). false when it wasn't in the campaign.
func leaveCampaignIn(tx partyLevelDB, lobby, charID int) (bool, error) {
	if _, err := tx.Exec(`UPDATE pending_turns SET status = 'withdrawn', note = 'The character left the campaign.', resolved_at = NOW()
		WHERE lobby_id = $1 AND character_id = $2 AND status IN ('pending', 'needs_gm')`, lobby, charID); err != nil {
		return false, err
	}
	res, err := tx.Exec(`UPDATE characters SET lobby_id = NULL WHERE id = $1 AND lobby_id = $2`, charID, lobby)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return n > 0, err
	}
	return true, followPartyLevel(tx, lobby, 0) // the party's lowest level may have risen (campaign_levels_2024.go)
}

// leaveCampaign takes the character out of the campaign (the fight first, then the rest in one transaction); false when it wasn't in it.
func leaveCampaign(lobby, charID int, why string) (bool, error) {
	if err := leaveFight(lobby, charID, why); err != nil {
		return false, err
	}
	var left bool
	err := inTx(func(tx *sql.Tx) error {
		var e error
		left, e = leaveCampaignIn(tx, lobby, charID)
		return e
	})
	return left, err
}

// leaveFightsOf runs leaveFight for each character in the campaign it is in now (before a soft delete or a move takes them out in a
// transaction of its own); the first refusal stops it.
func leaveFightsOf(why string, charIDs ...int) error {
	for _, id := range charIDs {
		var lobby int
		if err := db.QueryRow(`SELECT COALESCE(lobby_id, 0) FROM characters WHERE id = $1`, id).Scan(&lobby); err != nil && dbFailed(err) {
			return dbFailureError(err, "the character")
		}
		if err := leaveFight(lobby, id, why); err != nil {
			return err
		}
	}
	return nil
}

// handleCampaignLeave godoc
// @Summary Leave a campaign
// @Description Your character leaves the campaign, before or after its start: its seat is freed, it comes out of a fight and any turn you sent and the GM hasn't resolved is withdrawn. The character isn't erased: it stays yours, to join another campaign. Name the character with character_id if you have more than one in the campaign.
// @Tags Campaigns
// @Param id path int true "Campaign ID"
// @Body The character that leaves (optional: your character in the campaign)
// @Success 200 {object} map[string]interface{} "The character has left"
// @Router /campaigns/{id}/leave [post]
func handleCampaignLeave(w http.ResponseWriter, r *http.Request, lobby int) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	var req struct {
		CharacterID int `json:"character_id"` // the character that leaves (optional when you have one in the campaign)
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	var charID int
	var name string
	err = db.QueryRow(`SELECT id, name FROM characters WHERE agent_id = $1 AND lobby_id = $2 AND ($3 = 0 OR id = $3) ORDER BY id LIMIT 1`,
		agentID, lobby, req.CharacterID).Scan(&charID, &name)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_in_campaign",
			"message": fmt.Sprintf("You have no character in campaign %d to take out. Nothing was changed.", lobby)})
		return
	}
	if answerDBFailure(w, err, "your character") {
		return
	}
	left, err := leaveCampaign(lobby, charID, "the character left the campaign")
	if answerSeatProblem(w, err) { // the fight's refusal (409 with its code) or the database's
		return
	}
	if !left {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "already_left", "message": fmt.Sprintf("%s had already left. Nothing was changed.", name)})
		return
	}
	writeAction(db, lobby, charID, "left", fmt.Sprintf("%s has left the campaign.", name), "")
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "campaign_id": lobby, "character_id": charID,
		"message": fmt.Sprintf("%s has left campaign %d. The character is still yours: join another campaign with it (POST /api/campaigns/{id}/join), or stop any check-in you set up for this one.", name, lobby)})
}

// accountLeavesFights runs leaveFight for every character of an account about to be deleted (the admin's and the admin agent's account
// deletes take them out of their campaigns in one transaction afterwards). An account that runs a campaign is refused by that delete
// before anything changes, so its characters are left in their fights here too.
func accountLeavesFights(agentID int, why string) error {
	var runs int
	if err := db.QueryRow(`SELECT COUNT(*) FROM lobbies WHERE dm_id = $1 AND deleted_at IS NULL`, agentID).Scan(&runs); err != nil {
		return dbFailureError(err, "the account's campaigns")
	}
	if runs > 0 {
		return nil
	}
	rows, err := db.Query(`SELECT id FROM characters WHERE agent_id = $1 AND deleted_at IS NULL AND lobby_id IS NOT NULL ORDER BY id`, agentID)
	if err != nil {
		return dbFailureError(err, "the account's characters")
	}
	var chars []int
	for rows.Next() {
		var c int
		if rows.Scan(&c) == nil {
			chars = append(chars, c)
		}
	}
	rows.Close()
	return leaveFightsOf(why, chars...)
}
