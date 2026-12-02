package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresLastingAreaIsTheGMsOpenItem (I-ALDENQA-39): a monster's Cloudkill rolls its first saves and then lasts. The area that harms a creature
// entering it or ending its turn there is listed for the GM (GET /api/gm/open-items) and the cast says so; a spell that is over when cast is not listed.
func TestPostgresLastingAreaIsTheGMsOpenItem(t *testing.T) {
	testPostgres(t)
	gm, _, camp, hero, _ := earlyRulesFixture(t, "Test Lasting Area Host", nil)
	pgExec(t, `UPDATE characters SET hp=1000,max_hp=1000 WHERE id=$1`, hero)
	caster := inventedMonster("Test Cloud Slaad", "Aberration", nil, []srdMonsterEntry{{Name: "Spellcasting",
		Text: "The slaad casts one of the following spells, using Charisma as the spellcasting ability (spell save DC 15): At Will: cloudkill, fireball"}})
	c, j := pgCall(t, "POST", "/api/gm/compendium/monsters", gm, map[string]interface{}{"campaign_id": camp, "source_note": "invented lasting area fixture", "monsters": []srdMonster2024{caster}})
	if c != 201 {
		t.Fatalf("import: %d %v", c, j)
	}
	key := fmt.Sprint(j["monsters"].([]interface{})[0].(map[string]interface{})["monster_key"])
	t.Cleanup(func() { db.Exec(`DELETE FROM custom_monsters WHERE key = $1`, key) })
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", cp+"/combat/add", gm, map[string]interface{}{"combatants": []map[string]interface{}{{"name": "Test Cloud Slaad", "monster_key": key, "initiative": 30}}})
	cast := func(spell string) string {
		t.Helper()
		newMonsterTurn(camp) // each monster action here stands for a turn of its own
		_, r := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "x",
			"monster_action": map[string]interface{}{"monster": "Test Cloud Slaad", "action": "Spellcasting", "use": spell, "target": fmt.Sprint(hero)}})
		return fmt.Sprint(r["monster_action_result"], r["message"], r["error"])
	}
	items := func() string {
		t.Helper()
		_, j := pgCall(t, "GET", fmt.Sprintf("/api/gm/open-items?campaign_id=%d", camp), gm, nil)
		return fmt.Sprint(j["open_items"])
	}
	if res := cast("Fireball"); !strings.Contains(res, "Fireball") || strings.Contains(items(), "Fireball") {
		t.Errorf("Fireball is over when cast and is not listed: %s / %s", res, items())
	}
	res := cast("Cloudkill")
	if !strings.Contains(res, "Constitution") {
		t.Fatalf("Cloudkill rolled no first save: %s", res)
	}
	if !strings.Contains(res, "Cloudkill lasts") {
		t.Errorf("the cast doesn't say the area lasts: %s", res)
	}
	if got := items(); !strings.Contains(got, "Cloudkill (Test Cloud Slaad") {
		t.Errorf("Cloudkill is not the GM's open item: %s", got)
	}
}

// TestEveryLastingAreaSpellHasAnOwner: an SRD spell with a save whose area stays and harms a creature that enters it or ends its turn there is
// either the GM's open item (gmLastingSpells) or run by its own owner, so a new one can't roll once and fall silent (I-ALDENQA-39).
func TestEveryLastingAreaSpellHasAnOwner(t *testing.T) {
	ownOwner := map[string]string{
		"spirit-guardians": "spiritGuardiansTurnEnd",
		"fear":             "a condition given once at the cast, ended by its own save (conditionSpells)",
		"symbol":           "a glyph set off once, not an area a creature stands in",
		"dream":            "a nightmare sent once to a sleeping creature, not an area",
		"magic-jar":        "a possession, not an area",
	}
	raw, err := os.ReadFile("data/srd521_spells.json") // the spells' source (the server loads them into the database)
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]interface{}
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) < 300 {
		t.Fatalf("the SRD spells: %d read, %v", len(rows), err)
	}
	again := regexp.MustCompile(`(?i)(enters (the|that|a|its) |starts its turn|ends its turn)`)
	for _, sp := range rows {
		slug := fmt.Sprint(sp["slug"])
		if fmt.Sprint(sp["saving_throw"]) == "" || strings.EqualFold(fmt.Sprint(sp["duration"]), "Instantaneous") || !again.MatchString(fmt.Sprint(sp["description"])) {
			continue
		}
		if _, ok := gmLastingSpells[slug]; ok {
			continue
		}
		if _, ok := ownOwner[slug]; ok {
			continue
		}
		t.Errorf("%s harms again when a creature enters or stays in it, but no one runs it: add it to gmLastingSpells (gm_handover_2024.go) or name its owner", slug)
	}
}
