package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// I-THISTLE-10, I-THISTLE-11: Bane, Faerie Fire and Slow are cast at a creature of the encounter on every route (POST /api/action and a pending
// turn's step): each target saves, a failure records the effect on it, and the owners read it (an ally's attack against an outlined monster
// has Advantage) until the caster's Concentration ends. A lasting spell only characters hold is still refused at a monster, on both routes,
// before anything is spent.
func TestPostgresHostileSpellsAtACreatureOfTheEncounter(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "hostilefx", 2)
	tok, caster, allyTok, ally, monster := toks[0], chars[0], toks[1], chars[1], mons[0]
	spells := `["bane","faerie-fire","slow","heroism"]`
	pgExec(t, `UPDATE characters SET class = 'bard', subclass = NULL, level = 9, cha = 20, hp = max_hp, concentrating_on = NULL,
		known_spells = $2::jsonb, prepared_spells = $2::jsonb,
		inventory = '[{"id":"i1","name":"Lute","type":"focus","spellcasting_focus":true},{"id":"i2","name":"Component Pouch","type":"focus","spellcasting_focus":true}]'::jsonb WHERE id = $1`, caster, spells)
	ready := func() {
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL, slot_spent_turn = '', spell_slots_used = '{}'::jsonb, concentrating_on = NULL WHERE id = $1`, caster)
		pgExec(t, `DELETE FROM spell_effects WHERE lobby_id = $1`, camp)
		pgTurnTo(t, camp, caster)
	}
	effectOn := func(id int, kind string) bool {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM spell_effects WHERE lobby_id = $1 AND target_id = $2 AND kind = $3`, camp, id, kind).Scan(&n)
		return n > 0
	}
	// cast until the monster fails its save (a goblin against DC 17), at most 12 tries: a refusal fails at once
	castAt := func(slug, kind string) string {
		t.Helper()
		for try := 0; try < 12; try++ {
			ready()
			c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": slug, "slot_level": 3, "target_id": monster,
				"description": "cast " + slug + " at the goblin"})
			res := fmt.Sprint(j["result"]) + fmt.Sprint(j["message"])
			if c != 200 || strings.Contains(res, "Cannot cast") || strings.Contains(res, "creature of the encounter") {
				t.Fatalf("%s at a monster through POST /api/action: %d %q", slug, c, res)
			}
			if effectOn(monster, kind) {
				return res
			}
			if !strings.Contains(res, "Rider Target") {
				t.Fatalf("%s: no save line for the monster: %q", slug, res)
			}
		}
		t.Fatalf("%s: the monster never failed its save in 12 casts", slug)
		return ""
	}
	for _, sp := range []struct{ slug, kind string }{{"bane", "bane"}, {"slow", "slowed"}, {"faerie-fire", "faerie_fire"}} {
		castAt(sp.slug, sp.kind)
	}

	// Faerie Fire is on the monster: an ally's attack against it has Advantage, from the attack owner's row
	pgExec(t, `UPDATE characters SET concentrating_on = 'Faerie Fire' WHERE id = $1`, caster)
	pgExec(t, `UPDATE characters SET action_used = false, attacks_remaining = NULL WHERE id = $1`, ally)
	pgTurnTo(t, camp, ally)
	c, j := pgCall(t, "POST", "/api/action", allyTok, map[string]interface{}{"action": "attack", "target_id": monster})
	if res := fmt.Sprint(j["result"]); c != 200 || !strings.Contains(res, "Advantage (Faerie Fire") {
		t.Errorf("an ally's attack against the outlined monster: %d %q", c, res)
	}
	// the caster's Concentration ends: the monster is no longer outlined
	pgExec(t, `UPDATE characters SET concentrating_on = NULL WHERE id = $1`, caster)
	if outlined(camp, monster) {
		t.Error("the monster is still outlined after the caster's Concentration ended")
	}

	// a lasting spell only characters hold, at a monster: refused on POST /api/action and on a pending turn's step, nothing spent
	ready()
	c, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "heroism", "slot_level": 1, "target_id": monster})
	if res := fmt.Sprint(j["result"]) + fmt.Sprint(j["message"]); !strings.Contains(res, "creature of the encounter") {
		t.Errorf("Heroism at a monster through POST /api/action: %d %q", c, res)
	}
	c, j = pgCall(t, "POST", "/api/pending-turn", tok, map[string]interface{}{"steps": []map[string]interface{}{
		{"action": "cast", "spell_slug": "heroism", "slot_level": 1, "target_id": monster}}})
	if c < 400 || !strings.Contains(fmt.Sprint(j), "creature of the encounter") {
		t.Errorf("Heroism at a monster through a pending turn was not refused at submission: %d %v", c, j)
	}

	// Faerie Fire through a pending turn: submitted off the caster's slot, resolved at it, the save rolled (not refused at the resolve)
	ready()
	raw, _ := json.Marshal(func() []map[string]interface{} {
		var first, rest []map[string]interface{}
		for _, e := range combatEntries(camp) {
			if asInt(e["id"]) == monster {
				first = append(first, e)
			} else if asInt(e["id"]) == caster {
				rest = append([]map[string]interface{}{e}, rest...)
			} else {
				rest = append(rest, e)
			}
		}
		return append(first, rest...)
	}())
	pgExec(t, `UPDATE combat_state SET turn_order = $1, current_turn_index = 0 WHERE lobby_id = $2 AND active = true`, raw, camp)
	if c, j := pgCall(t, "POST", "/api/pending-turn", tok, map[string]interface{}{"steps": []map[string]interface{}{
		{"action": "cast", "spell_slug": "faerie-fire", "slot_level": 1, "target_id": monster, "description": "Faerie Fire at the goblin"}}}); c != 200 {
		t.Fatalf("pending Faerie Fire: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/next", camp), gm, map[string]interface{}{}); c != 200 {
		t.Fatalf("next: %d %v", c, j)
	}
	var status, result string
	db.QueryRow(`SELECT status, COALESCE(result::text,'') FROM pending_turns WHERE character_id = $1 ORDER BY id DESC LIMIT 1`, caster).Scan(&status, &result)
	if status != "resolved" || strings.Contains(result, "Cannot cast") || !strings.Contains(result, "Rider Target") {
		t.Errorf("the pending Faerie Fire at the monster: %s %q", status, result)
	}
}

// Every spell the hostile branch resolves (a save by each target, monsters included) stays out of the characters-only refusal.
func TestHostileSpellsAreNotCharactersOnly(t *testing.T) {
	for slug, h := range hostileEffects {
		if _, _, ok := lastingKindOf(slug); ok {
			t.Errorf("%s (%s) is read as a lasting spell only characters hold, so a cast at a monster is refused", slug, h.Kind)
		}
		if h.Save == "" || h.Kind == "" || h.Rounds <= 0 {
			t.Errorf("%s: incomplete row %+v", slug, h)
		}
	}
}
