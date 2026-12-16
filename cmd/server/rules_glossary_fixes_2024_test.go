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
	// The owner, Dec 5: the server can't tell, so it hands the question to the GM as an open item (GM status), like every other mechanic it can't run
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
	me := mapToken{ID: 1, Name: "Lark", Size: 1, Position: mapSquare{X: 0, Y: 0}}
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

// pgLineMap puts a one-row battle map with these tokens on the campaign (the GM's PUT, with the revision it needs).
func pgLineMap(t *testing.T, gm string, camp int, toks ...mapToken) {
	t.Helper()
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	_, state := pgCall(t, "GET", cp+"/battle-map", gm, nil)
	req := map[string]interface{}{"map": encounterMap{Grid: []string{"............"}, Tokens: toks}, "forced_movement": true}
	if rev, ok := state["revision"].(string); ok {
		req["confirmation"] = rev
	}
	if c, r := pgCall(t, "PUT", cp+"/battle-map", gm, req); c != 200 {
		t.Fatalf("put map: %d %v", c, r)
	}
}

// SRD-GL-Help-6 (PHB p.369: the same): Assist an Attack Roll distracts "an enemy within 5 feet of you". On a battle map an enemy
// farther away is refused, and nothing is spent; without a map the GM places the creatures.
func TestPostgresHelpNeedsTheEnemyWithin5Feet(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, monsters := pgFightWith(t, "help5", 1)
	hero, m := chars[0], monsters[0]
	help := func() actionOutcome {
		helpTargets.Store(hero, helpReq{Enemy: m})
		defer helpTargets.Delete(hero)
		return helpAction(hero, "")
	}
	pgLineMap(t, gm, camp, mapToken{ID: hero, Name: "hero", Position: mapSquare{0, 0}, Size: 1}, mapToken{ID: m, Name: "foe", Position: mapSquare{4, 0}, Size: 1})
	if o := help(); !o.Refused() {
		t.Errorf("Help against an enemy 20 feet away: %q, want a refusal", o.String())
	}
	pgLineMap(t, gm, camp, mapToken{ID: hero, Name: "hero", Position: mapSquare{0, 0}, Size: 1}, mapToken{ID: m, Name: "foe", Position: mapSquare{1, 0}, Size: 1})
	if o := help(); o.Refused() {
		t.Errorf("Help against an enemy 5 feet away was refused: %q", o.String())
	}
}

// SRD-GL-UnarmedStrike-9 (PHB p.377: the same): a grapple "is possible only if ... you have a hand free to grab it". A character with
// a weapon in one hand and a Shield in the other can't grapple; a Shove needs no free hand.
func TestPostgresGrappleNeedsAFreeHand(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, monsters := pgFightWith(t, "grabhand", 1)
	hero, m := chars[0], monsters[0]
	_ = camp
	pgExec(t, `UPDATE characters SET equipped_main_hand = 'Longsword', equipped_off_hand = '', equipped_shield = true WHERE id = $1`, hero)
	attackTargets.Store(hero, m)
	defer attackTargets.Delete(hero)
	if o := playerUnarmedOption(hero, "grapple", ""); !o.Refused() || !strings.Contains(o.String(), "hand free") {
		t.Errorf("a grapple with a Longsword and a Shield in hand: %q, want a refusal that names the free hand", o.String())
	}
	if o := playerUnarmedOption(hero, "shove", ""); o.Refused() {
		t.Errorf("a Shove with both hands full was refused: %q", o.String())
	}
}

// SRD-GL-Falling-1/2 (PHB p.367, same as the SRD; DMG: nothing more): 1d6 per 10 feet fallen, at most 20d6 (a 5-foot fall deals none),
// and the creature lands Prone unless it takes no damage from the fall: the GM's falling damage and a fall the server runs alike.
func TestPostgresFallProneOnlyWithDamage(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "fallprone", 1)
	hero := chars[0]
	pgExec(t, `UPDATE characters SET hp = 200, max_hp = 200 WHERE id = $1`, hero)
	prone := func() bool { return len(recordsOf(camp, hero, "prone")) > 0 }
	fall := func(feet int) map[string]interface{} {
		t.Helper()
		c, r := pgCall(t, "POST", "/api/gm/falling-damage", gm, map[string]interface{}{"campaign_id": camp, "character_id": hero, "distance_feet": feet})
		if c != 200 {
			t.Fatalf("falling damage %d ft: %d %v", feet, c, r)
		}
		return r
	}
	if r := fall(5); asInt(r["final_damage"]) != 0 || prone() {
		t.Errorf("a 5-foot fall: %v damage, prone %v; want none and not Prone", r["final_damage"], prone())
	}
	if r := fall(30); asInt(r["final_damage"]) == 0 || !prone() {
		t.Errorf("a 30-foot fall: %v damage, prone %v; want damage and Prone", r["final_damage"], prone())
	}
	endConditionRecords(recordsOf(camp, hero, "prone"))
	if fallCharacter(hero, 5, "test"); prone() {
		t.Errorf("a 5-foot fall the server runs left the character Prone")
	}
	if fallCharacter(hero, 30, "test"); !prone() {
		t.Errorf("a 30-foot fall the server runs: not Prone")
	}
}

// SRD-GL-ArmorTraining-2/3 (PHB p.361: the same): untrained Light, Medium or Heavy armor gives Disadvantage on Strength and Dexterity
// D20 Tests and no spellcasting, including a Reaction order's spell; an untrained Shield only gives no AC bonus.
func TestPostgresArmorTrainingShieldAndCasting(t *testing.T) {
	testPostgres(t)
	_, _, _, chars, _ := pgFightWith(t, "armortrain", 1)
	hero := chars[0]
	pgExec(t, `UPDATE characters SET equipped_armor = '', equipped_shield = true, armor_proficiencies = '' WHERE id = $1`, hero)
	if isWearingNonProficientArmor(hero) {
		t.Errorf("an untrained Shield counted as untrained armor (Disadvantage and no spells)")
	}
	pgExec(t, `UPDATE characters SET equipped_armor = 'Chain Mail', equipped_shield = false, armor_proficiencies = 'light' WHERE id = $1`, hero)
	if !isWearingNonProficientArmor(hero) {
		t.Fatalf("Chain Mail without Heavy armor training: not counted")
	}
	if got := castableSpellsWhere(hero, func(SRDSpell) bool { return true }); len(got) != 0 {
		t.Errorf("a caster in untrained armor still lists spells to cast: %v", got)
	}
}

// SRD-GL-Dodge-2 (PHB p.366-367: the same): the Dodge's benefits end "if your Speed is 0", from any source: a speed_zero rider
// too, not only Grappled or Restrained.
func TestPostgresDodgeEndsAtSpeedZero(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "dodge0", 1)
	hero := chars[0]
	addCharacterCondition(hero, "dodging")
	if !dodgeActive(hero) {
		t.Fatalf("a Dodge with nothing else: not active")
	}
	addCondition(camp, hero, condAdd{Condition: "speed_zero", Source: "test rider", Force: true})
	if dodgeActive(hero) {
		t.Errorf("a Dodge at Speed 0 (a speed_zero rider) still gives its benefits")
	}
}

// SRD-GL-Charmed-3 (PHB p.363, book check Dec 5): the charmer has Advantage on "any ability check to interact socially" with the
// charmed creature: the Influence Checks table's skills (Animal Handling, a Wisdom skill, too) and a bare Charisma check, not a
// check that isn't social (Insight).
func TestPostgresCharmerSocialChecks(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, monsters := pgFightWith(t, "charmsocial", 1)
	hero, m := chars[0], monsters[0]
	addCondition(camp, m, condAdd{Condition: "charmed", Source: "Charm Person", SourceID: hero, Force: true})
	has := func(ability, skill string) bool {
		w := (checkCtx{lobby: camp, who: hero, ability: ability, skill: skill, targetID: m}).sources()
		return strings.Contains(strings.Join(w.Adv, ";"), "Charmed target")
	}
	for _, c := range []struct {
		ability, skill string
		want           bool
	}{{"cha", "persuasion", true}, {"cha", "deception", true}, {"wis", "animal handling", true}, {"cha", "", true}, {"wis", "insight", false}} {
		if got := has(c.ability, c.skill); got != c.want {
			t.Errorf("the charmer's %s (%s) check at the charmed: Advantage %v, want %v", c.ability, c.skill, got, c.want)
		}
	}
}

// SRD-GL-Charmed-2 (PHB p.363, book check Dec 5): a charmed creature "can't attack the charmer or target the charmer with damaging
// abilities or magical effects": a charmed monster's save spell aimed at its charmer is stopped before anything is rolled, like its attack.
func TestPostgresCharmedMonsterSpellAtCharmer(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, monsters := pgFightWith(t, "charmmon", 1)
	hero, m := chars[0], monsters[0]
	addCondition(camp, m, condAdd{Condition: "charmed", Source: "Charm Monster", SourceID: hero, Force: true})
	before := characterHP(hero)
	lines := resolveMonsterSpell(nil, camp, m, creatureName(camp, m), "Sacred Flame", 0, 13, 5, []int{hero}, false, true, "") // a save spell: the attack check doesn't see it
	if !strings.Contains(strings.Join(lines, " "), "Charmed") {
		t.Errorf("a charmed monster's Sacred Flame at its charmer: %v, want it stopped (Charmed)", lines)
	}
	if after := characterHP(hero); after != before {
		t.Errorf("the charmer took damage: %d -> %d", before, after)
	}
}

// SRD-GL-Hide-5 (PHB p.369, book check Dec 5): the Invisible condition from Hide ends when the creature casts a spell with a Verbal
// component: a hidden monster's too. And the GM can end a hidden monster's hiding (overrule-hide with its negative id).
func TestPostgresHiddenMonsterEndsOnVerbalAndOverrule(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, monsters := pgFightWith(t, "hidemon", 1)
	hero, m := chars[0], monsters[0]
	pgExec(t, `UPDATE characters SET hp = 200, max_hp = 200 WHERE id = $1`, hero)
	hidden := func() bool { return hasCond(creatureConditions(camp, m), "hidden") }
	addCondition(camp, m, condAdd{Condition: "hidden", Source: "Hide", Force: true})
	resolveMonsterSpell(nil, camp, m, creatureName(camp, m), "Sacred Flame", 0, 13, 5, []int{hero}, false, true, "")
	if hidden() {
		t.Errorf("a hidden monster cast Sacred Flame (V) and is still hidden")
	}
	addCondition(camp, m, condAdd{Condition: "hidden", Source: "Hide", Force: true})
	if c, r := pgCall(t, "POST", "/api/gm/overrule-hide", gm, map[string]interface{}{"campaign_id": camp, "character_id": m, "reason": "the guard spots it"}); c != 200 {
		t.Fatalf("the GM's overrule of a monster's hiding: %d %v", c, r)
	}
	if hidden() {
		t.Errorf("the GM overruled the monster's hiding and it is still hidden")
	}
}

// SRD-GL-OpportunityAttacks-1 (PHB p.371, book check Dec 5): an Opportunity Attack needs "a creature that you can see" leaving your
// reach: in darkness a reactor without Darkvision doesn't see the mover, the same reading as an attack roll's (lightOrAreaHides).
func TestPostgresNoOpportunityAttackInDarkness(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, monsters := pgFightWith(t, "oadark", 1)
	hero, m := chars[0], monsters[0]
	pgExec(t, `UPDATE characters SET species = 'Human', darkvision_range = 0 WHERE id = $1`, hero) // the fixture's character has Darkvision 120
	if !reactorSees(camp, hero, m, 5) {
		t.Fatalf("in the default light the character doesn't see the monster beside it")
	}
	if c, r := pgCall(t, "POST", "/api/gm/set-lighting", gm, map[string]interface{}{"campaign_id": camp, "lighting": "darkness"}); c != 200 {
		t.Fatalf("set lighting: %d %v", c, r)
	}
	if reactorSees(camp, hero, m, 5) {
		t.Errorf("a Human in darkness sees the monster leaving its reach (an Opportunity Attack it can't make)")
	}
}

// SRD-GL-Grappled-4, Grappling-10 (PHB p.367, book check Dec 5): a grappler "can drag or carry you when it moves, but every foot of
// movement costs it 1 extra foot unless you are Tiny or two or more sizes smaller"; and the condition ends "if the distance between
// the Grappled target and the grappler exceeds the grapple's range". A character's move drags the creature it grapples (each foot
// costs 2); a map change that leaves the two farther apart than the grapple's range ends it.
func TestPostgresGrapplerDragsAndGrappleEndsOutOfRange(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, monsters := pgFightWith(t, "dragrange", 1)
	hero, m := chars[0], monsters[0]
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	pgLineMap(t, gm, camp, mapToken{ID: hero, Name: "hero", Position: mapSquare{3, 0}, Size: 1}, mapToken{ID: m, Name: "foe", Position: mapSquare{4, 0}, Size: 1})
	addCondition(camp, m, condAdd{Condition: "grappled", Source: fmt.Sprintf("Grapple #%d", hero), SourceID: hero, Force: true})
	f, _ := readFight(db, camp)
	pgExec(t, `UPDATE combat_state SET current_turn_index=$1 WHERE lobby_id=$2`, idxOfID(f, hero), camp)
	pgExec(t, `UPDATE characters SET movement_remaining = 30 WHERE id = $1`, hero)
	body := map[string]interface{}{"character_id": hero, "path": []mapSquare{{2, 0}}}
	c, pv := pgCall(t, "POST", cp+"/battle-map/preview", toks[0], body)
	if c != 200 || asInt(pv["cost_ft"]) != 10 {
		t.Errorf("a 5-foot step dragging a grappled creature: preview %d, cost %v ft, want 10", c, pv["cost_ft"])
	}
	body["confirmation"] = pv["confirmation"]
	if c, r := pgCall(t, "POST", cp+"/battle-map/move", toks[0], body); c != 200 {
		t.Fatalf("the move: %d %v", c, r)
	}
	mm, _ := activeEncounterMap(camp)
	if tk, _ := mm.token(m); tk.Position != (mapSquare{3, 0}) {
		t.Errorf("the grappled creature wasn't dragged: at %v, want {3 0}", tk.Position)
	}
	if len(recordsOf(camp, m, "grappled")) == 0 {
		t.Fatalf("the grapple ended on a drag")
	}
	// the GM puts the grappled creature 20 feet away: the grapple ends
	pgLineMap(t, gm, camp, mapToken{ID: hero, Name: "hero", Position: mapSquare{2, 0}, Size: 1}, mapToken{ID: m, Name: "foe", Position: mapSquare{6, 0}, Size: 1})
	if len(recordsOf(camp, m, "grappled")) != 0 {
		t.Errorf("the grappled creature is 20 feet from its grappler and still Grappled")
	}
}

// SRD-GL-Cover-2 (PHB p.364, book check Dec 5): Half Cover +2 to AC and Dexterity saves, Three-Quarters +5, Total Cover "can't be
// targeted directly". A monster can have cover (the GM's POST /campaigns/{id}/cover), and declared Total Cover refuses attacks and
// targeted spells, a character's and a monster's, before anything is spent.
func TestPostgresCoverForMonstersAndTotalCover(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, monsters := pgFightWith(t, "cover", 1)
	hero, m := chars[0], monsters[0]
	cp := fmt.Sprintf("/api/campaigns/%d/cover", camp)
	base := armorClassOf(camp, m)
	if c, r := pgCall(t, "POST", cp, gm, map[string]interface{}{"creature_id": m, "cover": "three-quarters"}); c != 200 {
		t.Fatalf("the GM gives a monster Three-Quarters Cover: %d %v", c, r)
	}
	if ac := armorClassOf(camp, m); ac != base+5 {
		t.Errorf("a monster behind Three-Quarters Cover has AC %d, want %d", ac, base+5)
	}
	if c, _ := pgCall(t, "POST", cp, toks[0], map[string]interface{}{"creature_id": m, "cover": "none"}); c != 403 {
		t.Errorf("a player set a monster's cover: %d, want 403", c)
	}
	if c, r := pgCall(t, "POST", cp, gm, map[string]interface{}{"creature_id": m, "cover": "full"}); c != 200 {
		t.Fatalf("the GM gives a monster Total Cover: %d %v", c, r)
	}
	if why := attackRangeProblem(camp, hero, m, "attack with my longsword"); !strings.Contains(why, "Total Cover") {
		t.Errorf("an attack at a monster behind Total Cover: %q, want it refused", why)
	}
	if why := spellRangeProblem(camp, hero, spellOf("fire bolt"), []int{m}); !strings.Contains(why, "Total Cover") {
		t.Errorf("Fire Bolt at a monster behind Total Cover: %q, want it refused", why)
	}
	if c, r := pgCall(t, "POST", cp, gm, map[string]interface{}{"creature_id": m, "cover": "none"}); c != 200 {
		t.Fatalf("the GM removes the monster's cover: %d %v", c, r)
	}
	if ac := armorClassOf(camp, m); ac != base {
		t.Errorf("a monster with no cover has AC %d, want %d", ac, base)
	}
	if c, r := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/cover", hero), toks[0], map[string]interface{}{"cover": "full"}); c != 200 || r["applied"] != false {
		t.Fatalf("the player claims Total Cover (the GM confirms it: settled plan Q6): %d %v", c, r)
	}
	if c, r := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/cover", hero), gm, map[string]interface{}{"cover": "full"}); c != 200 || r["applied"] != true {
		t.Fatalf("the GM confirms Total Cover: %d %v", c, r)
	}
	before := characterHP(hero)
	lines := resolveMonsterSpell(nil, camp, m, creatureName(camp, m), "Sacred Flame", 0, 13, 5, []int{hero}, false, true, "")
	if !strings.Contains(strings.Join(lines, " "), "Total Cover") {
		t.Errorf("a monster's Sacred Flame at a character behind Total Cover: %v, want it refused", lines)
	}
	if after := characterHP(hero); after != before {
		t.Errorf("the character behind Total Cover took damage: %d -> %d", before, after)
	}
}

// SRD-GL-Attack-2 (PHB p.361 and p.25, book check Dec 5): "You can either equip or unequip one weapon when you make an attack as part
// of this action", before or after it (SRD-GL-Attack-3), besides the turn's one free object interaction. A fighter with Extra Attack
// has the free one and one with each attack, which may come before that attack.
func TestPostgresWeaponInteractionWithEachAttack(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "equipatk", 1)
	hero := chars[0]
	f, _ := readFight(db, camp)
	pgExec(t, `UPDATE combat_state SET current_turn_index=$1 WHERE lobby_id=$2`, idxOfID(f, hero), camp)
	pgExec(t, `UPDATE characters SET class='Fighter', level=5, action_used=false, attacks_remaining=NULL, turn_uses='{}'::jsonb WHERE id=$1`, hero)
	if weaponInteractionUsed(hero) {
		t.Fatalf("a fresh turn has no weapon interaction left")
	}
	markWeaponInteraction(hero) // the free one: draws a weapon before attacking
	if weaponInteractionUsed(hero) {
		t.Errorf("the free interaction spent before any attack: the first attack's, which may come before it (SRD-GL-Attack-3), is refused")
	}
	pgExec(t, `UPDATE characters SET equipped_main_hand='dagger', equipped_off_hand=NULL, equipped_shield=false WHERE id=$1`, hero)
	unequip := func() int {
		c, _ := pgCall(t, "POST", "/api/characters/unequip-weapon", toks[0], map[string]interface{}{"character_id": hero, "slot": "main_hand"})
		return c
	}
	if c := unequip(); c != 200 {
		t.Errorf("putting the dagger away before the first attack (that attack's interaction): %d, want 200", c)
	}
	if !weaponInteractionUsed(hero) {
		t.Errorf("the free one and the first attack's used, no attack made: there is still one left")
	}
	pgExec(t, `UPDATE characters SET equipped_main_hand='dagger' WHERE id=$1`, hero)
	if c := unequip(); c != 409 {
		t.Errorf("a third weapon interaction before any attack: %d, want 409", c)
	}
	consumeAttackAction(hero) // the first attack of the Attack action (Extra Attack: two)
	if weaponInteractionUsed(hero) {
		t.Errorf("after the first attack, the second attack's interaction (before it) is refused")
	}
	if c := unequip(); c != 200 {
		t.Errorf("putting the dagger away before the second attack: %d, want 200", c)
	}
	consumeAttackAction(hero) // the second attack
	if !weaponInteractionUsed(hero) {
		t.Errorf("two attacks made, the free one and both attacks' interactions used: one is still left")
	}
}

// SRD-GL-AreaOfEffect-5, -6, -7, -8 (PHB p.361-362 and the shape entries, book check Dec 5): a character aims a Sphere at a grid
// square; a wall between the point of origin and a creature keeps that creature out of the area (a character's area and a monster's);
// a point aimed through a wall the caster can't see past comes into being on the wall's near side.
func TestPostgresAreaAtAPointAndWallsBlockIt(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, monsters := pgFightWith(t, "aoepoint", 2)
	hero, ally, m := chars[0], chars[1], monsters[0]
	fireball := spellOf("fireball")
	if fireball.AoEShape != "sphere" || fireball.AoESize != 20 {
		t.Fatalf("Fireball's area: %q %d", fireball.AoEShape, fireball.AoESize)
	}
	put := func(row string, heroX, allyX, mX int) {
		t.Helper()
		cp := fmt.Sprintf("/api/campaigns/%d", camp)
		_, state := pgCall(t, "GET", cp+"/battle-map", gm, nil)
		req := map[string]interface{}{"forced_movement": true, "map": encounterMap{Grid: []string{row}, Tokens: []mapToken{
			{ID: hero, Name: "hero", Position: mapSquare{heroX, 0}, Size: 1}, {ID: ally, Name: "ally", Position: mapSquare{allyX, 0}, Size: 1},
			{ID: m, Name: "foe", Position: mapSquare{mX, 0}, Size: 1}}}}
		if rev, ok := state["revision"].(string); ok {
			req["confirmation"] = rev
		}
		if c, r := pgCall(t, "PUT", cp+"/battle-map", gm, req); c != 200 {
			t.Fatalf("put map: %d %v", c, r)
		}
	}
	has := func(ids []int, id int) bool {
		for _, x := range ids {
			if x == id {
				return true
			}
		}
		return false
	}
	// an open map: the Sphere at an empty square reaches the monster 5 ft away and not the hero 40 ft away
	put("....................", 0, 19, 9)
	ids, _, _, why := characterAreaAtPoint(camp, hero, fireball, []int{8, 0})
	if why != "" || !has(ids, m) || has(ids, hero) || has(ids, ally) {
		t.Errorf("Fireball at the empty square (8, 0): %v %q, want only the monster", ids, why)
	}
	// a wall at (6, 0): the ally at (5, 0) and the monster at (9, 0) are 15 ft from the origin (8, 0) and (5,0) is behind the wall
	put("......#.............", 0, 5, 9)
	if kept, _ := areaFilter(camp, hero, fireball, []int{m, ally}); has(kept, ally) || !has(kept, m) {
		t.Errorf("a character's Fireball centred on the monster: kept %v, want the ally behind the wall left out", kept)
	}
	all, _ := monsterSpellArea(camp, m, fireball, pointToken(mapSquare{8, 0}), nil)
	if has(all, ally) {
		t.Errorf("a monster's Fireball at (8, 0): %v, want the ally behind the wall left out", all)
	}
	// the hero aims through the wall at (9, 0): the point is on the near side, (5, 0), and the monster beyond the wall is out
	ids, at, note, why := characterAreaAtPoint(camp, hero, fireball, []int{9, 0})
	if why != "" || at != (mapSquare{5, 0}) || !strings.Contains(note, "near side") || has(ids, m) || !has(ids, ally) || has(ids, hero) {
		t.Errorf("Fireball aimed through the wall: %v at %v note %q refusal %q, want the near side (5, 0) holding the ally only (the hero is 25 ft away)", ids, at, note, why)
	}
}

// SRD-GL-HeroicInspiration-1 (PHB p.11 and its sidebar, book check Dec 5): Heroic Inspiration rerolls a die right after it is rolled
// and the new roll is used; with Advantage or Disadvantage "one of those dice, not both". use_inspiration rerolls only a failed d20 (the
// lower of two) and is spent only then: a success keeps it, on a check and a save alike.
func TestPostgresInspirationRerollsOneDieAndOnlyThenIsSpent(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "inspone", 1)
	hero := chars[0]
	held := func() bool {
		var v bool
		db.QueryRow(`SELECT COALESCE(inspiration,false) FROM characters WHERE id = $1`, hero).Scan(&v)
		return v
	}
	pgExec(t, `UPDATE characters SET inspiration = true WHERE id = $1`, hero)
	cc := checkCtx{lobby: camp, who: hero, ability: "wis"}
	if res := (checkRoll{Final: 18, R1: 18, Kind: "normal"}).resolve(cc, checkAfter{Bonus: 0, DC: 10, Inspiration: true}); res.InspirationSpent || !held() {
		t.Errorf("a check that succeeded spent Heroic Inspiration: %+v, held %v", res, held())
	}
	res := (checkRoll{Final: 7, R1: 2, R2: 7, Kind: "advantage"}).resolve(cc, checkAfter{Bonus: 0, DC: 40, Inspiration: true})
	if !res.InspirationRerolled || held() || res.D20 < 7 || !strings.Contains(strings.Join(res.Changes, " "), "lower die") {
		t.Errorf("a failed check with Advantage (2 and 7): %+v, held %v; want the 2 rerolled, the 7 kept (d20 at least 7), and Inspiration spent", res, held())
	}
	pgExec(t, `UPDATE characters SET inspiration = true WHERE id = $1`, hero)
	easy := saveCtx{lobby: camp, saver: hero, ability: "wis", dc: 1, inspiration: true}
	if r := easy.roll(); !r.Success || easy.inspirationUsed || !held() {
		t.Errorf("a saving throw against DC 1: success %v, Inspiration used %v, held %v; want it kept", r.Success, easy.inspirationUsed, held())
	}
	hard := saveCtx{lobby: camp, saver: hero, ability: "wis", dc: 60, inspiration: true}
	if hard.roll(); !hard.inspirationUsed || held() {
		t.Errorf("a failed saving throw: Inspiration used %v, held %v; want it spent on the reroll", hard.inspirationUsed, held())
	}
}

// SRD-GL-Cube-1, -2 (PHB p.364, book check Dec 5): a Cube's point of origin lies on a face and its size is the side. A Cube aimed at a
// square has that square on its near face and extends away from the caster; one "originating from you" sits beside the caster.
// Before, a monster's Cube aimed at a square was a radius around it.
func TestPostgresCubeAimedAtASquare(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, monsters := pgFightWith(t, "cubeat", 2)
	hero, ally, m := chars[0], chars[1], monsters[0]
	cube := SRDSpell{Name: "Test Cube", AoEShape: "cube", AoESize: 10, Range: "60 feet", Description: "a 10-foot Cube within range"}
	pgLineMap(t, gm, camp, mapToken{ID: m, Name: "foe", Position: mapSquare{0, 0}, Size: 1}, mapToken{ID: hero, Name: "hero", Position: mapSquare{7, 0}, Size: 1},
		mapToken{ID: ally, Name: "ally", Position: mapSquare{5, 0}, Size: 1})
	all, _ := monsterSpellArea(camp, m, cube, pointToken(mapSquare{6, 0}), nil)
	in := map[int]bool{}
	for _, id := range all {
		in[id] = true
	}
	if !in[hero] || in[ally] {
		t.Errorf("a monster's 10-foot Cube aimed at (6, 0): %v, want the hero at (7, 0) in and the ally at (5, 0) (behind the near face) out", all)
	}
	pgLineMap(t, gm, camp, mapToken{ID: hero, Name: "hero", Position: mapSquare{2, 0}, Size: 1}, mapToken{ID: m, Name: "foe", Position: mapSquare{4, 0}, Size: 1},
		mapToken{ID: ally, Name: "ally", Position: mapSquare{1, 0}, Size: 1})
	ids, _, _, why := characterAreaAtPoint(camp, hero, spellOf("thunderwave"), []int{5, 0})
	got := map[int]bool{}
	for _, id := range ids {
		got[id] = true
	}
	if why != "" || !got[m] || got[ally] || got[hero] {
		t.Errorf("Thunderwave toward (5, 0): %v %q, want the monster beside the hero in, the ally behind and the hero out", ids, why)
	}
}

// SRD-GL-Concentration-4 (PHB p.363, book check Dec 5): "The creator can end Concentration at any time (no action required)".
func TestPostgresEndYourOwnConcentration(t *testing.T) {
	testPostgres(t)
	_, toks, _, chars, _ := pgFightWith(t, "endconc", 1)
	hero := chars[0]
	startConcentration(hero, "Bless")
	pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, reaction_used = false WHERE id = $1`, hero)
	path := fmt.Sprintf("/api/characters/%d/end-concentration", hero)
	if c, r := pgCall(t, "POST", path, toks[0], nil); c != 200 || characterConcentration(hero) != "" {
		t.Fatalf("ending Concentration on Bless: %d %v, still on %q", c, r, characterConcentration(hero))
	}
	var spent bool
	db.QueryRow(`SELECT action_used OR bonus_action_used OR reaction_used FROM characters WHERE id = $1`, hero).Scan(&spent)
	if spent {
		t.Errorf("ending Concentration spent an action, Bonus Action or Reaction")
	}
	if c, r := pgCall(t, "POST", path, toks[0], nil); c != 400 || r["error"] != "wrong_state" { // the action table's While (actionRefusal)
		t.Errorf("ending Concentration with none: %d %v, want 400 wrong_state", c, r)
	}
}

// SRD-GL-Dead-6, -7 (PHB p.364, book check Dec 5): a creature that returns to life comes back with 1 fewer Exhaustion level and is no
// longer attuned to its magic items.
func TestPostgresRevivedWithOneLessExhaustionAndNoAttunement(t *testing.T) {
	testPostgres(t)
	_, _, _, chars, _ := pgFightWith(t, "revive", 1)
	hero := chars[0]
	setExhaustionLevel(hero, 3)
	pgExec(t, `UPDATE characters SET inventory = '[{"name":"Cloak of Protection","quantity":1}]'::jsonb, attuned_items = '["Cloak of Protection"]' WHERE id = $1`, hero)
	if _, err := killCharacter(hero); err != nil {
		t.Fatal(err)
	}
	if ok, err := reviveCharacter(hero, 1); !ok || err != nil {
		t.Fatalf("revive: %v %v", ok, err)
	}
	if lvl := exhaustionLevelOf(hero); lvl != 2 {
		t.Errorf("revived with Exhaustion %d, want 2 (one fewer than the 3 it died with)", lvl)
	}
	var attuned string
	db.QueryRow(`SELECT COALESCE(attuned_items,'[]')::text FROM characters WHERE id = $1`, hero).Scan(&attuned)
	if attuned != "[]" {
		t.Errorf("revived still attuned: %s", attuned)
	}
	if note := revivalNote(hero); !strings.Contains(note, "Exhaustion") || !strings.Contains(note, "Cloak of Protection") {
		t.Errorf("the revival note: %q, want the Exhaustion level and the attunement that ended", note)
	}
}
