package main

import (
	"fmt"
	"strings"
	"testing"
)

// One Action a turn (owner, Nov 30): a Multiattack is that one Action, sent whole or as its attacks one by one, until no reading of it has room;
// another entry of the Actions takes the Action whole; a preview spends nothing, a refusal gives it back, the GM may allow more, and the
// monster's next turn gives it back.
func TestPostgresMonsterActionOnceATurn(t *testing.T) {
	testPostgres(t)
	gm, _, camp, hero, _ := earlyRulesFixture(t, "Test Action Knave", nil)
	keepsActionLedger.Store(camp, true)
	t.Cleanup(func() { keepsActionLedger.Delete(camp) })
	brute := inventedMonster("Test One Action", "Monstrosity", nil, []srdMonsterEntry{
		{Name: "Multiattack", Text: "The brute makes two Claw attacks and one Bite attack."},
		{Name: "Claw", Text: "Melee Attack Roll: +0, reach 5 ft. Hit: 1 Slashing damage."},
		{Name: "Bite", Text: "Melee Attack Roll: +0, reach 5 ft. Hit: 1 Piercing damage."},
		{Name: "Roar", Text: "Wisdom Saving Throw: DC 1, one creature within 30 feet. Failure: The target has the Frightened condition until the end of its next turn."},
	})
	c, j := pgCall(t, "POST", "/api/gm/compendium/monsters", gm, map[string]interface{}{"campaign_id": camp, "source_note": "invented action fixture", "monsters": []srdMonster2024{brute}})
	if c != 201 {
		t.Fatalf("import: %d %v", c, j)
	}
	key := fmt.Sprint(j["monsters"].([]interface{})[0].(map[string]interface{})["monster_key"])
	t.Cleanup(func() { db.Exec(`DELETE FROM custom_monsters WHERE key = $1`, key) })
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{{"name": "Test One Action", "monster_key": key, "initiative": 30}}})
	mid := monsterIDsByKeyOrName(camp, "Test One Action")[0]
	act := func(action string, extra map[string]interface{}) (int, string) {
		ma := map[string]interface{}{"monster": "Test One Action", "action": action, "target": fmt.Sprint(hero), "confirm_targeting": true}
		for k, v := range extra {
			ma[k] = v
		}
		code, r := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "x", "monster_action": ma})
		return code, fmt.Sprint(r["monster_action_result"], r["message"], r["error"])
	}
	state := func() (int, string) {
		var used int
		var parts string
		db.QueryRow(`SELECT action_used, multi_parts FROM combat_monster_state WHERE lobby_id = $1 AND monster_id = $2`, camp, mid).Scan(&used, &parts)
		return used, parts
	}
	turn := func() {
		db.Exec(`UPDATE characters SET hp = max_hp WHERE id = $1`, hero)
		resetMonsterTurnUses(camp, mid)
	}
	must := func(what string, code int, res string, want int, wantUsed int, wantParts string) {
		t.Helper()
		used, parts := state()
		if code != want || used != wantUsed || parts != wantParts {
			t.Errorf("%s: %d %s (used %d, parts %q; want %d, %d, %q)", what, code, res, used, parts, want, wantUsed, wantParts)
		}
	}
	// the Multiattack one attack at a time: two Claws and a Bite in any order, then no more
	code, res := act("Claw", nil)
	must("first Claw", code, res, 200, 1, "claw")
	code, res = act("Bite", nil)
	must("the Bite", code, res, 200, 1, "claw|bite")
	code, res = act("Claw", nil)
	must("second Claw", code, res, 200, 1, "claw|bite|claw")
	code, res = act("Claw", nil)
	must("a third Claw", code, res, 409, 1, "claw|bite|claw")
	if !strings.Contains(res, "no room") {
		t.Errorf("the third Claw's refusal: %s", res)
	}
	code, res = act("Roar", nil)
	must("Roar after the Multiattack", code, res, 409, 1, "claw|bite|claw")
	if !strings.Contains(res, "already taken its Action") {
		t.Errorf("Roar's refusal: %s", res)
	}
	// the Multiattack whole is the Action: no attack after it
	turn()
	code, res = act("Multiattack", nil)
	must("the Multiattack whole", code, res, 200, 1, "")
	code, res = act("Bite", nil)
	must("a Bite after the whole Multiattack", code, res, 409, 1, "")
	// another entry takes the Action whole
	turn()
	code, res = act("Roar", nil)
	must("Roar", code, res, 200, 1, "")
	code, res = act("Claw", nil)
	must("a Claw after Roar", code, res, 409, 1, "")
	// a preview reads it and spends nothing; a refusal before the roll gives it back
	turn()
	code, res = act("Claw", map[string]interface{}{"apply_damage": false})
	must("a preview", code, res, 200, 0, "")
	if h, why := takeMonsterTurnUse(camp, "Test One Action", "Claw", true); why != "" {
		t.Errorf("a Claw: %s", why)
	} else if h.release(camp); true {
		if used, parts := state(); used != 0 || parts != "" {
			t.Errorf("a released Claw kept the Action: used %d, parts %q", used, parts)
		}
	}
	// the GM says its stat block gives it two Actions
	if code, j := pgCall(t, "POST", "/api/gm/monster-features", gm, map[string]interface{}{"campaign_id": camp, "combatant_id": mid, "actions": 2}); code != 200 {
		t.Fatalf("actions: %d %v", code, j)
	}
	code, res = act("Roar", nil)
	must("Roar of two", code, res, 200, 1, "")
	code, res = act("Multiattack", nil)
	must("the Multiattack as the second Action", code, res, 200, 2, "")
	code, res = act("Roar", nil)
	must("a third Action", code, res, 409, 2, "")
	if code, _ := pgCall(t, "POST", "/api/gm/monster-features", gm, map[string]interface{}{"campaign_id": camp, "combatant_id": mid, "actions": 9}); code != 400 {
		t.Errorf("actions 9: %d", code)
	}
	if code, j := pgCall(t, "GET", fmt.Sprintf("/api/gm/monster-features?campaign_id=%d&combatant_id=%d", camp, mid), gm, nil); code != 200 || !strings.Contains(fmt.Sprint(j), "allowed_per_turn:2") {
		_, meta, ok := monsterCombatant(camp, mid)
		t.Errorf("the GM's view: %d %v (%v %v %v)", code, j, ok, meta != nil, monsterFeaturesInfo(camp, mid))
	}
}
