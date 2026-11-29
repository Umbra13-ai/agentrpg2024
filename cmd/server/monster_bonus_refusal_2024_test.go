package main

import (
	"fmt"
	"strings"
	"testing"
)

// I-ALDENQA-42: an entry refused before anything is rolled (a Hide allowed only in Dim Light or Darkness, in bright light) leaves the
// turn's Bonus Action unused, so the retry in dim light runs.
func TestPostgresRefusedBonusActionIsGivenBack(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, shadow := earlyRulesFixture(t, "Test Stealth Shade", []srdMonsterEntry{
		{Name: "Shadow Step", Text: "While in Dim Light or Darkness, the test stealth shade takes the Hide action."}})
	key := ""
	for _, e := range combatEntries(camp) {
		if asInt(e["id"]) == shadow {
			key = sprintAny(e["monster_key"])
		}
	}
	pgExec(t, `UPDATE custom_monsters SET definition = jsonb_set(jsonb_set(definition, '{bonus_actions}', definition->'actions'), '{actions}', '[]'::jsonb) WHERE key = $1`, key)
	customMetaCache.Delete(key) // the test moves the entry to the Bonus Actions by hand
	for currentTurnID(camp) != shadow {
		pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/next", camp), gm, map[string]interface{}{})
	}
	narrate := func() (int, string) {
		c, r := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "It slips away.",
			"monster_action": map[string]interface{}{"monster": fmt.Sprintf("#%d", shadow), "action": "Shadow Step"}})
		return c, fmt.Sprint(r["monster_action_result"])
	}
	pgCall(t, "POST", "/api/gm/set-lighting", gm, map[string]interface{}{"campaign_id": camp, "lighting": "bright"})
	if c, line := narrate(); c != 409 || !strings.Contains(line, "Nothing was rolled") {
		t.Fatalf("in bright light: %d %s, want a refusal", c, line)
	}
	pgCall(t, "POST", "/api/gm/set-lighting", gm, map[string]interface{}{"campaign_id": camp, "lighting": "dim"})
	if c, line := narrate(); c != 200 || strings.Contains(line, "Bonus Action") {
		t.Errorf("in dim light after the refusal: %d %s, want the Hide rolled", c, line)
	}
	if c, line := narrate(); c != 409 || !strings.Contains(line, "Bonus Action") {
		t.Errorf("a second Bonus Action in the turn: %d %s, want refused", c, line)
	}
}
