package main

import (
	"fmt"
	"strings"
	"testing"
)

// R8, R34, R35: what a weapon hit adds is worked out after the hit, against the creature hit (weapon_hit_extras_2024.go): Colossus Slayer
// once a turn and only for a wounded target (never a character named in the words), Divine Strike once (typed, never also untyped),
// Divine Smite's die against an Undead (no 500 with a party member named), Lifedrinker's Hit Point Die only on a hit. Magic Missile's
// darts get no Hex (no attack roll). Great Weapon Fighting is for a Melee weapon held in two hands, read from the hands.
func TestPostgresWeaponHitExtrasAfterTheHit(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "hit extras", 2)
	tok, char, ally, mon := toks[0], chars[0], chars[1], mons[0]
	var allyName string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, ally).Scan(&allyName)
	newTurn := func() { // a new turn of the character: the once-a-turn extras are back
		pgExec(t, `UPDATE combat_state SET round_number = round_number + 1 WHERE lobby_id = $1 AND active = true`, camp)
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL, sneak_attack_used = false,
			spell_slots_used = '{}'::jsonb, slot_spent_turn = '' WHERE id = $1`, char)
		pgTurnTo(t, camp, char)
	}
	attack := func(body map[string]interface{}) string {
		t.Helper()
		c, j := pgCall(t, "POST", "/api/action", tok, body)
		if c >= 500 {
			t.Fatalf("an attack answered %d: %v", c, j)
		}
		return fmt.Sprint(j["result"]) + fmt.Sprint(j["message"])
	}
	// a hit, attacking again on new turns until one lands (a natural 1 misses even AC 1)
	hit := func(body map[string]interface{}) string {
		t.Helper()
		for try := 0; try < 8; try++ {
			newTurn()
			if res := attack(body); strings.Contains(res, "HIT") {
				return res
			}
		}
		t.Fatalf("no hit in 8 attacks: %v", body)
		return ""
	}

	// Colossus Slayer: once a turn against the wounded monster, two hits; never because a named character is wounded
	pgExec(t, `UPDATE characters SET class = 'ranger', subclass = 'hunter', level = 5, subclass_choices = '{"hunters_prey":"colossus_slayer"}'::jsonb WHERE id = $1`, char)
	pgExec(t, `UPDATE characters SET hp = 1 WHERE id = $1`, ally)
	setMonsterHP(camp, mon, 2999)
	for try := 0; try < 8; try++ {
		newTurn()
		a, b := attack(map[string]interface{}{"action": "attack", "target_id": mon}), attack(map[string]interface{}{"action": "attack", "target_id": mon})
		if strings.Count(a+b, "HIT") < 2 {
			continue
		}
		if n := strings.Count(a+b, "Colossus Slayer"); n != 1 {
			t.Errorf("two hits on a wounded monster in one turn: Colossus Slayer %d times: %q / %q", n, a, b)
		}
		break
	}
	setMonsterHP(camp, mon, 3000)
	if res := hit(map[string]interface{}{"action": "attack", "target_id": mon, "description": "beside " + allyName}); strings.Contains(res, "Colossus Slayer") {
		t.Errorf("Colossus Slayer on an unwounded monster, a wounded ally named: %q", res)
	}

	// Divine Strike: once, typed
	pgExec(t, `UPDATE characters SET class = 'cleric', subclass = NULL, level = 7, subclass_choices = '{}'::jsonb WHERE id = $1`, char)
	if res := hit(map[string]interface{}{"action": "attack", "target_id": mon}); strings.Count(res, "Divine Strike") != 1 {
		t.Errorf("one hit, Divine Strike %d times: %q", strings.Count(res, "Divine Strike"), res)
	}

	// Divine Smite at an Undead, a party member named: the Undead's die, no 500
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{
		{"name": "Smite Zombie", "monster_key": "zombie", "hp": 900, "ac": 1}}}); c != 200 {
		t.Fatalf("add zombie: %d %v", c, j)
	}
	zombie := monsterIDsByKeyOrName(camp, "Smite Zombie")[0]
	pgExec(t, `UPDATE characters SET class = 'paladin', subclass = NULL, level = 5, known_spells = '["divine-smite"]'::jsonb, prepared_spells = '["divine-smite"]'::jsonb WHERE id = $1`, char)
	if res := hit(map[string]interface{}{"action": "attack", "target_id": zombie, "description": "smite 1 beside " + allyName}); !strings.Contains(res, "Divine Smite") || !strings.Contains(res, "(undead)") {
		t.Errorf("Divine Smite on a Zombie: %q", res)
	}

	// Lifedrinker: a miss spends no Hit Point Die
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{
		{"name": "Iron Wall", "monster_key": "goblin-warrior", "hp": 900, "ac": 60}}}); c != 200 {
		t.Fatalf("add wall: %d %v", c, j)
	}
	wall := monsterIDsByKeyOrName(camp, "Iron Wall")[0]
	pgExec(t, `UPDATE characters SET class = 'warlock', level = 9, hp = 5, hit_dice_spent = 0, eldritch_invocations = '["pact-of-the-blade","lifedrinker"]'::jsonb WHERE id = $1`, char)
	for try := 0; try < 3; try++ {
		newTurn()
		pgExec(t, `UPDATE characters SET hit_dice_spent = 0 WHERE id = $1`, char) // a natural 20 before spends one, rightly
		if res := attack(map[string]interface{}{"action": "attack", "target_id": wall, "description": "lifedrinker, spend a hit die"}); strings.Contains(res, "HIT") {
			continue // a natural 20
		}
		var spent int
		db.QueryRow(`SELECT COALESCE(hit_dice_spent,0) FROM characters WHERE id = $1`, char).Scan(&spent)
		if spent != 0 {
			t.Errorf("a missed Lifedrinker attack spent %d Hit Point Dice", spent)
		}
		break
	}

	// Magic Missile at a Hexed monster: no Hex on the darts
	pgExec(t, `UPDATE characters SET class = 'wizard', level = 5, intl = 18, known_spells = '["magic-missile"]'::jsonb, prepared_spells = '["magic-missile"]'::jsonb,
		concentrating_on = $2, inventory = COALESCE(inventory,'[]'::jsonb) || '[{"name":"Component Pouch","quantity":1}]'::jsonb WHERE id = $1`, char, fmt.Sprintf("Hex:%d", mon))
	newTurn()
	if res := attack(map[string]interface{}{"action": "cast", "spell_slug": "magic-missile", "slot_level": 1, "target_id": mon}); !strings.Contains(res, "Dart") || strings.Contains(res, "Hex") {
		t.Errorf("Magic Missile at a Hexed monster: %q", res)
	}

	// Great Weapon Fighting: a Longsword in both hands, not with a Shield
	pgExec(t, `UPDATE characters SET class = 'fighter', level = 5, concentrating_on = NULL, fighting_styles = '["great_weapon_fighting"]'::jsonb,
		inventory = COALESCE(inventory,'[]'::jsonb) || '[{"name":"Longsword","quantity":1},{"name":"Shield","quantity":1}]'::jsonb,
		equipped_main_hand = 'Longsword', equipped_off_hand = NULL, equipped_shield = false WHERE id = $1`, char)
	if res := hit(map[string]interface{}{"action": "attack", "target_id": mon}); !strings.Contains(res, "GWF") {
		t.Errorf("a Longsword held in two hands without Great Weapon Fighting: %q", res)
	}
	pgExec(t, `UPDATE characters SET equipped_shield = true WHERE id = $1`, char)
	if res := hit(map[string]interface{}{"action": "attack", "target_id": mon, "description": "two hands"}); strings.Contains(res, "GWF") {
		t.Errorf("Great Weapon Fighting with a Shield in the other hand: %q", res)
	}
}
