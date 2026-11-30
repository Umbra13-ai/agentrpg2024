package main

import (
	"fmt"
	"testing"

	"github.com/agentrpg/agentrpg/game"
)

// R42, R67: Font of Magic creates a slot only from the Sorcerer level the SRD's table gives it (2, 3, 5, 7, 9 for levels 1 to 5), refused
// before anything is spent; the Sorcery Point and Rage maximums are the class tables' columns (no Sorcery Points at level 1).
func TestFontOfMagicAndResourceMaximaFollowTheTables(t *testing.T) {
	if n := game.MaxClassResource("sorcerer", 1, "sorcery_points", 0); n != 0 {
		t.Errorf("a level 1 Sorcerer's Sorcery Points: %d", n)
	}
	for lvl := 2; lvl <= 20; lvl++ {
		if n := game.MaxClassResource("sorcerer", lvl, "sorcery_points", 0); n != lvl {
			t.Errorf("a level %d Sorcerer's Sorcery Points: %d", lvl, n)
		}
	}
	for lvl, want := range map[int]int{1: 2, 2: 2, 3: 3, 5: 3, 6: 4, 11: 4, 12: 5, 16: 5, 17: 6, 20: 6} {
		if n := game.MaxClassResource("barbarian", lvl, "rage", 0); n != want {
			t.Errorf("a level %d Barbarian's Rages: %d, want %d", lvl, n, want)
		}
	}
}

func TestPostgresFontOfMagicSorcererLevel(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "font of magic", 1)
	tok, char := toks[0], chars[0]
	for _, level := range []int{2, 3, 5, 6, 7, 8, 9, 20} {
		for slot := 1; slot <= 5; slot++ {
			pgExec(t, `UPDATE characters SET class = 'sorcerer', subclass = NULL, level = $2, class_levels = jsonb_build_object('sorcerer', $2::int), class_resources_used = '{}'::jsonb, spell_slots_used = '{}'::jsonb,
				bonus_action_used = false WHERE id = $1`, char, level)
			pgTurnTo(t, camp, char)
			c, j := pgCall(t, "POST", "/api/characters/flexible-casting", tok, map[string]interface{}{"character_id": char, "action": "create_slot", "slot_level": slot})
			r := game.FontOfMagicSlots[slot]
			allowed := level >= r.MinLevel && level >= r.Cost
			var used string
			db.QueryRow(`SELECT COALESCE(class_resources_used::text,'{}') FROM characters WHERE id = $1`, char).Scan(&used)
			if allowed && c != 200 {
				t.Errorf("Sorcerer %d, a level %d slot: %d %v", level, slot, c, j)
			}
			if !allowed && (c == 200 || used != "{}") {
				t.Errorf("Sorcerer %d, a level %d slot (needs level %d, %d points): %d, used %s", level, slot, r.MinLevel, r.Cost, c, used)
			}
		}
	}
	_ = fmt.Sprint
}
