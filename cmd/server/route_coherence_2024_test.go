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
		{"action": "declare", "description": "I cast bless on everyone"},                // a declaration that casts
		{"action": "fly_to_the_moon"},
	}
	for _, b := range bodies {
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL, slot_spent_turn = '', spell_slots_used = '{}'::jsonb,
			concentrating_on = NULL WHERE id = $1`, hero)
		pgExec(t, `DELETE FROM pending_turns WHERE lobby_id = $1`, camp)
		setMonsterHP(camp, foe, 3000)
		pgTurnTo(t, camp, hero)
		pc, pj := pgCall(t, "POST", "/api/pending-turn", tok, map[string]interface{}{"steps": []map[string]interface{}{b}}) // on the slot: resolved now
		_, queuedWhy := replyOutcome(pc, pj)
		queuedOK := queuedWhy == "" && pc == 200
		pgExec(t, `DELETE FROM pending_turns WHERE lobby_id = $1`, camp)
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL, slot_spent_turn = '', spell_slots_used = '{}'::jsonb,
			concentrating_on = NULL WHERE id = $1`, hero)
		pgExec(t, `DELETE FROM spell_effects WHERE lobby_id = $1`, camp)
		setMonsterHP(camp, foe, 3000)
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

// TestPostgresOneSendRoute (consensus step 2): POST /api/pending-turn always works for a fight turn and its reply says which happened: on
// the character's own slot (no turn schedule) the turn resolves now, with what it spent; before the slot it is queued, with its place.
func TestPostgresOneSendRoute(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "one route", 1)
	tok, hero, foe := toks[0], chars[0], mons[0]
	pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL WHERE id = $1`, hero)
	pgTurnTo(t, camp, hero)
	c, j := pgCall(t, "POST", "/api/pending-turn", tok, map[string]interface{}{"steps": []map[string]interface{}{{"action": "dodge"}}})
	var used bool
	db.QueryRow(`SELECT COALESCE(action_used, false) FROM characters WHERE id = $1`, hero).Scan(&used)
	if c != 200 || j["status"] != "resolved now" || j["spent"] == nil || !used {
		t.Errorf("on the character's own slot: %d %v (action used: %v)", c, j, used)
	}
	var queued int
	db.QueryRow(`SELECT COUNT(*) FROM pending_turns WHERE lobby_id = $1 AND status = 'pending'`, camp).Scan(&queued)
	if queued != 0 {
		t.Errorf("a turn resolved now was also queued (%d)", queued)
	}
	pgTurnTo(t, camp, foe) // another creature's slot: the turn is queued for the character's
	c, j = pgCall(t, "POST", "/api/pending-turn", tok, map[string]interface{}{"steps": []map[string]interface{}{{"action": "dodge"}}})
	if c != 200 || j["status"] != "queued for your slot" || j["position"] == nil {
		t.Errorf("before the character's slot: %d %v", c, j)
	}
}
