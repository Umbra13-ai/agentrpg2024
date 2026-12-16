package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestPostgresCastModeConflict (Corwin, Dec 13: a Forest Gnome's "free" Speak with Animals sent with ritual: true became a Ritual, and
// nothing said the free use was passed over): a cast that asks for two ways of casting at once (a free use, a Ritual, a higher spell
// slot) is refused before anything is spent, naming both choices, on POST /api/action and when a turn's step is sent; each way alone
// casts as before, and a cast with a slot says what it spent and that its free uses are untouched.
func TestPostgresCastModeConflict(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "castmode", 1)
	tok, caster := toks[0], chars[0]
	origin, _ := json.Marshal(recFor(t, "gnome", map[string]string{"lineage": "forest", "spellcasting_ability": "wis"}))
	pgExec(t, `UPDATE characters SET class = 'bard', subclass = NULL, level = 5, cha = 16, wis = 14, origin = $2::jsonb, species = 'gnome',
		spell_slots_used = '{}'::jsonb, species_uses = '{}'::jsonb,
		inventory = '[{"id":"i1","name":"Lute","type":"focus","spellcasting_focus":true}]'::jsonb WHERE id = $1`, caster, string(origin))
	pgExec(t, `UPDATE combat_state SET active = false WHERE lobby_id = $1`, camp)
	if o := originSpellsOf(caster)["speak-with-animals"]; o.FreeMax == 0 {
		t.Fatalf("the Forest Gnome has no free Speak with Animals: %+v", o)
	}
	state := func() string {
		var uses, slots string
		var rounds int64
		db.QueryRow(`SELECT COALESCE(species_uses,'{}')::text, COALESCE(spell_slots_used,'{}')::text FROM characters WHERE id = $1`, caster).Scan(&uses, &slots)
		db.QueryRow(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp).Scan(&rounds)
		return fmt.Sprintf("uses %s, slots %s, clock %d", uses, slots, rounds)
	}
	cast := func(fields map[string]interface{}) (int, string) {
		t.Helper()
		pgNewBeat(t, gm, camp, "The moment passes.") // a new exploration beat
		body := map[string]interface{}{"action": "cast", "spell_slug": "speak-with-animals"}
		for k, v := range fields {
			body[k] = v
		}
		c, j := pgCall(t, "POST", "/api/action", tok, body)
		return c, fmt.Sprint(j["result"], j["message"], j["error"])
	}

	// two ways at once: refused, nothing spent, both choices named
	for _, tc := range []struct {
		name   string
		fields map[string]interface{}
		want   []string
	}{
		{"free and a Ritual", map[string]interface{}{"description": "one of my free uses", "ritual": true}, []string{"a free use (Forest Gnome)", "a Ritual", "not both"}},
		{"free and a higher slot", map[string]interface{}{"description": "free", "slot_level": 2}, []string{"a free use (Forest Gnome)", "a level 2 spell slot"}},
		{"a Ritual and a higher slot", map[string]interface{}{"ritual": true, "slot_level": 2}, []string{"a Ritual", "a level 2 spell slot", "own level"}},
	} {
		before := state()
		c, res := cast(tc.fields)
		for _, w := range tc.want {
			if !strings.Contains(res, w) {
				t.Errorf("%s: the refusal doesn't say %q: %d %s", tc.name, w, c, res)
			}
		}
		if !strings.Contains(res, "Nothing was spent") || strings.Contains(res, "Cast Speak with Animals") {
			t.Errorf("%s: not refused: %d %s", tc.name, c, res)
		}
		if after := state(); after != before {
			t.Errorf("%s: a refusal spent something: %s -> %s", tc.name, before, after)
		}
	}

	// a sent turn's step is checked the same way when it is sent
	step := func(desc string, ritual bool, slot int) ptStep {
		var s ptStep
		s.Action, s.Description, s.Ritual, s.SlotLevel = "cast", desc, ritual, slot
		return s
	}
	sp := srdSpellsMemory["speak-with-animals"]
	if why := ptSlotProblem(caster, sp, "speak-with-animals", step("free", true, 0)); !strings.Contains(why, "not both") {
		t.Errorf("a step asking for a free use and a Ritual: %q", why)
	}
	if why := ptSlotProblem(caster, sp, "speak-with-animals", step("free", false, 0)); why != "" {
		t.Errorf("a step asking for a free use alone: %q", why)
	}
	if why := ptSlotProblem(caster, sp, "speak-with-animals", step("", true, 0)); why != "" {
		t.Errorf("a step asking for a Ritual alone: %q", why)
	}

	// each way alone
	if c, res := cast(map[string]interface{}{"description": "free"}); c != 200 || !strings.Contains(res, "Forest Gnome: no spell slot") {
		t.Errorf("a free use: %d %s", c, res)
	}
	slots := func() string {
		var s string
		db.QueryRow(`SELECT COALESCE(spell_slots_used,'{}')::text FROM characters WHERE id = $1`, caster).Scan(&s)
		return s
	}
	before := slots()
	if c, res := cast(map[string]interface{}{"ritual": true}); c != 200 || !strings.Contains(res, "Ritual") {
		t.Errorf("a Ritual: %d %s", c, res)
	}
	if after := slots(); after != before {
		t.Errorf("a Ritual spent a slot: %s -> %s", before, after)
	}
	c, res := cast(map[string]interface{}{})
	if c != 200 || !strings.Contains(res, "a level 1 spell slot spent: 3 of 4 left") || !strings.Contains(res, "free uses of it (Forest Gnome) are untouched") {
		t.Errorf("a cast with a slot doesn't say what it spent and the free uses left: %d %s", c, res)
	}

	// a class's free cast: a Ranger's Favored Enemy Hunter's Mark is cast at level 1, so a higher slot with it is two ways at once
	pgExec(t, `UPDATE characters SET class = 'ranger', level = 5, origin = '{}'::jsonb WHERE id = $1`, caster)
	if why := ptSlotProblem(caster, srdSpellsMemory["hunters-mark"], "hunters-mark", step("favored enemy", false, 2)); !strings.Contains(why, "a free use (Favored Enemy)") || !strings.Contains(why, "level 2 spell slot") {
		t.Errorf("Favored Enemy with slot_level 2: %q", why)
	}
	if why := ptSlotProblem(caster, srdSpellsMemory["hunters-mark"], "hunters-mark", step("favored enemy", false, 1)); strings.Contains(why, "both") {
		t.Errorf("Favored Enemy at the spell's own level is one way: %q", why)
	}
}

// TestCastLevelSaid: the one reading of the slot level a cast names, slot_level's text included.
func TestCastLevelSaid(t *testing.T) {
	for desc, want := range map[string]int{
		"I cast it at level 3": 3, "at 4th level": 4, "using a level 5 slot": 5, "with a 2nd level slot": 2,
		"I cast it" + castLevelText(6): 6, "I cast it": 0, "a level of 3 cats": 0,
	} {
		if got := castLevelSaid(desc); got != want {
			t.Errorf("castLevelSaid(%q) = %d, want %d", desc, got, want)
		}
	}
}

// TestNoOtherCastLevelReading: the slot level a cast names is read only by castLevelSaid; a second reading of "at level N" drifts
// from the one the conflict check reads (the cast once read its own copy of the patterns).
func TestNoOtherCastLevelReading(t *testing.T) {
	fragments := []string{`at level (\d`, `using (?:a )?level (\d`, `with (?:a )?level (\d`, `(\d+)(?:st|nd|rd|th) level`}
	files, _ := os.ReadDir(".")
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") || f.Name() == "cast_mode_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f.Name())
		for _, frag := range fragments {
			if strings.Contains(string(b), frag) {
				t.Errorf("%s reads a cast's slot level itself (%s): castLevelSaid (cast_mode_2024.go) is the one reading", f.Name(), frag)
			}
		}
	}
}
