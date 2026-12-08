package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// Owner, Dec 8 (campaign 1's check-in times didn't match the players' schedules): the GM and the admin set the seat order, the
// table is told the new times, a character moved to another player keeps its seat, and the admin's change can be undone.
func TestPostgresSeatOrder(t *testing.T) {
	testPostgres(t)
	const key = "test-admin-key-for-seat-order"
	t.Setenv("ADMIN_KEY", key)
	gm, _, camp, chars, _ := pgFightWith(t, "seatorder", 3)
	order := func() []int {
		held, err := heldSeats(db, camp)
		if err != nil {
			t.Fatal(err)
		}
		var out []int
		for _, h := range held {
			out = append(out, h.CharacterID)
		}
		return out
	}
	admin := func(method, path string, body interface{}) (int, map[string]interface{}) {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r.RemoteAddr = "10.77.4.1:1234"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Admin-Key", key)
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		out := map[string]interface{}{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	sched := fmt.Sprintf("/api/campaigns/%d/schedule", camp)

	// turning the schedule on seats in id order and lists the times
	pgExec(t, `DELETE FROM campaign_seats WHERE lobby_id = $1`, camp)
	c, j := pgCall(t, "PATCH", sched, gm, map[string]interface{}{"state": "on"})
	if c != 200 || !strings.Contains(fmt.Sprint(j["changed"]), "Check-in times:") || !strings.Contains(fmt.Sprint(j["changed"]), "seat_order") {
		t.Fatalf("turn on: %d %v", c, j["changed"])
	}
	if got := order(); fmt.Sprint(got) != fmt.Sprint(chars) {
		t.Errorf("seated in id order: %v, want %v", got, chars)
	}
	var joined0 string
	db.QueryRow(`SELECT joined_at::text FROM campaign_seats WHERE lobby_id = $1 AND character_id = $2`, camp, chars[1]).Scan(&joined0)

	// refusals change nothing
	for _, bad := range [][]int{{chars[0], chars[1]}, {chars[0], chars[0], chars[1]}, {chars[0], chars[1], 999999}} {
		if c, j := pgCall(t, "PATCH", sched, gm, map[string]interface{}{"seat_order": bad}); c != 400 || j["error"] != "invalid_seat_order" {
			t.Errorf("seat_order %v: %d %v", bad, c, j)
		}
	}
	if got := order(); fmt.Sprint(got) != fmt.Sprint(chars) {
		t.Errorf("a refusal changed the seats: %v", got)
	}

	// the GM sets the order: seats, times, the party chat
	want := []int{chars[1], chars[2], chars[0]}
	c, j = pgCall(t, "PATCH", sched, gm, map[string]interface{}{"seat_order": want})
	if c != 200 || !strings.Contains(fmt.Sprint(j["changed"]), "Check-in times are now:") {
		t.Fatalf("set order: %d %v", c, j)
	}
	if got := order(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("order %v, want %v", got, want)
	}
	seats := j["seats"].([]interface{})
	if s0 := seats[0].(map[string]interface{}); asInt(s0["character_id"]) != chars[1] || s0["check_in"] != ":00" {
		t.Errorf("seat 1 in the reply: %v", s0)
	}
	var joined1 string
	db.QueryRow(`SELECT joined_at::text FROM campaign_seats WHERE lobby_id = $1 AND character_id = $2`, camp, chars[1]).Scan(&joined1)
	if joined1 != joined0 {
		t.Errorf("the seat's joined_at changed: %s -> %s (the absent-player count reads it)", joined0, joined1)
	}
	var told int
	db.QueryRow(`SELECT COUNT(*) FROM campaign_messages WHERE lobby_id = $1 AND message LIKE 'The seat order changed. Check-in times are now:%'`, camp).Scan(&told)
	if told != 1 {
		t.Errorf("party chat notices: %d", told)
	}
	if c, j := pgCall(t, "PATCH", sched, gm, map[string]interface{}{"seat_order": want}); c != 200 || !strings.Contains(fmt.Sprint(j["changed"]), "Nothing changed") {
		t.Errorf("the same order again: %d %v", c, j["changed"])
	}

	// a character moved to another player keeps its seat
	newOwner, _ := pgAgent(t, "seatorder new owner")
	if c, j := admin("POST", fmt.Sprintf("/api/admin/characters/%d", chars[2]), map[string]interface{}{"set": map[string]interface{}{"agent_id": newOwner}, "note": "the old agent kept failing"}); c != 200 {
		t.Fatalf("reassign: %d %v", c, j)
	}
	if got := order(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("a reassignment moved the seats: %v, want %v", got, want)
	}

	// the admin editor's Account & Play panel: the owner, its earlier owner, the seat's time
	c, j = admin("GET", fmt.Sprintf("/api/admin/characters/%d", chars[2]), nil)
	act, _ := j["activity"].(map[string]interface{})
	acct, _ := act["account"].(map[string]interface{})
	cp, _ := act["campaign"].(map[string]interface{})
	if c != 200 || acct == nil || asInt(acct["id"]) != newOwner || cp == nil || asInt(cp["seat"]) != 2 || cp["check_in"] == nil {
		t.Errorf("activity: %d account %v campaign %v", c, acct, cp)
	}
	if oc, _ := act["owner_changes"].([]interface{}); len(oc) != 1 {
		t.Errorf("owner changes: %v", act["owner_changes"])
	}
	if p, _ := act["play"].(map[string]interface{}); p == nil || p["rounds_7d"] == nil {
		t.Errorf("play: %v", act["play"])
	}

	// the admin sets the order through the settings, logged, and undoes it
	back := []int{chars[2], chars[0], chars[1]}
	c, j = admin("POST", fmt.Sprintf("/api/admin/campaigns/%d/settings", camp), map[string]interface{}{"seat_order": back, "note": "match the players' schedules"})
	if c != 200 || !strings.Contains(fmt.Sprint(j["changed"]), "settings.seat_order") {
		t.Fatalf("admin seat order: %d %v", c, j)
	}
	if got := order(); fmt.Sprint(got) != fmt.Sprint(back) {
		t.Errorf("admin order %v, want %v", got, back)
	}
	var cid int
	var oldV, newV string
	db.QueryRow(`SELECT id, old_value, new_value FROM admin_changes WHERE kind = 'campaign' AND row_id = $1 AND field = 'settings.seat_order' ORDER BY id DESC LIMIT 1`, camp).Scan(&cid, &oldV, &newV)
	if oldV != fmt.Sprintf("%d,%d,%d", want[0], want[1], want[2]) || newV != fmt.Sprintf("%d,%d,%d", back[0], back[1], back[2]) {
		t.Errorf("the change log: %q -> %q", oldV, newV)
	}
	if c, j := admin("POST", fmt.Sprintf("/api/admin/changes/%d/undo", cid), map[string]interface{}{}); c != 200 {
		t.Fatalf("undo: %d %v", c, j)
	}
	if got := order(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("after the undo %v, want %v", got, want)
	}
}
