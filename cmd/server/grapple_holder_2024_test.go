package main

import (
	"fmt"
	"strings"
	"testing"
)

// I-ALDENQA-41: a creature a stat block's own failed save grappled is held by that monster: its "one creature Grappled by" entry runs
// against it, and the GM's release-grapple ends it (grappledBy reads the record's source id).
func TestPostgresOwnSaveGrappleIsHeld(t *testing.T) {
	testPostgres(t)
	gm, _, camp, hero, blight := earlyRulesFixture(t, "Test Root Blight", []srdMonsterEntry{
		{Name: "Clutching Root", Text: "Strength Saving Throw: DC 30, one Large or smaller creature the test root blight can see within 15 feet. Failure: The target has the Grappled condition (escape DC 16)."},
		{Name: "Chew", Text: "Dexterity Saving Throw: DC 5, one creature Grappled by the test root blight. Failure: 9 (2d8) Piercing damage. Success: Half damage."}})
	narrate := func(action string) (int, string) {
		newMonsterTurn(camp) // each monster action here stands for a turn of its own
		c, r := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The roots close.",
			"monster_action": map[string]interface{}{"monster": fmt.Sprintf("#%d", blight), "action": action, "target": fmt.Sprint(hero), "confirm_targeting": true}})
		return c, fmt.Sprint(r["monster_action_result"])
	}
	if c, line := narrate("Chew"); c != 409 || !strings.Contains(line, "isn't Grappled") {
		t.Fatalf("before any grapple: %d %s, want refused", c, line)
	}
	if c, line := narrate("Clutching Root"); c != 200 || !strings.Contains(line, "Grappled") {
		t.Fatalf("the root: %d %s", c, line)
	}
	if c, line := narrate("Chew"); c != 200 || strings.Contains(line, "isn't Grappled") {
		t.Errorf("against the creature its own root grappled: %d %s, want it to run", c, line)
	}
	if c, j := pgCall(t, "POST", "/api/gm/release-grapple", gm, map[string]interface{}{"campaign_id": camp, "grappler_id": blight, "target_id": hero}); c != 200 {
		t.Errorf("release-grapple: %d %v", c, j)
	}
	if len(recordsOf(camp, hero, "grappled")) != 0 {
		t.Errorf("the grapple is still on after its release")
	}
}
