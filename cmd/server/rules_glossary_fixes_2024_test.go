package main

import (
	"fmt"
	"strings"
	"testing"
)

// Fixes from the Rules Glossary audit (docs/rules/ledger/rules_glossary.tsv, Dec 5 2026), each named by its ledger id.

// SRD-GL-Unconscious-2, -3: a character that drops to 0 Hit Points drops what it holds and falls Prone, and the Prone stays when a
// heal brings it back (it used to follow from the Hit Points only).
func TestPostgresDownedCharacterStaysProne(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "downprone", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	c := chars[0]
	pgExec(t, `UPDATE characters SET equipped_main_hand = 'dagger', hp = 0 WHERE id = $1`, c)
	characterDown(c)
	pgExec(t, `UPDATE characters SET hp = 5 WHERE id = $1`, c)
	if !hasCondition(c, "prone") {
		t.Errorf("healed from 0 Hit Points: not Prone (conditions %v)", getCharConditions(c))
	}
	var main string
	db.QueryRow(`SELECT COALESCE(equipped_main_hand, '') FROM characters WHERE id = $1`, c).Scan(&main)
	if main != "" {
		t.Errorf("still holding %q after dropping to 0 Hit Points", main)
	}
}

// SRD-GL-LongRest-5, SRD-GL-ShortRest-11: a player's Long Rest needs 1 Hit Point, and no rest starts during a fight; the GM's own
// request is its ruling.
func TestPostgresRestNeedsHPAndNoFight(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "restfight", 1)
	c := chars[0]
	rest := func(tok, kind string) (int, map[string]interface{}) {
		return pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", c), tok, map[string]interface{}{"type": kind})
	}
	if code, j := rest(toks[0], "short"); code != 409 || j["error"] != "rest_in_fight" {
		t.Errorf("a Short Rest mid-fight: %d %v", code, j)
	}
	if code, j := rest(toks[0], "long"); code != 409 || j["error"] != "rest_in_fight" {
		t.Errorf("a Long Rest mid-fight: %d %v", code, j)
	}
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `UPDATE characters SET hp = 0 WHERE id = $1`, c)
	if code, j := rest(toks[0], "long"); code != 409 || j["error"] != "needs_1_hit_point" {
		t.Errorf("a Long Rest at 0 Hit Points: %d %v", code, j)
	}
	if code, j := rest(gm, "long"); code != 200 {
		t.Errorf("the GM's own Long Rest for the character: %d %v", code, j)
	}
}

// SRD-GL-Prone-3: standing up costs half your Speed, so at Speed 0 you can't stand.
func TestPostgresNoStandingAtSpeedZero(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "standzero", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The net holds."})
	c := chars[0]
	addCondition(camp, c, condAdd{Condition: "prone", Source: "test"})
	addCondition(camp, c, condAdd{Condition: "restrained", Source: "test", Force: true})
	if code, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"character_id": c, "action": "stand"}); code != 409 || j["error"] != "speed_zero" {
		t.Errorf("standing at Speed 0: %d %v", code, j)
	}
}

// SRD-GL-Grappled-3, Charmed-2, Charmed-3: a stat-block grapple or charm (a condition record whose SourceID is the monster) names its
// grappler and charmer: the charmed character can't attack the monster or cast at it, and the monster's Charisma checks at it have
// Advantage.
func TestPostgresMonsterGrappleAndCharmSource(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, monsters := pgFightWith(t, "charmsrc", 1)
	c, m := chars[0], monsters[0]
	addCondition(camp, c, condAdd{Condition: "grappled", Source: "Giant Crab's Claw", SourceID: m, Force: true})
	if g, ok := grapplerOf(camp, c); !ok || g != m {
		t.Errorf("grapplerOf a stat-block grapple: %d %v, want %d", g, ok, m)
	}
	addCondition(camp, c, condAdd{Condition: "charmed", Source: "Vampire's Charm", SourceID: m, Force: true})
	if !charmedBy(camp, c, m) {
		t.Fatalf("a monster's charm record isn't read")
	}
	atk := attackCtx{lobby: camp, attacker: c, target: m, name: "Dagger"}
	if lost, why := atk.blocked(); !lost || why == "" {
		t.Errorf("a charmed character attacking its charmer: lost %v %q", lost, why)
	}
	if why := charmSpellRefusal(c, srdSpellsMemory["fire-bolt"], fmt.Sprintf("Fire Bolt at %s", creatureName(camp, m))); why == "" {
		castTargets.Store(c, []int{m})
		defer castTargets.Delete(c)
		if why = charmSpellRefusal(c, srdSpellsMemory["fire-bolt"], "Fire Bolt"); why == "" {
			t.Errorf("a charmed character's Fire Bolt at its charmer isn't refused")
		}
	}
	w := checkCtx{lobby: camp, who: m, ability: "cha", targetID: c}.sources()
	if !w.hasAdv("Charmed target") {
		t.Errorf("the monster charmer's Charisma check at the charmed: %v", w.Adv)
	}
}

// SRD-GL-Blindsight-3, Truesight-4: Blindsight sees an Invisible creature only within its range (Feral Senses: 30 feet); with no
// battle map (distance 0) the GM places them, and the sense counts.
func TestSeesUnseenWithinRange(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "blindrange", 1)
	c := chars[0]
	pgExec(t, `UPDATE characters SET class = 'Ranger', level = 18 WHERE id = $1`, c)
	if !hasFeralSenses(c) {
		t.Skip("Feral Senses isn't read from class and level on this build")
	}
	if !seesUnseen(camp, c, 25) || !seesUnseen(camp, c, 0) {
		t.Errorf("Feral Senses within 30 feet (or no map) doesn't see the Invisible")
	}
	if seesUnseen(camp, c, 60) {
		t.Errorf("Feral Senses sees an Invisible creature 60 feet away")
	}
}

// SRD-GL-Hide-3, Hide-5: a hidden target is Invisible to an attacker; hiding ends on a spell with a Verbal component (not a Subtle
// one) or on words said aloud, not on a whisper.
func TestPostgresHiddenIsInvisibleAndEndsOnSound(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, monsters := pgFightWith(t, "hidesound", 1)
	c := chars[0]
	atk := attackCtx{lobby: camp, attacker: monsters[0], target: c, targetConds: []string{"hidden"}}
	if !atk.targetInvisibleToAttacker() {
		t.Errorf("a hidden target isn't Invisible to the attacker")
	}
	hide := func() { addCharacterCondition(c, "hidden") }
	hide()
	soundEndsHidden(camp, c, "speak", "", "\"Over here,\" I whisper.", nil)
	if !hasCondition(c, "hidden") {
		t.Errorf("a whisper ended hiding")
	}
	soundEndsHidden(camp, c, "speak", "", "\"Over here!\"", nil)
	if hasCondition(c, "hidden") {
		t.Errorf("words said aloud didn't end hiding")
	}
	hide()
	soundEndsHidden(camp, c, "cast", "fire-bolt", "subtle Fire Bolt", []string{"subtle"})
	if !hasCondition(c, "hidden") {
		t.Errorf("a Subtle spell ended hiding")
	}
	soundEndsHidden(camp, c, "cast", "fire-bolt", "Fire Bolt", nil)
	if hasCondition(c, "hidden") {
		t.Errorf("a spell with a Verbal component didn't end hiding")
	}
}

// SRD-GL-Frightened-2: with no battle map a Frightened creature's source is assumed in sight, so its ability checks have
// Disadvantage (they had none without a map).
func TestPostgresFrightenedChecksWithoutAMap(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, monsters := pgFightWith(t, "frightchk", 1)
	addCondition(camp, chars[0], condAdd{Condition: "frightened", Source: "Dragon's Frightful Presence", SourceID: monsters[0], Force: true})
	if _, onMap := activeEncounterMap(camp); onMap {
		t.Skip("the fixture has a battle map")
	}
	check := func() checkWhy {
		return (checkCtx{lobby: camp, who: chars[0], ability: "wis", skill: "perception"}).sources()
	}
	if w := check(); !w.Disadvantage() || !strings.Contains(strings.Join(w.Dis, ";"), "GM decides") {
		t.Errorf("a Frightened character's check without a map: want Disadvantage assumed until the GM decides, got %v", w.Dis)
	}
	// Matt, Dec 5: the server can't tell, so it hands the question to the GM as an open item (GM status), like every other mechanic it can't run
	asked := func() bool {
		items, _, err := gmOpenItems(camp, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range items {
			if e.Entry == frightenedSightEntry && len(e.Targets) == 1 {
				return true
			}
		}
		return false
	}
	if !asked() {
		t.Fatalf("the GM's open items don't ask about the Frightened character's line of sight")
	}
	path := fmt.Sprintf("/api/campaigns/%d/frightened-sight", camp)
	if c, _ := pgCall(t, "POST", path, toks[0], map[string]interface{}{"creature_id": chars[0], "in_sight": false}); c != 403 {
		t.Errorf("a player ruled on line of sight: %d", c)
	}
	if c, r := pgCall(t, "POST", path, gm, map[string]interface{}{"creature_id": chars[0], "in_sight": false}); c != 200 {
		t.Fatalf("the GM's ruling: %d %v", c, r)
	}
	if w := check(); w.Disadvantage() {
		t.Errorf("the GM ruled the source out of sight, but the check still has Disadvantage: %v", w.Dis)
	}
	if asked() {
		t.Errorf("the inbox still asks after the GM ruled")
	}
	if c, _ := pgCall(t, "POST", path, gm, map[string]interface{}{"creature_id": chars[0], "in_sight": true}); c != 200 {
		t.Fatalf("the GM's second ruling: %d", c)
	}
	if w := check(); !w.Disadvantage() || strings.Contains(strings.Join(w.Dis, ";"), "GM decides") {
		t.Errorf("the GM ruled the source in sight: %v", w.Dis)
	}
	// a new source of fear asks again
	addCondition(camp, chars[0], condAdd{Condition: "frightened", Source: "Cause Fear", Force: true})
	check() // the next roll that has to assume asks
	if !asked() {
		t.Errorf("a new source of fear didn't ask the GM again")
	}
	if c, _ := pgCall(t, "POST", path, gm, map[string]interface{}{"creature_id": chars[0]}); c != 400 {
		t.Errorf("a ruling without in_sight: %d", c)
	}
}

// SRD-GL-Frightened-3: a step that brings the mover closer to the source of its fear is refused; one that keeps or widens the
// distance isn't.
func TestCloserToFear(t *testing.T) {
	me := mapToken{ID: 1, Name: "Wren", Size: 1, Position: mapSquare{X: 0, Y: 0}}
	dragon := mapToken{ID: -5, Name: "Dragon", Size: 1, Position: mapSquare{X: 6, Y: 0}}
	fears := []mapToken{dragon}
	if who := closerToFear(me, mapSquare{X: 0, Y: 0}, mapSquare{X: 1, Y: 0}, fears); who != "Dragon" {
		t.Errorf("a step toward the dragon: %q", who)
	}
	if who := closerToFear(me, mapSquare{X: 0, Y: 0}, mapSquare{X: 0, Y: 1}, fears); who != "" {
		t.Errorf("a step that keeps the distance: %q", who)
	}
	if who := closerToFear(me, mapSquare{X: 1, Y: 0}, mapSquare{X: 0, Y: 0}, fears); who != "" {
		t.Errorf("a step away: %q", who)
	}
}

// SRD-GL-Invisible-3, OpportunityAttacks-1: an Invisible creature isn't seen by a creature without a sense that perceives it, so it
// provokes no Opportunity Attack from it and isn't a target for its "a creature you can see" spell.
func TestPostgresInvisibleUnseenByReactorAndCaster(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, monsters := pgFightWith(t, "invisreact", 1)
	c, m := chars[0], monsters[0]
	if !reactorSees(camp, m, c, 5) {
		t.Fatalf("a visible character isn't seen by the monster beside it")
	}
	addCondition(camp, c, condAdd{Condition: "invisible", Source: "Invisibility", Force: true})
	if seesUnseen(camp, m, 5) {
		t.Skip("the fixture's monster sees the Invisible")
	}
	if reactorSees(camp, m, c, 5) {
		t.Errorf("an Invisible character leaving the monster's reach is seen by it")
	}
	if !spellNeedsSight(srdSpellsMemory["hold-person"]) {
		t.Errorf("Hold Person isn't read as needing sight")
	}
	if !invisibleTo(camp, m, c, 30) {
		t.Errorf("invisibleTo: the Invisible character is seen")
	}
}

// SRD-GL-HeroicInspiration-1: use_inspiration on an attack spends Heroic Inspiration to reroll a missed attack roll (it did nothing).
func TestPostgresInspirationRerollsAMissedAttack(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, monsters := pgFightWith(t, "inspatk", 1)
	c := chars[0]
	pgExec(t, `UPDATE characters SET inspiration = true WHERE id = $1`, c)
	for i := 0; i < 20; i++ {
		inspiredAttack.Store(c, true)
		atk := attackCtx{lobby: camp, attacker: c, target: monsters[0], name: "Dagger", bonus: -30, melee: true, weapon: true}
		_, _, note := atk.roll()
		inspiredAttack.Delete(c)
		var still bool
		db.QueryRow(`SELECT COALESCE(inspiration, false) FROM characters WHERE id = $1`, c).Scan(&still)
		if !still {
			if !strings.Contains(note, "Heroic Inspiration") {
				t.Errorf("inspiration spent without the reroll note: %q", note)
			}
			return
		}
	}
	t.Errorf("twenty attacks at -30 never spent Heroic Inspiration on a miss")
}

// SRD-GL-Ready-7, Ready-8: readying a spell needs a casting time of an action, spends its slot at the Ready, and holds it with
// Concentration; if that Concentration ends first, firing finds the spell gone.
func TestPostgresReadiedSpellSpendsAndConcentrates(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, monsters := pgFightWith(t, "readyspell", 1)
	tok, c := toks[0], chars[0]
	pgExec(t, `UPDATE characters SET class = 'bard', subclass = NULL, level = 5, cha = 16, known_spells = '["hold-person","healing-word"]'::jsonb,
		prepared_spells = '["hold-person","healing-word"]'::jsonb, concentrating_on = NULL, action_used = false, bonus_action_used = false WHERE id = $1`, c)
	pgTurnTo(t, camp, c)
	ready := func(slug string) (int, map[string]interface{}) {
		return pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"character_id": c, "action": "ready", "spell_slug": slug, "target_id": monsters[0],
			"description": "trigger: the goblin raises its bow; action: cast at it"})
	}
	if code, j := ready("healing-word"); code == 200 && j["success"] != false {
		t.Errorf("readying a Bonus Action spell: %d %v", code, j)
	}
	_, _, usedBefore := castSlot(c, "bard", 5, 2)
	if code, j := ready("hold-person"); code != 200 || j["success"] == false {
		t.Fatalf("ready Hold Person: %d %v", code, j)
	}
	if _, _, used := castSlot(c, "bard", 5, 2); used != usedBefore+1 {
		t.Errorf("the Ready didn't spend the level 2 slot: used %d, was %d", used, usedBefore)
	}
	var on string
	db.QueryRow(`SELECT COALESCE(concentrating_on, '') FROM characters WHERE id = $1`, c).Scan(&on)
	if on != "Readied Hold Person" {
		t.Errorf("concentrating on %q, want the readied spell", on)
	}
	pgExec(t, `UPDATE characters SET concentrating_on = NULL WHERE id = $1`, c) // the Concentration breaks
	if code, j := fireReadied(c, camp, "test"); code != 409 || j["error"] != "readied_spell_lost" {
		t.Errorf("firing after the Concentration broke: %d %v", code, j)
	}
}
