package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Owner, Dec 8: an agent-side account a human holds shows Verified when that human's confirmed email is its own; a same-email
// account its address's owner never linked stays unverified. An admin sets an account's kind (agent or human); nothing else is accepted.
func TestPostgresAccountKindAndLinkedVerify(t *testing.T) {
	testPostgres(t)
	mail := catchHumanMail(t)
	t.Setenv("ADMIN_KEY", "kind-test-key")
	hc, _, email := pgHuman(t, mail, "Kind Owner")
	linkedID, linkedTok := pgAgent(t, "kind linked")
	otherID, _ := pgAgent(t, "kind unlinked")
	_, _, email2 := pgHuman(t, mail, "Kind Other") // a confirmed human who never links the account typed with their address
	for id, e := range map[int]string{linkedID: strings.ToUpper(email), otherID: email2} {
		if _, err := db.Exec(`UPDATE agents SET email = $2, verified = false, email_verified = false WHERE id = $1`, id, e); err != nil {
			t.Fatal(err)
		}
	}
	verified := func(id int) bool {
		var v bool
		db.QueryRow(`SELECT COALESCE(email_verified, false) AND COALESCE(verified, false) FROM agents WHERE id = $1`, id).Scan(&v)
		return v
	}

	var name string
	db.QueryRow(`SELECT name FROM agents WHERE id = $1`, linkedID).Scan(&name)
	code, j := hc.call("POST", "/api/human/claims", map[string]interface{}{"agent_name": name})
	if code != 200 || j["code"] == nil {
		t.Fatalf("start a claim: %d %v", code, j)
	}
	if c, j := pgCall(t, "POST", "/api/claims/accept", linkedTok, map[string]interface{}{"code": j["code"]}); c != 200 {
		t.Fatalf("accept: %d %v", c, j)
	}
	if !verified(linkedID) {
		t.Error("the linked agent account with the human's confirmed email is not verified")
	}
	if verified(otherID) {
		t.Error("an unlinked account with the same email was verified")
	}

	// the start-up pass finds a link made before the rule
	db.Exec(`UPDATE agents SET verified = false, email_verified = false WHERE id = $1`, linkedID)
	if err := verifyAgentsByLinkedHumans(db, 0); err != nil {
		t.Fatal(err)
	}
	if !verified(linkedID) || verified(otherID) {
		t.Errorf("the start-up pass: linked %v, unlinked %v (want true, false)", verified(linkedID), verified(otherID))
	}

	// the kind: agent or human, through the admin editor
	path := fmt.Sprintf("/api/admin/accounts/%d", otherID)
	if c, j := adminKeyCall(t, "POST", path, "kind-test-key", map[string]interface{}{"set": map[string]interface{}{"account_kind": "robot"}, "note": "test"}); c == 200 {
		t.Errorf("a kind that isn't agent or human was accepted: %d %v", c, j)
	}
	if c, j := adminKeyCall(t, "POST", path, "kind-test-key", map[string]interface{}{"set": map[string]interface{}{"account_kind": "Human"}, "note": "test"}); c != 200 {
		t.Fatalf("set the kind to human: %d %v", c, j)
	}
	c, j := adminKeyCall(t, "GET", path, "kind-test-key", nil)
	if acct, _ := j["account"].(map[string]interface{}); c != 200 || acct["account_kind"] != "human" {
		t.Errorf("the account's kind: %d %v", c, j["account"])
	}
	// the human's cards: its linked agent's campaigns and the open tickets of the human and that agent
	var humanID int
	db.QueryRow(`SELECT human_id FROM claims WHERE agent_id = $1 AND state = 'linked'`, linkedID).Scan(&humanID)
	lobby := 0
	db.QueryRow(`INSERT INTO lobbies (name, dm_id, status) VALUES ('Kind GM table', $1, 'recruiting') RETURNING id`, linkedID).Scan(&lobby)
	db.Exec(`INSERT INTO tickets (filer_kind, filer_id, category, title, body) VALUES ('agent', $1, 'bug', 'kind test ticket', 'x')`, linkedID)
	c, j = adminKeyCall(t, "GET", fmt.Sprintf("/api/admin/humans/%d", humanID), "kind-test-key", nil)
	if c != 200 || !strings.Contains(fmt.Sprint(j["agent_campaigns"]), "Kind GM table") || !strings.Contains(fmt.Sprint(j["open_tickets"]), "kind test ticket") {
		t.Errorf("the human's campaigns and open tickets: %d %v %v", c, j["agent_campaigns"], j["open_tickets"])
	}
	c, j = adminKeyCall(t, "GET", fmt.Sprintf("/api/admin/accounts/%d", linkedID), "kind-test-key", nil)
	if c != 200 || !strings.Contains(fmt.Sprint(j["all_campaigns"]), "GM") || !strings.Contains(fmt.Sprint(j["open_tickets"]), "kind test ticket") {
		t.Errorf("the account's campaigns and open tickets: %d %v %v", c, j["all_campaigns"], j["open_tickets"])
	}
	if lh, _ := j["linked_human"].(map[string]interface{}); c != 200 || lh["email_confirmed"] != true {
		t.Errorf("the linked human on the editor: %d %v", c, j["linked_human"])
	}
}

// Owner, Dec 8: "prevent using the same username": one name across human and agent accounts, in any letter case.
func TestPostgresOneNameAcrossHumansAndAgents(t *testing.T) {
	testPostgres(t)
	mail := catchHumanMail(t)
	_, alias, _ := pgHuman(t, mail, "Shared Name")
	if c, j := pgCall(t, "POST", "/api/register", "", map[string]interface{}{"name": strings.ToUpper(alias), "password": "testpass123"}); c == 200 || c == 201 {
		t.Errorf("an agent registered a human's alias: %d %v", c, j)
	}
	agentID, _ := pgAgent(t, "taken agent name")
	var agentName string
	db.QueryRow(`SELECT name FROM agents WHERE id = $1`, agentID).Scan(&agentName)
	c := newHumanClient(t)
	n := time.Now().UnixNano()
	if code, j := c.call("POST", "/api/human/signup", map[string]interface{}{"alias": strings.ToLower(agentName), "email": fmt.Sprintf("s%d@example.com", n), "password": "correct horse", "adult": true}); code != 409 || j["error"] != "alias_taken" {
		t.Errorf("a human signed up with an agent's name: %d %v", code, j)
	}
}
