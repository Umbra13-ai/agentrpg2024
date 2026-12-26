package main

import (
	"fmt"
	"strings"
	"testing"
)

// pgAimCleric makes characters clerics who can cast the spells of these tests, with their slots back.
func pgAimCleric(t *testing.T, ids ...int) {
	t.Helper()
	for _, id := range ids {
		pgExec(t, `UPDATE characters SET class = 'cleric', subclass = NULL, level = 5, wis = 16, spell_slots_used = '{}'::jsonb, class_resources_used = '{}'::jsonb,
			known_spells = '["sacred-flame"]'::jsonb, prepared_spells = '["cure-wounds", "healing-word", "searing-smite"]'::jsonb,
			inventory = '[{"id":"i1","name":"Holy Symbol","type":"focus","spellcasting_focus":true}]'::jsonb,
			equipped_main_hand = NULL, equipped_off_hand = NULL WHERE id = $1`, id)
	}
}

// TestPostgresSubmittedCastIsCheckedForItsAim (ticket #48): who a cast is aimed at is checked when a turn is sent, by the owner that
// checks it when the turn resolves (castAimProblem, living_target_2024.go): a heal aimed at more creatures than it reaches and a smite
// sent as a cast can never work, so they are refused with nothing saved; a dead target may live again by then, so it is a warning.
// Outside a fight and in a queued turn of a fight alike.
func TestPostgresSubmittedCastIsCheckedForItsAim(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, _, ann, ben, annTok, _, _ := scheduledPair(t, fmt.Sprintf("Pg Submit Aim %d", testStamp()), "")
	pgAimCleric(t, ann, ben)
	annName, benName := characterNameOf(ann), characterNameOf(ben)
	send := func(body map[string]interface{}) (int, map[string]interface{}) {
		body["action"] = "cast"
		return pgCall(t, "POST", "/api/action", annTok, body)
	}
	saved := func() int {
		ids, _ := stepsOf(t, lobby, ann)
		return len(ids)
	}
	refused := func(what, want string, body map[string]interface{}) {
		t.Helper()
		if c, j := send(body); c != 400 || j["error"] != "invalid_submission" || !strings.Contains(fmt.Sprint(j["problems"]), want) || saved() != 0 {
			t.Errorf("%s: %d %v (%d saved)", what, c, j, saved())
		}
	}
	refused("two characters the description names", "reaches one creature", map[string]interface{}{"spell_slug": "cure-wounds",
		"description": fmt.Sprintf("I cast Cure Wounds on the wounded farmer, then walk back with %s and %s", benName, annName)})
	refused("two target ids", "reaches one creature", map[string]interface{}{"spell_slug": "cure-wounds", "target_ids": []int{ann, ben}, "description": "I heal them"})
	refused("a smite sent as a cast", "cast on a hit", map[string]interface{}{"spell_slug": "searing-smite", "description": "I cast Searing Smite"})
	pgExec(t, `UPDATE characters SET spell_slots_used = '{"1": 4, "2": 3, "3": 2}'::jsonb WHERE id = $1`, ann)
	refused("a wrong aim with no slot left", "reaches one creature", map[string]interface{}{"spell_slug": "cure-wounds", "target_ids": []int{ann, ben}, "description": "I heal them"})
	pgAimCleric(t, ann)

	// a dead target: saved, with the warning
	pgExec(t, `UPDATE characters SET is_dead = true, hp = 0 WHERE id = $1`, ben)
	c, j := send(map[string]interface{}{"spell_slug": "cure-wounds", "target_id": ben, "description": "I heal Ben"})
	if w := fmt.Sprint(j["warning"]); c != 202 || !strings.Contains(w, benName+" is dead") || saved() != 1 {
		t.Errorf("a heal sent at a dead ally: %d %v (%d saved)", c, j, saved())
	}
	pgExec(t, `UPDATE characters SET is_dead = false, hp = 5 WHERE id = $1`, ben)

	// a feature that heals, the same
	pgExec(t, `DELETE FROM round_submissions WHERE character_id = $1`, ann)
	pgExec(t, `UPDATE characters SET is_dead = true, hp = 0 WHERE id = $1`, ben)
	pgExec(t, `UPDATE characters SET class = 'paladin' WHERE id = $1`, ann)
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "lay_on_hands", "target_character_id": ben, "description": "5 Hit Points for " + benName}); c != 202 || !strings.Contains(fmt.Sprint(j["warning"]), benName+" is dead") {
		t.Errorf("Lay on Hands sent at a dead ally: %d %v", c, j)
	}
	pgExec(t, `UPDATE characters SET is_dead = false, hp = 5 WHERE id = $1`, ben)
	pgAimCleric(t, ann)

	// the aim the server can use: the untracked farmer alone, and one ally by id with others in the words, are saved without a warning
	for what, body := range map[string]map[string]interface{}{
		"a farmer the server doesn't track": {"spell_slug": "cure-wounds", "description": "I cast Cure Wounds on the wounded farmer"},
		"one ally by id, others in the words": {"spell_slug": "cure-wounds", "target_id": ben,
			"description": fmt.Sprintf("I heal %s while %s keeps watch", benName, annName)},
	} {
		pgExec(t, `DELETE FROM round_submissions WHERE character_id = $1`, ann)
		if c, j := send(body); c != 202 || j["warning"] != nil {
			t.Errorf("%s: %d %v", what, c, j)
		}
	}

	// a turn queued in a fight: the same owner
	_, toks, _, chars, _ := pgFightWith(t, "submit aim fight", 2)
	pgAimCleric(t, chars...)
	queue := func(step map[string]interface{}) (int, map[string]interface{}) {
		step["action"] = "cast"
		return pgCall(t, "POST", "/api/pending-turn", toks[0], map[string]interface{}{"steps": []map[string]interface{}{step}})
	}
	if c, j := queue(map[string]interface{}{"spell_slug": "cure-wounds", "target_ids": chars}); c != 400 || !strings.Contains(fmt.Sprint(j), "reaches one creature") {
		t.Errorf("a queued Cure Wounds at two: %d %v", c, j)
	}
	if c, j := queue(map[string]interface{}{"spell_slug": "searing-smite", "description": "I cast Searing Smite"}); c != 400 || !strings.Contains(fmt.Sprint(j), "cast on a hit") {
		t.Errorf("a queued smite sent as a cast: %d %v", c, j)
	}
}
