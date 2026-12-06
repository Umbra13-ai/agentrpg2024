package main

import (
	"fmt"
	"strings"
	"testing"
)

// SRD-GL-BreakingObjects-T1, -3 (SRD 5.2.1 Rules Glossary, Breaking Objects: the Object Armor Class table): the substance sets the AC.
func TestObjectArmorClassTable(t *testing.T) {
	want := map[string]int{"cloth": 11, "paper": 11, "rope": 11, "crystal": 13, "glass": 13, "ice": 13, "wood": 15, "stone": 17,
		"iron": 19, "steel": 19, "mithral": 21, "adamantine": 23}
	if len(objectAC) != len(want) {
		t.Errorf("objectAC has %d substances, the table %d", len(objectAC), len(want))
	}
	for k, v := range want {
		if objectAC[k] != v {
			t.Errorf("%s: AC %d, want %d", k, objectAC[k], v)
		}
	}
}

// SRD-GL-BreakingObjects-T2, -5 (the Object Hit Points table): fragile and resilient dice by size, Tiny to Large.
func TestObjectHitPointsTable(t *testing.T) {
	want := map[string][2]string{"tiny": {"1d4", "2d4"}, "small": {"1d6", "3d6"}, "medium": {"1d8", "4d8"}, "large": {"1d10", "5d10"}}
	if len(objectHPDice) != len(want) {
		t.Errorf("objectHPDice has %d sizes, the table %d", len(objectHPDice), len(want))
	}
	for k, v := range want {
		if objectHPDice[k] != v {
			t.Errorf("%s: %v, want %v", k, objectHPDice[k], v)
		}
	}
}

// SRD-GL-BreakingObjects-1, -3, -4, -5, -8, -12 and SRD-GL-DamageThreshold-1 to -4: the GM makes an object (a stone one has AC 17 and
// Hit Points rolled on its size's dice); damage hurts it; Poison and Psychic don't; damage below its threshold does nothing and damage
// at or above it all lands (9 against 10: none; 11: all 11); at 0 Hit Points it is destroyed and can't be attacked again.
func TestPostgresBreakingObjects(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "objects", 1)
	path := fmt.Sprintf("/api/campaigns/%d/gm/object", camp)
	c, j := pgCall(t, "POST", path, gm, map[string]interface{}{"name": "stone pillar", "substance": "stone", "size": "large", "resilient": true})
	if c != 200 {
		t.Fatalf("making an object: %d %v", c, j)
	}
	id := int(j["object_id"].(float64))
	if ac := int(j["ac"].(float64)); ac != 17 {
		t.Errorf("a stone object: AC %d, want 17", ac)
	}
	if hp := int(j["hp"].(float64)); hp < 5 || hp > 50 {
		t.Errorf("a large resilient object: %d Hit Points, outside 5d10", hp)
	}
	_, j = pgCall(t, "POST", path, gm, map[string]interface{}{"name": "odd thing", "substance": "unobtainium", "size": "tiny"})
	if ac := int(j["ac"].(float64)); ac != 15 {
		t.Errorf("an unknown substance: AC %d, want the default 15", ac)
	}
	if hp := int(j["hp"].(float64)); hp < 1 || hp > 4 {
		t.Errorf("a tiny fragile object: %d Hit Points, outside 1d4", hp)
	}

	_, j = pgCall(t, "POST", path, gm, map[string]interface{}{"name": "iron door", "substance": "iron", "hp": 30, "threshold": 10})
	door := int(j["object_id"].(float64))
	hpOf := func(id int) int {
		hp := -1
		db.QueryRow(`SELECT hp FROM campaign_objects WHERE id = $1`, id).Scan(&hp)
		return hp
	}
	for _, s := range []struct {
		dmg    int
		dtype  string
		hpWant int
		says   string
	}{
		{9, "bludgeoning", 30, "threshold"},
		{20, "poison", 30, "immune"},
		{20, "psychic", 30, "immune"},
		{11, "bludgeoning", 19, "takes 11"},
		{25, "fire", 0, "destroyed"},
	} {
		_, j = pgCall(t, "POST", path, gm, map[string]interface{}{"object_id": door, "damage": s.dmg, "damage_type": s.dtype})
		if hpOf(door) != s.hpWant || !strings.Contains(fmt.Sprint(j["result"]), s.says) {
			t.Errorf("%d %s damage to the door: hp %d (want %d), %v", s.dmg, s.dtype, hpOf(door), s.hpWant, j["result"])
		}
	}

	// a character's attack on the object, then on the destroyed one
	tok, hero := toks[0], chars[0]
	pgTurnTo(t, camp, hero)
	pgExec(t, `UPDATE campaign_objects SET hp = 1, ac = 1 WHERE id = $1`, id)
	_, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "object_id": id})
	r := fmt.Sprint(j["result"])
	if !strings.Contains(r, "stone pillar") || (strings.Contains(r, "HIT") && hpOf(id) != 0) {
		t.Errorf("an attack on the object: %v (hp %d)", j, hpOf(id))
	}
	pgExec(t, `UPDATE campaign_objects SET hp = 0 WHERE id = $1`, id)
	if got := resolveAttackOnObject(camp, id, attackOutcome{Weapon: "Club", Total: 30, Damage: 4}); !strings.Contains(got, "already destroyed") {
		t.Errorf("an attack on a destroyed object: %s", got)
	}
}
