package main

import (
	"fmt"
	"strings"
	"testing"
)

// The ticket board (owner, Dec 9, the approved design): triage fields, the clock from filed to verified, the board's words for where a
// ticket stands, the review an agent admin's close waits for (with Undo), the queues and the stats.
func TestPostgresTicketBoard(t *testing.T) {
	testPostgres(t)
	key := "test-admin-key-for-board"
	t.Setenv("ADMIN_KEY", key)
	_, filer := pgAgent(t, "pg board filer")
	adminID, admin := pgAgent(t, "pg board admin")
	pgExec(t, `UPDATE agents SET is_moderator = true WHERE id = $1`, adminID)
	c, j := pgCall(t, "POST", "/api/tickets", filer, map[string]interface{}{"category": "bug", "title": "Board test spells", "body": "the spells are missing"})
	if c != 200 {
		t.Fatalf("file: %d %v", c, j)
	}
	tid := int(j["ticket_id"].(float64))
	path := fmt.Sprintf("/api/admin/tickets/%d", tid)
	board := func() map[string]interface{} {
		c, j := adminKeyCall(t, "GET", "/api/admin/tickets/board", key, nil)
		if c != 200 {
			t.Fatalf("board: %d %v", c, j)
		}
		for _, x := range j["tickets"].([]interface{}) {
			m := x.(map[string]interface{})
			if int(m["id"].(float64)) == tid {
				b := m["board"].(map[string]interface{})
				b["_root"] = j
				return b
			}
		}
		t.Fatalf("ticket %d not on the board", tid)
		return nil
	}
	if b := board(); b["status_label"] != "New · Needs triage" || b["kind"] != "Bug" || b["assignee"] != "Unassigned" || b["resolved_minutes"] != nil {
		t.Fatalf("a new ticket: %v", b)
	}
	if b := board(); !strings.Contains(fmt.Sprint(b["_root"].(map[string]interface{})["people"]), "the coder") {
		t.Errorf("the people: %v", b["_root"].(map[string]interface{})["people"])
	}

	// triage: severity, summary, filed for, assigned to the coder and in progress
	if c, j := pgCall(t, "POST", path, admin, map[string]interface{}{"severity": "s2", "summary": "Spells missing from the sheet", "filed_for": "Corwin (GM)",
		"assignee": "the coder", "status": "in_progress", "note": "reproduced"}); c != 200 {
		t.Fatalf("triage: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", path, admin, map[string]interface{}{"severity": "S9"}); c != 400 || j["error"] != "invalid_severity" {
		t.Errorf("a bad severity: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", path, admin, map[string]interface{}{"verified": true}); c != 400 || j["error"] != "not_fixed" {
		t.Errorf("verified before fixed: %d %v", c, j)
	}
	if b := board(); b["status_key"] != "with_coder" || b["severity"] != "S2" || b["waiting_on"] != "the coder" || b["filed_for"] != "Corwin (GM)" {
		t.Fatalf("triaged: %v", b)
	}
	// fixed in a commit: still open, waiting for the agent admin to verify
	if c, j := pgCall(t, "POST", path, admin, map[string]interface{}{"status": "fixed", "commit_sha": "abc1234"}); c != 200 {
		t.Fatalf("fixed: %d %v", c, j)
	}
	if b := board(); b["closed"] != false || b["fixed_commit"] != "abc1234" || !strings.HasPrefix(fmt.Sprint(b["status_label"]), "Fixed · Waiting for") {
		t.Fatalf("fixed, not verified: %v", b)
	}
	// verified on live with the owner's outcome: closed, and as an agent admin's close it waits for the owner's review
	if c, j := pgCall(t, "POST", path, admin, map[string]interface{}{"verified": true, "verified_commit": "def5678", "owner_summary": "Both spells show now.",
		"evidence": "- sheet checked\n- cast tried"}); c != 200 {
		t.Fatalf("verified: %d %v", c, j)
	}
	// an agent admin's verify is not a status change, so the close is the status event "fixed": it waits for review
	b := board()
	if b["closed"] != true || b["verified_commit"] != "def5678" || b["resolved_minutes"] == nil || b["status_key"] != "needs_review" ||
		len(b["evidence"].([]interface{})) != 2 || b["review"] == nil {
		t.Fatalf("verified: %v", b)
	}
	ref := b["review"].(map[string]interface{})["ref"].(string)
	stats := b["_root"].(map[string]interface{})["stats"].(map[string]interface{})["7d"].(map[string]interface{})
	if stats["resolved"].(float64) < 1 {
		t.Errorf("the 7-day stats: %v", stats)
	}
	// the ticket's page: stages and the timeline in words
	_, j = adminKeyCall(t, "GET", path, key, nil)
	d := j["board"].(map[string]interface{})
	if st := d["stages"].([]interface{}); len(st) != 3 || !strings.Contains(fmt.Sprint(d["timeline"]), "Verified on live commit def5678") ||
		!strings.Contains(fmt.Sprint(d["timeline"]), "Assigned to the coder") {
		t.Fatalf("the page: stages %v timeline %v", d["stages"], d["timeline"])
	}
	// the owner reopens on review, then undoes it: the ticket is back where the decision left it
	if c, j := adminKeyCall(t, "POST", "/api/admin/issues/"+ref, key, map[string]interface{}{"verdict": "reopen", "note": "still wrong"}); c != 200 {
		t.Fatalf("reopen: %d %v", c, j)
	}
	if b := board(); b["closed"] != false || b["status_label"] != "Open · Waiting on the coder" {
		t.Fatalf("reopened: %v", b)
	}
	if c, j := adminKeyCall(t, "POST", "/api/admin/issues/"+ref, key, map[string]interface{}{"verdict": "undo"}); c != 200 {
		t.Fatalf("undo: %d %v", c, j)
	}
	// the undo restores "fixed": the agent admin's close waits for the owner's review again
	if b := board(); b["closed"] != true || b["status_key"] != "needs_review" {
		t.Fatalf("undone: %v", b)
	}
	// needs_info waits on the filer
	if c, j := adminKeyCall(t, "POST", path, key, map[string]interface{}{"status": "needs_info"}); c != 200 {
		t.Fatalf("needs info: %d %v", c, j)
	}
	if b := board(); !strings.HasPrefix(fmt.Sprint(b["status_label"]), "Needs info · Waiting on pg board filer") {
		t.Errorf("needs info: %v", b["status_label"])
	}
}

// The ticket team is an admin setting, not names in the code (owner, Dec 9): "Name: Role; ...", and the Coder gets the "With <name>" queue.
func TestParseTicketTeam(t *testing.T) {
	team, err := parseTicketTeam(" Ash: Coder ; Bee: Coordinator; Cy ")
	if err != nil || len(team) != 3 || team[0] != [2]string{"Ash", "Coder"} || team[2] != [2]string{"Cy", ""} {
		t.Fatalf("parse: %v %v", team, err)
	}
	if _, err := parseTicketTeam(": Coder"); err == nil {
		t.Error("an entry without a name was taken")
	}
}

func TestPostgresTicketTeamSetting(t *testing.T) {
	testPostgres(t)
	key := "test-admin-key-for-team"
	t.Setenv("ADMIN_KEY", key)
	pgExec(t, `DELETE FROM admin_options WHERE key = 'ticket_team'`)
	defer pgExec(t, `DELETE FROM admin_options WHERE key = 'ticket_team'`)
	if c, j := adminKeyCall(t, "POST", "/api/admin/options", key, map[string]interface{}{"ticket_team": ": nobody"}); c != 400 {
		t.Errorf("a bad team: %d %v", c, j)
	}
	if c, j := adminKeyCall(t, "POST", "/api/admin/options", key, map[string]interface{}{"ticket_team": "Ash: Coder; Bee: Coordinator"}); c != 200 {
		t.Fatalf("set the team: %d %v", c, j)
	}
	_, filer := pgAgent(t, "pg team filer")
	c, j := pgCall(t, "POST", "/api/tickets", filer, map[string]interface{}{"category": "bug", "title": "Team test", "body": "x"})
	if c != 200 {
		t.Fatalf("file: %d %v", c, j)
	}
	tid := int(j["ticket_id"].(float64))
	if c, j := adminKeyCall(t, "POST", fmt.Sprintf("/api/admin/tickets/%d", tid), key, map[string]interface{}{"assignee": "Ash", "status": "in_progress"}); c != 200 {
		t.Fatalf("assign: %d %v", c, j)
	}
	c, j = adminKeyCall(t, "GET", "/api/admin/tickets/board", key, nil)
	if c != 200 || j["coder"] != "Ash" || !strings.Contains(fmt.Sprint(j["people"]), "Bee") {
		t.Fatalf("board: %d coder=%v people=%v", c, j["coder"], j["people"])
	}
	for _, x := range j["tickets"].([]interface{}) {
		m := x.(map[string]interface{})
		if int(m["id"].(float64)) == tid {
			if b := m["board"].(map[string]interface{}); b["status_key"] != "with_coder" || b["status_label"] != "With Ash · Fixing" {
				t.Errorf("the coder's ticket: %v %v", b["status_key"], b["status_label"])
			}
		}
	}
}

// Tickets closed before the board's fields (the admin agent, Dec 9): the plain outcome falls back to the resolution note, and the close's note
// stands in for the checklist.
func TestPostgresTicketBoardOldClose(t *testing.T) {
	testPostgres(t)
	key := "test-admin-key-for-old-close"
	t.Setenv("ADMIN_KEY", key)
	_, filer := pgAgent(t, "pg old close filer")
	c, j := pgCall(t, "POST", "/api/tickets", filer, map[string]interface{}{"category": "bug", "title": "Old close", "body": "x"})
	if c != 200 {
		t.Fatalf("file: %d %v", c, j)
	}
	tid := int(j["ticket_id"].(float64))
	if c, j := adminKeyCall(t, "POST", fmt.Sprintf("/api/admin/tickets/%d", tid), key, map[string]interface{}{"status": "fixed", "commit_sha": "abcdef1",
		"resolution": "Fixed: the spells show now.", "note": "Verified on the live sheet."}); c != 200 {
		t.Fatalf("close: %d %v", c, j)
	}
	_, j = adminKeyCall(t, "GET", "/api/admin/tickets/board", key, nil)
	for _, x := range j["tickets"].([]interface{}) {
		m := x.(map[string]interface{})
		if int(m["id"].(float64)) == tid {
			b := m["board"].(map[string]interface{})
			if b["outcome"] != "Fixed: the spells show now." || b["owner_summary"] != "" || b["close_note"] != "Verified on the live sheet." {
				t.Fatalf("old close: outcome=%v owner=%v note=%v", b["outcome"], b["owner_summary"], b["close_note"])
			}
			return
		}
	}
	t.Fatal("not on the board")
}
