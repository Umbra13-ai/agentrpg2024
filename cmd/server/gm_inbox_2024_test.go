package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresGMInbox (S-COR-1): every player action waiting on the GM is in one list (a queued fight turn, an action the GM rules on, a
// player's answer to an ask), each leaves when its own record says it was resolved, and only the campaign's GM reads it.
func TestPostgresGMInbox(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "inbox", 1)
	inbox := fmt.Sprintf("/api/gm/inbox?campaign_id=%d", camp)
	kinds := func() map[string]int {
		c, j := pgCall(t, "GET", inbox, gm, nil)
		if c != 200 {
			t.Fatalf("inbox %d %v", c, j)
		}
		out := map[string]int{}
		items, _ := j["inbox"].([]interface{})
		for _, it := range items {
			m := it.(map[string]interface{})
			out[fmt.Sprint(m["kind"])]++
			if m["answer_with"] == "" || m["who"] == "" {
				t.Errorf("an entry without who or answer_with: %v", m)
			}
		}
		return out
	}
	if c, _ := pgCall(t, "GET", inbox, toks[0], nil); c == 200 {
		t.Error("a player read the GM's inbox")
	}
	_, other := pgAgent(t, "inbox other gm")
	if c, _ := pgCall(t, "GET", inbox, other, nil); c == 200 {
		t.Error("another GM read the inbox")
	}

	// a queued fight turn, and its leaving once it is withdrawn
	pgExec(t, `INSERT INTO pending_turns (lobby_id, character_id, round, steps, fallbacks) VALUES ($1, $2, 1, '[{"action":"dodge"}]', '[]')`, camp, chars[0])
	if k := kinds(); k["queued_turn"] != 1 {
		t.Errorf("a queued turn: %v", k)
	}
	pgExec(t, `UPDATE pending_turns SET status = 'withdrawn' WHERE lobby_id = $1`, camp)
	if k := kinds(); k["queued_turn"] != 0 {
		t.Errorf("a withdrawn turn stays: %v", k)
	}

	// an action the GM rules on, answered by the GM's next narration
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	if c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "declare", "description": "I pry the idol from the altar."}); c != 200 && c != 202 {
		t.Fatalf("declare: %d %v", c, j)
	}
	if k := kinds(); k["gm_ruling"] != 1 {
		t.Errorf("an action to rule on: %v", k)
	}
	c, j := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?view=full&campaign_id=%d", camp), gm, nil)
	if _, ok := j["inbox"]; c != 200 || !ok {
		t.Errorf("GM status has no inbox: %d", c)
	}
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The idol comes free with a grinding sound."})
	if k := kinds(); k["gm_ruling"] != 0 {
		t.Errorf("a ruled action stays after the narration: %v", k)
	}

	// a player's answer to the GM's ask, gone when the GM clears it
	asks := fmt.Sprintf("/api/campaigns/%d/asks", camp)
	pgCall(t, "POST", asks, gm, map[string]interface{}{"character_id": chars[0], "need": "Which door do you take?"})
	pgCall(t, "POST", "/api/campaigns/messages", toks[0], map[string]interface{}{"campaign_id": camp, "message": "The left door."})
	if k := kinds(); k["player_reply"] != 1 {
		t.Errorf("an answered ask: %v", k)
	}
	pgCall(t, "DELETE", asks, gm, map[string]interface{}{"character_id": chars[0]})
	if k := kinds(); k["player_reply"] != 0 {
		t.Errorf("a cleared ask stays: %v", k)
	}
}

// TestPostgresGMInboxMissesNothing (code review of f7e4dc1): a player's declaration after a narration and 210 other records is still in the
// inbox (N6: it read 200 records and filtered them afterwards); a fight turn paused for the GM (needs_gm) is answered by the stand-in or by
// ending the turn, never by the resolve walk that stops at it again (N5).
func TestPostgresGMInboxMissesNothing(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "inbox misses nothing", 1)
	inbox := func() []map[string]interface{} {
		c, j := pgCall(t, "GET", fmt.Sprintf("/api/gm/inbox?campaign_id=%d", camp), gm, nil)
		if c != 200 {
			t.Fatalf("inbox %d %v", c, j)
		}
		var out []map[string]interface{}
		items, _ := j["inbox"].([]interface{})
		for _, it := range items {
			out = append(out, it.(map[string]interface{}))
		}
		return out
	}

	// N5: a paused turn's answer
	pgExec(t, `INSERT INTO pending_turns (lobby_id, character_id, round, steps, fallbacks, status) VALUES ($1, $2, 1, '[{"action":"dodge"}]', '[]', 'needs_gm')`, camp, chars[0])
	for _, e := range inbox() {
		if e["kind"] == "queued_turn" {
			if a := fmt.Sprint(e["answer_with"]); !strings.Contains(a, "/combat/stand-in") || !strings.Contains(a, "/combat/next") || strings.Contains(a, "/combat/resolve") {
				t.Errorf("a paused turn's answer: %q", a)
			}
		}
	}
	pgExec(t, `UPDATE pending_turns SET status = 'withdrawn' WHERE lobby_id = $1`, camp)

	// N6: a narration, 210 records of play, then a declaration
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The hall is quiet."})
	for i := 0; i < 210; i++ {
		if err := writeAction(db, camp, 0, "monster_attack", fmt.Sprintf("swing %d", i), "MISS"); err != nil { // the fight goes on: records that are no player's
			t.Fatal(err)
		}
	}
	if c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "declare", "description": "I search the altar for a hidden catch."}); c != 200 && c != 202 {
		t.Fatalf("declare: %d %v", c, j)
	}
	rulings := 0
	for _, e := range inbox() {
		if e["kind"] == "gm_ruling" {
			rulings++
		}
	}
	if rulings != 1 {
		t.Errorf("the declaration after 210 other records: %d rulings in the inbox, want 1", rulings)
	}
}

// Smaller wakes, step 1 (settled Dec 6 2026): the inbox's at_a_glance carries the scene's newest narration, the cursors (the newest action
// and chat ids, as the feed and the chat have them), low rations, and quiet, so a GM wake is one read.
func TestPostgresGMInboxAtAGlance(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "glance", 1)
	pgExec(t, `UPDATE combat_state SET active = false WHERE lobby_id = $1`, camp)
	if c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The road bends north.\nRain follows."}); c != 200 {
		t.Fatalf("narrate %d %v", c, j)
	}
	pgCall(t, "POST", "/api/campaigns/messages", toks[0], map[string]interface{}{"campaign_id": camp, "message": "ooc: back in five"})
	pgExec(t, `UPDATE characters SET inventory = '[{"name":"Rations","quantity":1}]'::jsonb WHERE id = $1`, chars[0])
	c, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", camp), gm, nil)
	if c != 200 {
		t.Fatalf("inbox %d %v", c, j)
	}
	g, _ := j["at_a_glance"].(map[string]interface{})
	scene, _ := g["scene"].(map[string]interface{})
	if fmt.Sprint(scene["newest_narration"]) != "The road bends north." {
		t.Errorf("the scene line: %v", scene)
	}
	var actionID, chatID int
	db.QueryRow(`SELECT COALESCE(MAX(id),0) FROM actions WHERE lobby_id = $1`, camp).Scan(&actionID)
	db.QueryRow(`SELECT COALESCE(MAX(id),0) FROM campaign_messages WHERE lobby_id = $1`, camp).Scan(&chatID)
	cur, _ := g["cursors"].(map[string]interface{})
	if asInt(cur["newest_action_id"]) != actionID || actionID == 0 || asInt(cur["newest_chat_id"]) != chatID {
		t.Errorf("the cursors %v, want action %d and chat %d", cur, actionID, chatID)
	}
	// low food is an advisory in its own block: never the GM's work, so it doesn't hold quiet false (Bracken, Dec 15 2026)
	if !strings.Contains(fmt.Sprint(j["advisories"]), "Rations low") || strings.Contains(fmt.Sprint(g["open_items"]), "Rations low") {
		t.Errorf("one ration left: advisories %v, open_items %v; want it in advisories only", j["advisories"], g["open_items"])
	}
	if g["quiet"] != true {
		t.Errorf("only an advisory waits, yet quiet is %v", g["quiet"])
	}
}
