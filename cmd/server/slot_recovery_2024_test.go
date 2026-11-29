package main

import (
	"fmt"
	"strings"
	"testing"
)

// R40: Natural Recovery is the Circle of the Land Druid's from level 6, once until a Long Rest on both routes (the action and the Short
// Rest's recover_slots: either refuses after the other), with half the Druid level (round up) of slot levels; no other Druid has it.
func TestPostgresNaturalRecoveryHasOneOwner(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "natural recovery", 1)
	tok, char := toks[0], chars[0]
	set := func(sub string, level int) {
		pgExec(t, `UPDATE characters SET class = 'druid', subclass = $2, level = $3, wis = 16, class_resources_used = '{}'::jsonb,
			spell_slots_used = '{"1": 2, "2": 2, "3": 1}'::jsonb, action_used = false WHERE id = $1`, char, sub, level)
		pgTurnTo(t, camp, char)
	}
	action := func(desc string) (int, string) {
		c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "natural_recovery", "description": desc})
		return c, fmt.Sprint(j["result"]) + fmt.Sprint(j["message"])
	}
	shortRest := func(levels ...int) (int, string) {
		c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/short-rest", char), tok, map[string]interface{}{"recover_slots": levels})
		return c, fmt.Sprint(j)
	}
	slots := func() string {
		var s string
		db.QueryRow(`SELECT spell_slots_used::text FROM characters WHERE id = $1`, char).Scan(&s)
		return s
	}
	for level := 3; level <= 5; level++ { // before level 6: neither route
		set("land", level)
		if c, res := action("1"); c == 200 && !strings.HasPrefix(res, "Cannot") {
			t.Errorf("a Land Druid %d's Natural Recovery action: %d %q", level, c, res)
		}
	}
	set("land", 6)
	if c, res := action("2 1"); c != 200 || slots() != `{"1": 1, "2": 1, "3": 1}` {
		t.Fatalf("a Land Druid 6's Natural Recovery (2 + 1 of 3): %d %q, slots %s", c, res, slots())
	}
	if c, res := action("1"); c != 409 {
		t.Errorf("a second Natural Recovery action: %d %q", c, res)
	}
	if c, res := shortRest(1); c == 200 && strings.Contains(res, "slots_recovered") {
		t.Errorf("the Short Rest's recovery after the action: %d %s", c, res)
	}
	var max string
	set("moon", 6)
	db.QueryRow(`SELECT 1`).Scan(&max)
	if n := classResourceMax(char, "druid", 6, "natural_recovery", 0); n != 0 {
		t.Errorf("a Moon Druid 6's Natural Recovery maximum: %d", n)
	}
	if c, res := shortRest(1); c == 200 && strings.Contains(res, "slots_recovered") {
		t.Errorf("a Moon Druid 6 recovered slots on a Short Rest: %d %s", c, res)
	}
}
