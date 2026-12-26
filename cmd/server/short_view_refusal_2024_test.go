package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresRefusedTurnIsWholeInTheShortView (ticket #49): why the character's own turn was refused at resolution is the server's word
// to its player, so the short view gives it whole; the player's own words are still cut.
func TestPostgresRefusedTurnIsWholeInTheShortView(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	_, gm, ann, ben, annTok, _, base := scheduledPair(t, fmt.Sprintf("Pg Refused Whole %d", testStamp()), "")
	pgAimCleric(t, ann)
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "cast", "spell_slug": "cure-wounds", "target_id": ben, "description": "I heal Ben"}); c != 202 {
		t.Fatalf("submit: %d %v", c, j)
	}
	pgExec(t, `UPDATE characters SET is_dead = true, hp = 0 WHERE id = $1`, ben) // dead by the time it resolves
	pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann})
	_, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&character_id=%d", ann), annTok, nil)
	line := ""
	for _, e := range j["scene"].(map[string]interface{})["since_your_last_action"].([]interface{}) {
		if m := e.(map[string]interface{}); strings.Contains(fmt.Sprint(m["line"]), "refused at resolution") {
			line = fmt.Sprint(m["line"])
			if m["full_text"] != nil {
				t.Errorf("a whole line points at a fuller one: %v", m)
			}
		}
	}
	if !strings.Contains(line, "bring back the dead") || !strings.Contains(line, "Nothing was spent.") {
		t.Errorf("the refusal in the short view is cut: %q", line)
	}
}
