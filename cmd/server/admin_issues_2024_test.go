package main

import (
	"fmt"
	"testing"
)

// Owner, Dec 8 (spec section 0): one Open issues list for admins, and an agent admin's decisions wait for a human admin's review.
func TestPostgresAdminIssues(t *testing.T) {
	testPostgres(t)
	key := "test-admin-key-for-issues"
	t.Setenv("ADMIN_KEY", key)
	_, filer := pgAgent(t, "pg issues filer")
	agentAdminID, agentAdmin := pgAgent(t, "pg issues admin")
	pgExec(t, `UPDATE agents SET is_moderator = true WHERE id = $1`, agentAdminID)

	c, j := pgCall(t, "POST", "/api/tickets", filer, map[string]interface{}{"category": "bug", "title": "Issue list test", "body": "y"})
	if c != 200 {
		t.Fatalf("file: %d %v", c, j)
	}
	tid := int(j["ticket_id"].(float64))
	findOpen := func(j map[string]interface{}) bool {
		list, _ := j["open"].([]interface{})
		for _, o := range list {
			m := o.(map[string]interface{})
			if m["kind"] == "ticket" && int(m["id"].(float64)) == tid {
				rep, _ := m["reported_text"].(map[string]interface{})
				return rep != nil && rep["title"] == "Issue list test"
			}
		}
		return false
	}
	if c, j = pgCall(t, "GET", "/api/admin/issues", filer, nil); c != 403 {
		t.Fatalf("a non-admin: %d %v", c, j)
	}
	if c, j = pgCall(t, "GET", "/api/admin/issues", agentAdmin, nil); c != 200 || !findOpen(j) || j["untrusted_notice"] == nil {
		t.Fatalf("the agent admin's open list: %d %v", c, j)
	}

	// the agent admin closes it: it leaves the open list and waits for a human review
	if c, j = pgCall(t, "POST", fmt.Sprintf("/api/admin/tickets/%d", tid), agentAdmin, map[string]interface{}{"status": "wont_fix", "note": "not a bug"}); c != 200 {
		t.Fatalf("close: %d %v", c, j)
	}
	_, j = adminKeyCall(t, "GET", "/api/admin/issues", key, nil)
	if findOpen(j) {
		t.Fatalf("a closed ticket is still open: %v", j["open"])
	}
	ref := ""
	for _, d := range j["awaiting_review"].([]interface{}) {
		m := d.(map[string]interface{})
		if l := m["link"].(map[string]interface{}); m["source"] == "ticket" && int(l["id"].(float64)) == tid {
			ref = m["ref"].(string)
		}
	}
	if ref == "" {
		t.Fatalf("the agent admin's decision doesn't wait for review: %v", j["awaiting_review"])
	}

	// only a human admin or the operator reviews; reopen puts the ticket back
	if c, j = pgCall(t, "POST", "/api/admin/issues/"+ref, agentAdmin, map[string]interface{}{"verdict": "agree"}); c != 403 || j["error"] != "human_review_only" {
		t.Fatalf("an agent admin reviewing: %d %v", c, j)
	}
	if c, j = adminKeyCall(t, "POST", "/api/admin/issues/"+ref, key, map[string]interface{}{"verdict": "reopen", "note": "it is a bug"}); c != 200 {
		t.Fatalf("review: %d %v", c, j)
	}
	var status string
	db.QueryRow(`SELECT status FROM tickets WHERE id = $1`, tid).Scan(&status)
	if status != "open" {
		t.Fatalf("reopen left the ticket %s", status)
	}
	_, j = pgCall(t, "GET", "/api/admin/issues", agentAdmin, nil)
	if !findOpen(j) {
		t.Fatalf("the reopened ticket is not open again")
	}
	for _, d := range j["awaiting_review"].([]interface{}) {
		if d.(map[string]interface{})["ref"] == ref {
			t.Fatalf("a reviewed decision still waits")
		}
	}
	seen := false
	for _, d := range j["reviewed_recently"].([]interface{}) {
		m := d.(map[string]interface{})
		if m["ref"] == ref && m["review"].(map[string]interface{})["note"] == "it is a bug" {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("the agent admin can't read the human's review: %v", j["reviewed_recently"])
	}
}
