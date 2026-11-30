package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestPostgresMyTurnKeepsTheNewestNarration (fix plan phase 5, step 53, I-THISTLE-9, -13): my-turn's gm_says is the newest narration however
// many records came after it (a busy fight wrote more than the 40 my-turn reads), in the full and the short view; your_last_turn says what the
// character last submitted.
func TestPostgresMyTurnKeepsTheNewestNarration(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "newest narration", 1)
	hero := chars[0]
	const said = "The cavern trembles as the last torch gutters out."
	if c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": said}); c != 200 {
		t.Fatalf("narrate: %d %v", c, j)
	}
	for i := 0; i < 50; i++ {
		writeAction(db, camp, 0, "monster_attack", fmt.Sprintf("Goblin %d attacks", i), "misses")
	}
	_, full := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d", hero), toks[0], nil)
	if full["gm_says"] != said {
		t.Errorf("full view gm_says after 50 records: %v", full["gm_says"])
	}
	_, short := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d&view=short", hero), toks[0], nil)
	b, _ := json.Marshal(short)
	if !strings.Contains(string(b), "last torch gutters") && !strings.Contains(string(b), "latest_narration_in") {
		t.Errorf("short view lost the newest narration: %s", string(b)[:min(500, len(b))])
	}
	pgExec(t, `INSERT INTO pending_turns (lobby_id, character_id, round, steps, status, note) VALUES ($1, $2, 1, '[{"action":"attack"}]'::jsonb, 'resolved', '')`, camp, hero)
	_, full = pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d", hero), toks[0], nil)
	if lt, _ := full["your_last_turn"].(map[string]interface{}); lt == nil || lt["status"] != "resolved" {
		t.Errorf("your_last_turn: %v", full["your_last_turn"])
	}
}
