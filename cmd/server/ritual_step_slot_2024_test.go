package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresRitualStepNeedsNoSlot (I-THISTLE-18): a turn sent with a Ritual spell cast as a Ritual (the word "ritual", or the feature word)
// is not refused for a slot when it is sent: a Ritual takes none, as the cast itself rules. The same spell cast the ordinary way still is.
func TestPostgresRitualStepNeedsNoSlot(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "pg ritual step player")
	_, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Ritual %d", time.Now().UnixNano()%1e9)))
	char := int(j["character_id"].(float64)) // a Rogue: no spell slots at all
	sp, ok := srdSpellsMemory["detect-magic"]
	if !ok || !sp.IsRitual {
		t.Fatalf("Detect Magic is not a Ritual spell here: %v %v", ok, sp.IsRitual)
	}
	step := func(desc string, features ...string) ptStep {
		var s ptStep
		s.Action, s.Description, s.Features = "cast", desc, features
		return s
	}
	if why := ptSlotProblem(char, sp, "detect-magic", step("I perform the ritual of Detect Magic")); why != "" {
		t.Errorf("a Ritual cast by the word was refused: %s", why)
	}
	if why := ptSlotProblem(char, sp, "detect-magic", step("", "ritual")); why != "" {
		t.Errorf("a Ritual cast by the feature word was refused: %s", why)
	}
	if why := ptSlotProblem(char, sp, "detect-magic", step("I cast Detect Magic")); !strings.Contains(why, "needs a spell slot") {
		t.Errorf("an ordinary cast without a slot was not refused: %q", why)
	}
	if sh, ok := srdSpellsMemory["shield"]; ok && !sh.IsRitual {
		if why := ptSlotProblem(char, sh, "shield", step("ritual shield")); why == "" {
			t.Error("a spell that isn't a Ritual was let through by the word ritual")
		}
	}
}

// TestPostgresRitualFieldAndStepHint: a player says a Ritual cast with "ritual": true, as the GM's cast does, on POST /api/action and in a
// sent turn's step (no slot needed). A step's unknown field is refused without the pending turn's character_id hint unless the step
// carries character_id or campaign_id, and the refusal ends with one period.
func TestPostgresRitualFieldAndStepHint(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "ritualfield", 1)
	tok, caster := toks[0], chars[0]
	pgExec(t, `UPDATE characters SET class = 'bard', subclass = NULL, level = 5, cha = 16, known_spells = '["detect-magic"]'::jsonb, prepared_spells = '["detect-magic"]'::jsonb,
		inventory = '[{"id":"i1","name":"Lute","type":"focus","spellcasting_focus":true}]'::jsonb WHERE id = $1`, caster)
	pgTurnTo(t, camp, caster)
	// in a fight a Ritual is refused: it takes 10 minutes longer (SRD-GL-Ritual-2)
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "detect-magic", "ritual": true}); c == 200 && !strings.Contains(fmt.Sprint(j["result"]), "can't be cast as a Ritual in a fight") {
		t.Errorf("a Ritual cast in a fight: %d %v", c, j)
	}
	pgExec(t, `UPDATE combat_state SET active = false WHERE lobby_id = $1`, camp)
	var before int64
	db.QueryRow(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp).Scan(&before)
	c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "detect-magic", "ritual": true})
	if res := fmt.Sprint(j["result"]); c != 200 || !strings.Contains(res, "Cast Detect Magic") || !strings.Contains(res, "Ritual: 10 minutes longer, no spell slot used") {
		t.Errorf("ritual: true on POST /api/action: %d %v", c, j)
	}
	var after int64
	db.QueryRow(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp).Scan(&after)
	if after-before != 100 {
		t.Errorf("a Ritual moved the story clock %d rounds, want 100 (10 minutes)", after-before)
	}
	pgExec(t, `UPDATE combat_state SET active = true WHERE lobby_id = $1`, camp)
	var s ptStep
	s.Action, s.Ritual = "cast", true
	if why := ptSlotProblem(caster, srdSpellsMemory["detect-magic"], "detect-magic", s); why != "" {
		t.Errorf("a step with ritual: true was refused for a slot: %s", why)
	}
	_, p := ptDecodeStep(map[string]interface{}{"action": "cast", "rituel": true})
	if p == nil || strings.Contains(p.Message, "top of the pending turn") || !strings.Contains(p.Message, `did you mean "ritual"`) {
		t.Errorf("a step's misspelled field: %+v", p)
	}
	_, p = ptDecodeStep(map[string]interface{}{"action": "dodge", "campaign_id": camp})
	if p == nil || !strings.Contains(p.Message, "top of the pending turn") {
		t.Errorf("a step's campaign_id: %+v", p)
	}
	c, j = pgCall(t, "POST", "/api/pending-turn", tok, map[string]interface{}{"steps": []interface{}{map[string]interface{}{"action": "dodge", "rituel": true}}})
	if msg := fmt.Sprint(j["message"]); c != 400 || strings.Contains(msg, "..") {
		t.Errorf("a sent turn with a misspelled step field: %d %q", c, msg)
	}
}
