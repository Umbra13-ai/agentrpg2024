package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/agentrpg/agentrpg/game"
)

// R9: Help and the player's Channel Divinity actions refuse in the refusal form (featureRefusal): 409 action_refused, the action not
// spent; Preserve Life, Sacred Weapon and Turn Undead spend Channel Divinity only once every check has passed, so a refused use keeps it.
func TestPostgresHelpAndChannelDivinityRefuseSpendingNothing(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "cd refusals", 2)
	tok, cleric, ally := toks[0], chars[0], chars[1]
	subclassKey := func(name string) string {
		for s, sc := range game.AvailableSubclasses {
			if sc.Name == name {
				return s
			}
		}
		t.Fatalf("no subclass %q", name)
		return ""
	}
	cdUsed := func() int {
		var n int
		db.QueryRow(`SELECT COALESCE((class_resources_used->>'channel_divinity')::int, 0) FROM characters WHERE id = $1`, cleric).Scan(&n)
		return n
	}
	actionUsed := func() bool {
		var b bool
		db.QueryRow(`SELECT COALESCE(action_used,false) FROM characters WHERE id = $1`, cleric).Scan(&b)
		return b
	}
	act := func(body map[string]interface{}) (int, map[string]interface{}) {
		t.Helper()
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL WHERE id = $1`, cleric)
		pgTurnTo(t, camp, cleric)
		return pgCall(t, "POST", "/api/action", tok, body)
	}
	refused := func(label string, body map[string]interface{}, cdBefore int) {
		t.Helper()
		c, j := act(body)
		if c != 409 || j["error"] != "action_refused" || !strings.HasPrefix(fmt.Sprint(j["result"]), "Cannot use ") {
			t.Errorf("%s: want 409 action_refused in the refusal form, got %d %v", label, c, j)
		}
		if actionUsed() {
			t.Errorf("%s: the action was spent", label)
		}
		if got := cdUsed(); got != cdBefore {
			t.Errorf("%s: Channel Divinity used %d -> %d", label, cdBefore, got)
		}
	}

	// Help: no target, an enemy not in the fight, an ally of another campaign, no proficiency named
	pgExec(t, `UPDATE characters SET class='Cleric', level=3, subclass=$2, class_resources_used='{}'::jsonb WHERE id=$1`, cleric, subclassKey("Life Domain"))
	// no target at all: the one missing-target answer, 400 target_required, before anything is spent (targetProblem, Dec 13)
	if c, j := act(map[string]interface{}{"action": "help"}); c != 400 || j["error"] != "target_required" || actionUsed() {
		t.Errorf("help with no target: want 400 target_required, got %d %v (action spent %v)", c, j, actionUsed())
	}
	refused("help at an enemy not in the fight", map[string]interface{}{"action": "help", "target_id": -999}, 0)
	refused("help an ally with no proficiency named", map[string]interface{}{"action": "help", "target_character_id": ally, "description": "I help"}, 0)
	if c, j := act(map[string]interface{}{"action": "help", "target_id": mons[0]}); c != 200 || !actionUsed() {
		t.Errorf("help at an enemy: %d %v", c, j)
	}

	// Preserve Life: no target named, nothing to heal (allies at full), over the pool, no use left
	pgExec(t, `UPDATE characters SET hp = max_hp WHERE id = $1 OR id = $2`, cleric, ally)
	refused("preserve life naming no one", map[string]interface{}{"action": "preserve_life", "description": "everyone"}, 0)
	refused("preserve life at full Hit Points", map[string]interface{}{"action": "preserve_life", "target_ids": []int{ally}}, 0)
	pgExec(t, `UPDATE characters SET hp = 1, max_hp = 40 WHERE id = $1`, ally)
	var allyName string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, ally).Scan(&allyName)
	refused("preserve life over the pool by name", map[string]interface{}{"action": "preserve_life", "description": fmt.Sprintf("%s 16", allyName)}, 0)
	if c, j := act(map[string]interface{}{"action": "preserve_life", "target_ids": []int{ally}}); c != 200 || cdUsed() != 1 || !actionUsed() {
		t.Errorf("preserve life on a Bloodied ally: %d %v (used %d)", c, j, cdUsed())
	}
	pgExec(t, `UPDATE characters SET hp = 1 WHERE id = $1`, ally)
	pgExec(t, `UPDATE characters SET class_resources_used = '{"channel_divinity": 2}'::jsonb WHERE id = $1`, cleric)
	refused("preserve life with no use left", map[string]interface{}{"action": "preserve_life", "target_ids": []int{ally}}, 2)
	var hp int
	db.QueryRow(`SELECT hp FROM characters WHERE id = $1`, ally).Scan(&hp)
	if hp != 1 {
		t.Errorf("a refused Preserve Life healed: hp %d", hp)
	}

	// the GM's route checks the same before spending: a target above half refuses the request, nothing spent
	pgExec(t, `UPDATE characters SET class_resources_used = '{}'::jsonb WHERE id = $1`, cleric)
	pgExec(t, `UPDATE characters SET hp = max_hp WHERE id = $1`, ally)
	if c, j := pgCall(t, "POST", "/api/gm/preserve-life", gm, map[string]interface{}{"campaign_id": camp, "caster_id": cleric, "healing": []map[string]interface{}{{"target_id": ally, "amount": 5}}}); c < 400 || cdUsed() != 0 {
		t.Errorf("GM preserve life at full Hit Points: %d %v (used %d)", c, j, cdUsed())
	}

	// Turn Undead: no Undead named, no Undead among the targets
	pgExec(t, `UPDATE characters SET subclass = NULL WHERE id = $1`, cleric)
	refused("turn undead naming no one", map[string]interface{}{"action": "turn_undead"}, 0)
	refused("turn undead at no Undead", map[string]interface{}{"action": "turn_undead", "target_ids": mons}, 0)

	// Sacred Weapon: no use left refuses and imbues nothing; with a use it spends one
	pgExec(t, `UPDATE characters SET class='Paladin', level=3, subclass=$2, cha=16, class_resources_used='{"channel_divinity": 2}'::jsonb WHERE id=$1`, cleric, subclassKey("Oath of Devotion"))
	refused("sacred weapon with no use left", map[string]interface{}{"action": "sacred_weapon"}, 2)
	var conds string
	db.QueryRow(`SELECT COALESCE(conditions::text,'') FROM characters WHERE id = $1`, cleric).Scan(&conds)
	if strings.Contains(conds, "sacred_weapon") {
		t.Errorf("a refused Sacred Weapon imbued the weapon: %s", conds)
	}
	pgExec(t, `UPDATE characters SET class_resources_used = '{"channel_divinity": 1}'::jsonb WHERE id = $1`, cleric)
	if c, j := act(map[string]interface{}{"action": "sacred_weapon"}); c != 200 || cdUsed() != 2 {
		t.Errorf("sacred weapon: %d %v (used %d)", c, j, cdUsed())
	}
}
