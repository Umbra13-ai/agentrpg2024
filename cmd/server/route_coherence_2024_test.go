package main

import (
	"fmt"
	"testing"
)

// TestPostgresRouteCoherence (consensus step 2, Wren's route-coherence test, Nov 30): a turn's action body is accepted or refused the same
// way whether the player sends it on its own slot (POST /api/action) or queues it (POST /api/pending-turn): a body one route refuses before
// anything is spent, the other refuses too, and a body one accepts, the other accepts. Thistle's report (Faerie Fire at a monster refused on
// one route, taken on the other) is the failure this guards against.
func TestPostgresRouteCoherence(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "coherence", 2)
	tok, hero, ally, foe := toks[0], chars[0], chars[1], mons[0]
	pgExec(t, `UPDATE characters SET class = 'cleric', subclass = NULL, level = 9, wis = 20, hp = max_hp,
		known_spells = '["bless","cure-wounds","sacred-flame","bane","heroism"]'::jsonb, prepared_spells = '["bless","cure-wounds","sacred-flame","bane","heroism"]'::jsonb,
		inventory = '[{"id":"i1","name":"Holy Symbol","type":"focus","spellcasting_focus":true}]'::jsonb WHERE id = $1`, hero)
	bodies := []map[string]interface{}{
		{"action": "attack", "target_id": foe},
		{"action": "dodge"},
		{"action": "cast", "spell_slug": "sacred-flame", "target_id": foe},
		{"action": "cast", "spell_slug": "bane", "slot_level": 1, "target_id": foe},
		{"action": "cast", "spell_slug": "bless", "slot_level": 1, "target_id": ally},
		{"action": "cast", "spell_slug": "bless", "slot_level": 1},                     // names no target (D2)
		{"action": "cast", "spell_slug": "heroism", "slot_level": 1, "target_id": foe}, // a lasting spell only characters hold
		{"action": "cast", "spell_slug": "cure-wounds", "slot_level": 1, "target_character_id": ally},
		{"action": "cast", "spell_slug": "fireball", "slot_level": 3, "target_id": foe}, // not prepared
		{"action": "declare", "description": "I cast bless on everyone"},               // a declaration that casts
		{"action": "fly_to_the_moon"},
	}
	for _, b := range bodies {
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL, slot_spent_turn = '', spell_slots_used = '{}'::jsonb,
			concentrating_on = NULL WHERE id = $1`, hero)
		pgExec(t, `DELETE FROM pending_turns WHERE lobby_id = $1`, camp)
		setMonsterHP(camp, foe, 3000)
		pgTurnTo(t, camp, hero)
		pc, pj := pgCall(t, "POST", "/api/pending-turn", tok, map[string]interface{}{"steps": []map[string]interface{}{b}})
		queuedOK := pc == 200
		pgExec(t, `DELETE FROM pending_turns WHERE lobby_id = $1`, camp)
		body := map[string]interface{}{}
		for k, v := range b {
			body[k] = v
		}
		ac, aj := pgCall(t, "POST", "/api/action", tok, body)
		_, refused := replyOutcome(ac, aj)
		actOK := refused == ""
		if queuedOK != actOK {
			t.Errorf("%v: queued %d %v, but sent now %d %v", b, pc, pj["problems"], ac, fmt.Sprint(aj["error"], " ", aj["message"], aj["result"]))
		}
	}
}
