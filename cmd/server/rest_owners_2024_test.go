package main

import (
	"fmt"
	"testing"
)

// TestPostgresRestsAsTheRulesSay (fix plan phase 5, step 50, code review R36, R37): a Long Rest restores a reduced ability score; a Short Rest
// that refuses its recover_slots changes nothing (no hour passed, no Hit Point Die spent).
func TestPostgresRestsAsTheRulesSay(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "rests rules", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	hero := chars[0]
	pgExec(t, `UPDATE characters SET class = 'wizard', level = 5, str = 14, hp = max_hp, hit_dice_spent = 0, spell_slots_used = '{}'::jsonb,
		class_resources_used = '{}'::jsonb WHERE id = $1`, hero)

	// R37: no expended slot to recover: refused before anything changes
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/short-rest", hero), gm, map[string]interface{}{"hit_dice": 1, "recover_slots": []int{1}})
	var spentDice int
	db.QueryRow(`SELECT COALESCE(hit_dice_spent, 0) FROM characters WHERE id = $1`, hero).Scan(&spentDice)
	if c != 409 || j["error"] != "slot_recovery_refused" || spentDice != 0 {
		t.Errorf("a Short Rest with a refused recover_slots: %d %v, Hit Point Dice spent %d (want 409, none spent)", c, j, spentDice)
	}

	// R36: a reduced Strength comes back with a Long Rest
	if _, err := reduceAbility(camp, hero, "str", 3, "test shadow"); err != nil {
		t.Fatal(err)
	}
	var str int
	db.QueryRow(`SELECT str FROM characters WHERE id = $1`, hero).Scan(&str)
	if str != 11 {
		t.Fatalf("the reduction: Strength %d (want 11)", str)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", hero), gm, map[string]interface{}{}); c != 200 {
		t.Fatalf("Long Rest: %d %v", c, j)
	}
	db.QueryRow(`SELECT str FROM characters WHERE id = $1`, hero).Scan(&str)
	if str != 14 {
		t.Errorf("after a Long Rest Strength is %d (want 14, the reduction restored)", str)
	}
	_ = toks
}
