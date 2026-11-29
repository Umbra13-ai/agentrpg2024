package main

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/agentrpg/agentrpg/game"
)

// pgArm gives a test character weapons to carry and puts them in its hands through the hand writer.
func pgArm(t *testing.T, charID int, carried, main, off string) {
	t.Helper()
	pgExec(t, `UPDATE characters SET inventory = COALESCE(inventory,'[]'::jsonb) || $1::jsonb WHERE id = $2`, carried, charID)
	offSQL := "NULL"
	if off != "" {
		offSQL = "'" + off + "'"
	}
	changeHands(charID, `UPDATE characters SET equipped_main_hand = '`+main+`', equipped_off_hand = `+offSQL+` WHERE id = $1`, charID)
}

// Code review R10: Reckless Attack's Advantage is the attack rule's (an attackSources row), for every attack roll that uses Strength
// until the start of the Barbarian's next turn: the declaring attack, Extra Attack, the off-hand attack, a thrown Strength weapon,
// both Opportunity Attack routes and Cleave. An attack that uses Dexterity has none, a declaration after the turn's first attack
// roll is refused, and the marker ends at the start of the next turn.
func TestPostgresRecklessAttackOnEveryStrengthAttack(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "reckless", 2)
	tok, barb, other, target, second := toks[0], chars[0], chars[1], mons[0], mons[1]
	pgExec(t, `UPDATE characters SET class = 'barbarian', subclass = NULL, level = 5, str = 18, dex = 10, weapon_masteries = '["greataxe"]' WHERE id = $1`, barb)
	pgArm(t, barb, `[{"name":"Handaxe","quantity":4},{"name":"Greataxe","quantity":1},{"name":"Dagger","quantity":1}]`, "Handaxe", "Handaxe")
	pgTurnTo(t, camp, barb)
	act := func(body map[string]interface{}) string {
		t.Helper()
		c, j := pgCall(t, "POST", "/api/action", tok, body)
		if c != 200 {
			t.Fatalf("%v: %d %v", body, c, j)
		}
		return fmt.Sprint(j["result"])
	}
	const adv = "Reckless Attack"
	reckless := func() bool { return hasCondition(barb, "reckless") }

	// the declaring attack
	res := act(map[string]interface{}{"action": "attack", "target_id": target, "description": "reckless attack with my handaxe"})
	if !strings.Contains(res, adv) || !reckless() {
		t.Fatalf("the declaring attack: %q, marker %v", res, reckless())
	}
	// Extra Attack: the second attack of the same Attack action, without the word
	if res = act(map[string]interface{}{"action": "attack", "target_id": target, "description": "again with my handaxe"}); !strings.Contains(res, adv) {
		t.Errorf("Extra Attack after Reckless Attack: %q", res)
	}
	// the off-hand attack (the Light property's Bonus Action)
	if res = act(map[string]interface{}{"action": "offhand_attack", "target_id": target, "description": "handaxe"}); !strings.Contains(res, adv) {
		t.Errorf("the off-hand attack after Reckless Attack: %q", res)
	}
	// a thrown Strength weapon
	pgExec(t, `UPDATE characters SET action_used = false, attacks_remaining = NULL WHERE id = $1`, barb)
	if res = act(map[string]interface{}{"action": "attack", "target_id": target, "description": "I throw a handaxe at it"}); !strings.Contains(res, adv) {
		t.Errorf("a thrown handaxe after Reckless Attack: %q", res)
	}
	// an Opportunity Attack on the monster's turn (POST /api/action)
	pgTurnTo(t, camp, target)
	v, _ := oaWindows.LoadOrStore(oaKey(camp, barb), &sync.Map{})
	v.(*sync.Map).Store(target, true)
	if res = act(map[string]interface{}{"action": "opportunity_attack", "target_id": target, "description": "handaxe"}); !strings.Contains(res, adv) {
		t.Errorf("an Opportunity Attack after Reckless Attack: %q", res)
	}
	// the GM's Opportunity Attack route
	pgExec(t, `UPDATE characters SET reaction_used = false WHERE id = $1`, barb)
	c, j := pgCall(t, "POST", "/api/gm/opportunity-attack", gm, map[string]interface{}{"attacker_id": barb, "target_id": other, "weapon": "handaxe"})
	if c != 200 || !strings.Contains(fmt.Sprint(j["result"]), adv) {
		t.Errorf("the GM's Opportunity Attack after Reckless Attack: %d %v", c, j)
	}
	// Cleave: the second attack with the same Strength weapon (tried until the first attack hits AC 1)
	pgTurnTo(t, camp, barb)
	pgArm(t, barb, `[]`, "Greataxe", "")
	cleaved := false
	for i := 0; i < 20 && !cleaved; i++ {
		pgExec(t, `UPDATE characters SET action_used = false, attacks_remaining = NULL, cleave_used = false WHERE id = $1`, barb)
		res = act(map[string]interface{}{"action": "attack", "target_id": target, "cleave_target_id": second, "description": "greataxe"})
		if _, after, ok := strings.Cut(res, "Cleave: Attack with"); ok {
			cleaved = true
			if !strings.Contains(after, adv) {
				t.Errorf("Cleave after Reckless Attack: %q", res)
			}
		}
	}
	if !cleaved {
		t.Errorf("no Cleave in 20 attacks at AC 1: %q", res)
	}
	// an attack that uses Dexterity gets nothing from it
	pgExec(t, `UPDATE characters SET dex = 20, action_used = false, attacks_remaining = NULL WHERE id = $1`, barb)
	pgArm(t, barb, `[]`, "Dagger", "")
	if res = act(map[string]interface{}{"action": "attack", "target_id": target, "description": "dagger"}); strings.Contains(res, adv) {
		t.Errorf("a Dexterity attack got Reckless Attack's Advantage: %q", res)
	}
	pgExec(t, `UPDATE characters SET dex = 10 WHERE id = $1`, barb)
	pgArm(t, barb, `[]`, "Handaxe", "Handaxe")

	// the next turn: the marker is gone at its start; a declaration after the turn's first attack roll is refused
	endUntilNextTurn(barb)
	pgExec(t, `UPDATE characters SET action_used = false, attacks_remaining = NULL, bonus_action_used = false WHERE id = $1`, barb)
	if reckless() {
		t.Fatal("the reckless marker outlived the start of the next turn")
	}
	if res = act(map[string]interface{}{"action": "attack", "target_id": target, "description": "handaxe"}); strings.Contains(res, adv) {
		t.Errorf("a plain attack the next turn: %q", res)
	}
	res = act(map[string]interface{}{"action": "attack", "target_id": target, "description": "now a reckless attack with my handaxe"})
	if strings.Contains(res, "with Advantage ("+adv) || reckless() || !strings.Contains(res, "first attack roll on your turn") {
		t.Errorf("a declaration after the turn's first attack roll: %q, marker %v", res, reckless())
	}
	// not on another creature's turn either
	endUntilNextTurn(barb)
	pgTurnTo(t, camp, target)
	pgExec(t, `UPDATE characters SET action_used = false, attacks_remaining = NULL, reaction_used = false WHERE id = $1`, barb)
	v.(*sync.Map).Store(target, true)
	if res = act(map[string]interface{}{"action": "opportunity_attack", "target_id": target, "description": "reckless, handaxe"}); reckless() || strings.Contains(res, "with Advantage ("+adv) {
		t.Errorf("a declaration on an Opportunity Attack: %q, marker %v", res, reckless())
	}
}

// Code review R32: Sneak Attack reads the roll's own mode: Advantage that cancelled against Disadvantage is not Advantage, and with
// it an ally next to the target is what counts (and the roll then has no Disadvantage either).
func TestPostgresSneakAttackReadsTheRollsMode(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "sneak mode", 1)
	tok, rogue, target := toks[0], chars[0], mons[0]
	pgExec(t, `UPDATE characters SET level = 5 WHERE id = $1`, rogue)
	pgArm(t, rogue, `[{"name":"Rapier","quantity":1}]`, "Rapier", "")
	modes := map[string]game.AttackRoll{
		"advantage":    {Advantage: []string{"a"}},
		"disadvantage": {Disadvantage: []string{"d"}},
		"cancelled":    {Advantage: []string{"a"}, Disadvantage: []string{"d"}},
		"straight":     {},
	}
	want := map[string][2]bool{ // without an ally, with one
		"advantage": {true, true}, "disadvantage": {false, false}, "cancelled": {false, true}, "straight": {false, true}}
	for name, r := range modes {
		for i, said := range []string{"", withAllyContext("rapier", true)} {
			attackDescriptions.Store(rogue, said)
			attackTargets.Store(rogue, target)
			if got := canSneakAttack(rogue, "rapier", r, target); got != want[name][i] {
				t.Errorf("%s, ally %v: Sneak Attack %v", name, said != "", got)
			}
			attackTargets.Delete(rogue)
		}
	}
	attackDescriptions.Delete(rogue)

	// through the route: a Poisoned Rogue at a Restrained monster with no ally near: the roll is cancelled, and no Sneak Attack
	pgTurnTo(t, camp, rogue)
	addCharacterCondition(rogue, "poisoned")
	applyCondition(camp, target, "restrained", "test", 10, "", 0)
	for i := 0; i < 5; i++ {
		pgExec(t, `UPDATE characters SET action_used = false, attacks_remaining = NULL, sneak_attack_used = false WHERE id = $1`, rogue)
		c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "target_id": target, "description": "rapier"})
		res := fmt.Sprint(j["result"])
		if c != 200 || !strings.Contains(res, "cancel") {
			t.Fatalf("a Poisoned Rogue at a Restrained monster: %d %q", c, res)
		}
		if strings.Contains(res, "Sneak Attack") {
			t.Fatalf("Sneak Attack on a cancelled roll with no ally near: %q", res)
		}
	}
}

// Code review R33: Seeking Spell rerolls the cast's first missed spell attack roll, on every spell attack route (a beam spell
// too), and never outlives its cast: a later spell attack that misses is not rerolled.
func TestPostgresSeekingSpellBelongsToItsCast(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "seeking", 1)
	tok, sorc := toks[0], chars[0]
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{
		{"name": "Armored Target", "monster_key": "goblin-warrior", "hp": 3000, "ac": 99}}}); c != 200 {
		t.Fatalf("add: %d %v", c, j)
	}
	armored := 0
	for _, e := range combatEntries(camp) {
		if fmt.Sprint(e["name"]) == "Armored Target" {
			armored = asInt(e["id"])
		}
	}
	pgExec(t, `UPDATE characters SET class = 'sorcerer', subclass = NULL, level = 5, cha = 18, spell_slots_used = '{}', class_resources_used = '{}',
		metamagic_choices = '["seeking","quickened"]', known_spells = '["fire-bolt","scorching-ray"]', prepared_spells = '["scorching-ray"]',
		inventory = COALESCE(inventory,'[]'::jsonb) || '[{"name":"Component Pouch","quantity":1}]'::jsonb WHERE id = $1`, sorc)
	pgTurnTo(t, camp, sorc)
	cast := func(body map[string]interface{}) string {
		t.Helper()
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false WHERE id = $1`, sorc)
		c, j := pgCall(t, "POST", "/api/action", tok, body)
		if c != 200 {
			t.Fatalf("%v: %d %v", body, c, j)
		}
		return fmt.Sprint(j["result"])
	}
	const note = "Seeking Spell: the miss is rerolled"
	res := cast(map[string]interface{}{"action": "cast", "spell_slug": "scorching-ray", "target_id": armored, "description": "seeking scorching ray"})
	if n := strings.Count(res, note); n > 1 || (n == 0 && strings.Contains(res, "MISS")) {
		t.Errorf("Seeking Scorching Ray: %d rerolls: %q", n, res)
	}
	if _, held := seekingSpell.Load(sorc); held {
		t.Error("Seeking Spell outlived its cast")
	}
	for i := 0; i < 5; i++ {
		if res = cast(map[string]interface{}{"action": "cast", "spell_slug": "fire-bolt", "target_id": armored}); strings.Contains(res, note) {
			t.Fatalf("a later Fire Bolt got Seeking Spell's reroll: %q", res)
		}
	}
}
