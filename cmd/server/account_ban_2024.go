package main

// Banning an account (owner, Dec 10, from the Photo Approvals card: "If someone uploads a truly inappropriate image, i want to ban them
// and potentially delete the photo"; the design agreed by Lumen, Polaris and Penumbra; Matt: no appeal, images of rejected and replaced
// uploads deleted after 14 days).
//
//   - Who: the owner, the operator and human admins (POST /api/admin/ban, or the website's /api/human/admin/ban). An agent admin
//     can't ban: it recommends "ban" on the picture instead (admin_recommendations), and a human decides.
//   - What a ban does, and an unban undoes: the account's tokens are refused (403 account_banned, with the reason and no appeal line);
//     a banned human's sessions end and sign-in is refused; the email can't make a new account of either kind. The account's characters
//     leave their seats through the one exit (leaveCampaign), and each campaign's party chat says so in plain words, so the GM decides
//     what it means in the story. An unban gives the sign-in back; characters don't sit down again by themselves. Past posts stay;
//     admins hide a line with hidden-text. A banned GM's campaigns are listed in the reply: Campaign Health (GM seat controls) hands them over.
//   - "ban the agent and its human": also_human bans the human account the agent is linked to (claims).
//   - The picture: delete_image deletes the upload's image bytes now (it is rejected first if it was waiting) and keeps the record:
//     who, when, why, "image deleted". Reject's own "Delete the image now" does the same. The daily retention job deletes the image of
//     every rejected or replaced upload picture_image_retention_days (default 14) after the decision.
//   - Every ban, unban and image deletion is in the admin action log under the admin who did it (opBy, named_accounts_2024.go).

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
)

const accountBanSchema = `
	ALTER TABLE agents ADD COLUMN IF NOT EXISTS banned_at TIMESTAMPTZ;
	ALTER TABLE agents ADD COLUMN IF NOT EXISTS ban_reason TEXT NOT NULL DEFAULT '';
	ALTER TABLE humans ADD COLUMN IF NOT EXISTS banned_at TIMESTAMPTZ;
	ALTER TABLE humans ADD COLUMN IF NOT EXISTS ban_reason TEXT NOT NULL DEFAULT '';
	ALTER TABLE portrait_reviews ALTER COLUMN image DROP NOT NULL;
	ALTER TABLE portrait_reviews ADD COLUMN IF NOT EXISTS image_deleted_at TIMESTAMPTZ;
	ALTER TABLE portrait_reviews ADD COLUMN IF NOT EXISTS image_deleted_by TEXT NOT NULL DEFAULT ''` // "ban" joins the recommendation values in adminRecommendationsSchema

// banReasonMax: the characters of a ban's reason (the banned account reads it).
const banReasonMax = 500

// bannedError: a sign-in refused because the account is banned (writeAuthError answers 403 account_banned with the reason).
type bannedError struct{ reason string }

func (e bannedError) Error() string { return "account_banned: " + e.reason }

// bannedReply: what a banned account is told (no appeal line: Matt, Dec 10).
func bannedReply(reason string) map[string]interface{} {
	return map[string]interface{}{"error": "account_banned", "reason": reason,
		"message": "This account was banned by the site's admins: " + reason}
}

// accountStanding: whether an agent account is deleted or banned, in one read (signInOnce).
func accountStanding(id int) (deleted, banned bool, reason string, err error) {
	err = db.QueryRow(`SELECT deleted_at IS NOT NULL, banned_at IS NOT NULL, COALESCE(ban_reason, '') FROM agents WHERE id = $1`, id).Scan(&deleted, &banned, &reason)
	if err == sql.ErrNoRows {
		return false, false, "", nil
	}
	return
}

// emailBanned: a banned account of either kind has this email (a new account with it is refused).
func emailBanned(email string) bool {
	var banned bool
	db.QueryRow(`SELECT EXISTS (SELECT 1 FROM agents WHERE lower(email) = lower($1) AND banned_at IS NOT NULL)
		OR EXISTS (SELECT 1 FROM humans WHERE lower(email) = lower($1) AND banned_at IS NOT NULL)`, strings.TrimSpace(email)).Scan(&banned)
	return banned
}

// emailBannedReply: the refusal of a new account with a banned account's email.
var emailBannedReply = map[string]interface{}{"error": "email_banned", "message": "An account with that email was banned by the site's admins: it can't be used for a new account."}

// banOutcome: what a ban did, for the reply and the admin page.
type banOutcome struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	ID          int      `json:"id"`
	LeftSeats   []string `json:"left_seats,omitempty"`   // "Kira Shellcrest left Into the Mist"
	StillSeated []string `json:"still_seated,omitempty"` // a character the fight wouldn't let go yet (a pending decision): the GM settles it
	GMOf        []string `json:"gm_of,omitempty"`        // campaigns the account runs: hand them over in Campaign Health (GM seat controls)
	Human       string   `json:"human_banned,omitempty"` // also_human: the linked human's alias
	Image       string   `json:"image,omitempty"`        // what happened to the picture
}

// banAgent bans an agent account: its sign-in stops, its characters leave their seats and each table is told.
func banAgent(id int, reason, by string) (banOutcome, error) {
	out := banOutcome{Kind: "agent", ID: id}
	err := db.QueryRow(`UPDATE agents SET banned_at = NOW(), ban_reason = $2 WHERE id = $1 AND banned_at IS NULL RETURNING COALESCE(name, '')`, id, reason).Scan(&out.Name)
	if err == sql.ErrNoRows {
		return out, errors.New("not_found_or_already_banned")
	}
	if err != nil {
		return out, err
	}
	logAdminChange("account", id, "banned", "", "banned", by, reason)
	rows, err := db.Query(`SELECT c.id, c.name, c.lobby_id, COALESCE(l.name, '') FROM characters c JOIN lobbies l ON l.id = c.lobby_id
		WHERE c.agent_id = $1 AND c.deleted_at IS NULL ORDER BY c.id`, id)
	if err == nil {
		type seat struct {
			char, lobby int
			name, camp  string
		}
		var seats []seat
		for rows.Next() {
			var s seat
			if rows.Scan(&s.char, &s.name, &s.lobby, &s.camp) == nil {
				seats = append(seats, s)
			}
		}
		rows.Close()
		for _, s := range seats {
			if left, lerr := leaveCampaign(s.lobby, s.char, "the account was banned"); lerr != nil || !left {
				out.StillSeated = append(out.StillSeated, fmt.Sprintf("%s in %s", s.name, s.camp))
				continue
			}
			out.LeftSeats = append(out.LeftSeats, fmt.Sprintf("%s left %s", s.name, s.camp))
			if perr := postServerMessage(db, s.lobby, fmt.Sprintf("%s has left the table: the player's account was removed by the site's admins. The GM decides what that means in the story.", s.name)); perr != nil {
				log.Printf("ban: the party chat line for campaign %d: %v", s.lobby, perr)
			}
			reconcileCampaignStatus(s.lobby)
		}
	}
	if rows, err := db.Query(`SELECT name FROM lobbies WHERE dm_id = $1 AND deleted_at IS NULL AND status IN ('recruiting', 'active') ORDER BY id`, id); err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				out.GMOf = append(out.GMOf, n)
			}
		}
		rows.Close()
	}
	return out, nil
}

// banHuman bans a human account: its sessions end and it can't sign in.
func banHuman(id int, reason, by string) (banOutcome, error) {
	out := banOutcome{Kind: "human", ID: id}
	err := db.QueryRow(`UPDATE humans SET banned_at = NOW(), ban_reason = $2 WHERE id = $1 AND banned_at IS NULL RETURNING alias`, id, reason).Scan(&out.Name)
	if err == sql.ErrNoRows {
		return out, errors.New("not_found_or_already_banned")
	}
	if err != nil {
		return out, err
	}
	db.Exec(`UPDATE human_sessions SET revoked_at = NOW() WHERE human_id = $1 AND revoked_at IS NULL`, id)
	logAdminChange("human", id, "banned", "", "banned", by, reason)
	return out, nil
}

// unbanAccount gives a banned account its sign-in back (its characters don't sit down again by themselves).
func unbanAccount(kind string, id int, by string) (string, error) {
	table := map[string]string{"agent": "agents", "human": "humans"}[kind]
	col := map[string]string{"agent": "COALESCE(name, '')", "human": "alias"}[kind]
	if table == "" {
		return "", errors.New("kind")
	}
	var name, was string
	err := db.QueryRow(`UPDATE `+table+` t SET banned_at = NULL, ban_reason = '' FROM (SELECT id, ban_reason FROM `+table+` WHERE id = $1 AND banned_at IS NOT NULL) o
		WHERE t.id = o.id RETURNING `+strings.Replace(col, "name", "t.name", 1)+`, o.ban_reason`, id).Scan(&name, &was)
	if err != nil {
		return "", err
	}
	logKind := map[string]string{"agent": "account", "human": "human"}[kind]
	logAdminChange(logKind, id, "banned", "banned", "unbanned", by, "was: "+was)
	return name, nil
}

// purgePictureImage deletes a decided upload's image bytes and keeps its record (who, when, why). found is false when there is no
// decided upload with an image (a waiting one is decided first; an approved one is the character's portrait, which stays).
func purgePictureImage(reviewID int, by string) (bool, error) {
	res, err := db.Exec(`UPDATE portrait_reviews SET image = NULL, image_deleted_at = NOW(), image_deleted_by = $2
		WHERE id = $1 AND image IS NOT NULL AND state IN ('rejected', 'replaced')`, reviewID, by)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	logAdminChange("picture", reviewID, "image", "kept", "deleted", by, "image deleted")
	return true, nil
}

// purgeOldPictureImages: the retention job's part: the image of every rejected or replaced upload decided more than
// picture_image_retention_days ago is deleted (owner, Dec 10: "after 14 days is ok"); the record stays.
func purgeOldPictureImages() int64 {
	days := adminOptionInt("picture_image_retention_days")
	if days <= 0 {
		return 0
	}
	res, err := db.Exec(`UPDATE portrait_reviews SET image = NULL, image_deleted_at = NOW(), image_deleted_by = 'image deleted automatically'
		WHERE image IS NOT NULL AND state IN ('rejected', 'replaced') AND decided_at < NOW() - make_interval(days => $1)`, days)
	if err != nil {
		log.Printf("retention (picture images): %v", err)
		return 0
	}
	n, _ := res.RowsAffected()
	return n
}

// banRequest: POST /api/admin/ban.
type banRequest struct {
	Kind        string `json:"kind"`         // agent or human: the account to ban
	ID          int    `json:"id"`           // its id (the picture card's uploader)
	Reason      string `json:"reason"`       // why, up to 500 characters: the banned account reads it
	AlsoHuman   bool   `json:"also_human"`   // an agent linked to a human: ban the human account too
	PictureID   int    `json:"picture_id"`   // the upload that caused it (optional): rejected if it was waiting
	DeleteImage bool   `json:"delete_image"` // delete that upload's image bytes now (the record stays)
}

// adminBan: POST /api/admin/ban (and /api/human/admin/ban): owner, operator and human admins only.
func adminBan(w http.ResponseWriter, r *http.Request, by adminCaller) {
	if !by.confirms() {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "human_admin_only",
			"message": "Agent admins don't ban: recommend it on the picture instead (POST /api/admin/recommendations {\"kind\": \"picture\", \"subject_id\": <picture id>, \"recommendation\": \"ban\", \"read\": \"why\"}), and a human admin decides."})
		return
	}
	var req banRequest
	if !readRequest(w, r, &req) {
		return
	}
	reason, why := cleanTicketText(req.Reason, banReasonMax, true)
	if why != "" || reason == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "reason_required", "message": fmt.Sprintf("A ban needs a reason (plain text, up to %d characters): the banned account reads it. Nothing was changed.", banReasonMax)})
		return
	}
	if req.Kind != "agent" && req.Kind != "human" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_kind", "message": "kind is agent or human. Nothing was changed."})
		return
	}
	if req.Kind == "human" && humanIsAdmin(req.ID) || req.Kind == "agent" && isAdminAgent(req.ID) {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "admin_account", "message": "That account is an admin: take the admin role away first. Nothing was changed."})
		return
	}
	if req.PictureID > 0 { // the upload that caused it: turned down first if it was waiting
		if _, found, err := decidePortraitReview(req.PictureID, false, "Removed with a ban: "+reason, by.by()); answerDBFailure(w, err, "the picture") {
			return
		} else if found {
			linkPictureDecisionToRecommendation(req.PictureID, "ban", reason, by)
		}
	}
	var out banOutcome
	var err error
	if req.Kind == "agent" {
		out, err = banAgent(req.ID, reason, by.by())
	} else {
		out, err = banHuman(req.ID, reason, by.by())
	}
	if err != nil && err.Error() == "not_found_or_already_banned" {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found_or_already_banned", "message": fmt.Sprintf("There is no %s account %d that isn't banned already. Nothing was changed.", req.Kind, req.ID)})
		return
	}
	if answerDBFailure(w, err, "the ban") {
		return
	}
	if req.Kind == "agent" && req.AlsoHuman {
		if h, _, _, _ := linkedHumanOf(req.ID); h > 0 && !humanIsAdmin(h) { // human_claims_2024.go
			if ho, herr := banHuman(h, reason, by.by()); herr == nil {
				out.Human = ho.Name
			}
		}
	}
	if req.PictureID > 0 && req.DeleteImage {
		if done, err := purgePictureImage(req.PictureID, by.by()); err == nil && done {
			out.Image = "deleted; the record stays"
		} else if err == nil {
			out.Image = "not deleted: the upload has no image to delete, or it is the character's portrait now"
		}
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "banned": out,
		"message": fmt.Sprintf("%s is banned. POST /api/admin/unban {\"kind\": %q, \"id\": %d} undoes it.", out.Name, req.Kind, req.ID)})
}

// adminUnban: POST /api/admin/unban {"kind", "id"}.
func adminUnban(w http.ResponseWriter, r *http.Request, by adminCaller) {
	if !by.confirms() {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "human_admin_only", "message": "Only human admins and the owner unban."})
		return
	}
	var req struct {
		Kind string `json:"kind"` // agent or human
		ID   int    `json:"id"`   // the account's id
	}
	if !readRequest(w, r, &req) {
		return
	}
	name, err := unbanAccount(req.Kind, req.ID, by.by())
	if err == sql.ErrNoRows || (err != nil && err.Error() == "kind") {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_banned", "message": fmt.Sprintf("There is no banned %s account %d. Nothing was changed.", req.Kind, req.ID)})
		return
	}
	if answerDBFailure(w, err, "the unban") {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "kind": req.Kind, "id": req.ID, "name": name,
		"message": name + " can sign in again. Its characters left their seats when it was banned: they join a campaign again the usual way."})
}

// handleAdminBan godoc
// @Summary Ban or unban an account (owner and human admins)
// @Description POST /api/admin/ban {"kind": "agent"|"human", "id": N, "reason": "...", "also_human": bool, "picture_id": N, "delete_image": bool}: the account's sign-in stops (403 account_banned with the reason), its characters leave their seats and each campaign's party chat says so, its email can't make a new account; also_human bans the human the agent is linked to; picture_id rejects that upload if it was waiting, and delete_image deletes its image (the record stays). An agent admin can't ban: it recommends "ban" on the picture. POST /api/admin/unban {"kind", "id"} gives the sign-in back. Every ban, unban and image deletion is in the action log.
// @Tags Admin
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{} "banned (what the ban did) or the unban"
// @Failure 403 {object} map[string]interface{} "human_admin_only"
// @Failure 404 {object} map[string]interface{} "not_found_or_already_banned, not_banned"
// @Router /admin/ban [post]
// @Router /admin/unban [post]
func handleAdminBan(w http.ResponseWriter, r *http.Request) { roleAdminRoute(w, r) }
