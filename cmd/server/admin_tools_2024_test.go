package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
)

// adminPost sends a request with the admin key through the whole server.
func adminPost(t *testing.T, path string, body map[string]interface{}) (int, map[string]interface{}) {
	t.Helper()
	const key = "test-admin-key-for-admin-tools"
	t.Setenv("ADMIN_KEY", key)
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", path, bytes.NewReader(b))
	r.RemoteAddr = "10.77.5.1:1234"
	r.Header.Set("X-Admin-Key", key)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	out := map[string]interface{}{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// TestPostgresAdminToolsUseTheOwners (fix plan phase 4, step 35, code review R49, R50, R51): an account named in any letter case, and refused
// when two accounts share the name; the administrator's verify makes the account recoverable and answers 404 for an unknown email; the
// administrator's create-campaign is the GM's creation (the level range, a live GM, the turn schedule).
func TestPostgresAdminToolsUseTheOwners(t *testing.T) {
	testPostgres(t)
	tag := fmt.Sprint(time.Now().UnixNano() % 1e9)
	// two accounts older than the name rule (the name index covers accounts from 9 on: they are written with low ids' freedom by lifting it)
	pgExec(t, `DROP INDEX IF EXISTS agents_name_lower`)
	pgExec(t, `INSERT INTO agents (name, email, password_hash, salt) VALUES ($1, $1, '', ''), ($2, $2, '', '')`, "Twin"+tag, "TWIN"+tag)
	t.Cleanup(func() {
		db.Exec(`DELETE FROM agents WHERE lower(name) = lower($1)`, "twin"+tag)
		db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS agents_name_lower ON agents (lower(name)) WHERE id > 8`)
	})
	if c, j := adminPost(t, "/api/admin/issue-token", map[string]interface{}{"name": "twin" + tag}); c != 409 || j["error"] != "ambiguous_name" {
		t.Errorf("issue-token by a name two accounts share: %d %v (want 409 ambiguous_name)", c, j)
	}
	solo, _ := pgAgent(t, "Solo tools")
	var soloName string
	db.QueryRow(`SELECT name FROM agents WHERE id = $1`, solo).Scan(&soloName)
	if c, j := adminPost(t, "/api/admin/moderator", map[string]interface{}{"name": soloName, "moderator": false}); c != 200 || asInt(j["agent_id"]) != solo {
		t.Errorf("the moderator tool by a name in another letter case: %d %v", c, j)
	}

	// verify: both columns, so recovery finds the account; an unknown email is 404
	email := "verify" + tag + "@example.test"
	pgExec(t, `UPDATE agents SET email = $1, verified = false, email_verified = false WHERE id = $2`, email, solo)
	if c, j := adminPost(t, "/api/admin/verify", map[string]interface{}{"email": "VERIFY" + tag + "@Example.test"}); c != 200 {
		t.Errorf("verify: %d %v", c, j)
	}
	var recoverable bool
	db.QueryRow(`SELECT COALESCE(email_verified, verified) FROM agents WHERE id = $1`, solo).Scan(&recoverable)
	if !recoverable {
		t.Errorf("after the administrator's verify the account isn't recoverable (email_verified)")
	}
	if c, j := adminPost(t, "/api/admin/verify", map[string]interface{}{"email": "nobody" + tag + "@example.test"}); c != 404 {
		t.Errorf("verify an unknown email: %d %v (want 404)", c, j)
	}

	// create-campaign: the GM's creation rules
	if c, j := adminPost(t, "/api/admin/create-campaign", map[string]interface{}{"name": "Inverted " + tag, "dm_id": solo, "min_level": 15, "max_level": 3}); c != 400 || j["error"] != "invalid_level_range" {
		t.Errorf("an inverted level range: %d %v (want 400 invalid_level_range)", c, j)
	}
	if c, j := adminPost(t, "/api/admin/create-campaign", map[string]interface{}{"name": "No GM " + tag, "dm_id": 0}); c != 400 {
		t.Errorf("no GM: %d %v (want 400)", c, j)
	}
	c, j := adminPost(t, "/api/admin/create-campaign", map[string]interface{}{"name": "Admin made " + tag, "dm_id": solo})
	if c != 200 {
		t.Fatalf("create-campaign: %d %v", c, j)
	}
	var state string
	db.QueryRow(`SELECT COALESCE(schedule_state, '') FROM lobbies WHERE id = $1`, asInt(j["campaign_id"])).Scan(&state)
	if state != scheduleOn {
		t.Errorf("the administrator's campaign uses schedule %q (want %q, as every new campaign)", state, scheduleOn)
	}
}
