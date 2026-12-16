package main

import (
	"fmt"
	"strings"
	"testing"
)

const optionalKnightHit = "Melee Attack Roll: +6, reach 5 ft. Hit: 8 (1d8 + 4) Slashing damage. Once on each of its turns, the test knight can also cause the blade to gleam with holy light. If it does so, the target has the Blinded condition until the start of the test knight's next turn."

// TestOptionalHitRider: a rider the creature may choose is not in a plain hit; use naming it puts it in the hit, and the rest of a hit is untouched.
func TestOptionalHitRider(t *testing.T) {
	plain, taken := withOptionalRider(optionalKnightHit, "")
	if taken || strings.Contains(plain, "Blinded") || strings.Contains(plain, "gleam") || !strings.Contains(plain, "8 (1d8 + 4) Slashing damage") {
		t.Errorf("a plain hit: %q (taken %v)", plain, taken)
	}
	if e, ok := parseHitRider(plain); ok && len(e.Conditions) > 0 {
		t.Errorf("a plain hit gives conditions: %+v", e)
	}
	for _, use := range []string{"gleam", "optional", "also", "Holy blade gleam"} {
		text, taken := withOptionalRider(optionalKnightHit, use)
		e, ok := parseHitRider(text)
		if !taken || !ok || len(e.Conditions) == 0 || !strings.Contains(strings.ToLower(strings.Join(e.Conditions, " ")), "blinded") {
			t.Errorf("use %q: taken %v, rider %+v, text %q", use, taken, e, text)
		}
	}
	if text, taken := withOptionalRider(optionalKnightHit, "something else"); taken || strings.Contains(text, "Blinded") {
		t.Errorf("an unrelated use took it: %q", text)
	}
	other := "Melee Attack Roll: +4. Hit: 5 (1d6 + 2) Piercing damage, and the target has the Prone condition."
	if text, taken := withOptionalRider(other, "gleam"); taken || text != other {
		t.Errorf("a hit with no optional rider changed: %q", text)
	}
}

// TestPostgresOptionalHitRiderOnTheRoute: a plain hit gives no optional rider; use naming it blinds the target, once a turn: a second hit
// that names it is refused before anything is rolled, a Multiattack's later attacks go without it, and the creature's next turn gives it back.
func TestPostgresOptionalHitRiderOnTheRoute(t *testing.T) {
	testPostgres(t)
	gm, _, camp, hero, _ := earlyRulesFixture(t, "Test Gleam Knave", nil)
	knight := inventedMonster("Test Gleam Knight", "Humanoid", nil, []srdMonsterEntry{
		{Name: "Gleam Blade", Text: strings.Replace(optionalKnightHit, "+6", "+60", 1)},
		{Name: "Multiattack", Text: "The test knight makes two Gleam Blade attacks."},
	})
	c, j := pgCall(t, "POST", "/api/gm/compendium/monsters", gm, map[string]interface{}{"campaign_id": camp, "source_note": "invented optional rider fixture", "monsters": []srdMonster2024{knight}})
	if c != 201 {
		t.Fatalf("import: %d %v", c, j)
	}
	key := fmt.Sprint(j["monsters"].([]interface{})[0].(map[string]interface{})["monster_key"])
	t.Cleanup(func() { db.Exec(`DELETE FROM custom_monsters WHERE key = $1`, key) })
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{{"name": "Test Gleam Knight", "monster_key": key, "initiative": 30}}})
	mid := monsterIDsByKeyOrName(camp, "Test Gleam Knight")[0]
	act := func(action, use string) (int, string) {
		ma := map[string]interface{}{"monster": "Test Gleam Knight", "action": action, "target": fmt.Sprint(hero), "confirm_targeting": true}
		if use != "" {
			ma["use"] = use
		}
		newMonsterTurn(camp) // each monster action here stands for a turn of its own
		code, r := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "x", "monster_action": ma})
		return code, fmt.Sprint(r["monster_action_result"], r["message"], r["error"])
	}
	blind := func() bool { return hasCondition(hero, "blinded") }
	// a natural 1 misses even at +60: a gleam that missed leaves the turn's use for the next attack (the use is spent by a hit)
	gleam := func() (int, string) {
		code, res := act("Gleam Blade", "gleam")
		for try := 0; try < 8 && code == 200 && strings.Contains(res, "MISS"); try++ {
			if optionalRiderUsed(camp, mid) {
				t.Errorf("a missed gleam spent the turn's use: %s", res)
			}
			code, res = act("Gleam Blade", "gleam")
		}
		return code, res
	}
	if code, res := act("Gleam Blade", ""); code != 200 || blind() {
		t.Fatalf("a plain hit: %d, blinded %v: %s", code, blind(), res)
	}
	if code, res := gleam(); code != 200 || !blind() {
		t.Fatalf("the hit that gleams: %d, blinded %v: %s", code, blind(), res)
	}
	removeConditionsWhere(camp, hero, func(conditionRecord) bool { return true })
	if code, res := act("Gleam Blade", "gleam"); code != 409 || !strings.Contains(res, "already used this turn") || blind() {
		t.Errorf("a second gleam in the turn: %d, blinded %v: %s", code, blind(), res)
	}
	resetMonsterTurnUses(camp, mid)
	if code, res := gleam(); code != 200 || !blind() {
		t.Errorf("after its turn began: %d, blinded %v: %s", code, blind(), res)
	}

	// an attack that can only miss (but on a natural 20): the gleam it asked for is not spent, and the next attack of the turn may take it
	removeConditionsWhere(camp, hero, func(conditionRecord) bool { return true })
	fumbler := inventedMonster("Test Gleam Fumbler", "Humanoid", nil, []srdMonsterEntry{{Name: "Gleam Blade", Text: strings.Replace(optionalKnightHit, "+6", "-60", 1)}})
	if c, j := pgCall(t, "POST", "/api/gm/compendium/monsters", gm, map[string]interface{}{"campaign_id": camp, "source_note": "invented optional rider fixture", "monsters": []srdMonster2024{fumbler}}); c != 201 {
		t.Fatalf("import the fumbler: %d %v", c, j)
	} else {
		fkey := fmt.Sprint(j["monsters"].([]interface{})[0].(map[string]interface{})["monster_key"])
		t.Cleanup(func() { db.Exec(`DELETE FROM custom_monsters WHERE key = $1`, fkey) })
		pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{{"name": "Test Gleam Fumbler", "monster_key": fkey, "initiative": 29}}})
	}
	mid = monsterIDsByKeyOrName(camp, "Test Gleam Fumbler")[0]
	missed := false
	for try := 0; try < 8 && !missed; try++ {
		ma := map[string]interface{}{"monster": "Test Gleam Fumbler", "action": "Gleam Blade", "target": fmt.Sprint(hero), "confirm_targeting": true, "use": "gleam"}
		newMonsterTurn(camp) // each monster action here stands for a turn of its own
		code, r := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "x", "monster_action": ma})
		res := fmt.Sprint(r["monster_action_result"], r["message"], r["error"])
		if code != 200 {
			t.Fatalf("a gleam at -60: %d %s", code, res)
		}
		if strings.Contains(res, "MISS") {
			missed = true
			if optionalRiderUsed(camp, mid) || blind() {
				t.Errorf("a missed gleam spent the turn's use (used %v, blinded %v): %s", optionalRiderUsed(camp, mid), blind(), res)
			}
		} else {
			removeConditionsWhere(camp, hero, func(conditionRecord) bool { return true })
			resetMonsterTurnUses(camp, mid)
		}
	}
	if !missed {
		t.Errorf("a -60 attack hit 8 times")
	}
}

// TestOptionalEffectsAreListedForTheGM: the GM's stat block lists the optional effect with its attack, what it gives and the request that takes it.
func TestOptionalEffectsAreListedForTheGM(t *testing.T) {
	meta := &monsterMeta{Actions: []srdMonsterEntry{{Name: "Gleam Blade", Text: optionalKnightHit}, {Name: "Plain Claw", Text: "Melee Attack Roll: +4. Hit: 5 (1d6 + 2) Piercing damage."}}}
	got := optionalEffectsView(meta)
	if len(got) != 1 || got[0]["action"] != "Gleam Blade" || got[0]["once_a_turn"] != true ||
		!strings.Contains(fmt.Sprint(got[0]["gives"]), "Blinded") || !strings.Contains(fmt.Sprint(got[0]["how"]), `"use"`) {
		t.Errorf("the GM's list: %+v", got)
	}
	if optionalEffectsView(nil) != nil {
		t.Errorf("a creature with no stat block lists none")
	}
}

// TestMultiattackGivesTheOptionalRiderOnce (code review N4): two attacks of a Multiattack that both took the optional rider: the first keeps
// it, the second is made without it, its text holding no part of it (the rider was written into its text, so it can't be read out again).
func TestMultiattackGivesTheOptionalRiderOnce(t *testing.T) {
	taken, ok := withOptionalRider(optionalKnightHit, "gleam")
	plain, _ := withOptionalRider(optionalKnightHit, "")
	if !ok {
		t.Fatal("the rider was not taken")
	}
	chosen := []monsterActionRow{
		{Name: "Longsword", Desc: taken, PlainDesc: plain, OptionalTaken: true},
		{Name: "Longsword", Desc: taken, PlainDesc: plain, OptionalTaken: true},
	}
	if why, ok := settleOptionalRiders(nil, 0, 0, false, chosen, "gleam"); !ok {
		t.Fatalf("settled: %s", why)
	}
	if !chosen[0].OptionalTaken || !strings.Contains(chosen[0].Desc, "Blinded") {
		t.Errorf("the first attack lost the rider: %+v", chosen[0])
	}
	if chosen[1].OptionalTaken || strings.Contains(chosen[1].Desc, "Blinded") {
		t.Errorf("the second attack keeps the rider: taken %v, text %q", chosen[1].OptionalTaken, chosen[1].Desc)
	}
}
