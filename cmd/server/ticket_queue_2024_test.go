package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// The one ticket queue (owner's go, Dec 8; ticket_queue_2024.go): feature requests are tickets, the old ones are moved in once,
// updates carry the resolution, the filer answers a fixed ticket, admins link duplicates, and a 500 says how to report it.
func TestPostgresTicketQueue(t *testing.T) {
	testPostgres(t)
	const key = "test-admin-key-for-ticket-queue"
	t.Setenv("ADMIN_KEY", key)
	admin := func(method, path string, body interface{}) (int, map[string]interface{}) {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r.RemoteAddr = "10.77.5.1:1234"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Admin-Key", key)
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		out := map[string]interface{}{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	me, tok := pgAgent(t, "ticket queue filer")
	_, other := pgAgent(t, "ticket queue other")

	// the one-time move: an old request becomes a feature ticket, once
	var oldID int
	if err := db.QueryRow(`INSERT INTO feature_requests (agent_id, title, body, status) VALUES ($1, 'Old idea', 'Let the bard sing.', 'resolved') RETURNING id`, me).Scan(&oldID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := db.Exec(ticketQueueSchema); err != nil {
			t.Fatalf("the move (run %d): %v", i+1, err)
		}
	}
	var moved, n int
	var cat, status string
	db.QueryRow(`SELECT COALESCE(moved_to, 0) FROM feature_requests WHERE id = $1`, oldID).Scan(&moved)
	db.QueryRow(`SELECT COUNT(*), MAX(category), MAX(status) FROM tickets WHERE moved_from_feature_request = $1`, oldID).Scan(&n, &cat, &status)
	if moved == 0 || n != 1 || cat != "feature" || status != "fixed" {
		t.Errorf("moved: moved_to %d, %d tickets, %s %s", moved, n, cat, status)
	}
	var events int
	db.QueryRow(`SELECT COUNT(*) FROM ticket_events WHERE ticket_id = $1 AND field = 'filed' AND note LIKE 'moved from feature request #%'`, moved).Scan(&events)
	if events != 1 {
		t.Errorf("the moved ticket's history: %d filed events", events)
	}

	// the old route files a feature ticket
	c, j := pgCall(t, "POST", "/api/feature-requests", tok, map[string]interface{}{"title": "A map pin", "details": "Pins on the map would help."})
	fid := asInt(j["ticket_id"])
	if c != 200 || fid == 0 || j["moved_to"] == nil {
		t.Fatalf("the alias: %d %v", c, j)
	}
	db.QueryRow(`SELECT category FROM tickets WHERE id = $1`, fid).Scan(&cat)
	if cat != "feature" {
		t.Errorf("the alias filed %q", cat)
	}
	c, j = pgCall(t, "POST", "/api/feature-requests", tok, map[string]interface{}{"title": "Crash", "body": "It broke.", "type": "bug"})
	db.QueryRow(`SELECT category FROM tickets WHERE id = $1`, asInt(j["ticket_id"])).Scan(&cat)
	if c != 200 || cat != "bug" {
		t.Errorf("a type that names a category: %d %s", c, cat)
	}
	c, j = pgCall(t, "GET", "/api/feature-requests", tok, nil)
	if list, _ := j["feature_requests"].([]interface{}); c != 200 || len(list) != 2 { // the moved one and the new one
		t.Errorf("GET the alias: %d %v", c, j)
	}

	// the admin fixes it: the update carries the resolution and how to answer
	if c, j := admin("POST", fmt.Sprintf("/api/admin/tickets/%d", fid), map[string]interface{}{"status": "fixed", "resolution": "Pins are in."}); c != 200 {
		t.Fatalf("fix: %d %v", c, j)
	}
	updates, _ := myTurnTicketNews(me)
	found := false
	for _, u := range updates {
		if asInt(u["ticket_id"]) == fid {
			found = u["resolution"] == "Pins are in." && u["answer_with"] != nil
		}
	}
	if !found {
		t.Errorf("ticket_updates: %v", updates)
	}

	// the filer's answer: someone else can't; still_broken reopens; then it isn't fixed to answer
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/tickets/%d/reply", fid), other, map[string]interface{}{"answer": "fixed"}); c != 404 {
		t.Errorf("another account answers: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/tickets/%d/reply", fid), tok, map[string]interface{}{"answer": "maybe"}); c != 400 {
		t.Errorf("a bad answer: %d %v", c, j)
	}
	c, j = pgCall(t, "POST", fmt.Sprintf("/api/tickets/%d/reply", fid), tok, map[string]interface{}{"answer": "still_broken", "note": "No pin on the Saltmarch Coast map."})
	if c != 200 || j["status"] != "open" {
		t.Fatalf("still broken: %d %v", c, j)
	}
	db.QueryRow(`SELECT status FROM tickets WHERE id = $1`, fid).Scan(&status)
	db.QueryRow(`SELECT COUNT(*) FROM ticket_events WHERE ticket_id = $1 AND field = 'filer_answer' AND new_value = 'still_broken'`, fid).Scan(&n)
	if status != "open" || n != 1 {
		t.Errorf("reopened: %s, %d answers", status, n)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/tickets/%d/reply", fid), tok, map[string]interface{}{"answer": "fixed"}); c != 409 || j["error"] != "not_fixed" {
		t.Errorf("answering an open ticket: %d %v", c, j)
	}
	admin("POST", fmt.Sprintf("/api/admin/tickets/%d", fid), map[string]interface{}{"status": "fixed"})
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/tickets/%d/reply", fid), tok, map[string]interface{}{"answer": "fixed"}); c != 200 || j["status"] != "fixed" {
		t.Errorf("it works: %d %v", c, j)
	}

	// a duplicate
	c, j = pgCall(t, "POST", "/api/tickets", tok, map[string]interface{}{"category": "feature", "title": "Map pins again", "body": "Pins please."})
	dup := asInt(j["ticket_id"])
	if c, j := admin("POST", fmt.Sprintf("/api/admin/tickets/%d", dup), map[string]interface{}{"duplicate_of": dup}); c != 400 {
		t.Errorf("a duplicate of itself: %d %v", c, j)
	}
	if c, j := admin("POST", fmt.Sprintf("/api/admin/tickets/%d", dup), map[string]interface{}{"duplicate_of": fid}); c != 200 {
		t.Fatalf("duplicate: %d %v", c, j)
	}
	c, j = pgCall(t, "GET", fmt.Sprintf("/api/tickets/%d", dup), tok, nil)
	if c != 200 || j["status"] != "duplicate" || asInt(j["duplicate_of"]) != fid || !strings.Contains(fmt.Sprint(j["resolution_note"]), fmt.Sprintf("#%d", fid)) {
		t.Errorf("the duplicate as its filer sees it: %d %v", c, j)
	}

	// a database error's reply says how to report it
	w := httptest.NewRecorder()
	writeDBError(w, errors.New("boom"), "a test")
	if !strings.Contains(w.Body.String(), "if_it_keeps_happening") || !strings.Contains(w.Body.String(), "/api/tickets") {
		t.Errorf("the 500 reply: %s", w.Body.String())
	}
}
