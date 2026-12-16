package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresRoundSubmissionIsCheckedWhenSent (I-PEM-17): a round submission outside a fight is checked by the one check of a turn's steps
// (validateTurnSteps) before it is saved: a cast with no slot of its level left is refused at once, in the player's window, and nothing is saved;
// a cast at another character by id and a spell at someone the server doesn't track, named only in the description, are still saved.
func TestPostgresRoundSubmissionIsCheckedWhenSent(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	_, gm := pgAgent(t, "pg subcheck gm")
	c, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": "Pg Submission Check", "max_players": 3})
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	lobby := int(j["campaign_id"].(float64))
	base := fmt.Sprintf("/api/campaigns/%d", lobby)
	join := func(who string) (int, string) {
		_, tok := pgAgent(t, "pg subcheck "+who)
		c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg %s %d", who, testStamp())))
		if c != 200 {
			t.Fatalf("create %s: %d %v", who, c, j)
		}
		id := int(j["character_id"].(float64))
		if c, j := pgCall(t, "POST", base+"/join", tok, map[string]interface{}{"character_id": id}); c != 200 {
			t.Fatalf("join %s: %d %v", who, c, j)
		}
		pgFinish(t, tok, id)
		pgCall(t, "POST", base+"/ready", tok, nil)
		return id, tok
	}
	ann, annTok := join("Ann")
	ben, benTok := join("Ben")
	cal, calTok := join("Cal")
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:00:00Z"})
	pgCall(t, "POST", base+"/ready", gm, nil)
	if c, j := pgCall(t, "POST", base+"/start", gm, nil); c != 200 || j["round"] == nil {
		t.Fatalf("start: %d %v", c, j)
	}
	for _, id := range []int{ann, ben, cal} {
		pgExec(t, `UPDATE characters SET class = 'cleric', subclass = NULL, level = 1, wis = 16, spell_slots_used = '{}'::jsonb,
			known_spells = '["cure-wounds", "command"]'::jsonb, prepared_spells = '["cure-wounds", "command"]'::jsonb,
			inventory = '[{"id":"i1","name":"Holy Symbol","type":"focus","spellcasting_focus":true}]'::jsonb,
			equipped_main_hand = NULL, equipped_off_hand = NULL WHERE id = $1`, id)
	}
	saved := func(id int) int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM round_submissions WHERE character_id = $1`, id).Scan(&n)
		return n
	}

	// no 1st-level slot left: refused now, with the reason, nothing saved
	pgExec(t, `UPDATE characters SET spell_slots_used = '{"1": 2}'::jsonb WHERE id = $1`, ann)
	c, j = pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "cast", "spell_slug": "cure-wounds", "slot_level": 1,
		"target_id": ben, "description": "I heal Ben"})
	if c != 400 || j["error"] != "invalid_submission" || !strings.Contains(fmt.Sprint(j["problems"]), "spell slot of level 1") {
		t.Errorf("a cast with no slot left is refused at submission: %d %v", c, j)
	}
	if n := saved(ann); n != 0 {
		t.Errorf("a refused submission was saved (%d)", n)
	}
	// the same cast with a slot, at another character by id: saved
	pgExec(t, `UPDATE characters SET spell_slots_used = '{}'::jsonb WHERE id = $1`, ann)
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "cast", "spell_slug": "cure-wounds", "slot_level": 1,
		"target_id": ben, "description": "I heal Ben"}); c != 202 || j["submitted"] != true {
		t.Errorf("a cast at a character of the campaign by id: %d %v", c, j)
	}
	// a target id that is no character of the campaign: refused
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "cast", "spell_slug": "cure-wounds", "slot_level": 1,
		"target_id": 999999999, "description": "I heal a stranger"}); c != 400 || !strings.Contains(fmt.Sprint(j["problems"]), "in this campaign") {
		t.Errorf("a target id outside the campaign: %d %v", c, j)
	}
	// a spell at someone the server doesn't track, named in the description (the GM rules on an NPC): saved, as outside the schedule
	if c, j := pgCall(t, "POST", "/api/action", calTok, map[string]interface{}{"action": "cast", "spell_slug": "command", "slot_level": 1,
		"description": "I cast Command on the innkeeper: Flee!"}); c != 202 {
		t.Errorf("a spell at an NPC named in the description: %d %v", c, j)
	}

	// B1, never lose a turn (Dec 10). A feature with every use spent: refused now, nothing saved
	pgExec(t, `UPDATE characters SET class = 'fighter', class_resources_used = '{"second_wind": 9}'::jsonb WHERE id = $1`, cal)
	before := saved(cal)
	if c, j := pgCall(t, "POST", "/api/action", calTok, map[string]interface{}{"action": "second_wind", "description": "I catch my breath"}); c != 400 ||
		!strings.Contains(fmt.Sprint(j["problems"]), "Second Wind has no uses left") {
		t.Errorf("a feature with no uses left: %d %v", c, j)
	}
	if saved(cal) != before {
		t.Errorf("the refused feature was saved")
	}
	// an item the character doesn't carry: refused now
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "use_item", "item": "Potion of Giant Strength", "description": "I drink it"}); c != 400 ||
		!strings.Contains(fmt.Sprint(j["problems"]), "isn't in your inventory") {
		t.Errorf("an item not carried: %d %v", c, j)
	}
	// no slot left, but the character's own rest waits earlier in the round: saved with a warning, which the GM's view shows
	pgExec(t, `UPDATE characters SET spell_slots_used = '{"1": 2}'::jsonb WHERE id = $1`, ben)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", ben), benTok, map[string]interface{}{"type": "short"}); c != 202 {
		t.Fatalf("Ben's rest saved: %d %v", c, j)
	}
	c, j = pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "cast", "spell_slug": "cure-wounds", "slot_level": 1, "target_id": ann, "description": "I heal Ann"})
	if c != 202 || !strings.Contains(fmt.Sprint(j["warning"]), "will fail unless your rest") || j["replace"] == nil {
		t.Errorf("a slot a waiting rest could give back: %d %v", c, j)
	}
	_, rv := pgCall(t, "GET", base+"/round", gm, nil)
	if !strings.Contains(fmt.Sprint(rv["submissions"]), "will fail unless your rest") {
		t.Errorf("the GM's round view doesn't show the warning: %v", rv["submissions"])
	}
	// a warned turn is replaced by the next story action
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "cast", "spell_slug": "cure-wounds", "slot_level": 1, "target_id": cal, "description": "I heal Cal instead"}); c != 202 {
		t.Errorf("the replacing turn: %d %v", c, j)
	}
	var pendingStory, replaced int
	db.QueryRow(`SELECT COUNT(*) FILTER (WHERE status = 'pending' AND story), COUNT(*) FILTER (WHERE status = 'withdrawn' AND result LIKE 'replaced%') FROM round_submissions WHERE character_id = $1`, ben).Scan(&pendingStory, &replaced)
	if pendingStory != 1 || replaced != 1 {
		t.Errorf("replacing a warned turn: %d pending story steps, %d replaced (want 1 and 1)", pendingStory, replaced)
	}
	// a submitted turn is told about its words as a direct one is (storyTurnNote; story-flow plan stage 7, D1)
	if c, j := pgCall(t, "DELETE", fmt.Sprintf("%s/round?character_id=%d", base, ann), annTok, nil); c != 200 {
		t.Fatalf("withdrawing Ann's turn: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": "Is the ford still passable after the rain?"}); c != 202 ||
		!strings.Contains(fmt.Sprint(j["story_note"]), "names no one in asks") {
		t.Errorf("a submitted question with no asks: %d story_note %v", c, j["story_note"])
	}
}
