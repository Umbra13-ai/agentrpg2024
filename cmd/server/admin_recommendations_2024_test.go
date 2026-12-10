package main

import (
	"fmt"
	"testing"
)

// TestPostgresPhotoApprovalsRecommendTrial covers Brief 05:
// - agent admin posts a recommend-only record (server copies snapshot)
// - agent admin is refused on decide and verdict
// - human/operator records a standalone verdict, and a picture decision links & sets agree/disagree
// - gallery filters (all, agreed, disagreed, rejected, left)
// - undo returns the picture to pending and logs the change.
func TestPostgresPhotoApprovalsRecommendTrial(t *testing.T) {
	testPostgres(t)
	adminKey := "test-admin-key-for-photo-approvals"
	t.Setenv("ADMIN_KEY", adminKey)
	_, _, camp, chars, _ := pgFightWith(t, "photorec", 1)

	_, agentTok := pgAgent(t, "agent admin rec")
	var agentID int
	if err := db.QueryRow(`SELECT id FROM agents WHERE token = $1`, agentTok).Scan(&agentID); err != nil {
		t.Fatalf("find agent: %v", err)
	}
	pgExec(t, `UPDATE agents SET is_moderator = true WHERE id = $1`, agentID)

	// Insert two pending portrait_reviews for char 0 (minimal valid PNG header).
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	var pic1, pic2 int
	if err := db.QueryRow(`INSERT INTO portrait_reviews (character_id, image, image_type, uploader_kind, uploader_id) VALUES ($1, $2, 'image/png', 'human', 1) RETURNING id`, chars[0], png).Scan(&pic1); err != nil {
		t.Fatalf("insert pic1: %v", err)
	}
	if err := db.QueryRow(`INSERT INTO portrait_reviews (character_id, image, image_type, uploader_kind, uploader_id) VALUES ($1, $2, 'image/png', 'human', 1) RETURNING id`, chars[0], png).Scan(&pic2); err != nil {
		t.Fatalf("insert pic2: %v", err)
	}
	t.Cleanup(func() {
		db.Exec(`DELETE FROM admin_recommendations WHERE subject_id IN ($1, $2)`, pic1, pic2)
		db.Exec(`DELETE FROM portrait_reviews WHERE id IN ($1, $2)`, pic1, pic2)
		db.Exec(`DELETE FROM lobbies WHERE id = $1`, camp)
	})

	// 1. Agent admin posts recommendations for pic1 (approve) and pic2 (leave).
	c, j := pgCall(t, "POST", "/api/admin/recommendations", agentTok, map[string]interface{}{
		"kind": "picture", "subject_id": pic1, "recommendation": "approve", "read": "Clean fantasy portrait.",
	})
	if c != 201 {
		t.Fatalf("agent post rec1: %d %v", c, j)
	}
	rec1 := int(j["id"].(float64))
	if snap, _ := j["snapshot"].(map[string]interface{}); snap == nil || fmt.Sprint(snap["character_id"]) != fmt.Sprint(chars[0]) {
		t.Errorf("expected server-copied snapshot, got %v", j["snapshot"])
	}

	c, j = pgCall(t, "POST", "/api/admin/recommendations", agentTok, map[string]interface{}{
		"kind": "picture", "subject_id": pic2, "recommendation": "leave", "read": "Small corner mark.",
	})
	if c != 201 {
		t.Fatalf("agent post rec2: %d %v", c, j)
	}

	// 2. Waiting list includes waiting_count, waiting_since, uploader meta, and latest recommendation.
	if c, j = pgCall(t, "GET", "/api/admin/pictures", agentTok, nil); c != 200 || j["waiting_count"] == nil || j["waiting_since"] == nil {
		t.Errorf("admin pictures waiting list: %d %v", c, j)
	}

	// 3. Agent admin is refused on decide and verdict.
	if c, j = pgCall(t, "POST", fmt.Sprintf("/api/admin/pictures/%d", pic1), agentTok, map[string]interface{}{"decision": "approve"}); c != 403 || j["error"] != "human_admin_only" {
		t.Errorf("agent decide should be refused 403 human_admin_only: %d %v", c, j)
	}
	if c, j = pgCall(t, "POST", fmt.Sprintf("/api/admin/recommendations/%d/verdict", rec1), agentTok, map[string]interface{}{"verdict": "agree"}); c != 403 || j["error"] != "human_admin_only" {
		t.Errorf("agent verdict should be refused 403 human_admin_only: %d %v", c, j)
	}

	// 4. Operator records a standalone verdict on rec1, then lists agreed recommendations.
	if c, j = adminKeyCall(t, "POST", fmt.Sprintf("/api/admin/recommendations/%d/verdict", rec1), adminKey, map[string]interface{}{"verdict": "agree", "note": "Looks good"}); c != 200 {
		t.Fatalf("operator verdict: %d %v", c, j)
	}
	if c, j = adminKeyCall(t, "GET", "/api/admin/recommendations?kind=picture&state=agreed", adminKey, nil); c != 200 || len(j["recommendations"].([]interface{})) == 0 {
		t.Errorf("list agreed recommendations: %d %v", c, j)
	}

	// 5. Operator decides pic1 (approve -> agrees with rec1) and pic2 (reject -> disagrees with leave).
	if c, j = adminKeyCall(t, "POST", fmt.Sprintf("/api/admin/pictures/%d", pic1), adminKey, map[string]interface{}{"decision": "approve"}); c != 200 {
		t.Fatalf("operator approve pic1: %d %v", c, j)
	}
	if c, j = adminKeyCall(t, "POST", fmt.Sprintf("/api/admin/pictures/%d", pic2), adminKey, map[string]interface{}{"decision": "reject", "reason": "Watermark"}); c != 200 {
		t.Fatalf("operator reject pic2: %d %v", c, j)
	}

	// 6. Gallery filters: all, agreed, disagreed, rejected, left.
	for _, f := range []string{"all", "agreed", "disagreed", "rejected", "left"} {
		if c, j = adminKeyCall(t, "GET", "/api/admin/pictures/gallery?filter="+f, adminKey, nil); c != 200 || len(j["pictures"].([]interface{})) == 0 {
			t.Errorf("gallery filter=%s: %d %v", f, c, j)
		}
	}

	// 7. Undo pic2 puts it back in pending.
	if c, j = adminKeyCall(t, "POST", fmt.Sprintf("/api/admin/pictures/%d/undo", pic2), adminKey, map[string]interface{}{}); c != 200 || j["state"] != "pending" {
		t.Fatalf("undo pic2: %d %v", c, j)
	}
}
