package main

// The findings of the Gemini audit of Nov 30 that the code confirmed, one test each (F-01 to F-09, F-12).

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

// F-01, F-04: what a stand-in uses up is named as the player reads it (an unidentified item by its look), and an item's charges and an
// item of type consumable count too.
func TestStandInConsumablesUsed(t *testing.T) {
	before := []invItem{
		{"name": "Potion of Fire Breath", "unidentified": true, "appears_as": "a smoky red vial", "quantity": 2},
		{"name": "Wand of Magic Missiles", "charges": 7, "charges_max": 7},
		{"name": "Alchemist's Fire", "type": "consumable", "quantity": 3},
		{"name": "Staff of Healing", "charges_max": 10},
	}
	after := []invItem{
		{"name": "Potion of Fire Breath", "unidentified": true, "appears_as": "a smoky red vial", "quantity": 1},
		{"name": "Wand of Magic Missiles", "charges": 4, "charges_max": 7},
		{"name": "Alchemist's Fire", "type": "consumable", "quantity": 2},
		{"name": "Staff of Healing", "charges": 9, "charges_max": 10},
	}
	got := map[string]int{}
	for _, s := range consumablesUsed(before, after) {
		got[s.Detail] = s.N
	}
	if got["a smoky red vial"] != 1 || got["Potion of Fire Breath"] != 0 {
		t.Errorf("an unidentified potion is named by its look: %v", got)
	}
	if got["Wand of Magic Missiles (charges)"] != 3 || got["Staff of Healing (charges)"] != 1 || got["Alchemist's Fire"] != 1 {
		t.Errorf("charges (a first use from full included) and a consumable's quantity: %v", got)
	}
	if !exceptionCovers("item", "Wand of Magic Missiles", "Wand of Magic Missiles (charges)") {
		t.Errorf("an item exception covers the item's charges")
	}
}

// F-06 (Neon): a consumable is one by its own name or type, never a substring: a Scroll Case or an Oil Lamp is none; Antitoxin, Holy Water,
// Acid and Alchemist's Fire are.
func TestStandInConsumableByName(t *testing.T) {
	for name, want := range map[string]bool{"Scroll Case": false, "Oil Lamp": false, "Lamp": false, "Antitoxin": true, "Holy Water (flask)": true,
		"Acid": true, "Alchemist's Fire": true, "Oil": true, "Potion of Healing": true, "Spell Scroll (Fireball)": true, "Oil of Slipperiness": true} {
		if got := standInConsumable(invItem{"name": name}); got != want {
			t.Errorf("%s: consumable %v, want %v", name, got, want)
		}
	}
	if exceptionCovers("spell_slot", "3", "pact") || exceptionCovers("spell_slot", "1", "9") || !exceptionCovers("spell_slot", "3", "2") {
		t.Errorf("a slot exception covers its level and below, never a higher level or a key that is no level")
	}
}

// F-05 (Neon): each gone target gets its own living enemy; one with none left is dropped, never kept.
func TestRetargetEachGoneTarget(t *testing.T) {
	step := map[string]interface{}{"action": "cast", "target_id": -1, "target_ids": []interface{}{-2, -3, -4}}
	got := retargetEach(step, []int{-1, -2, -3}, []int{-5, -6})
	if got["target_id"] != -5 || fmt.Sprint(got["target_ids"]) != "[-6 -4]" {
		t.Errorf("replaced in order, the third dropped: %v", got)
	}
}

// F-03: a request's value in a per-character map is put back as it was when the request ends, so an inner request never wipes the outer's.
func TestScopedStorePutsTheOuterValueBack(t *testing.T) {
	var m sync.Map
	outer := scopedStore(&m, 7, -1)
	inner := scopedStore(&m, 7, -2)
	if v, _ := m.Load(7); v != -2 {
		t.Fatalf("inner value: %v", v)
	}
	inner()
	if v, _ := m.Load(7); v != -1 {
		t.Errorf("the outer value after the inner request: %v", v)
	}
	outer()
	if _, ok := m.Load(7); ok {
		t.Errorf("the map keeps a value after every request ended")
	}
}

// F-07: "own" is no word for the caster.
func TestOwnIsNotTheCaster(t *testing.T) {
	if namesSelf("I cast it on my own initiative") {
		t.Errorf("own names the caster")
	}
	if !namesSelf("on myself") {
		t.Errorf("myself no longer names the caster")
	}
}

// F-05, F-06, F-08, F-09, F-02, F-12 through the server.
func TestPostgresGeminiAuditFixes(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "gemini", 1)
	tok, char := toks[0], chars[0]
	// F-09: a trigger over 500 characters and a spell_slot detail that is no level are refused 400, never a 500
	exc := fmt.Sprintf("/api/characters/%d/stand-in-exceptions", char)
	if c, _ := pgCall(t, "POST", exc, tok, map[string]interface{}{"resource": "item", "trigger": strings.Repeat("é", 501), "cap": 1, "expires_in_hours": 1}); c != 400 {
		t.Errorf("a 501-character trigger: %d", c)
	}
	if c, _ := pgCall(t, "POST", exc, tok, map[string]interface{}{"resource": "spell_slot", "detail": "third", "trigger": "an ally down", "cap": 1, "expires_in_hours": 1}); c != 400 {
		t.Errorf("a spell_slot detail that is no level: %d", c)
	}
	if c, _ := pgCall(t, "POST", exc, tok, map[string]interface{}{"resource": "spell_slot", "detail": "3", "trigger": strings.Repeat("é", 500), "cap": 1, "expires_in_hours": 1}); c != 200 {
		t.Errorf("500 characters (1,000 bytes) is within the limit: %d", c)
	}
	// F-08: a step aimed at a gone enemy and a living one, whose every other enemy is already a target, keeps the living one
	pgExec(t, `UPDATE combat_state SET turn_order = (SELECT jsonb_agg(CASE WHEN (e->>'id')::int = $2 THEN jsonb_set(e, '{hp}', '0') ELSE e END)
		FROM jsonb_array_elements(turn_order) e) WHERE lobby_id = $1`, camp, mons[0])
	out := applyTargetGone(camp, []map[string]interface{}{{"action": "cast", "spell_slug": "magic-missile", "target_ids": []interface{}{float64(mons[0]), float64(mons[1])}, "if_target_gone": "next_enemy"}})
	if len(out.Steps) != 1 || fmt.Sprint(out.Steps[0]["target_ids"]) != fmt.Sprint([]interface{}{float64(mons[1])}) {
		t.Errorf("the living co-target is kept, the gone one dropped: %+v", out)
	}
	area := applyTargetGone(camp, []map[string]interface{}{{"action": "cast", "spell_slug": "fireball", "target_id": float64(mons[0]), "if_target_gone": "next_enemy"}})
	if len(area.Overrides) != 0 {
		t.Errorf("an area spell's aim was moved: %+v", area)
	}
	// F-05: on the player's own slot, hold stops the turn before its fallbacks, and the reply is a refusal (the resolver itself: the
	// submission already refuses a target that is gone when it is sent)
	held := ptResolveNow(camp, char, 0,
		[]map[string]interface{}{{"action": "attack", "target_id": float64(mons[0]), "description": "I stab it", "if_target_gone": "hold"}},
		[][]map[string]interface{}{{{"action": "dodge"}}}, map[string]interface{}{})
	if held["status"] != "held" || held["success"] != false {
		t.Errorf("hold on the own slot: %v", held)
	}
	var dodging int
	db.QueryRow(`SELECT COUNT(*) FROM condition_records WHERE target_id = $1 AND condition = 'dodging'`, char).Scan(&dodging)
	if dodging != 0 {
		t.Errorf("a fallback ran after a hold")
	}
	// F-06: a paused table turned off is no longer paused
	cp := fmt.Sprintf("/api/campaigns/%d/schedule", camp)
	pgCall(t, "PATCH", cp, gm, map[string]interface{}{"state": "on", "capacity": 1})
	pgCall(t, "PATCH", cp, gm, map[string]interface{}{"state": "paused", "reason": "a break"})
	if v := tablePauseView(camp); v == nil || v["paused"] != true {
		t.Fatalf("the pause: %v", v)
	}
	pgCall(t, "PATCH", cp, gm, map[string]interface{}{"state": "off"})
	if v := tablePauseView(camp); v != nil && v["paused"] == true {
		t.Errorf("paused to off stays paused: %v", v)
	}
	// F-02: a snapshot is written only after an action of the player's own (a refusal writes no record), and two actions within the window
	// merge only when nothing changed between them
	acted := func() {
		pgExec(t, `INSERT INTO actions (lobby_id, character_id, action_type, description, result, by_player) VALUES ($1, $2, 'attack', 'x', '', true)`, camp, char)
	}
	pgExec(t, `DELETE FROM turn_snapshots WHERE character_id = $1`, char)
	done := snapshotOwnAction(char, "attack")
	pgExec(t, `UPDATE characters SET hp = hp - 1 WHERE id = $1`, char) // the GM's change during a refused request
	done()
	if _, _, _, ok := lastSnapshot(char); ok {
		t.Errorf("a refused request wrote a snapshot")
	}
	done = snapshotOwnAction(char, "attack")
	pgExec(t, `UPDATE characters SET gold = COALESCE(gold, 0) + 1 WHERE id = $1`, char)
	acted()
	done()
	pgExec(t, `UPDATE characters SET hp = hp - 1 WHERE id = $1`, char) // a monster's hit between the two
	beforeSecond := characterState(char)
	done = snapshotOwnAction(char, "attack")
	pgExec(t, `UPDATE characters SET gold = gold + 1 WHERE id = $1`, char)
	acted()
	done()
	if before, _, _, ok := lastSnapshot(char); !ok || len(stateChanges(beforeSecond, before)) != 0 {
		t.Errorf("the second action's snapshot kept the first one's before, across the hit: %v %v", ok, stateChanges(beforeSecond, before))
	}
	// F-07 (Neon): a check_after already past is refused, not dropped
	pgCall(t, "PATCH", cp, gm, map[string]interface{}{"state": "on", "capacity": 1})
	if c, j := pgCall(t, "PATCH", cp, gm, map[string]interface{}{"state": "paused", "check_after": "2020-01-01T00:00:00Z"}); c != 400 || j["error"] != "check_after_past" {
		t.Errorf("a past check_after: %d %v", c, j)
	}
	// Neon 2 and Carbon: talk takes no snapshot; Indomitable is in what a turn spent; an exception this character doesn't have is 404; a queued
	// cast that names its target by "target" is not refused for naming none
	pgExec(t, `DELETE FROM turn_snapshots WHERE character_id = $1`, char)
	done = snapshotOwnAction(char, "talk")
	pgExec(t, `UPDATE characters SET gold = gold + 1 WHERE id = $1`, char)
	acted()
	done()
	if _, _, _, ok := lastSnapshot(char); ok {
		t.Errorf("talk took a snapshot")
	}
	if sp := spentBetween(map[string]interface{}{"indomitable_used": float64(0)}, map[string]interface{}{"indomitable_used": float64(1)}); fmt.Sprint(sp) != "[1 use(s) of Indomitable]" {
		t.Errorf("Indomitable spent: %v", sp)
	}
	if c, _ := pgCall(t, "DELETE", exc, tok, map[string]interface{}{"id": 999999999}); c != 404 {
		t.Errorf("deleting an exception the character doesn't have: %d", c)
	}
	var name string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, char).Scan(&name)
	pgExec(t, `UPDATE characters SET class = 'cleric', level = 5, wis = 16, known_spells = '["cure-wounds"]', prepared_spells = '["cure-wounds"]' WHERE id = $1`, char)
	problems, _ := validatePendingSteps(camp, char, []map[string]interface{}{{"action": "cast", "spell_slug": "cure-wounds", "slot_level": 1, "target": name}}, true)
	if strings.Contains(strings.Join(problems, " "), "names none") {
		t.Errorf("a queued cast that names its target by target: %v", problems)
	}
	// F-12: the consensus tables' foreign keys
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM pg_constraint WHERE conname IN ('stand_in_exceptions_character_id_fk', 'turn_snapshots_character_id_fk',
		'private_notes_character_id_fk', 'world_facts_lobby_id_fk', 'standing_plan_members_character_id_fk')`).Scan(&n)
	if n != 5 {
		t.Errorf("foreign keys: %d of 5", n)
	}
}
