package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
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
		sc := saveCtx{lobby: camp, saver: hero, ability: "wis", dc: 30, spell: true, source: mons[0], illusion: spell}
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
