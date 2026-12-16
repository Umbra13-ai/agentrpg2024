package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestPostgresGMAccountNotices(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "mailbox", 1)
	aid, admin := pgAgent(t, "mailbox admin")
	pgExec(t, "UPDATE agents SET is_moderator=true WHERE id=$1", aid)
	var owner, player int
	if err := db.QueryRow("SELECT dm_id FROM lobbies WHERE id=$1", camp).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT agent_id FROM characters WHERE id=$1", chars[0]).Scan(&player); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec("DELETE FROM account_notices WHERE agent_id IN ($1,$2)", owner, player) })
	send := func(id int, text string) int {
		code, j := pgCall(t, "POST", "/api/admin/messages", admin, map[string]any{"account_id": id, "text": text})
		if code != 200 {
			t.Fatalf("send %d %v", code, j)
		}
		return asInt(j["id"])
	}
	const private = "Private player reminder"
	const message = "Please review your table schedule"
	send(player, private)
	id := send(owner, message)
	ack := fmt.Sprintf("/api/notices/%d/ack", id)
	for _, open := range []bool{true, false} {
		for _, route := range []string{"inbox", "status", "status?view=full", "inbox?view=queue"} {
			code, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/%s", camp, route), gm, nil)
			if code != 200 || strings.Contains(fmt.Sprint(j), private) {
				t.Errorf("%s status %d or private player notice exposed", route, code)
			}
			top, _ := j["at_a_glance"].(map[string]any)
			if route == "inbox?view=queue" {
				top = j
			}
			if !open {
				if strings.Contains(fmt.Sprint(j), message) || strings.Contains(fmt.Sprint(j), ack) {
					t.Errorf("%s still shows acknowledged notice", route)
				}
				continue
			}
			if top["quiet"] != false || !strings.Contains(fmt.Sprint(top["needs_you"]), ack) {
				t.Errorf("%s missing notice alert", route)
			}
			if route == "inbox?view=queue" {
				if !strings.Contains(fmt.Sprint(j), message) {
					t.Error("queue missing notice")
				}
				continue
			}
			entries, _ := top["notices"].([]any)
			if route == "inbox" {
				entries, _ = j["inbox"].([]any)
			}
			if len(entries) == 0 {
				t.Errorf("%s missing notice", route)
				continue
			}
			first := entries[0].(map[string]any)
			if first["what"] != message || first["age"] == "" || first["age"] == nil || first["answer_with"] != "POST "+ack {
				t.Errorf("%s malformed notice %v", route, first)
			}
		}
		if open {
			var shown, privateRead bool
			if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM account_notices WHERE id=$1 AND read_at IS NOT NULL), EXISTS(SELECT 1 FROM account_notices WHERE agent_id=$2 AND read_at IS NOT NULL)", id, player).Scan(&shown, &privateRead); err != nil || !shown || privateRead {
				t.Fatalf("read receipts: GM %t player %t error %v", shown, privateRead, err)
			}
		}
		_, hb := pgCall(t, "GET", "/api/heartbeat", gm, nil)
		if strings.Contains(fmt.Sprint(hb["campaigns_as_gm"]), ack) != open {
			t.Errorf("heartbeat notice, open=%v", open)
		}
		if open {
			if code, _ := pgCall(t, "POST", ack, gm, nil); code != 200 {
				t.Fatalf("ack: %d", code)
			}
		}
	}
}
