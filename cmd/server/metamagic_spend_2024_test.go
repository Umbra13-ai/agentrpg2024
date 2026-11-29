package main

import (
	"fmt"
	"strings"
	"testing"
)

// R11: Metamagic's Sorcery Points and Arcane Apotheosis are spent with the slot, after every refusal of the cast: a cast refused for
// want of a slot keeps them; a cantrip with Metamagic spends its points; Apotheosis at level 20 is spent only by a cast that happens.
func TestPostgresMetamagicSpentOnlyWithTheCast(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "metamagic spend", 1)
	tok, char, mon := toks[0], chars[0], mons[0]
	uses := func() string {
		var u string
		db.QueryRow(`SELECT COALESCE(class_resources_used::text,'{}') FROM characters WHERE id = $1`, char).Scan(&u)
		return u
	}
	cast := func(slots string, body map[string]interface{}) (int, string) {
		t.Helper()
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL, slot_spent_turn = '',
			spell_slots_used = $2::jsonb, concentrating_on = NULL WHERE id = $1`, char, slots)
		pgTurnTo(t, camp, char)
		c, j := pgCall(t, "POST", "/api/action", tok, body)
		return c, fmt.Sprint(j["result"]) + fmt.Sprint(j["message"])
	}
	pgExec(t, `UPDATE characters SET class = 'sorcerer', subclass = NULL, level = 5, cha = 18, class_resources_used = '{}'::jsonb, metamagic_choices = '["quickened","distant"]'::jsonb,
		known_spells = '["fireball","fire-bolt"]'::jsonb, prepared_spells = '["fireball","fire-bolt"]'::jsonb,
		inventory = COALESCE(inventory,'[]'::jsonb) || '[{"name":"Component Pouch","quantity":1}]'::jsonb WHERE id = $1`, char)
	if c, res := cast(`{"3": 2}`, map[string]interface{}{"action": "cast", "spell_slug": "fireball", "slot_level": 3, "target_id": mon, "description": "quickened fireball"}); c != 409 || uses() != "{}" {
		t.Errorf("a Quickened Fireball with no level 3 slot: %d %q, uses %s", c, res, uses())
	}
	if c, res := cast(`{}`, map[string]interface{}{"action": "cast", "spell_slug": "fire-bolt", "target_id": mon, "description": "distant fire bolt"}); c != 200 || !strings.Contains(uses(), `"sorcery_points": 1`) {
		t.Errorf("a Distant Fire Bolt: %d %q, uses %s", c, res, uses())
	}
	// level 20, Innate Sorcery active: Apotheosis is not spent by a refused cast
	pgExec(t, `UPDATE characters SET level = 20, class_resources_used = '{}'::jsonb, innate_sorcery_rounds = 10 WHERE id = $1`, char)
	if c, res := cast(`{"3": 3}`, map[string]interface{}{"action": "cast", "spell_slug": "fireball", "slot_level": 3, "target_id": mon, "description": "quickened fireball"}); c != 409 || uses() != "{}" {
		t.Errorf("a refused Quickened Fireball at level 20: %d %q, uses %s", c, res, uses())
	}
}
