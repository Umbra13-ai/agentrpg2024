package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresChangedStateStripAndSpent (consensus A6 and step 2, Nov 30): your_last_turn says what the player's own turn used up (a spell
// slot), and changed_since_your_last_action says what changed afterwards (an item the GM gave), in both my-turn views; evidence only.
func TestPostgresChangedStateStripAndSpent(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "strip", 1)
	tok, hero := toks[0], chars[0]
	pgExec(t, `UPDATE characters SET class = 'cleric', subclass = NULL, level = 5, wis = 18, hp = max_hp - 5, spell_slots_used = '{}'::jsonb, known_spells = '["cure-wounds"]'::jsonb,
		prepared_spells = '["cure-wounds"]'::jsonb, inventory = '[{"id":"i1","name":"Holy Symbol","type":"focus","spellcasting_focus":true}]'::jsonb WHERE id = $1`, hero)
	pgTurnTo(t, camp, hero)
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "cure-wounds", "slot_level": 1, "description": "on myself"}); c != 200 {
		t.Fatalf("cast: %d %v", c, j)
	}
	_, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d", hero), tok, nil)
	if lt, _ := j["your_last_turn"].(map[string]interface{}); lt == nil || !strings.Contains(fmt.Sprint(lt["spent"]), "level 1") {
		t.Errorf("your_last_turn after a cast at level 1: %v", j["your_last_turn"])
	}
	if j["changed_since_your_last_action"] != nil {
		t.Errorf("nothing changed after the cast, but the strip says %v", j["changed_since_your_last_action"])
	}
	pgCall(t, "POST", "/api/gm/give-item", gm, map[string]interface{}{"campaign_id": camp, "character_id": hero, "item_name": "Blanket"})
	for _, view := range []string{"", "&view=short"} {
		_, j = pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d%s", hero, view), tok, nil)
		if s := fmt.Sprint(j["changed_since_your_last_action"]); !strings.Contains(s, "carried: Blanket") {
			t.Errorf("my-turn%s after the GM gave a blanket: %s", view, s)
		}
	}
	// I-THISTLE-16: an own action that changes nothing moves the baseline too, so the blanket given before it is no longer listed
	pgTurnTo(t, camp, hero)
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "declare", "description": "As a bonus action, I hum a tune and watch the door"}); c != 200 {
		t.Fatalf("declare: %d %v", c, j)
	}
	for _, view := range []string{"", "&view=short"} {
		_, j = pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d%s", hero, view), tok, nil)
		if j["changed_since_your_last_action"] != nil {
			t.Errorf("my-turn%s after an own action that changed nothing: the baseline stayed behind it: %v", view, j["changed_since_your_last_action"])
		}
	}
	// a snapshot stored before the server compared a part (Indomitable, Nov 30) is no change of that part
	pgExec(t, `UPDATE turn_snapshots SET after_state = after_state - 'indomitable_used' WHERE character_id = $1`, hero)
	if s := changedSinceLastAction(hero); s != nil {
		t.Errorf("a part the stored state doesn't hold is listed as changed: %v", s)
	}
}
