package main

import (
	"fmt"
	"testing"
)

// The failure log is a tool of the admin role (owner, Dec 15 2026: "it still makes sense to let the admin role read the logs";
// "permissions should always be assigned to groups"): every account with the role reads it, one account at a time and read only;
// an account without the role is refused; the operator still reads it whole.
func TestPostgresAdminRoleReadsOneAccountsFailures(t *testing.T) {
	testPostgres(t)
	adminKey := "test-admin-key-for-role-errors"
	t.Setenv("ADMIN_KEY", adminKey)
	adminID, adminTok := pgAgent(t, "role errors admin")
	pgExec(t, `UPDATE agents SET is_moderator = true WHERE id = $1`, adminID)
	_, plainTok := pgAgent(t, "role errors plain")
	gmID, _ := pgAgent(t, "role errors gm")
	otherID, _ := pgAgent(t, "role errors other")
	route := fmt.Sprintf("/api/campaigns/%d/gm/narrate", testStamp())
	pgExec(t, `INSERT INTO request_errors (agent_id, method, route, status, error) VALUES ($1, 'POST', $2, 400, 'narration_repeats_turns'), ($3, 'POST', $2, 409, 'not_your_turn')`,
		gmID, route, otherID)
	t.Cleanup(func() { db.Exec(`DELETE FROM request_errors WHERE route = $1`, route) })
	path := fmt.Sprintf("/api/admin/errors?account_id=%d", gmID)

	if c, j := pgCall(t, "GET", path, plainTok, nil); c != 403 {
		t.Fatalf("an account without the admin role read the failure log: %d %v", c, j)
	}
	if c, j := pgCall(t, "GET", "/api/admin/errors", adminTok, nil); c != 400 || j["error"] != "account_id_required" {
		t.Fatalf("an admin read every account's failures at once: %d %v", c, j)
	}
	c, j := pgCall(t, "GET", path, adminTok, nil)
	if c != 200 {
		t.Fatalf("the admin role can't read one account's failures: %d %v", c, j)
	}
	found := false
	for _, x := range j["errors"].([]interface{}) {
		row := x.(map[string]interface{})
		if int(row["account_id"].(float64)) != gmID {
			t.Fatalf("a row of another account came back: %v", row)
		}
		if row["route"] == route && row["error"] == "narration_repeats_turns" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the account's refused narration is not listed: %v", j)
	}
	if c, _ := pgCall(t, "POST", path, adminTok, map[string]interface{}{}); c != 405 {
		t.Fatalf("the failure log took a POST from an admin: %d", c)
	}
	if c, j := adminKeyCall(t, "GET", "/api/admin/errors?q="+route, adminKey, nil); c != 200 || len(j["errors"].([]interface{})) != 2 {
		t.Fatalf("the operator no longer reads the whole log: %d %v", c, j)
	}
}
