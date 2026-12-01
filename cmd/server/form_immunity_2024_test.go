package main

import (
	"fmt"
	"strings"
	"testing"
)

// I-ALDENQA-43: a monster's Polymorph at a creature immune to having its form altered rolls nothing and has no effect, as a character's
// does (formImmunity: Immutable Form by its name, or a trait in its words); at another creature the save is rolled.
func TestPostgresMonsterPolymorphRespectsFormImmunity(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, caster := earlyRulesFixture(t, "Test Shaper", []srdMonsterEntry{
		{Name: "Spellcasting", Text: "The test shaper casts one of the following spells, using Intelligence as the spellcasting ability (spell save DC 13): At Will: Polymorph."}})
	add := func(name string, traits []srdMonsterEntry) int {
		m := inventedMonster(name, "Construct", traits, nil)
		c, j := pgCall(t, "POST", "/api/gm/compendium/monsters", gm, map[string]interface{}{"source_note": "invented form fixture", "monsters": []srdMonster2024{m}})
		if c != 201 {
			t.Fatalf("import: %d %v", c, j)
		}
		key := fmt.Sprint(j["monsters"].([]interface{})[0].(map[string]interface{})["monster_key"])
		t.Cleanup(func() { db.Exec(`DELETE FROM custom_monsters WHERE key = $1`, key) })
		pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{{"name": name, "monster_key": key, "initiative": 1}}})
		return monsterIDsByKeyOrName(camp, name)[0]
	}
	golem := add("Test Glass Golem", []srdMonsterEntry{{Name: "Unchanging Shape", Text: "The test glass golem is immune to any spell or effect that would alter its form."}})
	plain := add("Test Clay Pot", nil)
	cast := func(target int) string {
		newMonsterTurn(camp) // each monster action here stands for a turn of its own
		_, r := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "A word of change.",
			"monster_action": map[string]interface{}{"monster": fmt.Sprintf("#%d", caster), "action": "Spellcasting", "use": "Polymorph", "target": fmt.Sprintf("#%d", target), "confirm_targeting": true}})
		return fmt.Sprint(r["monster_action_result"])
	}
	if line := cast(golem); !strings.Contains(line, "immune to Polymorph") || strings.Contains(line, "saving throw") {
		t.Errorf("at the form-immune golem: %s", line)
	}
	if line := cast(plain); !strings.Contains(line, "saving throw") {
		t.Errorf("at another creature: %s, want its save", line)
	}
}
