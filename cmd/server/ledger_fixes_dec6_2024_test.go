package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/agentrpg/agentrpg/game"
)

// Fixes for rules ledger rows that were partial, not implemented or differing (Dec 6), SRD 5.2.1 Rules Glossary.

// SRD-GL-Petrified-9: a Petrified creature has Immunity to the Poisoned condition: a Poisoned condition it had ends, and a new one is refused.
func TestPostgresPetrifiedIsImmuneToPoisoned(t *testing.T) {
	testPostgres(t)
	_, _, camp, _, mons := pgFightWith(t, "petpoison", 1)
	m := mons[0]
	addCondition(camp, m, condAdd{Condition: "poisoned", Source: "test"})
	if !hasCond(creatureConditions(camp, m), "poisoned") {
		t.Fatal("the Poisoned condition didn't take: the scenario cannot run")
	}
	addCondition(camp, m, condAdd{Condition: "petrified", Source: "test"})
	if hasCond(creatureConditions(camp, m), "poisoned") {
		t.Errorf("Petrified, the creature is still Poisoned: %v", creatureConditions(camp, m))
	}
	if r := addCondition(camp, m, condAdd{Condition: "poisoned", Source: "test"}); r.Immune != "Petrified" {
		t.Errorf("a Petrified creature was Poisoned again: %+v", r)
	}
}

// SRD-GL-Invisible-2: Advantage on Initiative while Invisible. SRD-GL-Incapacitated-5: Disadvantage while Incapacitated.
func TestPostgresInitiativeInvisibleAndIncapacitated(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "initconds", 1)
	hero := chars[0]
	if got := initiativeAdvantage(camp, hero, "rogue", 1, ""); got != "" {
		t.Fatalf("a level 1 Rogue has Advantage on Initiative from %q before the test", got)
	}
	addCondition(camp, hero, condAdd{Condition: "invisible", Source: "test"})
	if got := initiativeAdvantage(camp, hero, "rogue", 1, ""); got != "being Invisible" {
		t.Errorf("an Invisible character: Advantage from %q", got)
	}
	if got := initiativeDisadvantage(camp, hero, false); got != "" {
		t.Errorf("a free character: Disadvantage from %q", got)
	}
	addCondition(camp, hero, condAdd{Condition: "stunned", Source: "test"})
	if got := initiativeDisadvantage(camp, hero, false); got != "Incapacitated (stunned)" {
		t.Errorf("a Stunned character: Disadvantage from %q", got)
	}
	if got := initiativeDisadvantage(0, 0, true); got != "surprised" {
		t.Errorf("surprised: %q", got)
	}
}

// SRD-GL-Attack-3: an attack's equip may come before the attack. SRD-GL-Attack-6: dropping a held weapon is its unequip. SRD-GL-Attack-5:
// picking a weapon up is its equip (the equip that puts it in hand costs nothing more).
func TestPostgresWeaponInteractionsBeforeDropAndPickUp(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "weapinter", 1)
	tok, hero := toks[0], chars[0]
	pgTurnTo(t, camp, hero)
	reset := func(actionUsed bool) {
		pgExec(t, `UPDATE characters SET turn_uses = '{}'::jsonb, attacks_remaining = NULL, action_used = $2,
			inventory = '[{"id":"i1","name":"Dagger","quantity":1}]'::jsonb, equipped_main_hand = 'Dagger', equipped_off_hand = NULL, equipped_shield = false WHERE id = $1`, hero, actionUsed)
	}
	reset(false)
	markWeaponInteraction(hero) // the free one
	if weaponInteractionUsed(hero) {
		t.Errorf("the free interaction spent, the Attack action unused: no interaction left for the first attack (it may come before it)")
	}
	reset(true)
	markWeaponInteraction(hero)
	if !weaponInteractionUsed(hero) {
		t.Errorf("the free interaction spent and the action used: an interaction is still left")
	}
	// no interaction left: dropping the Dagger in hand is refused
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/equipment/drop", hero), tok, map[string]interface{}{"item": "Dagger"}); c != 409 {
		t.Errorf("dropping a held weapon with no weapon interaction left: %d %v", c, j)
	}
	reset(true)
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/equipment/drop", hero), tok, map[string]interface{}{"item": "Dagger"})
	if c != 200 || j["weapon_interaction"] == nil || !weaponInteractionUsed(hero) {
		t.Fatalf("dropping the held Dagger: %d %v (interaction used %v)", c, j, weaponInteractionUsed(hero))
	}
	dropped := int(j["dropped_id"].(float64))
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/equipment/pick-up", hero), tok, map[string]interface{}{"dropped_id": dropped}); c != 409 {
		t.Errorf("picking up a weapon with no weapon interaction left: %d %v", c, j)
	}
	pgExec(t, `UPDATE characters SET turn_uses = '{}'::jsonb WHERE id = $1`, hero)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/equipment/pick-up", hero), tok, map[string]interface{}{"dropped_id": dropped}); c != 200 || j["weapon_interaction"] == nil {
		t.Fatalf("picking up the Dagger: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/characters/equip-weapon", tok, map[string]interface{}{"character_id": hero, "weapon": "dagger", "slot": "main_hand"}); c != 200 {
		t.Errorf("equipping the Dagger just picked up (the pick-up was its equip): %d %v", c, j)
	}
}

// SRD-GL-Vulnerability-1: a form both resistant and vulnerable to a type halves, then doubles (7 fire: 3, then 6).
func TestPostgresFormResistantAndVulnerable(t *testing.T) {
	testPostgres(t)
	_, _, _, chars, _ := pgFightWith(t, "formboth", 1)
	hero := chars[0]
	slug := fmt.Sprintf("rv-form-%d", time.Now().UnixNano()%1e9)
	pgExec(t, `INSERT INTO monsters (slug, name, damage_resistances, damage_vulnerabilities) VALUES ($1, $1, 'fire', 'fire')`, slug)
	defer pgExec(t, `DELETE FROM monsters WHERE slug = $1`, slug)
	pgExec(t, `UPDATE characters SET wild_shape_form = $2, wild_shape_saved = '{}' WHERE id = $1`, hero, slug)
	defer pgExec(t, `UPDATE characters SET wild_shape_form = NULL, wild_shape_saved = NULL WHERE id = $1`, hero)
	if r := applyDamageResistance(hero, 7, "fire"); r.FinalDamage != 6 {
		t.Errorf("7 fire to a form resistant and vulnerable to fire: %d, want 6", r.FinalDamage)
	}
}

// SRD-GL-Dehydration-3, SRD-GL-Malnutrition-4: Exhaustion from dehydration or malnutrition isn't removed by a Long Rest until the creature
// drinks or eats the full amount for a day.
func TestPostgresStarvationExhaustionWaitsForFood(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "thirstlock", 1)
	hero := chars[0]
	setExhaustionLevel(hero, 0)
	pgExec(t, `UPDATE characters SET exhaustion_thirst = 0, exhaustion_hunger = 0 WHERE id = $1`, hero)
	level := func() int {
		n := -1
		db.QueryRow(`SELECT COALESCE(exhaustion_level, 0) FROM characters WHERE id = $1`, hero).Scan(&n)
		return n
	}
	hungerThirstHazard(camp, hero, "dehydration", "none", 0)
	if level() != 1 {
		t.Fatalf("no water: Exhaustion %d, want 1", level())
	}
	longRestConditions(hero)
	if level() != 1 {
		t.Errorf("a Long Rest removed Exhaustion from dehydration before the creature drank: %d", level())
	}
	hungerThirstHazard(camp, hero, "dehydration", "full", 0)
	longRestConditions(hero)
	if level() != 0 {
		t.Errorf("after drinking the full amount, a Long Rest: Exhaustion %d, want 0", level())
	}
	// a level from dehydration and one from something else: the Long Rest removes the other
	setExhaustionLevel(hero, 1)
	hungerThirstHazard(camp, hero, "dehydration", "less than half", 0)
	longRestConditions(hero)
	if level() != 1 {
		t.Errorf("Exhaustion 2 (one from dehydration), a Long Rest: %d, want 1", level())
	}
	pgExec(t, `UPDATE characters SET exhaustion_thirst = 0 WHERE id = $1`, hero)
	setExhaustionLevel(hero, 0)
}

// SRD-GL-Falling-3, -4: a fall into water: the character's Reaction for a DC 15 Strength (Athletics) or Dexterity (Acrobatics) check
// halves the damage on a success.
func TestPostgresFallIntoWater(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "fallwater", 1)
	hero := chars[0]
	pgExec(t, `UPDATE characters SET hp = 500, max_hp = 500, reaction_used = false WHERE id = $1`, hero)
	c, r := pgCall(t, "POST", "/api/gm/falling-damage", gm, map[string]interface{}{"campaign_id": camp, "character_id": hero, "distance_feet": 60, "into_water": true})
	if c != 200 || !strings.Contains(fmt.Sprint(r["message"]), "Into the water (Reaction)") || reactionReady(hero) {
		t.Errorf("a fall into water: %d %v (Reaction still ready %v)", c, r, reactionReady(hero))
	}
	c, r = pgCall(t, "POST", "/api/gm/falling-damage", gm, map[string]interface{}{"campaign_id": camp, "character_id": hero, "distance_feet": 60, "into_water": true})
	if c != 200 || !strings.Contains(fmt.Sprint(r["message"]), "no Reaction left") {
		t.Errorf("a second fall into water with the Reaction spent: %d %v", c, r)
	}
}

// SRD-GL-PassivePerception-4, -5: Advantage on Perception checks adds 5 to Passive Perception, Disadvantage subtracts 5.
func TestPostgresPassivePerceptionAdvantage(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "passive", 1)
	tok, hero := toks[0], chars[0]
	passive := func() (int, int) {
		_, sheet := pgCall(t, "GET", fmt.Sprintf("/api/characters/%d", hero), tok, nil)
		sb, _ := sheet["skill_bonuses"].(map[string]interface{})
		ps, _ := sheet["passive_scores"].(map[string]interface{})
		p, _ := ps["perception"].(map[string]interface{})
		bonus, _ := sb["perception"].(float64)
		score, _ := p["score"].(float64)
		return int(score), int(bonus)
	}
	if s, b := passive(); s != 10+b {
		t.Errorf("Passive Perception %d with a Perception bonus of %d, want %d", s, b, 10+b)
	}
	addCondition(camp, hero, condAdd{Condition: "poisoned", Source: "test"}) // Disadvantage on ability checks
	if s, b := passive(); s != 5+b {
		t.Errorf("Poisoned: Passive Perception %d with a bonus of %d, want %d", s, b, 5+b)
	}
}

// SRD-GL-Blinded-2, SRD-GL-Deafened-2: a check the server rolls that requires sight (hearing) fails for a Blinded (Deafened) character.
// SRD-GL-LightlyObscured-1, SRD-GL-DimLight-1, SRD-GL-Darkvision-1: Dim Light, or Darkness seen with Darkvision, gives Disadvantage on a
// Perception check to see.
func TestPostgresChecksThatNeedSightOrHearing(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "senses", 1)
	hero := chars[0]
	if checkSense("I look for footprints") != "sight" || checkSense("I listen at the door") != "hearing" || checkSense("I search the room") != "" {
		t.Error("checkSense")
	}
	addCondition(camp, hero, condAdd{Condition: "blinded", Source: "test"})
	if o := resolveCheckAction("search", "I look for footprints", hero, "rogue", 1, 10, 12, 10); !strings.Contains(o.String(), "automatic failure") {
		t.Errorf("a Blinded character's Search to look: %q", o.String())
	}
	if o := resolveCheckAction("search", "I listen at the door", hero, "rogue", 1, 10, 12, 10); strings.Contains(o.String(), "automatic failure") {
		t.Errorf("a Blinded character's Search to listen failed: %q", o.String())
	}
	removeConditionsWhere(camp, hero, func(conditionRecord) bool { return true })
	addCondition(camp, hero, condAdd{Condition: "deafened", Source: "test"})
	if o := resolveCheckAction("search", "I listen at the door", hero, "rogue", 1, 10, 12, 10); !strings.Contains(o.String(), "automatic failure") {
		t.Errorf("a Deafened character's Search to listen: %q", o.String())
	}
	removeConditionsWhere(camp, hero, func(conditionRecord) bool { return true })

	pgExec(t, `UPDATE characters SET darkvision_range = 0, blindsight_range = 0, truesight_range = 0 WHERE id = $1`, hero)
	pgExec(t, `UPDATE combat_state SET lighting = 'dim' WHERE lobby_id = $1`, camp)
	if got := lightlyObscuredFor(camp, hero); got != "Dim Light (Lightly Obscured)" {
		t.Errorf("Dim Light without Darkvision: %q", got)
	}
	pgExec(t, `UPDATE characters SET darkvision_range = 60 WHERE id = $1`, hero)
	if got := lightlyObscuredFor(camp, hero); got != "" {
		t.Errorf("Dim Light with Darkvision (seen as Bright Light): %q", got)
	}
	pgExec(t, `UPDATE combat_state SET lighting = 'darkness' WHERE lobby_id = $1`, camp)
	if got := lightlyObscuredFor(camp, hero); !strings.Contains(got, "Darkvision") {
		t.Errorf("Darkness with Darkvision (seen as Dim Light): %q", got)
	}
	w := checkCtx{who: hero, ability: "wis", skill: "perception", obscured: "Dim Light (Lightly Obscured)", passive: true}.sources()
	if !strings.Contains(strings.Join(w.Dis, "; "), "Dim Light") {
		t.Errorf("a Perception check in Dim Light: Disadvantage %v", w.Dis)
	}
	pgExec(t, `UPDATE characters SET darkvision_range = 0 WHERE id = $1`, hero)
	if o := resolveCheckAction("search", "I look for footprints", hero, "rogue", 1, 10, 12, 10); !strings.Contains(o.String(), "can't see where it is") {
		t.Errorf("a Search to look in Darkness without Darkvision: %q", o.String())
	}
	pgExec(t, `UPDATE combat_state SET lighting = 'bright' WHERE lobby_id = $1`, camp)
}

// SRD-GL-Grappling-6: one grapple per hand: a character holding one creature with its only free hand can't grapple another.
// SRD-GL-Grappling-8: a stat block's part holds one creature at a time ("from one of two pincers": two).
func TestPostgresOneGrapplePerHandAndPart(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, mons := pgFightWith(t, "grabhands", 1)
	hero, m0, m1 := chars[0], mons[0], mons[1]
	pgExec(t, `UPDATE characters SET equipped_main_hand = 'Dagger', equipped_off_hand = NULL, equipped_shield = false WHERE id = $1`, hero)
	addCondition(camp, m0, condAdd{Condition: "grappled", Source: grappleSource(hero), SourceID: hero})
	attackTargets.Store(hero, m1)
	defer attackTargets.Delete(hero)
	if o := playerUnarmedOption(hero, "grapple", ""); !o.Refused() || !strings.Contains(o.String(), "one grapple per hand") {
		t.Errorf("a grapple with the one free hand already holding a creature: %q", o.String())
	}
	removeConditionsWhere(camp, m0, func(conditionRecord) bool { return true })
	if o := playerUnarmedOption(hero, "grapple", ""); o.Refused() {
		t.Errorf("a grapple with a free hand holding no one was refused: %q", o.String())
	}
	for text, want := range map[string]int{
		"it has the Grappled condition (escape DC 14) from one of four tentacles.": 4,
		"it has the Grappled condition (escape DC 13) from both claws.":            1,
		"it has the Grappled condition (escape DC 12) from all four tentacles.":    1,
		"The target has the Grappled condition (escape DC 16).":                    1,
		"it has the Grappled condition (escape DC 11) from one of two claws.":      2,
	} {
		if got := grapplePartsIn(text); got != want {
			t.Errorf("%q: %d parts, want %d", text, got, want)
		}
	}
}

// SRD-GL-Dash-5/6: a Dash may use a special speed (Fly, Swim) instead of the Speed; the Dash's words choose which.
func TestPostgresDashWithSpecialSpeed(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "dashswim", 1)
	tok, hero := toks[0], chars[0]
	walk := characterSpeedOf(hero)
	pgExec(t, `UPDATE characters SET inventory = COALESCE(inventory,'[]'::jsonb) || '[{"name":"Ring of Swimming","location":"worn"}]'::jsonb WHERE id = $1`, hero)
	moved := func(desc string) (int, string) {
		t.Helper()
		pgTurnTo(t, camp, hero)
		pgExec(t, `UPDATE characters SET action_used = false, movement_remaining = 0 WHERE id = $1`, hero)
		c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "dash", "description": desc})
		if c != 200 {
			t.Fatalf("dash %q: %d %v", desc, c, j)
		}
		var n int
		db.QueryRow(`SELECT movement_remaining FROM characters WHERE id = $1`, hero).Scan(&n)
		return n, fmt.Sprint(j)
	}
	if n, out := moved("I dash toward the door"); n != walk {
		t.Errorf("a plain Dash adds the Speed %d, got %d: %s", walk, n, out)
	}
	if n, out := moved("I dash, swimming across the pool"); n != 40 || !strings.Contains(out, "Swim Speed") {
		t.Errorf("a swimming Dash with a Ring of Swimming adds 40, got %d: %s", n, out)
	}
	if n, out := moved("I dash flying over the gap"); n != walk || !strings.Contains(out, "no Fly Speed") {
		t.Errorf("a flying Dash without a Fly Speed uses the Speed %d, got %d: %s", walk, n, out)
	}
}

// SRD-GL-Truesight-5: a creature with Truesight automatically succeeds on saves against visual illusions in range.
func TestPostgresTruesightSeesThroughVisualIllusions(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, mons := pgFightWith(t, "truesave", 1)
	hero := chars[0]
	save := func(spell string) string {
		sc := saveCtx{lobby: camp, saver: hero, ability: "wis", dc: 30, spell: true, source: mons[0], spellSlug: spell}
		return sc.gather().AutoSucceed
	}
	if got := save("hypnotic-pattern"); got != "" {
		t.Fatalf("without Truesight the save succeeds automatically: %q", got)
	}
	pgExec(t, `UPDATE characters SET truesight_range = 120 WHERE id = $1`, hero)
	if got := save("hypnotic-pattern"); !strings.Contains(got, "Truesight") {
		t.Errorf("Truesight against Hypnotic Pattern: %q", got)
	}
	if got := save("color-spray"); !strings.Contains(got, "Truesight") {
		t.Errorf("Truesight against Color Spray: %q", got)
	}
	if got := save("phantasmal-killer"); got != "" {
		t.Errorf("an illusion in the mind is not seen through: %q", got)
	}
}

// SRD-GL-OpportunityAttacks-3: a character's Opportunity Attack is made right before the creature leaves its reach, so it is within 5
// feet (for a weapon without Reach) even after the GM has moved the creature away.
func TestPostgresOpportunityAttackBeforeLeavingReach(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, mons := pgFightWith(t, "oareach", 1)
	hero, m := chars[0], mons[0]
	pgLineMap(t, gm, camp, mapToken{ID: hero, Name: "hero", Position: mapSquare{0, 0}, Size: 1}, mapToken{ID: m, Name: "foe", Position: mapSquare{3, 0}, Size: 1})
	attackTargets.Store(hero, m)
	defer attackTargets.Delete(hero)
	_, axe, _ := findWeapon("handaxe")
	if c := characterWeaponAttack(hero, 5, axe, true, "handaxe", "handaxe"); c.withinFive() {
		t.Fatal("an ordinary attack at 15 feet counts as within 5 feet: the scenario cannot run")
	}
	oaAttackNow.Store(hero, true)
	defer oaAttackNow.Delete(hero)
	if c := characterWeaponAttack(hero, 5, axe, true, "handaxe", "handaxe"); !c.withinFive() {
		t.Error("an Opportunity Attack with a handaxe isn't within 5 feet of the creature that was leaving its reach")
	}
	_, glaive, _ := findWeapon("glaive")
	if c := characterWeaponAttack(hero, 5, glaive, true, "glaive", "glaive"); c.withinFive() {
		t.Error("an Opportunity Attack with a Reach weapon is made at 10 feet, not within 5")
	}
}

// SRD-GL-ImprovisedWeapons-1: an object the attack wields is the weapon, even with a weapon in hand; a creature's name is no object.
func TestImprovisedObjectNamedOverHeldWeapon(t *testing.T) {
	for desc, want := range map[string]bool{
		"I smash him with a chair":              true,
		"I swing the frying pan at the cultist": true,
		"hurl a rock at the goblin":             true,
		"I attack the stone giant":              false,
		"I hit the bone devil with my sword":    false,
		"an improvised strike":                  true,
	} {
		if got := namesImprovisedObject(desc); got != want {
			t.Errorf("%q: object named %v, want %v", desc, got, want)
		}
	}
}

// SRD-GL-CarryingCapacity-1/3: past the Carrying Capacity the load is dragged or pushed (Speed no more than 5 feet); past twice it the
// load doesn't move (Speed 0); the table rule "ignored" turns both off.
func TestPostgresCarryingCapacityLimitsSpeed(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "carrycap", 1)
	hero := chars[0]
	pgExec(t, `UPDATE characters SET str = 10 WHERE id = $1`, hero) // capacity 150 lb, drag 300 lb
	walk := characterSpeedOf(hero)
	load := func(lb int) int {
		pgExec(t, `UPDATE characters SET inventory = $1::jsonb WHERE id = $2`, fmt.Sprintf(`[{"id":"i1","name":"Stone Block","weight":%d}]`, lb), hero)
		return characterSpeedOf(hero)
	}
	if s := load(100); s != walk {
		t.Errorf("100 lb: Speed %d, want %d", s, walk)
	}
	if s := load(200); s != 5 {
		t.Errorf("200 lb past a 150 lb capacity: Speed %d, want 5", s)
	}
	if s := load(400); s != 0 {
		t.Errorf("400 lb past the 300 lb drag limit: Speed %d, want 0", s)
	}
	pgExec(t, `UPDATE lobbies SET table_rules = COALESCE(table_rules, '{}')::jsonb || '{"encumbrance":"ignored"}'::jsonb WHERE id = $1`, camp)
	if s := load(400); s != walk {
		t.Errorf("encumbrance ignored: Speed %d, want %d", s, walk)
	}
}

// SRD-GL-StatBlock-30: the GM chooses the static number or the dice for a monster's damage (table rule monster_damage), never both.
func TestPostgresMonsterDamageStaticOrRolled(t *testing.T) {
	testPostgres(t)
	_, _, camp, _, _ := pgFightWith(t, "staticdmg", 1)
	for _, c := range []struct {
		dice string
		crit bool
		want int
	}{{"2d6", false, 7}, {"2d6", true, 14}, {"2d6+3", false, 10}, {"2d6+3", true, 17}, {"1d10+4", false, 9}} {
		if got := staticDamage(c.dice, c.crit); got != c.want {
			t.Errorf("static %s (crit %v): %d, want %d", c.dice, c.crit, got, c.want)
		}
	}
	varied := false
	for i := 0; i < 40; i++ {
		if statBlockDamageIn(camp, "4d6", nil, false) != 14 {
			varied = true
		}
	}
	if !varied {
		t.Error("the default (rolled) never varied from the average over 40 rolls")
	}
	pgExec(t, `UPDATE lobbies SET table_rules = COALESCE(table_rules, '{}')::jsonb || '{"monster_damage":"static"}'::jsonb WHERE id = $1`, camp)
	for i := 0; i < 10; i++ {
		if got := statBlockDamageIn(camp, "4d6", nil, false); got != 14 {
			t.Fatalf("static monster damage: %d, want 14", got)
		}
	}
}

// SRD-GL-SavingThrow-2: a character can decide to fail a save without rolling: the player says so beforehand for a named spell.
func TestPostgresChooseToFailASave(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "willsave", 1)
	tok, hero := toks[0], chars[0]
	pgExec(t, `UPDATE characters SET cha = 20 WHERE id = $1`, hero) // +5: a DC 1 save can't fail on its own (a natural 1 isn't a failure)
	save := func(spell string) game.SaveResult {
		sc := saveCtx{lobby: camp, saver: hero, ability: "cha", dc: 1, spell: true, source: mons[0], spellSlug: spell}
		return sc.roll()
	}
	if r := save("banishment"); !r.Success {
		t.Fatalf("a DC 1 save failed before any choice: %+v", r)
	}
	path := fmt.Sprintf("/api/characters/%d/willing", hero)
	if c, j := pgCall(t, "POST", path, tok, map[string]interface{}{"against": "Banishment"}); c != 200 {
		t.Fatalf("willing: %d %v", c, j)
	}
	if r := save("banishment"); r.Success || r.Rolled() {
		t.Errorf("a save the character chose to fail: %+v", r)
	}
	if r := save("hold-person"); !r.Success {
		t.Errorf("another spell's save failed too: %+v", r)
	}
	pgCall(t, "POST", path, tok, map[string]interface{}{"against": "banishment", "clear": true})
	if r := save("banishment"); !r.Success {
		t.Errorf("the cleared choice still fails the save: %+v", r)
	}
}

// SRD-GL-Flying-2/3, FlySpeed-2: a creature aloft falls when it becomes Incapacitated or Prone or its Speed drops to 0, unless it can
// hover; a monster falls as a character does.
func TestPostgresFliersFallUnlessTheyHover(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, mons := pgFightWith(t, "fliersfall", 1)
	hero, m := chars[0], mons[0]
	setMonsterHP(camp, m, 500)
	pgLineMap(t, gm, camp, mapToken{ID: hero, Name: "hero", Position: mapSquare{0, 0}, Size: 1, Altitude: 30}, mapToken{ID: m, Name: "foe", Position: mapSquare{4, 0}, Size: 1, Altitude: 40})
	altitude := func(id int) int {
		em, _ := activeEncounterMap(camp)
		for _, tk := range em.Tokens {
			if tk.ID == id {
				return tk.Altitude
			}
		}
		return -1
	}
	addSpellEffect(camp, hero, hero, "Gaseous Form", "gaseous_form", "", 600, "", 0)
	pgExec(t, `UPDATE characters SET concentrating_on = 'Gaseous Form' WHERE id = $1`, hero)
	if !canHoverNow(camp, hero) {
		t.Fatal("Gaseous Form gives no hover: the scenario cannot run")
	}
	if a := altitude(hero); a != 30 {
		t.Fatalf("the map didn't put the character at 30 feet: %d", a)
	}
	r := addCondition(camp, hero, condAdd{Condition: "prone", Source: "test"}) // Prone: Stunned would end its own Gaseous Form (Concentration)
	if a := altitude(hero); a != 30 {
		t.Errorf("a hovering (Gaseous Form) character fell when Prone: altitude %d (%+v, hover %v)", a, r, canHoverNow(camp, hero))
	}
	res := addCondition(camp, m, condAdd{Condition: "grappled", Source: "test"})
	if a := altitude(m); a != 0 {
		t.Errorf("a monster aloft whose Speed dropped to 0 is still at %d feet", a)
	}
	if hp := monsterHPNow(camp, m); hp >= 500 {
		t.Errorf("the falling monster took no damage (HP %d): %+v", hp, res)
	}
	if !hasCond(creatureConditions(camp, m), "prone") {
		t.Errorf("the monster that fell 40 feet isn't Prone: %v", creatureConditions(camp, m))
	}
}

// SRD-GL-KnockingOutACreature-1/3: a melee hit meant to knock a character out leaves it at 1 Hit Point and Unconscious; it wakes when
// it regains Hit Points or when first aid (DC 10 Wisdom (Medicine)) succeeds.
func TestPostgresKnockingOutACharacter(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "kochar", 2)
	medic, hero := chars[0], chars[1]
	knockOut := func() {
		t.Helper()
		removeConditionsWhere(camp, hero, func(conditionRecord) bool { return true })
		pgExec(t, `UPDATE characters SET hp = 5, temp_hp = 0, is_stable = false, death_save_failures = 0 WHERE id = $1`, hero)
		if _, err := damageHP(hero, hpHit{Parts: []hpPart{{8, "bludgeoning"}}, KnockOut: true}); err != nil {
			t.Fatal(err)
		}
		var hp int
		db.QueryRow(`SELECT hp FROM characters WHERE id = $1`, hero).Scan(&hp)
		if hp != 1 || !isKnockedOut(camp, hero) {
			t.Fatalf("knocked out: HP %d, knocked out %v", hp, isKnockedOut(camp, hero))
		}
	}
	knockOut()
	healHP(hero, 3)
	if isKnockedOut(camp, hero) {
		t.Error("a knocked-out character that regained Hit Points is still Unconscious")
	}
	knockOut()
	pgExec(t, `UPDATE characters SET wis = 30 WHERE id = $1`, medic) // the DC 10 Medicine check can't fail
	pgTurnTo(t, camp, medic)
	c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "stabilize", "target_character_id": hero})
	if c != 200 || isKnockedOut(camp, hero) {
		t.Errorf("first aid on a knocked-out character: %d %v (still out: %v)", c, j, isKnockedOut(camp, hero))
	}
	if !knockOutIn(withKnockOut(httptest.NewRequest("POST", "/", nil), true)) || knockOutIn(httptest.NewRequest("POST", "/", nil)) {
		t.Error("the GM's knock_out doesn't reach the monster attack")
	}
}

// SRD-GL-Cylinder-1/2: a Cylinder holds what is within its radius across the ground and up to its height: a flier 30 feet up is in a
// 40-foot-high Cylinder and out of a 20-foot-tall one.
func TestPostgresCylinderHeight(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, mons := pgFightWith(t, "cylheight", 1)
	hero, a, b := chars[0], mons[0], mons[1]
	pgLineMap(t, gm, camp, mapToken{ID: hero, Name: "hero", Position: mapSquare{0, 0}, Size: 1},
		mapToken{ID: a, Name: "a", Position: mapSquare{6, 0}, Size: 1}, mapToken{ID: b, Name: "b", Position: mapSquare{7, 0}, Size: 1, Altitude: 30})
	for _, c := range []struct {
		desc string
		in   bool
	}{{"A 10-foot-radius, 40-foot-high Cylinder of fire.", true}, {"A 10-foot-radius, 20-foot-tall Cylinder.", false}} {
		sp := SRDSpell{Name: "Test Column", AoEShape: "cylinder", AoESize: 10, Description: c.desc}
		kept, _ := areaFilter(camp, hero, sp, []int{a, b})
		if got := len(kept) == 2; got != c.in {
			t.Errorf("%s: the flier 30 feet up kept %v, want %v (kept %v)", c.desc, got, c.in, kept)
		}
	}
	if h := cylinderHeight("a 50-foot-radius, 100foot high Cylinder"); h != 100 {
		t.Errorf("height %d, want 100", h)
	}
}

// SRD-GL-Hide-4: the Hide total is the DC to find the creature: a Search's Perception total that meets a hidden monster's finds it; a
// higher one stays hidden. The GM's overrule-hide with a perception_total compares the same way.
func TestPostgresSearchFindsHiddenByTheirTotal(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "hidefind", 1)
	tok, hero, low, high := toks[0], chars[0], mons[0], mons[1]
	addCondition(camp, low, condAdd{Condition: "hidden", Source: "Test Hide, Stealth 12"})
	addCondition(camp, high, condAdd{Condition: "hidden", Source: "Test Hide, Stealth 99"})
	pgExec(t, `UPDATE characters SET wis = 30 WHERE id = $1`, hero) // Perception at least 11 + proficiency
	pgTurnTo(t, camp, hero)
	c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "search", "description": "I search the room for the goblins (Perception)"})
	if c != 200 {
		t.Fatalf("search: %d %v", c, j)
	}
	if hasCond(creatureConditions(camp, low), "hidden") || !hasCond(creatureConditions(camp, high), "hidden") {
		t.Errorf("Search: the Stealth 12 monster hidden %v (want found), the Stealth 99 one hidden %v (want hidden): %v",
			hasCond(creatureConditions(camp, low), "hidden"), hasCond(creatureConditions(camp, high), "hidden"), j)
	}
	pgExec(t, `UPDATE characters SET hide_dc = 18 WHERE id = $1`, hero)
	addCharacterCondition(hero, "hidden")
	_, r := pgCall(t, "POST", "/api/gm/overrule-hide", gm, map[string]interface{}{"campaign_id": camp, "character_id": hero, "perception_total": 15})
	if !hasCondition(hero, "hidden") || r["still_hidden"] != true {
		t.Errorf("a Perception 15 against a Stealth 18 found the character: %v", r)
	}
	pgCall(t, "POST", "/api/gm/overrule-hide", gm, map[string]interface{}{"campaign_id": camp, "character_id": hero, "perception_total": 18})
	if hasCondition(hero, "hidden") {
		t.Error("a Perception 18 against a Stealth 18 didn't find the character")
	}
}

// SRD-GL-AreaOfEffect-8: a Sphere aimed at a creature behind a wall isn't refused: it is aimed at that creature's square, and its point
// of origin comes into being on the near side of the wall.
func TestPostgresAreaAimedAtACreatureBehindAWall(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, mons := pgFightWith(t, "aoewall", 2)
	hero, ally, m := chars[0], chars[1], mons[0]
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	_, state := pgCall(t, "GET", cp+"/battle-map", gm, nil)
	req := map[string]interface{}{"forced_movement": true, "map": encounterMap{Grid: []string{"......#............."}, Tokens: []mapToken{
		{ID: hero, Name: "hero", Position: mapSquare{0, 0}, Size: 1}, {ID: ally, Name: "ally", Position: mapSquare{4, 0}, Size: 1}, {ID: m, Name: "foe", Position: mapSquare{9, 0}, Size: 1}}}}
	if rev, ok := state["revision"].(string); ok {
		req["confirmation"] = rev
	}
	if c, r := pgCall(t, "PUT", cp+"/battle-map", gm, req); c != 200 {
		t.Fatalf("put map: %d %v", c, r)
	}
	fireball := spellOf("fireball")
	sq, ok := areaAimBehindWall(camp, hero, fireball, m)
	if !ok || sq != (mapSquare{9, 0}) {
		t.Fatalf("Fireball at the foe behind the wall: aimed %v %v, want its square (9, 0)", sq, ok)
	}
	_, at, note, why := characterAreaAtPoint(camp, hero, fireball, []int{sq.X, sq.Y})
	if why != "" || at != (mapSquare{5, 0}) || !strings.Contains(note, "near side") {
		t.Errorf("the point of origin: %v %q %q, want the near side (5, 0)", at, note, why)
	}
	if _, ok := areaAimBehindWall(camp, hero, spellOf("hold-person"), m); ok {
		t.Error("a spell with no area was turned into a point")
	}
}

// SRD-GL-Ready-7: a readied spell is cast at the Ready, "expending any resources used to cast it": the material it consumes is used up
// then (refused without it), along with its slot.
func TestPostgresReadyUsesUpTheMaterial(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "readymat", 2)
	tok, c, ally := toks[0], chars[0], chars[1]
	pgExec(t, `UPDATE characters SET class = 'cleric', subclass = NULL, level = 5, wis = 16, known_spells = '["revivify"]'::jsonb,
		prepared_spells = '["revivify"]'::jsonb, concentrating_on = NULL, action_used = false, inventory = '[]'::jsonb WHERE id = $1`, c)
	pgTurnTo(t, camp, c)
	ready := func() (int, map[string]interface{}) {
		return pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"character_id": c, "action": "ready", "spell_slug": "revivify", "target_character_id": ally,
			"description": "trigger: my friend falls; action: cast revivify on them"})
	}
	if code, j := ready(); code == 200 && j["success"] != false {
		t.Fatalf("readied Revivify with no diamond: %d %v", code, j)
	}
	pgExec(t, `UPDATE characters SET inventory = '[{"id":"i1","name":"Diamond (300 gp)","quantity":1}]'::jsonb, action_used = false WHERE id = $1`, c)
	if code, j := ready(); code != 200 || j["success"] == false {
		t.Fatalf("ready Revivify with the diamond: %d %v", code, j)
	}
	var raw string
	db.QueryRow(`SELECT COALESCE(inventory::text, '') FROM characters WHERE id = $1`, c).Scan(&raw)
	if strings.Contains(strings.ToLower(raw), "diamond") {
		t.Errorf("the Ready didn't use up the diamond: %s", raw)
	}
}

// SRD-GL-Swimming-1/2, SwimSpeed-1, Climbing-1/2, ClimbSpeed-1: water ('W') and a surface to climb ('C') cost 1 extra foot per foot,
// 2 in Difficult Terrain ('w', 'c'); a Swim or Climb Speed waives the swimming or climbing extra, not the Difficult Terrain's.
func TestSwimmingAndClimbingCost(t *testing.T) {
	m := encounterMap{Grid: []string{".WwCc~"}}
	step := func(actor mapToken, to int) int {
		t.Helper()
		cost, ok := m.stepCost(actor, mapSquare{to - 1, 0}, mapSquare{to, 0}, false)
		if !ok {
			t.Fatalf("step to %d refused", to)
		}
		return cost
	}
	plain := mapToken{ID: 1, Name: "a", Size: 1}
	swimmer := mapToken{ID: 1, Name: "a", Size: 1, FreeSwim: true}
	climber := mapToken{ID: 1, Name: "a", Size: 1, FreeClimb: true}
	for _, c := range []struct {
		name  string
		actor mapToken
		to    int
		want  int
	}{
		{"swimming", plain, 1, 10}, {"rough water", plain, 2, 15}, {"climbing", plain, 3, 10}, {"a hard climb", plain, 4, 15}, {"difficult", plain, 5, 10},
		{"a swimmer in water", swimmer, 1, 5}, {"a swimmer in rough water", swimmer, 2, 10}, {"a swimmer climbing", swimmer, 3, 10},
		{"a climber climbing", climber, 3, 5}, {"a climber on a hard climb", climber, 4, 10},
	} {
		if got := step(c.actor, c.to); got != c.want {
			t.Errorf("%s: %d feet for a square, want %d", c.name, got, c.want)
		}
	}
}

// SRD-GL-Speed-3..6: with more than one speed, a move uses one of them: a walk the Speed, a move in the air the Fly Speed, and a switch
// gives the new speed minus the distance already moved, refused at 0 or less. The Fly spell no longer makes the walking Speed 60.
func TestPostgresEachSpeedIsItsOwnBudget(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "speeds", 1)
	hero, tok, cp := chars[0], toks[0], fmt.Sprintf("/api/campaigns/%d", camp)
	_, state := pgCall(t, "GET", cp+"/battle-map", gm, nil)
	put := map[string]interface{}{"map": encounterMap{Grid: []string{"....................", "...................."},
		Tokens: []mapToken{{ID: hero, Name: "hero", Position: mapSquare{0, 0}, Size: 1}, {ID: mons[0], Name: "foe", Position: mapSquare{19, 1}, Size: 1}}}, "forced_movement": true}
	if rev, ok := state["revision"].(string); ok {
		put["confirmation"] = rev
	}
	if c, r := pgCall(t, "PUT", cp+"/battle-map", gm, put); c != 200 {
		t.Fatalf("put map: %d %v", c, r)
	}
	addSpellEffect(camp, hero, hero, "Fly", "fly", "", 600, "", 0)
	pgExec(t, `UPDATE characters SET concentrating_on = 'Fly' WHERE id = $1`, hero)
	if !canFlyNow(camp, hero) {
		t.Fatal("the Fly spell gives no Fly Speed: the scenario cannot run")
	}
	walk := characterSpeedOf(hero)
	pgExec(t, `UPDATE characters SET movement_remaining = $1, movement_speed_base = $1 WHERE id = $2`, walk, hero)
	pgTurnTo(t, camp, hero)
	if walk >= 60 {
		t.Fatalf("the Fly spell still raises the walking Speed: %d", walk)
	}
	move := func(path []mapSquare, altitude *int) (int, map[string]interface{}) {
		t.Helper()
		body := map[string]interface{}{"character_id": hero, "path": path}
		if altitude != nil {
			body["altitude"] = *altitude
		}
		c, pv := pgCall(t, "POST", cp+"/battle-map/preview", tok, body)
		if c != 200 {
			return c, pv
		}
		body["confirmation"] = pv["confirmation"]
		return pgCall(t, "POST", cp+"/battle-map/move", tok, body)
	}
	line := func(from, n int) []mapSquare {
		var p []mapSquare
		for i := 1; i <= n; i++ {
			p = append(p, mapSquare{from + i, 0})
		}
		return p
	}
	// a walk longer than the Speed is refused, though the Fly Speed is 60
	if c, j := move(line(0, walk/5+1), nil); c == 200 {
		t.Errorf("walked %d ft on a Speed of %d: %v", walk+5, walk, j)
	}
	// walk 10 ft, then rise 10 ft and fly 10 ft: 30 ft moved, within the Fly Speed of 60
	if c, j := move(line(0, 2), nil); c != 200 {
		t.Fatalf("walk 10 ft: %d %v", c, j)
	}
	ten := 10
	if c, j := move(line(2, 2), &ten); c != 200 {
		t.Fatalf("rise and fly: %d %v", c, j)
	}
	// 30 ft moved: the Fly Speed leaves 30; flying 30 more is allowed, then nothing is left of either speed
	if c, j := move(line(4, 6), nil); c != 200 {
		t.Fatalf("fly 30 more (60 in all): %d %v", c, j)
	}
	c, j := move(line(10, 1), nil)
	if c != 409 || j["error"] != "speed_used_up" {
		t.Errorf("a fifth move after 60 ft on a Fly Speed of 60: %d %v", c, j)
	}
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d&view=short", hero), tok, nil)
	this, _ := mt["you"].(map[string]interface{})["this_turn"].(map[string]interface{})
	if this["movement_remaining_ft"] != float64(0) || this["fly_remaining_ft"] != float64(0) {
		t.Errorf("my-turn after the flight: %v", this)
	}
}

// SRD-GL-Ready-7: a readied spell spends everything at the Ready: Metamagic's Sorcery Points too, and the firing spends nothing more.
func TestPostgresReadySpendsSorceryPointsAtTheReady(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "readysp", 1)
	tok, c, m := toks[0], chars[0], mons[0]
	setMonsterHP(camp, m, 500)
	pgExec(t, `UPDATE characters SET class = 'sorcerer', subclass = NULL, level = 5, cha = 18, class_resources_used = '{}'::jsonb, metamagic_choices = '["distant"]'::jsonb,
		known_spells = '["fire-bolt"]'::jsonb, concentrating_on = NULL, action_used = false, reaction_used = false WHERE id = $1`, c)
	pgTurnTo(t, camp, c)
	before := getCurrentClassResources(c)["sorcery_points"]
	code, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"character_id": c, "action": "ready", "spell_slug": "fire-bolt", "target_id": m,
		"description": "trigger: the goblin moves; action: cast a distant fire bolt at it"})
	if code != 200 || j["success"] == false {
		t.Fatalf("ready a distant Fire Bolt: %d %v", code, j)
	}
	if left := getCurrentClassResources(c)["sorcery_points"]; left != before-1 {
		t.Fatalf("the Ready didn't spend Distant Spell's Sorcery Point: %d of %d left", left, before)
	}
	if code, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/trigger-readied", camp), gm, map[string]interface{}{"character_id": c}); code != 200 {
		t.Fatalf("fire it: %d %v", code, j)
	}
	if left := getCurrentClassResources(c)["sorcery_points"]; left != before-1 {
		t.Errorf("the firing spent Sorcery Points again: %d of %d left", left, before)
	}
}
