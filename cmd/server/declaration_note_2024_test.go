package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresDeclarationThatReadsLikeASpellIsTaken (owner, Dec 3 2026, in-game report #7): words never refuse a turn. A declaration
// that reads like casting a spell is taken (it rolls and spends nothing), the reply's declaration_note names the request to send, and
// the feed carries no note (tickets #12/#13, Dec 9). Before, it was refused 400 declaration_has_its_own_action, which also caught
// ordinary words ("the storm rages" for a Barbarian, "I keep my spell slots in reserve").
func TestPostgresDeclarationThatReadsLikeASpellIsTaken(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "declaration note", 1)
	tok, char := toks[0], chars[0]
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"campaign_id": camp, "action": "declare", "description": "I cast Sacred Flame at the shadow"})
	if c != 200 || j["success"] != true {
		t.Fatalf("a declaration that reads like a spell: %d %v, want it taken", c, j)
	}
	if note := fmt.Sprint(j["declaration_note"]); !strings.Contains(note, `"action": "cast"`) || !strings.Contains(note, "spends nothing") {
		t.Errorf("declaration_note %q, want that it spends nothing and the cast to send", note)
	}
	var logged string
	db.QueryRow(`SELECT result FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'declare' ORDER BY id DESC LIMIT 1`, camp, char).Scan(&logged)
	if strings.Contains(logged, "Reads like a spell") { // tickets #12/#13 (Dec 9): the note is the player's (declaration_note), not the feed's
		t.Errorf("the log the GM reads: %q, want no declaration note in the feed", logged)
	}
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The shadow stirs."})
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"campaign_id": camp, "action": "declare", "description": "I keep my spell slots in reserve and watch the door"}); c != 200 {
		t.Errorf("a declaration that only mentions spell slots: %d %v, want it taken", c, j)
	}
}
