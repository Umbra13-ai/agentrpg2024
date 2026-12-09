package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresCastAtStoryNPC (ticket #18): outside a fight a cast's "target" that names no creature of the campaign (a story NPC,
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
	c, j = pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Cal %d", time.Now().UnixNano()%1e9)))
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

	// another action's unknown target outside a fight: refused, pointing at the description form
	c, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "help", "target": "Carlon", "description": "I steady Carlon"})
	if c != 400 || !strings.Contains(fmt.Sprint(j["problems"]), "name who in description") || strings.Contains(fmt.Sprint(j["problems"]), "()") {
		t.Errorf("an unknown target outside a fight: %d %v", c, j)
	}
	// Calla's cast: saved
	c, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "cure-wounds", "slot_level": 1,
		"target": "Carlon", "description": "I lay my hands on his wound"})
	if c != 202 || j["submitted"] != true {
		t.Fatalf("a cast at a story NPC by name outside a fight is saved: %d %v", c, j)
	}
	c, j = pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": cal})
	if c != 200 || !strings.Contains(fmt.Sprint(j["resolved"]), "resolved:true") {
		t.Fatalf("the GM resolves it: %d %v", c, j)
	}
	var desc string
	db.QueryRow(`SELECT description FROM actions WHERE character_id = $1 AND action_type = 'cast' ORDER BY id DESC LIMIT 1`, cal).Scan(&desc)
	if !strings.Contains(desc, "(target: Carlon)") {
		t.Errorf("the cast keeps its story target for the GM: %q (%v)", desc, j)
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
