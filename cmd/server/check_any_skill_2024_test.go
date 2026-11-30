package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresSearchWithAnySkill (I-ALDEN-6): a Search naming a skill outside its table (Investigation) rolls that skill through the
// whole request path; a word that is no skill is refused in the refusal form, nothing spent.
func TestPostgresSearchWithAnySkill(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "anyskill", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "search", "skill": "investigation", "description": "I examine the open pillowcase without lifting it."})
	if c != 200 || !strings.Contains(strings.ToLower(fmt.Sprint(j)), "investigation") {
		t.Errorf("a Search with Investigation: %d %v", c, j)
	}
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The room is quiet."}) // a new exploration beat
	c, j = pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "search", "skill": "juggling", "description": "I look around."})
	if c != 409 || !strings.Contains(fmt.Sprint(j), "isn't a skill") {
		t.Errorf("a word that is no skill: %d %v", c, j)
	}
}
