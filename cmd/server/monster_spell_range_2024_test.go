package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestPostgresMonsterSpellRangeOnTheMap: a monster's spell aimed at a creature beyond the spell's range on the battle map is refused
// (nothing rolled or stored), as a character's cast and a monster's attack are; within range it is cast. Hold Person: range 60 feet
// (SRD 5.2.1). Before Dec 3 (#32) only a character's cast was checked.
func TestPostgresMonsterSpellRangeOnTheMap(t *testing.T) {
	testPostgres(t)
	gm, _, camp, char, _, _ := companionReactionFixture(t)
	m := compendiumFixture()
	m.Name, m.Type = "Range Spell Caster", "Aberration"
	m.Actions = []srdMonsterEntry{{Name: "Spellcasting", Text: "The caster casts one of the following spells, using Intelligence as the spellcasting ability (spell save DC 99, +60 to hit with spell attacks): At Will: Hold Person."}}
	st, j := pgCall(t, "POST", "/api/gm/compendium/monsters", gm, map[string]interface{}{"source_note": "invented spell range fixture", "monsters": []srdMonster2024{m}})
	if st != 201 {
		t.Fatalf("import: %d %v", st, j)
	}
	key := j["monsters"].([]interface{})[0].(map[string]interface{})["monster_key"].(string)
	t.Cleanup(func() { db.Exec(`DELETE FROM custom_monsters WHERE key=$1`, key) })
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", cp+"/combat/add", gm, map[string]interface{}{"combatants": []map[string]interface{}{{"name": "Range Caster", "monster_key": key, "hp": 1000, "ac": 1, "initiative": -100}}})
	caster := monsterIDsByKeyOrName(camp, "Range Caster")[0]
	place := func(altitude int) {
		t.Helper()
		_, state := pgCall(t, "GET", cp+"/battle-map", gm, nil)
		req := map[string]interface{}{"map": encounterMap{Grid: []string{"...."}, Tokens: []mapToken{
			{ID: caster, Name: "caster", Position: mapSquare{0, 0}, Size: 1}, {ID: char, Name: "target", Position: mapSquare{1, 0}, Size: 1, Altitude: altitude}}},
			"forced_movement": true}
		if rev, ok := state["revision"].(string); ok {
			req["confirmation"] = rev
		}
		if c, r := pgCall(t, "PUT", cp+"/battle-map", gm, req); c != 200 {
			t.Fatalf("put map: %d %v", c, r)
		}
	}
	paralyzed := func() bool { return hasCondition(char, "paralyzed") }
	cast := func() string {
		newMonsterTurn(camp)
		_, r := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "x",
			"monster_action": map[string]interface{}{"monster": "Range Caster", "action": "Spellcasting", "use": "Hold Person", "target_ids": []int{char}}})
		return fmt.Sprint(r)
	}
	place(200)
	if r := cast(); paralyzed() || !strings.Contains(r, "beyond its 60 ft range") {
		t.Errorf("Hold Person at a target 200 ft away: paralyzed %v, reply %s", paralyzed(), r)
	}
	place(30)
	if r := cast(); !paralyzed() {
		t.Errorf("Hold Person at a target within 60 ft (DC 99) did not land: %s", r)
	}
}

// TestNoOtherSpellRange: the range of a cast at creatures is spellRangeMissOf's, for a character's cast and a monster's.
func TestNoOtherSpellRange(t *testing.T) {
	b, _ := os.ReadFile("monster_effects_2024.go")
	if !strings.Contains(string(b), "monsterSpellRangeProblem(") {
		t.Error("a monster's spell is not range-checked (monsterSpellRangeProblem, map_rules.go)")
	}
	b, _ = os.ReadFile("map_rules.go")
	if strings.Count(string(b), "tokenDistanceFeet(a, b); d > limit") != 1 {
		t.Error("map_rules.go measures a spell's range in more than one place: spellRangeMissOf is the rule")
	}
}
