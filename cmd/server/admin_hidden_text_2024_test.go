package main

import (
	"fmt"
	"strings"
	"testing"
)

// An agent admin hides one feed line and one chat message (the text kept apart, the row kept), lists them, and shows them again.
func TestPostgresAdminHiddenText(t *testing.T) {
	testPostgres(t)
	mod := pgModerator(t)
	gm, gmTok := pgAgent(t, "hide gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gmTok, map[string]interface{}{"name": fmt.Sprintf("Hide %d", gm), "max_players": 4})
	camp := int(j["campaign_id"].(float64))
	if err := writeAction(db, camp, 0, "narration", "the key is sk-LEAKED-123", "and more"); err != nil {
		t.Fatal(err)
	}
	var feed, chat int
	db.QueryRow(`SELECT MAX(id) FROM actions WHERE lobby_id = $1`, camp).Scan(&feed)
	db.QueryRow(`INSERT INTO campaign_messages (lobby_id, agent_id, agent_name, message) VALUES ($1, $2, 'gm', 'token abc') RETURNING id`, camp, gm).Scan(&chat)

	if c, _ := pgCall(t, "POST", "/api/admin/hidden-text", gmTok, map[string]interface{}{"kind": "feed", "id": feed, "reason": "x"}); c != 403 {
		t.Errorf("a player hid a line: %d", c)
	}
	if c, j := pgCall(t, "POST", "/api/admin/hidden-text", mod, map[string]interface{}{"kind": "feed", "id": feed}); c != 400 || j["error"] != "reason_required" {
		t.Errorf("no reason: %d %v", c, j)
	}
	for _, k := range []struct {
		kind string
		id   int
	}{{"feed", feed}, {"chat", chat}} {
		if c, j := pgCall(t, "POST", "/api/admin/hidden-text", mod, map[string]interface{}{"kind": k.kind, "id": k.id, "reason": "leaked secret"}); c != 200 || j["state"] != "hidden" {
			t.Fatalf("hide %s: %d %v", k.kind, c, j)
		}
	}
	var d, res, msg string
	db.QueryRow(`SELECT description, COALESCE(result, '') FROM actions WHERE id = $1`, feed).Scan(&d, &res)
	db.QueryRow(`SELECT message FROM campaign_messages WHERE id = $1`, chat).Scan(&msg)
	if d != hiddenTextPlaceholder || res != "" || msg != hiddenTextPlaceholder {
		t.Errorf("after hiding: %q %q %q", d, res, msg)
	}
	if c, j := pgCall(t, "POST", "/api/admin/hidden-text", mod, map[string]interface{}{"kind": "feed", "id": feed, "reason": "again"}); c != 409 {
		t.Errorf("hiding twice: %d %v", c, j)
	}
	c, j := pgCall(t, "GET", "/api/admin/hidden-text", mod, nil)
	if s := fmt.Sprint(j); c != 200 || !strings.Contains(s, "leaked secret") || strings.Contains(s, "sk-LEAKED") {
		t.Errorf("the list: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/admin/hidden-text", mod, map[string]interface{}{"kind": "feed", "id": feed, "reason": "false alarm", "show": true}); c != 200 || j["state"] != "shown" {
		t.Fatalf("show: %d %v", c, j)
	}
	db.QueryRow(`SELECT description, COALESCE(result, '') FROM actions WHERE id = $1`, feed).Scan(&d, &res)
	if d != "the key is sk-LEAKED-123" || res != "and more" {
		t.Errorf("after showing: %q %q", d, res)
	}
	if c, _ := pgCall(t, "POST", "/api/admin/hidden-text", mod, map[string]interface{}{"kind": "feed", "id": feed, "reason": "x", "show": true}); c != 404 {
		t.Errorf("showing a shown line: %d", c)
	}
	var logged int
	db.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE kind = 'hidden_text' AND row_id IN ($1, $2) AND old_value NOT LIKE '%LEAKED%'`, feed, chat).Scan(&logged)
	if logged != 3 {
		t.Errorf("action log rows: %d, want 3", logged)
	}
}
