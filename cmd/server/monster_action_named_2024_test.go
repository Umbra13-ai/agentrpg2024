package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresMonsterActionNamesItsMonsterAndTarget (I-ALDENQA-INV-1): a monster_action that names no monster is refused before anything is
// rolled (a blank name matched every monster, so some monster of the fight acted and spent its turn); an attack whose one target is sent as
// target_ids hits that target (it was rolled against no one and applied nothing); an attack sent several target_ids is refused.
func TestPostgresMonsterActionNamesItsMonsterAndTarget(t *testing.T) {
	testPostgres(t)
	gm, _, camp, hero, _ := earlyRulesFixture(t, "Test Named Biter", []srdMonsterEntry{
		{Name: "Bite", Text: "Melee Attack Roll: +60, reach 5 ft. Hit: 5 (1d6 + 2) Piercing damage."},
	})
	if got := monsterIDsByKeyOrName(camp, ""); len(got) != 0 {
		t.Errorf("a blank monster name matched %v", got)
	}
	hp := func() (n int) {
		db.QueryRow(`SELECT hp FROM characters WHERE id=$1`, hero).Scan(&n)
		return
	}
	narrate := func(ma map[string]interface{}) (int, map[string]interface{}) {
		t.Helper()
		newMonsterTurn(camp) // each monster action here stands for a turn of its own
		return pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "x", "monster_action": ma})
	}
	before := hp()
	if c, r := narrate(map[string]interface{}{"action": "Bite", "target": fmt.Sprint(hero)}); c != 400 || r["narration_recorded"] != false || hp() != before {
		t.Errorf("an action with no monster: %d %v (hp %d -> %d)", c, r, before, hp())
	}
	c, r := narrate(map[string]interface{}{"monster": "Test Named Biter", "action": "Bite", "target_ids": []int{hero}})
	atk, _ := r["monster_attack"].(map[string]interface{})
	// resolved against the hero (a natural 1 still misses, so the HP is not the check)
	if c != 200 || atk == nil || atk["applied"] != true || !strings.HasPrefix(fmt.Sprint(atk["target"]), "Early Rules Hero") {
		t.Errorf("an attack on target_ids [hero]: %d %v (hp %d -> %d)", c, r, before, hp())
	}
	before = hp()
	if c, r := narrate(map[string]interface{}{"monster": "Test Named Biter", "action": "Bite", "target_ids": []int{hero, hero + 1}}); c != 400 || hp() != before {
		t.Errorf("an attack on two target_ids: %d %v", c, r)
	}
}
