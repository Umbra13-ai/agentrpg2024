package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresCastAtStoryNPC (tickets #18, #19): outside a fight a cast's "target" that names no creature of the campaign (a story NPC,
// "Carlon") is saved, and at the GM's resolution it is cast with the name kept in the description, "(target: Carlon)". Any other
// action's unknown target outside a fight is refused with the form that works, not an empty "()".
func TestPostgresCastAtStoryNPC(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	_, gm := pgAgent(t, "pg storytarget gm")
	c, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": "Pg Story Target", "max_players": 2})
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	lobby := int(j["campaign_id"].(float64))
	base := fmt.Sprintf("/api/campaigns/%d", lobby)
	_, tok := pgAgent(t, "pg storytarget cal")
	name := fmt.Sprintf("Callax Pg%d", testStamp())
	c, j = pgCall(t, "POST", "/api/characters", tok, pgRogue(name))
	if c != 200 {
		t.Fatalf("create char: %d %v", c, j)
	}
	cal := int(j["character_id"].(float64))
	if c, j := pgCall(t, "POST", base+"/join", tok, map[string]interface{}{"character_id": cal}); c != 200 {
		t.Fatalf("join: %d %v", c, j)
	}
	pgFinish(t, tok, cal)
	pgCall(t, "POST", base+"/ready", tok, nil)
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:00:00Z"})
	pgCall(t, "POST", base+"/ready", gm, nil)
	if c, j := pgCall(t, "POST", base+"/start", gm, nil); c != 200 {
		t.Fatalf("start: %d %v", c, j)
	}
	pgExec(t, `UPDATE characters SET class = 'cleric', subclass = NULL, level = 1, wis = 16, spell_slots_used = '{}'::jsonb,
		known_spells = '["cure-wounds"]'::jsonb, prepared_spells = '["cure-wounds"]'::jsonb,
		inventory = '[{"id":"i1","name":"Holy Symbol","type":"focus","spellcasting_focus":true}]'::jsonb,
		equipped_main_hand = NULL, equipped_off_hand = NULL WHERE id = $1`, cal)

	pgExec(t, `UPDATE characters SET hp = 1 WHERE id = $1`, cal)
	// an unknown target on an act that is aimed at no one, outside a fight: refused, pointing at the description form (every act aimed at a
	// creature takes a story character's name since Dec 13: takesStoryTarget)
	c, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "search", "target": "Carlon", "description": "I look Carlon over"})
	if c != 400 || !strings.Contains(fmt.Sprint(j["problems"]), "name who in description") || strings.Contains(fmt.Sprint(j["problems"]), "()") {
		t.Errorf("an unknown target outside a fight: %d %v", c, j)
	}
	// Brisa's cast: saved
	c, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "cure-wounds", "slot_level": 1,
		"target": "Carlon", "description": "I lay my hands on his wound"})
	if c != 202 || j["submitted"] != true {
		t.Fatalf("a cast at a story NPC by name outside a fight is saved: %d %v", c, j)
	}
	c, j = pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": cal})
	if c != 200 || !strings.Contains(fmt.Sprint(j["resolved"]), "resolved:true") {
		t.Fatalf("the GM resolves it: %d %v", c, j)
	}
	var desc, res string
	db.QueryRow(`SELECT description, COALESCE(result,'') FROM actions WHERE character_id = $1 AND action_type = 'cast' ORDER BY id DESC LIMIT 1`, cal).Scan(&desc, &res)
	if !strings.Contains(desc, "(target: Carlon)") {
		t.Errorf("the cast keeps its story target for the GM: %q (%v)", desc, j)
	}
	var hp int
	db.QueryRow(`SELECT hp FROM characters WHERE id = $1`, cal).Scan(&hp)
	if hp != 1 || !strings.Contains(res, "GM applies it") {
		t.Errorf("a cure at a story NPC healed the caster (hp %d): %q", hp, res)
	}
	// ticket #19: the caster's own name as the one acting is not the target; aimed at, it is
	if got := parseTargetsFromDescription("Day 47. Target: Carlon. Callax climbs up beside him and casts Cure Wounds. Callax's hand glows", cal); len(got) != 0 {
		t.Errorf("the caster named as the one acting was taken as the target: %v", got)
	}
	// a comma after a clause is no list: the name after it is the one acting (Dec 16)
	if got := parseTargetsFromDescription("Before the wagons move, Callax lays her hand on Carlon's dressing and casts Cure Wounds on him with a level 1 slot.", cal); len(got) != 0 {
		t.Errorf("the caster after a clause's comma was taken as the target: %v", got)
	}
	for _, d := range []string{"I cast Cure Wounds on Callax", "Callax casts Bless on Marigold and Callax", "bless Marigold, Callax", "Target: Callax",
		"I cast Bless on Marigold, Wexley, Callax"} {
		if got := parseTargetsFromDescription(d, cal); len(got) != 1 || got[0] != cal {
			t.Errorf("%q: the caster aimed at by name: %v", d, got)
		}
	}
}

func TestStoryTargetText(t *testing.T) {
	if got := storyTarget("I heal him", "Carlon"); got != "I heal him (target: Carlon)" {
		t.Errorf("%q", got)
	}
	if got := storyTarget("I heal carlon", "Carlon"); got != "I heal carlon" {
		t.Errorf("already named: %q", got)
	}
}
