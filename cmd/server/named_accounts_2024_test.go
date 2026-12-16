package main

import (
	"fmt"
	"testing"
	"time"
)

// TestPostgresNamedAccountsStepA: the owner uses the operator's tools as himself, scripts use named keys, and the break-glass key is
// loud (plan approved Dec 10, step a).
func TestPostgresNamedAccountsStepA(t *testing.T) {
	testPostgres(t)
	mail := catchHumanMail(t)
	key := "named-accounts-key"
	t.Setenv("ADMIN_KEY", key)
	operatorKeyUse.Lock()
	operatorKeyUse.last = map[string]time.Time{}
	operatorKeyUse.Unlock()
	owner, _, _ := pgHuman(t, mail, "Owner the owner Test")
	other, _, _ := pgHuman(t, mail, "Other Admin Test")
	var ownerID, otherID int
	db.QueryRow(`SELECT id FROM humans WHERE lower(alias) = lower($1)`, mustAlias(t, owner)).Scan(&ownerID)
	db.QueryRow(`SELECT id FROM humans WHERE lower(alias) = lower($1)`, mustAlias(t, other)).Scan(&otherID)
	pgExec(t, `UPDATE humans SET admin_password_ok = TRUE WHERE id IN ($1, $2)`, ownerID, otherID)
	t.Cleanup(func() { db.Exec(`DELETE FROM admin_keys WHERE name LIKE 'Test key %'`) })

	// the break-glass key writes a loud row
	var before int
	db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM admin_changes`).Scan(&before)
	for _, id := range []int{ownerID, otherID} {
		if c, j := adminKeyCall(t, "POST", "/api/admin/admins", key, map[string]interface{}{"human_id": id, "admin": true}); c != 200 {
			t.Fatalf("make admin: %d %v", c, j)
		}
	}
	var loud int
	db.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE kind = 'operator_key' AND id > $1`, before).Scan(&loud)
	if loud != 1 {
		t.Errorf("operator key uses logged %d times, want 1 (once an hour per address)", loud)
	}

	// the owner flag: only on an admin; the owner reaches the operator's tools, another admin doesn't
	if c, j := adminKeyCall(t, "POST", "/api/admin/admins", key, map[string]interface{}{"human_id": ownerID, "owner": true}); c != 200 || j["owner"] != true {
		t.Fatalf("owner flag: %d %v", c, j)
	}
	if c, j := owner.call("GET", "/api/human/admin/op/keys", nil); c != 200 || j["keys"] == nil {
		t.Errorf("the owner on the operator's keys: %d %v", c, j)
	}
	if c, j := other.call("GET", "/api/human/admin/op/keys", nil); c != 403 || j["error"] != "owner_only" {
		t.Errorf("another admin on the operator's tools: %d %v", c, j)
	}
	csrf := owner.csrf
	owner.csrf = ""
	if c, j := owner.call("POST", "/api/human/admin/op/keys", map[string]interface{}{"name": "Test key no csrf"}); c != 403 {
		t.Errorf("the owner's change without CSRF: %d %v", c, j)
	}
	owner.csrf = csrf

	// the owner makes a named key; the key works, its actions carry its name, and a revoked key stops
	c, j := owner.call("POST", "/api/human/admin/op/keys", map[string]interface{}{"name": fmt.Sprintf("Test key %d", ownerID)})
	if c != 201 || j["key"] == nil {
		t.Fatalf("make a key: %d %v", c, j)
	}
	named, kid := j["key"].(string), int(j["id"].(float64))
	if c, j := adminKeyCall(t, "GET", "/api/admin/keys", named, nil); c != 200 {
		t.Errorf("the named key: %d %v", c, j)
	}
	if c, j := adminKeyCall(t, "POST", "/api/admin/admins", named, map[string]interface{}{"human_id": otherID, "admin": true}); c != 200 {
		t.Errorf("an action with the named key: %d %v", c, j)
	}
	var by string
	db.QueryRow(`SELECT by_whom FROM admin_changes WHERE kind = 'human' AND row_id = $1 AND field = 'is_admin' ORDER BY id DESC LIMIT 1`, otherID).Scan(&by)
	if by != fmt.Sprintf("admin key %d", kid) {
		t.Errorf("the named key's action logged by %q", by)
	}
	db.QueryRow(`SELECT by_whom FROM admin_changes WHERE kind = 'admin_key' AND row_id = $1`, kid).Scan(&by)
	if by != fmt.Sprintf("admin human %d", ownerID) {
		t.Errorf("the owner's action logged by %q", by)
	}
	// the action log names them
	c, j = adminKeyCall(t, "GET", "/api/admin/action-log?kind=admin_key", key, nil)
	found := false
	for _, x := range j["changes"].([]interface{}) {
		m := x.(map[string]interface{})
		if fmt.Sprint(m["row_id"]) == fmt.Sprint(kid) && m["actor_kind"] == "owner" {
			found = true
		}
	}
	if c != 200 || !found {
		t.Errorf("the action log's actor for the owner: %d %v", c, j)
	}
	// only the operator key's session marks the owner: not a named key, not the owner's own session (the coordinator, Dec 10)
	if c, j := adminKeyCall(t, "POST", "/api/admin/admins", named, map[string]interface{}{"human_id": otherID, "owner": true}); c != 403 || j["error"] != "operator_only" {
		t.Errorf("a named key marked an owner: %d %v", c, j)
	}
	if c, j := owner.call("POST", "/api/human/admin/op/admins", map[string]interface{}{"human_id": otherID, "owner": true}); c != 403 || j["error"] != "operator_only" {
		t.Errorf("the owner's session marked an owner: %d %v", c, j)
	}
	// an admin no longer: no longer the owner either
	pgExec(t, `UPDATE humans SET is_owner = TRUE WHERE id = $1`, otherID)
	if c, j := adminKeyCall(t, "POST", "/api/admin/admins", key, map[string]interface{}{"human_id": otherID, "admin": false}); c != 200 {
		t.Errorf("admin off: %d %v", c, j)
	}
	if humanIsOwner(otherID) {
		t.Errorf("a human who is no longer an admin is still the owner")
	}
	if c, j := adminKeyCall(t, "DELETE", fmt.Sprintf("/api/admin/keys/%d", kid), key, nil); c != 200 {
		t.Errorf("revoke: %d %v", c, j)
	}
	if c, _ := adminKeyCall(t, "GET", "/api/admin/keys", named, nil); c != 401 {
		t.Errorf("a revoked key still works: %d", c)
	}
}
