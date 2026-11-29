package main

import (
	"fmt"
	"strings"
	"testing"
)

// I-ALDENQA-40: a saving throw written as prose is read in the 2024 layout by the save owner (invented sentences).
func TestProseSaveForm(t *testing.T) {
	flash := "When the test glimmer dies, light flashes out from it in a 10-foot radius. Any creature in that area must succeed on a DC 10 Constitution saving throw or be Blinded until the end of its next turn."
	e, ok := parseSaveEffect(flash)
	if !ok || e.Ability != "con" || e.DC != 10 || e.Emanation != 10 || len(e.Damage) != 0 {
		t.Fatalf("the succeed-or form: %v %+v", ok, e)
	}
	if !strings.Contains(proseSaveForm(flash), "Failure: The target has the Blinded condition until the end of its next turn.") || !strings.HasPrefix(proseSaveForm(flash), "When the test glimmer dies") {
		t.Errorf("rewritten: %q", proseSaveForm(flash))
	}
	burn := "When the test ember dies, light flashes out from it in a 10-foot radius. Any creature in that area must make a DC 11 Constitution saving throw. On a failed save, the creature takes 7 (2d6) Radiant damage and is Blinded until the end of its next turn. On a successful save, the creature takes half as much damage."
	e, ok = parseSaveEffect(burn)
	if !ok || e.DC != 11 || e.Emanation != 10 || len(e.Damage) != 1 || e.Damage[0].Type != "radiant" || !e.HalfOnSuccess {
		t.Fatalf("the make-a-save form: %v %+v", ok, e)
	}
	if got := proseSaveForm(burn); !strings.Contains(got, "Failure: 7 (2d6) Radiant damage, and the target has the Blinded condition until the end of its next turn. Success: Half damage.") {
		t.Errorf("rewritten: %q", got)
	}
	if got := "Constitution Saving Throw: DC 12, one creature. Failure: The target has the Poisoned condition."; proseSaveForm(got) != got {
		t.Errorf("the 2024 layout was rewritten")
	}
	for _, s := range []string{"The test glimmer sheds bright light in a 10-foot radius.", "A creature can use its action to make a DC 12 Strength check to escape."} {
		if proseSaveForm(s) != s {
			t.Errorf("not a save, rewritten: %q", s)
		}
	}
}

// I-ALDENQA-40: a death trait whose save is prose rolls it at the death for every creature in its radius on the battle map.
func TestPostgresProseSaveAtDeath(t *testing.T) {
	testPostgres(t)
	gm, _, camp, hero, glimmer := earlyRulesFixture(t, "Test Glimmer", nil)
	key := ""
	for _, e := range combatEntries(camp) {
		if asInt(e["id"]) == glimmer {
			key = sprintAny(e["monster_key"])
		}
	}
	trait := `[{"name": "Death Flash", "text": "When the test glimmer dies, light flashes out from it in a 10-foot radius. Any creature in that area must succeed on a DC 40 Constitution saving throw or be Blinded until the end of its next turn."}]`
	pgExec(t, `UPDATE custom_monsters SET definition = jsonb_set(definition, '{traits}', $2::jsonb), stats = jsonb_set(stats, '{traits}', $2::jsonb) WHERE key = $1`, key, trait)
	customMetaCache.Delete(key) // the test gives the fixture its trait by hand
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	_, state := pgCall(t, "GET", cp+"/battle-map", gm, nil)
	req := map[string]interface{}{"map": encounterMap{Grid: []string{"........"}, Tokens: []mapToken{
		{ID: glimmer, Name: "glimmer", Position: mapSquare{0, 0}, Size: 1}, {ID: hero, Name: "hero", Position: mapSquare{1, 0}, Size: 1}}}, "forced_movement": true}
	if rev, ok := state["revision"].(string); ok {
		req["confirmation"] = rev
	}
	if c, r := pgCall(t, "PUT", cp+"/battle-map", gm, req); c != 200 {
		t.Fatalf("put map: %d %v", c, r)
	}
	c, r := pgCall(t, "POST", "/api/gm/adjust-monster", gm, map[string]interface{}{"campaign_id": camp, "target": fmt.Sprintf("#%d", glimmer), "hp": 0})
	if c != 200 {
		t.Fatalf("kill: %d %v", c, r)
	}
	if s := fmt.Sprint(r); strings.Contains(s, "Nothing was rolled") || !strings.Contains(s, "Constitution saving throw") {
		t.Errorf("the death reply: %s", s)
	}
	if len(recordsOf(camp, hero, "blinded")) == 0 {
		t.Errorf("the hero within 10 feet failed a DC 40 save and is not Blinded")
	}
}
