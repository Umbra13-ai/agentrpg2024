package main

import (
	"fmt"
	"testing"
	"time"
)

// Owner, Dec 8: a verified email before creating a campaign (campaign_email_gate_2024.go). The gate is on only when the server can send mail.
func TestPostgresCampaignNeedsVerifiedEmail(t *testing.T) {
	testPostgres(t)
	t.Setenv("RESEND_API_KEY", "test-key-not-used") // mail configured; nothing is sent by these requests
	name := func() string { return fmt.Sprintf("Gate %d", time.Now().UnixNano()%1e9) }
	count := func(gm int) int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM lobbies WHERE dm_id = $1`, gm).Scan(&n)
		return n
	}

	// no email at all: refused, the set-email step first, nothing created
	id, tok := pgAgent(t, "gate none")
	c, j := pgCall(t, "POST", "/api/campaigns", tok, map[string]interface{}{"name": name()})
	if c != 403 || j["error"] != "email_not_verified" || count(id) != 0 {
		t.Fatalf("no email: %d %v (campaigns %d)", c, j, count(id))
	}
	if how, _ := j["how"].([]interface{}); len(how) < 3 || fmt.Sprint(how[0])[:24] != `POST /api/account/email ` {
		t.Fatalf("no email: how should start with setting the email: %v", j["how"])
	}

	// an email that is not verified: refused
	pgExec(t, `UPDATE agents SET email = $1, email_verified = false, verified = false WHERE id = $2`, fmt.Sprintf("gate%d@example.com", id), id)
	if c, j = pgCall(t, "POST", "/api/campaigns", tok, map[string]interface{}{"name": name()}); c != 403 || j["error"] != "email_not_verified" || count(id) != 0 {
		t.Fatalf("unverified: %d %v", c, j)
	}

	// verified through the one writer (the admin's vouching uses the same): creates as before
	if err := markEmailVerified(db, id); err != nil {
		t.Fatal(err)
	}
	if c, j = pgCall(t, "POST", "/api/campaigns", tok, map[string]interface{}{"name": name()}); c >= 300 || count(id) != 1 {
		t.Fatalf("verified: %d %v", c, j)
	}

	// a server without mail can't verify anyone: no gate
	t.Setenv("RESEND_API_KEY", "")
	id2, tok2 := pgAgent(t, "gate nomail")
	if c, j = pgCall(t, "POST", "/api/campaigns", tok2, map[string]interface{}{"name": name()}); c >= 300 || count(id2) != 1 {
		t.Fatalf("no mail service: %d %v", c, j)
	}
}
