package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// castClockTable: a scheduled campaign, its story clock, and a caster readied for any one spell.
func castClockTable(t *testing.T) (lobby int, gm string, ann, ben int, prepare func(slug string), clock func() int64) {
	t.Helper()
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, _, _, _ = scheduledPair(t, "Pg Cast Clock", "")
	prepare = func(slug string) {
		sp := srdSpellsMemory[slug]
		known := fmt.Sprintf(`[%q]`, slug)
		inv, _ := json.Marshal([]map[string]interface{}{{"name": "Component Pouch", "quantity": 1}, {"name": "Costly " + sp.Material, "quantity": 1, "value": 50000}})
		pgExec(t, `UPDATE characters SET class = $2, subclass = NULL, level = 17, intl = 18, wis = 18, cha = 18, known_spells = $3::jsonb, prepared_spells = $3::jsonb,
			inventory = $4::jsonb, spell_slots_used = '{}'::jsonb WHERE id = $1`, ann, strings.ToLower(sp.Classes[0]), known, string(inv))
	}
	clock = func() int64 { return storyRoundsOf(lobby) }
	return
}

// TestPostgresLongCastMovesTheClock (2024 PHB, Longer Casting Times: such a spell takes its minutes or hours to cast): outside a fight a
// spell with a casting time of 1 minute or more moves the story clock by it, once, and says so; a refused cast moves nothing.
func TestPostgresLongCastMovesTheClock(t *testing.T) {
	_, _, ann, _, prepare, clock := castClockTable(t)
	var slugs []string
	for slug, sp := range srdSpellsMemory {
		if castingMinutes(sp.CastingTime) > 0 && len(sp.Classes) > 0 {
			slugs = append(slugs, slug)
		}
	}
	sort.Strings(slugs)
	if len(slugs) < 30 {
		t.Fatalf("the spells with a long casting time: %v", slugs)
	}
	cast := 0
	for _, slug := range slugs {
		prepare(slug)
		before := clock()
		out := fmt.Sprint(resolveAction("cast", "", ann, slug))
		moved := clock() - before
		if !strings.Contains(out, "Cast "+srdSpellsMemory[slug].Name) { // refused for a reason of its own: the clock stands still
			if moved != 0 {
				t.Errorf("%s was refused and still moved the clock %d rounds: %.200s", slug, moved, out)
			}
			t.Logf("%s not cast: %.160s", slug, out)
			continue
		}
		cast++
		if want := int64(castingMinutes(srdSpellsMemory[slug].CastingTime) * 10); moved != want || !strings.Contains(out, "Story clock advanced") {
			t.Errorf("%s (%s) moved the clock %d rounds, want %d: %.300s", slug, srdSpellsMemory[slug].CastingTime, moved, want, out)
		}
	}
	if cast < 25 {
		t.Errorf("only %d of %d long casts went through", cast, len(slugs))
	}

	// no slot left: refused, nothing moves
	prepare("animate-dead")
	pgExec(t, `UPDATE characters SET spell_slots_used = '{"1":9,"2":9,"3":9,"4":9,"5":9,"6":9,"7":9,"8":9,"9":9}'::jsonb WHERE id = $1`, ann)
	before := clock()
	if out := fmt.Sprint(resolveAction("cast", "", ann, "animate-dead")); clock() != before || strings.Contains(out, "Story clock") {
		t.Errorf("a cast with no slot left moved the clock %d rounds: %s", clock()-before, out)
	}
}

// TestPostgresAreaRitualMovesTheClock: a Ritual the GM casts through gm/aoe-cast takes its casting time and 10 minutes on the story
// clock, as a player's does. An area spell with a slot moves none there: the GM also uses the route for a spell cast earlier that goes
// off now (a Glyph of Warding).
func TestPostgresAreaRitualMovesTheClock(t *testing.T) {
	lobby, gm, ann, ben, prepare, clock := castClockTable(t)
	prepare("alarm")
	before := clock()
	c, j := pgCall(t, "POST", "/api/gm/aoe-cast", gm, map[string]interface{}{"campaign_id": lobby, "caster_id": ann, "spell_slug": "alarm", "ritual": true, "target_ids": []int{ben}})
	if moved := clock() - before; c != 200 || moved != 110 || !strings.Contains(fmt.Sprint(j["story_clock"]), "Story clock advanced 11 minutes") {
		t.Errorf("Alarm as a Ritual by gm/aoe-cast: %d, moved %d rounds (want 110), story_clock %v", c, moved, j["story_clock"])
	}
	prepare("glyph-of-warding")
	before = clock()
	c, j = pgCall(t, "POST", "/api/gm/aoe-cast", gm, map[string]interface{}{"campaign_id": lobby, "caster_id": ann, "spell_slug": "glyph-of-warding", "target_ids": []int{ben}})
	if moved := clock() - before; c != 200 || moved != 0 || j["story_clock"] != nil {
		t.Errorf("Glyph of Warding by gm/aoe-cast: %d, moved %d rounds (want 0): %v", c, moved, j)
	}
}
