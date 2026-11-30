package main

import (
	"fmt"
	"strings"
	"testing"
)

// Every smite is cast on the hit its attack's words name (smite_2024.go; owner, Nov 30): Divine Smite, Searing Smite and Shining Smite deal
// their slot's dice of their own type, refused before anything is spent when not prepared, with too low a slot or on a ranged attack;
// a cast of a smite of its own is refused with nothing spent; what the spell does after the hit is the GM's open item.
func TestPostgresEverySmiteOnTheHit(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "smites", 1)
	tok, char, mon := toks[0], chars[0], mons[0]
	pgExec(t, `UPDATE characters SET class = 'paladin', subclass = NULL, level = 5, cha = 16,
		known_spells = '[]'::jsonb, prepared_spells = '["searing-smite","shining-smite"]'::jsonb,
		inventory = COALESCE(inventory,'[]'::jsonb) || '[{"name":"Longsword","quantity":1},{"name":"Longbow","quantity":1},{"name":"Arrows","quantity":20}]'::jsonb,
		equipped_main_hand = 'Longsword', equipped_off_hand = NULL WHERE id = $1`, char)
	newTurn := func() {
		pgExec(t, `UPDATE combat_state SET round_number = round_number + 1 WHERE lobby_id = $1 AND active = true`, camp)
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL,
			spell_slots_used = '{}'::jsonb, slot_spent_turn = '' WHERE id = $1`, char)
		pgTurnTo(t, camp, char)
	}
	slotsUsed := func() string {
		var s string
		db.QueryRow(`SELECT COALESCE(spell_slots_used,'{}')::text FROM characters WHERE id = $1`, char).Scan(&s)
		return s
	}
	hpOf := func() int {
		for _, e := range combatEntries(camp) {
			if asInt(e["id"]) == mon {
				return asInt(e["hp"])
			}
		}
		return -1
	}
	hit := func(words string) string {
		t.Helper()
		for try := 0; try < 8; try++ {
			newTurn()
			c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "target_id": mon, "description": words})
			if c >= 500 {
				t.Fatalf("attack %q: %d %v", words, c, j)
			}
			if res := fmt.Sprint(j["result"]); strings.Contains(res, "HIT") {
				return res
			}
		}
		t.Fatalf("no hit in 8 attacks: %q", words)
		return ""
	}

	// a cast of its own: refused, nothing spent
	newTurn()
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "divine-smite", "target_id": mon}); c != 409 || !strings.Contains(fmt.Sprint(j), "melee attack") || slotsUsed() != "{}" {
		t.Errorf("a cast of Divine Smite on its own: %d %v, slots used %s", c, j, slotsUsed())
	}

	// each smite on its hit: its own name, dice of its slot and type, the slot spent
	for _, s := range []struct{ words, name, dice, dtype, slot string }{
		{"smite", "Divine Smite", "2d8", "radiant", `"1": 1`},
		{"searing smite 2", "Searing Smite", "2d6", "fire", `"2": 1`},
		{"shining smite", "Shining Smite", "2d6", "radiant", `"2": 1`},
	} {
		before := hpOf()
		res := hit(s.words)
		crit := strings.Replace(s.dice, s.dice[:1], fmt.Sprint(2*int(s.dice[0]-'0')), 1)
		if !strings.Contains(res, "+") || !strings.Contains(res, s.name+", ") || !(strings.Contains(res, s.dice+" "+s.dtype) || strings.Contains(res, crit+" "+s.dtype)) {
			t.Errorf("%q: %q", s.words, res)
		}
		if !strings.Contains(slotsUsed(), s.slot) {
			t.Errorf("%q spent %s", s.words, slotsUsed())
		}
		if before-hpOf() < 3 {
			t.Errorf("%q took %d Hit Points", s.words, before-hpOf())
		}
	}
	var items int
	db.QueryRow(`SELECT COUNT(*) FROM gm_open_items WHERE lobby_id = $1 AND entry IN ('Searing Smite','Shining Smite') AND resolved_at IS NULL`, camp).Scan(&items)
	if items != 2 {
		t.Errorf("Searing and Shining Smite's lasting effects as open items: %d", items)
	}

	// refusals before anything is spent: a slot below the spell's level, a smite not prepared, a ranged attack
	if res := hit("shining smite 1"); !strings.Contains(res, "Cannot use Shining Smite: Shining Smite needs a spell slot of level 2") || slotsUsed() != "{}" {
		t.Errorf("Shining Smite with a level 1 slot: %q, slots %s", res, slotsUsed())
	}
	pgExec(t, `UPDATE characters SET prepared_spells = '[]'::jsonb WHERE id = $1`, char)
	if res := hit("searing smite"); !strings.Contains(res, "Cannot use Searing Smite: Searing Smite isn't among your prepared spells") || slotsUsed() != "{}" {
		t.Errorf("Searing Smite not prepared: %q, slots %s", res, slotsUsed())
	}
	pgExec(t, `UPDATE characters SET equipped_main_hand = 'Longbow' WHERE id = $1`, char)
	if res := hit("smite"); !strings.Contains(res, "Cannot use Divine Smite: Divine Smite is cast after a hit with a Melee weapon") || slotsUsed() != "{}" {
		t.Errorf("Divine Smite on a ranged hit: %q, slots %s", res, slotsUsed())
	}
}
