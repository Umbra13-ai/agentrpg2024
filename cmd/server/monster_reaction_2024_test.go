package main

import (
	"fmt"
	"strings"
	"testing"
)

// R7, R23: a monster's Reaction is the Reaction owner's (monster_reaction_2024.go). An Opportunity Attack is refused while an effect bars
// it (addled, staggering) or the monster can't take Reactions; a Reaction used stays used until the start of the monster's own turn, not
// the next round; Haste's extra attack is had only on the monster's own turn, never on an Opportunity Attack, and a preview doesn't take it.
func TestPostgresMonsterReactionAndHasteHaveOneOwner(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, mons := pgFightWith(t, "monster reaction", 1)
	hero, mon := chars[0], mons[0]
	pgExec(t, `UPDATE characters SET hp = 900, max_hp = 900, ac = 1 WHERE id = $1`, hero)
	hp := func() int {
		var n int
		db.QueryRow(`SELECT hp FROM characters WHERE id = $1`, hero).Scan(&n)
		return n
	}
	oa := func() (int, string) {
		c, j := pgCall(t, "POST", "/api/gm/opportunity-attack", gm, map[string]interface{}{"campaign_id": camp, "attacker_is_monster": true,
			"monster_name": "Rider Target", "target_id": hero})
		return c, fmt.Sprint(j)
	}
	for _, kind := range opportunityBarringEffects {
		addCombatEffect(camp, mon, hero, kind)
		was := hp()
		if c, res := oa(); c != 409 || hp() != was || strings.Contains(res, " vs AC ") {
			t.Errorf("an Opportunity Attack under %q: %d, HP %d -> %d: %s", kind, c, was, hp(), res)
		}
		pgExec(t, `DELETE FROM combat_effects WHERE lobby_id = $1 AND target_id = $2`, camp, mon)
	}
	applyCondition(camp, mon, "no_reactions", "test", 1, "", 0)
	if c, res := oa(); c != 409 || !strings.Contains(res, "can't take Reactions") {
		t.Errorf("an Opportunity Attack while it can't take Reactions: %d %s", c, res)
	}
	removeConditionsWhere(camp, mon, func(r conditionRecord) bool { return r.Condition == "no_reactions" })

	// Haste: an Opportunity Attack (not the monster's turn) is one attack
	pgExec(t, `UPDATE characters SET concentrating_on = 'Haste', con = 30 WHERE id = $1`, hero) // Haste lasts while its caster concentrates (the hits never break it)
	addSpellEffect(camp, mon, hero, "Haste", "hasted", "", 10, "", 0)
	if c, res := oa(); c != 200 || strings.Count(res, " vs AC ") != 1 {
		t.Fatalf("a Hasted monster's Opportunity Attack: %d (%d attacks): %s", c, strings.Count(res, " vs AC "), res)
	}
	// the Reaction is used; the round moving on doesn't give it back
	if c, res := oa(); c != 409 {
		t.Errorf("a second Opportunity Attack the same round: %d %s", c, res)
	}
	pgExec(t, `UPDATE combat_state SET round_number = round_number + 1 WHERE lobby_id = $1 AND active = true`, camp)
	if c, res := oa(); c != 409 {
		t.Errorf("an Opportunity Attack in the next round, before the monster's turn: %d %s", c, res)
	}
	// the monster's own turn begins: the Reaction is back, and its attack has Haste's extra one, once (a preview doesn't take it)
	entries := combatEntries(camp)
	for i, e := range entries {
		if asInt(e["id"]) == mon {
			pgExec(t, `UPDATE combat_state SET current_turn_index = $1 WHERE lobby_id = $2 AND active = true`, (i+len(entries)-1)%len(entries), camp)
		}
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/next", camp), gm, map[string]interface{}{}); c != 200 || currentTurnID(camp) != mon {
		t.Fatalf("to the monster's turn: %d %v (turn %d)", c, j, currentTurnID(camp))
	}
	if monsterReactionSpent(camp, mon) {
		t.Error("the Reaction is still used at the start of the monster's turn")
	}
	attack := func(apply bool) int {
		newMonsterTurn(camp) // each monster action here stands for a turn of its own
		_, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "x",
			"monster_action": map[string]interface{}{"monster": "Rider Target", "action": "Scimitar", "target": fmt.Sprint(hero), "apply_damage": apply}})
		return strings.Count(fmt.Sprint(j["monster_action_result"]), " vs AC ")
	}
	if n := attack(false); n != 2 {
		t.Errorf("a preview on its turn: %d attacks", n)
	}
	if n := attack(true); n != 2 {
		t.Errorf("its attack on its turn, Hasted: %d attacks (a preview took Haste's?)", n)
	}
	if n := attack(true); n != 1 {
		t.Errorf("a second attack on its turn: %d attacks (Haste's had once)", n)
	}
}
