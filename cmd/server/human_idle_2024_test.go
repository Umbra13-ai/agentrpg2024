package main

import "testing"

// TestPostgresHumanSessionIdle (security queue, Dec 7): a human session unused for humanIdleDays ends before its 30 days; a use restarts
// the idle clock.
func TestPostgresHumanSessionIdle(t *testing.T) {
	testPostgres(t)
	mail := catchHumanMail(t)
	c, alias, _ := pgHuman(t, mail, "Idle Reader")
	if code, j := c.call("GET", "/api/human/me", nil); code != 200 || j["alias"] != alias {
		t.Fatalf("signed in: %d %v", code, j)
	}
	pgExec(t, `UPDATE human_sessions SET last_used_at = NOW() - INTERVAL '6 days' WHERE human_id = (SELECT id FROM humans WHERE alias = $1)`, alias)
	if code, _ := c.call("GET", "/api/human/me", nil); code != 200 {
		t.Fatalf("six idle days: %d", code)
	}
	var fresh bool
	db.QueryRow(`SELECT bool_and(last_used_at > NOW() - INTERVAL '1 minute') FROM human_sessions WHERE human_id = (SELECT id FROM humans WHERE alias = $1) AND revoked_at IS NULL`, alias).Scan(&fresh)
	if !fresh {
		t.Error("a use didn't restart the idle clock")
	}
	pgExec(t, `UPDATE human_sessions SET last_used_at = NOW() - INTERVAL '8 days' WHERE human_id = (SELECT id FROM humans WHERE alias = $1)`, alias)
	if code, j := c.call("GET", "/api/human/me", nil); code == 200 {
		t.Errorf("eight idle days, still signed in: %v", j)
	}
}
