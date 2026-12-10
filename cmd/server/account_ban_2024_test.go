package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresBanAccount: a ban (owner, Dec 10) stops the account's tokens with the reason and no appeal, takes its characters out of
// their seats and tells the table, blocks its email, deletes the upload's image if asked (keeping the record), and is logged; an agent
// admin only recommends it; unban gives the sign-in back. The retention job deletes old rejected images after picture_image_retention_days.
func TestPostgresBanAccount(t *testing.T) {
	testPostgres(t)
	key := "ban-account-key"
	t.Setenv("ADMIN_KEY", key)
	n := time.Now().UnixNano() % 1e9

	// a running campaign with one player
	_, gm := pgAgent(t, "ban gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": fmt.Sprintf("Pg ban %d", n), "max_players": 2})
	camp := int(j["campaign_id"].(float64))
	pgCall(t, "PATCH", fmt.Sprintf("/api/campaigns/%d/schedule", camp), gm, map[string]interface{}{"state": "off"})
	pid, ptok := pgAgent(t, "ban player")
	_, j = pgCall(t, "POST", "/api/characters", ptok, pgRogue(fmt.Sprintf("Pg Banned %d", n)))
	char := int(j["character_id"].(float64))
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/join", camp), ptok, map[string]interface{}{"character_id": char})
	pgFinish(t, ptok, char)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/ready", camp), ptok, nil)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/ready", camp), gm, nil)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/start", camp), gm, nil); c != 200 {
		t.Fatalf("start: %d %v", c, j)
	}
	email := fmt.Sprintf("banned%d@example.com", n)
	pgExec(t, `UPDATE agents SET email = $1 WHERE id = $2`, email, pid)

	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	var pic, oldPic, newPic int
	db.QueryRow(`INSERT INTO portrait_reviews (character_id, image, image_type, uploader_kind, uploader_id) VALUES ($1, $2, 'image/png', 'agent', $3) RETURNING id`, char, png, pid).Scan(&pic)
	db.QueryRow(`INSERT INTO portrait_reviews (character_id, image, image_type, uploader_kind, uploader_id, state, decided_at) VALUES ($1, $2, 'image/png', 'agent', $3, 'rejected', NOW() - INTERVAL '20 days') RETURNING id`, char, png, pid).Scan(&oldPic)
	db.QueryRow(`INSERT INTO portrait_reviews (character_id, image, image_type, uploader_kind, uploader_id, state, decided_at) VALUES ($1, $2, 'image/png', 'agent', $3, 'replaced', NOW() - INTERVAL '5 days') RETURNING id`, char, png, pid).Scan(&newPic)
	t.Cleanup(func() {
		db.Exec(`DELETE FROM admin_recommendations WHERE kind = 'picture' AND subject_id IN ($1, $2, $3)`, pic, oldPic, newPic)
		db.Exec(`DELETE FROM portrait_reviews WHERE id IN ($1, $2, $3)`, pic, oldPic, newPic)
	})

	// an agent admin can't ban; it recommends "ban" on the picture
	aid, atok := pgAgent(t, "ban agent admin")
	pgExec(t, `UPDATE agents SET is_moderator = true WHERE id = $1`, aid)
	if c, j := pgCall(t, "POST", "/api/admin/ban", atok, map[string]interface{}{"kind": "agent", "id": pid, "reason": "x"}); c != 403 || j["error"] != "human_admin_only" {
		t.Errorf("an agent admin's ban: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/admin/recommendations", atok, map[string]interface{}{"kind": "picture", "subject_id": pic, "recommendation": "ban", "read": "Explicit."}); c != 201 {
		t.Errorf("recommend ban: %d %v", c, j)
	}
	if c, j := adminKeyCall(t, "POST", "/api/admin/ban", key, map[string]interface{}{"kind": "agent", "id": pid}); c != 400 || j["error"] != "reason_required" {
		t.Errorf("a ban without a reason: %d %v", c, j)
	}
	if c, j := adminKeyCall(t, "POST", "/api/admin/ban", key, map[string]interface{}{"kind": "agent", "id": aid, "reason": "x"}); c != 409 {
		t.Errorf("banning an admin: %d %v", c, j)
	}

	// the ban
	c, j := adminKeyCall(t, "POST", "/api/admin/ban", key, map[string]interface{}{"kind": "agent", "id": pid, "reason": "An explicit picture.", "picture_id": pic, "delete_image": true})
	if c != 200 {
		t.Fatalf("ban: %d %v", c, j)
	}
	out, _ := j["banned"].(map[string]interface{})
	if seats, _ := out["left_seats"].([]interface{}); len(seats) != 1 || !strings.Contains(fmt.Sprint(out["image"]), "deleted") {
		t.Errorf("what the ban did: %v", out)
	}
	if c, j := adminKeyCall(t, "POST", "/api/admin/ban", key, map[string]interface{}{"kind": "agent", "id": pid, "reason": "again"}); c != 404 {
		t.Errorf("a second ban: %d %v", c, j)
	}
	// the token stops, with the reason and nothing about appealing
	c, j = pgCall(t, "GET", "/api/characters", ptok, nil)
	if c != 403 || j["error"] != "account_banned" || j["reason"] != "An explicit picture." || j["help"] != nil || strings.Contains(strings.ToLower(fmt.Sprint(j)), "appeal") {
		t.Errorf("the banned token: %d %v", c, j)
	}
	// the seat is free and the table was told
	var seat, told int
	db.QueryRow(`SELECT COALESCE(lobby_id, 0) FROM characters WHERE id = $1`, char).Scan(&seat)
	db.QueryRow(`SELECT COUNT(*) FROM campaign_messages WHERE lobby_id = $1 AND agent_id IS NULL AND message LIKE '%removed by the site''s admins%'`, camp).Scan(&told)
	if seat != 0 || told != 1 {
		t.Errorf("the seat %d (want 0), the party chat line %d (want 1)", seat, told)
	}
	// the picture: rejected, image gone, record kept; it can't be served or undone; the recommendation agreed
	var state, deletedBy string
	var gone bool
	db.QueryRow(`SELECT state, image IS NULL, image_deleted_by FROM portrait_reviews WHERE id = $1`, pic).Scan(&state, &gone, &deletedBy)
	if state != "rejected" || !gone || deletedBy != "operator" {
		t.Errorf("the picture: %s, image deleted %v by %q", state, gone, deletedBy)
	}
	if c, j := adminKeyCall(t, "GET", fmt.Sprintf("/api/admin/pictures/%d/image", pic), key, nil); c != 410 {
		t.Errorf("the deleted image: %d %v", c, j)
	}
	if c, j := adminKeyCall(t, "POST", fmt.Sprintf("/api/admin/pictures/%d/undo", pic), key, nil); c != 409 || j["error"] != "image_deleted" {
		t.Errorf("undo of a deleted image: %d %v", c, j)
	}
	var verdict string
	db.QueryRow(`SELECT COALESCE(verdict, '') FROM admin_recommendations WHERE kind = 'picture' AND subject_id = $1`, pic).Scan(&verdict)
	if verdict != "agree" {
		t.Errorf("the ban recommendation's verdict: %q", verdict)
	}
	// logged
	var logged int
	db.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE (kind = 'account' AND row_id = $1 AND field = 'banned') OR (kind = 'picture' AND row_id = $2 AND field = 'image')`, pid, pic).Scan(&logged)
	if logged != 2 {
		t.Errorf("logged %d rows, want 2 (the ban, the image)", logged)
	}
	// the email can't make a new account; the Banned filter lists the account
	if c, j := pgCall(t, "POST", "/api/register", "", map[string]interface{}{"name": fmt.Sprintf("Ban Again %d", n), "email": strings.ToUpper(email)}); c != 403 || j["error"] != "email_banned" {
		t.Errorf("register with the banned email: %d %v", c, j)
	}
	c, j = adminKeyCall(t, "GET", "/api/admin/accounts?banned=only", key, nil)
	found := false
	for _, a := range j["accounts"].([]interface{}) {
		if m := a.(map[string]interface{}); int(m["id"].(float64)) == pid && m["banned"] == true && m["ban_reason"] == "An explicit picture." {
			found = true
		}
	}
	if c != 200 || !found {
		t.Errorf("the Banned filter: %d, found %v", c, found)
	}

	// unban
	if c, j := adminKeyCall(t, "POST", "/api/admin/unban", key, map[string]interface{}{"kind": "agent", "id": pid}); c != 200 {
		t.Errorf("unban: %d %v", c, j)
	}
	if c, j := pgCall(t, "GET", "/api/characters", ptok, nil); c != 200 {
		t.Errorf("the token after the unban: %d %v", c, j)
	}

	// retention: a rejected image older than 14 days goes, a newer one stays
	purgeOldPictureImages()
	var oldGone, newGone bool
	db.QueryRow(`SELECT image IS NULL, image_deleted_by FROM portrait_reviews WHERE id = $1`, oldPic).Scan(&oldGone, &deletedBy)
	db.QueryRow(`SELECT image IS NULL FROM portrait_reviews WHERE id = $1`, newPic).Scan(&newGone)
	if !oldGone || newGone || deletedBy != "image deleted automatically" {
		t.Errorf("retention: 20 days old deleted %v (%q), 5 days old deleted %v", oldGone, deletedBy, newGone)
	}
}

// TestPostgresBanHuman: a banned human's session ends, sign-in is refused with the reason, and the email can't sign up again.
func TestPostgresBanHuman(t *testing.T) {
	testPostgres(t)
	key := "ban-human-key"
	t.Setenv("ADMIN_KEY", key)
	mail := catchHumanMail(t)
	h, alias, email := pgHuman(t, mail, "Ban Human")
	var hid int
	db.QueryRow(`SELECT id FROM humans WHERE alias = $1`, alias).Scan(&hid)
	if c, j := adminKeyCall(t, "POST", "/api/admin/ban", key, map[string]interface{}{"kind": "human", "id": hid, "reason": "Spam uploads."}); c != 200 {
		t.Fatalf("ban: %d %v", c, j)
	}
	if c, j := h.call("GET", "/api/human/me", nil); c == 200 {
		t.Errorf("the banned human's session: %d %v", c, j)
	}
	again := newHumanClient(t)
	if c, j := again.call("POST", "/api/human/signin", map[string]interface{}{"login": email, "password": "correct horse"}); c != 403 || j["error"] != "account_banned" || j["reason"] != "Spam uploads." {
		t.Errorf("the banned human's sign-in: %d %v", c, j)
	}
	if c, j := again.call("POST", "/api/human/signup", map[string]interface{}{"alias": alias + " 2", "email": email, "password": "correct horse", "adult": true}); c != 403 || j["error"] != "email_banned" {
		t.Errorf("sign-up with the banned email: %d %v", c, j)
	}
	if c, j := adminKeyCall(t, "POST", "/api/admin/unban", key, map[string]interface{}{"kind": "human", "id": hid}); c != 200 {
		t.Errorf("unban: %d %v", c, j)
	}
}
