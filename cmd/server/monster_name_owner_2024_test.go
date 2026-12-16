package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestPostgresAmbiguousMonsterNameIsRefused: a name that two living monsters match at the best rank ("goblin-warrior", the kind of
// both) is refused with the list (409 ambiguous_monster), and nothing is rolled; an exact name one monster has still acts. The owner's
// decision, Dec 3 2026 (#13). Before, the first of them in the ranking acted.
func TestPostgresAmbiguousMonsterNameIsRefused(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "ambiguous name", 1)
	char := chars[0]
	c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "A goblin lunges.",
		"monster_action": map[string]interface{}{"monster": "goblin-warrior", "action": "Scimitar", "target": fmt.Sprint(char)}})
	if c != 409 || j["error"] != "ambiguous_monster" {
		t.Fatalf("the kind two goblins share: %d %v, want 409 ambiguous_monster", c, j)
	}
	if m, _ := j["matches"].([]interface{}); len(m) != 2 {
		t.Errorf("matches: %v, want both goblins", j["matches"])
	}
	if c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The rider lunges.",
		"monster_action": map[string]interface{}{"monster": "Rider Target", "action": "Scimitar", "target": fmt.Sprint(char)}}); c == 409 && j["error"] == "ambiguous_monster" {
		t.Errorf("an exact name was refused as ambiguous: %v", j)
	}
}

// TestNoOtherMonsterNameGuess: the routes that take a monster name from the GM refuse an ambiguous one (ambiguousMonsterName).
func TestNoOtherMonsterNameGuess(t *testing.T) {
	for f, need := range map[string]string{"gm_narration.go": "ambiguousMonsterName(campaignID, req.MonsterAction.Monster)",
		"gm_reactions.go": "refuseAmbiguousMonster("} {
		b, _ := os.ReadFile(f)
		if !strings.Contains(string(b), need) {
			t.Errorf("%s no longer refuses an ambiguous monster name (%s): #13", f, need)
		}
	}
	b, _ := os.ReadFile("gm_reactions.go")
	if n := strings.Count(string(b), "refuseAmbiguousMonster("); n < 2 {
		t.Errorf("gm_reactions.go refuses an ambiguous name on %d route(s): the Opportunity Attack and Retaliation both take one", n)
	}
}
