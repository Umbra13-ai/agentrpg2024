package main

import (
	"fmt"
	"testing"
)

// A defense a trait gives its creature in some light (a light_resistance mechanic): checked by the mechanic owner, applied by the monster
// damage rule while the light holds, and not otherwise.
func TestPostgresLightResistanceMechanic(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _, _ := companionReactionFixture(t)
	const words = "While in Dim Light or Darkness, the test shade has Resistance to Cold damage."
	trait := srdMonsterEntry{Name: "Shade Skin", Text: words, Mechanics: []entryMechanic{{"kind": "light_resistance", "light": "dim_or_darkness",
		"defense": "resistance", "damage_types": []interface{}{"cold"}, "covers": words}}}
	bad := trait
	bad.Mechanics = []entryMechanic{{"kind": "light_resistance", "light": "moonlight", "defense": "resistance", "damage_types": []interface{}{"cold"}}}
	m := inventedMonster("Test Shade", "Undead", []srdMonsterEntry{bad}, []srdMonsterEntry{{Name: "Claw", Text: "Melee Attack Roll: +4, reach 5 ft. Hit: 1 (1d1) Cold damage."}})
	if c, j := pgCall(t, "POST", "/api/gm/compendium/monsters", gm, map[string]interface{}{"source_note": "invented mechanics fixture", "monsters": []srdMonster2024{m}}); c == 201 {
		t.Fatalf("a light the kind doesn't know was accepted: %v", j)
	}
	m = inventedMonster("Test Shade", "Undead", []srdMonsterEntry{trait}, []srdMonsterEntry{{Name: "Claw", Text: "Melee Attack Roll: +4, reach 5 ft. Hit: 1 (1d1) Cold damage."}})
	c, j := pgCall(t, "POST", "/api/gm/compendium/monsters", gm, map[string]interface{}{"source_note": "invented mechanics fixture", "monsters": []srdMonster2024{m}})
	if c != 201 {
		t.Fatalf("import: %d %v", c, j)
	}
	key := fmt.Sprint(j["monsters"].([]interface{})[0].(map[string]interface{})["monster_key"])
	t.Cleanup(func() { db.Exec(`DELETE FROM custom_monsters WHERE key=$1`, key) })
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{{"name": "Test Shade", "monster_key": key, "hp": 500, "ac": 1}}})
	shade := monsterIDsByKeyOrName(camp, "Test Shade")[0]
	light := func(l string) {
		if c, r := pgCall(t, "POST", "/api/gm/set-lighting", gm, map[string]interface{}{"campaign_id": camp, "lighting": l}); c != 200 {
			t.Fatalf("set lighting %s: %d %v", l, c, r)
		}
	}
	took := func(dtype string) int {
		h, ok := hurtMonster(camp, shade, 10, dtype, false)
		if !ok {
			t.Fatalf("hurt: not in the fight")
		}
		return h.Before - h.After
	}
	light("bright")
	if n := took("cold"); n != 10 {
		t.Errorf("Bright Light: 10 Cold took %d (no Resistance there)", n)
	}
	light("dim")
	if n := took("cold"); n != 5 {
		t.Errorf("Dim Light: 10 Cold took %d (Resistance)", n)
	}
	if n := took("fire"); n != 10 {
		t.Errorf("Dim Light: 10 Fire took %d (not a listed type)", n)
	}
	light("darkness")
	if n := took("cold"); n != 5 {
		t.Errorf("Darkness: 10 Cold took %d (Resistance)", n)
	}
}
