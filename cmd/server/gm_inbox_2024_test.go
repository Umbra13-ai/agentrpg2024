package main

import (
	"fmt"
	"testing"
)

// TestPostgresGMInbox (S-ALDEN-1): every player action waiting on the GM is in one list (a queued fight turn, an action the GM rules on, a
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
	c, j := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?campaign_id=%d", camp), gm, nil)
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
