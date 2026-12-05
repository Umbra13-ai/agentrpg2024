package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresIfTargetGonePolicies (consensus B1, Nov 30): a queued step whose creature target fell first does what its player
// pre-authorized with if_target_gone, and nothing else: next_enemy aims the same action at the next living enemy, skip leaves the step out
// and the rest goes on, hold pauses the turn before anything is spent; with no policy the strict default stands (fallbacks, then the GM).
// A value that is no policy is refused when the turn is sent. The turn's note says what changed (your_last_turn).
func TestPostgresIfTargetGonePolicies(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "target gone", 1)
	tok, hero, first, second := toks[0], chars[0], mons[0], mons[1]
	run := func(steps []map[string]interface{}) (status, note string) {
		t.Helper()
		setMonsterHP(camp, first, 3000)
		setMonsterHP(camp, second, 3000)
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL, movement_remaining = 30 WHERE id = $1`, hero)
		pgExec(t, `DELETE FROM pending_turns WHERE lobby_id = $1`, camp)
		pgTurnTo(t, camp, hero)
		pgQueueTurn(t, camp, hero, steps) // held before the slot came
		setMonsterHP(camp, first, 0)      // the target falls before the turn resolves
		pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/resolve", camp), gm, nil)
		db.QueryRow(`SELECT status, note FROM pending_turns WHERE lobby_id = $1 AND character_id = $2 ORDER BY id DESC LIMIT 1`, camp, hero).Scan(&status, &note)
		return
	}
	attacked := func(id int) bool {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'attack' AND created_at > NOW() - INTERVAL '1 minute'
			AND (result ILIKE '%' || $3 || '%')`, camp, hero, creatureName(camp, id)).Scan(&n)
		return n > 0
	}

	status, note := run([]map[string]interface{}{{"action": "attack", "target_id": first, "if_target_gone": "next_enemy"}})
	if status != "resolved" || !strings.Contains(note, "next_enemy") || !attacked(second) {
		var last, at string // what the hero's newest attack record says, for a failure that only shows in the full suite (flaky twice, Dec 5)
		db.QueryRow(`SELECT COALESCE(result, ''), created_at::text || ' / now ' || NOW()::text FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'attack' ORDER BY id DESC LIMIT 1`, camp, hero).Scan(&last, &at)
		t.Errorf("next_enemy: %s %q (attacked the other: %v; newest attack record %s: %q)", status, note, attacked(second), at, last)
	}
	status, note = run([]map[string]interface{}{{"action": "attack", "target_id": first, "if_target_gone": "skip"}, {"action": "dodge"}})
	if status != "resolved" || !strings.Contains(note, "skip") {
		t.Errorf("skip: %s %q", status, note)
	}
	status, note = run([]map[string]interface{}{{"action": "attack", "target_id": first, "if_target_gone": "hold"}})
	var used bool
	db.QueryRow(`SELECT COALESCE(action_used, false) FROM characters WHERE id = $1`, hero).Scan(&used)
	if status != "needs_gm" || !strings.Contains(note, "hold") || used {
		t.Errorf("hold: %s %q (action spent: %v)", status, note, used)
	}
	status, _ = run([]map[string]interface{}{{"action": "attack", "target_id": first}}) // the strict default: no fallback, paused
	if status != "needs_gm" {
		t.Errorf("no policy and no fallback: %s, want needs_gm", status)
	}

	pgTurnTo(t, camp, hero)
	c, j := pgCall(t, "POST", "/api/pending-turn", tok, map[string]interface{}{"steps": []map[string]interface{}{{"action": "attack", "target_id": second, "if_target_gone": "anyone"}}})
	if c != 400 || !strings.Contains(fmt.Sprint(j["problems"]), "if_target_gone") {
		t.Errorf("an unknown policy: %d %v", c, j)
	}
}
