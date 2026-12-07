package main

// One attack function.
//
// Every attack roll in the server is made here: a monster's stat-block attack, a monster's spell attack, an Opportunity
// Attack, a character's weapon or spell attack, a companion's, an item's. The rule of the roll itself (Advantage and
// Disadvantage cancel, a natural 1 and a natural 20, Critical Hits, the wording of the result line) is game.AttackRoll
// (game/attack.go). This file is the server's side of it:
//
//   - attackSources is the ONLY list of what gives an attack roll Advantage or Disadvantage. A rule added to it reaches
//     every attack by every kind of creature. Do not test for Advantage or Disadvantage anywhere else.
//   - creatureConditions and armorClassOf are the only places an attack reads a creature's conditions and Armor Class.
//   - attackCtx.blocked is the only place an attack is stopped before the roll (Sanctuary, the Ethereal Plane).
//   - attackCtx.roll gathers all of that, rolls, applies what changes the die (Halfling Luck) and records what the hit
//     means for later rolls (Multiattack Defense).
//
// A caller says who attacks whom and how (attackCtx), calls blocked and roll, and then does only its own damage and effects.
// Before Nov 14 2026 there were about 25 separate copies of this logic, each with its own subset of the rules.

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// attackCtx is one attack roll about to be made.
type attackCtx struct {
	lobby    int
	attacker int    // a character's id (> 0); a monster's or companion's combat id (< 0); 0 when it has no place in the turn order
	target   int    // the same for the target; 0 when it is unknown
	name     string // the attack's name on the result line ("Scimitar", "Ray of Sickness")
	bonus    int    // the attack bonus

	melee           bool // made within reach; false: a ranged attack
	spell           bool // a spell attack
	weapon          bool // made with a weapon or an Unarmed Strike (it uses Strength or Dexterity)
	strength        bool // a Strength-based attack roll: the attack uses Strength (a weakened creature has Disadvantage on it, effect_records_2024.go)
	opportunity     bool // an Opportunity Attack
	longRange       bool // beyond the attack's normal range (the caller knows the attack's ranges)
	within5         *bool
	desc            string // the player's description of the action, where a rule reads it (close_range, the Oathbow's "swift death")
	statBlockAttack string // the stat-block wording for attack-specific roll modifiers
	weaponKey       string // the weapon used, where a rule reads it (the Oathbow)
	piercing        bool   // the weapon deals Piercing damage (underwater)
	closeRange      bool   // the player said an enemy is within 5 feet
	allySaid        bool   // the attacker said an ally is within 5 feet of the target (used only without a battle map: ally_adjacent_2024.go)

	ac       *int // the Armor Class to use when the caller holds the target itself (a companion, an object); else armorClassOf
	critFrom int  // the lowest natural roll that is a Critical Hit; 0: 20
	autoHit  bool // the attack's text says it hits automatically

	forgoAdvantage bool     // the attacker gives up any Advantage on this roll (Brutal Strike)
	extraAdv       []string // sources of Advantage only this caller can know
	extraDis       []string // sources of Disadvantage only this caller can know

	attackerConds []string // filled by gather
	targetConds   []string
	oathAdv       *bool // the Oathbow's ruling for this attack, asked once
	oathDis       bool
	effectKinds   map[int]map[string]bool // each creature's combat effects by kind, read once per attack (take)
}

// take uses up a one-roll effect on a creature (takeCombatEffectFrom), asking the database only when the creature has an effect of
// that kind: the attack reads each creature's effects once (database review D13: six probes per attack that found nothing).
func (c *attackCtx) take(id int, kind string, notFrom int) (bool, string) {
	if id == 0 || c.lobby <= 0 {
		return false, ""
	}
	if c.effectKinds == nil {
		c.effectKinds = map[int]map[string]bool{}
	}
	kinds, read := c.effectKinds[id]
	if !read {
		kinds = map[string]bool{}
		for _, e := range combatEffectsOn(c.lobby, id) {
			kinds[e.Kind] = true
		}
		c.effectKinds[id] = kinds
	}
	if !kinds[kind] {
		return false, ""
	}
	took, origin := takeCombatEffectFrom(c.lobby, id, kind, notFrom)
	if took {
		delete(c.effectKinds, id) // another of the kind may be left: the next take reads again
	}
	return took, origin
}

// oathbow: the Oathbow's effect on this attack: Advantage against the sworn enemy, Disadvantage with any other weapon while it
// lives (items_c4_2024.go). Asked once per attack: saying "swift death" names the sworn enemy.
func (c *attackCtx) oathbow() (adv, dis bool) {
	if c.oathAdv == nil {
		a, d := false, false
		if c.attacker > 0 && c.weapon {
			a, d, _ = oathbowRoll(c.attacker, c.weaponKey, c.desc)
		}
		c.oathAdv, c.oathDis = &a, d
	}
	return *c.oathAdv, c.oathDis
}

// hasCond: the condition is in the list, in any letter case, with or without a ":detail" suffix.
func hasCond(conds []string, name string) bool {
	for _, c := range conds {
		c = strings.ToLower(c)
		if c == name || strings.HasPrefix(c, name+":") {
			return true
		}
	}
	return false
}

// creatureConditions: the conditions of a creature as an attack roll sees them. A character at 0 Hit Points is Unconscious and
// Prone (SRD 5.2.1 "Falling to 0 Hit Points"); a creature outlined by Faerie Fire gets nothing from being Invisible.
func creatureConditions(lobbyID, id int) []string {
	var conds []string
	switch {
	case id > 0 && !isCompanionCombatID(id):
		refreshConcentrationConditions(id) // Invisibility whose caster lost Concentration
		conds = charConditionsNow(id)      // its records and, at 0 Hit Points, Unconscious, Incapacitated and Prone (conditions_legacy.go)
	case id < 0, isCompanionCombatID(id): // a companion's records are kept like a monster's (the condition owner), and were not read here: a Paralyzed companion gave attackers nothing
		conds = append(conditionNames(lobbyID, id), combatEffectNames(lobbyID, id)...)
	}
	return withoutInvisible(lobbyID, id, conds)
}

// armorClassOf: a creature's Armor Class against an attack: its own, what spells change (Shield, Shield of Faith, Haste, Slow,
// Warding Bond) and cover (coverBonusOf, cover_2024.go: the most protective source only).
func armorClassOf(lobbyID, id int) int {
	switch {
	case id >= companionIDBase: // a companion: its own Armor Class (before this branch the characters table was read: AC 0, no row)
		if c, ok := activeCompanionInCampaign(lobbyID, id); ok {
			return c.AC + coverBonusOf(lobbyID, id) + spellACAdjust(lobbyID, id)
		}
	case id > 0:
		var ac int
		db.QueryRow(`SELECT COALESCE(ac,10) FROM characters WHERE id = $1`, id).Scan(&ac)
		return ac + coverBonusOf(lobbyID, id) + spellACAdjust(lobbyID, id)
	case id < 0:
		for _, e := range combatEntries(lobbyID) {
			if asInt(e["id"]) == id {
				return asInt(e["ac"]) + coverBonusOf(lobbyID, id) + spellACAdjust(lobbyID, id) // a monster's cover too (SRD-GL-Cover-2)
			}
		}
	}
	return 10
}

// withinFive: the attacker is within 5 feet of the target. The battle map decides when both are on it; without one a melee
// attack is within 5 feet, and a character's ranged attack is when the character has said an enemy is next to it.
func (c *attackCtx) withinFive() bool {
	if c.within5 != nil {
		return *c.within5
	}
	if c.attacker != 0 && c.target != 0 {
		if d, ok := creatureDistance(c.lobby, c.attacker, c.target); ok {
			return d <= 5
		}
	}
	if c.melee {
		return true
	}
	return c.attacker > 0 && isInMeleeRange(c.attacker)
}

// seesUnseen: the creature perceives an Invisible or hidden creature distFeet away anyway: Blindsight or Truesight that reaches
// it (SRD 5.2.1: each sense works "within a specific range"), See Invisibility, a Ranger's Feral Senses (Blindsight 30 feet).
// distFeet 0 is an unknown distance (no battle map): any such sense counts, the GM placing the creatures. Before Dec 5 any
// Blindsight or Truesight saw an Invisible creature at any distance (ledger SRD-GL-Blindsight-3, Truesight-4).
func seesUnseen(lobbyID, id, distFeet int) bool {
	if id == 0 || isCompanionCombatID(id) {
		return false
	}
	_, blind, truesight := creatureVision(lobbyID, id) // a character's includes True Seeing's 120 feet (buffTruesight)
	if id > 0 {
		if _, ok := charBuff(id, "see_invisibility"); ok {
			return true
		}
		if hasFeralSenses(id) && blind < 30 {
			blind = 30
		}
	}
	reach := func(r int) bool { return r > 0 && (distFeet <= 0 || r >= distFeet) }
	return reach(blind) || reach(truesight)
}

// attackerSeesTarget: the attacker can see the target - the one reading of sight an attack roll asks (Faerie Fire's "if the attacker
// can see it"). A Blinded attacker perceives only what its Blindsight reaches; an Invisible target is seen only by Blindsight,
// Truesight and the like (targetInvisibleToAttacker); an area or the light can hide the target (lightOrAreaHidesTarget). The last two
// are also the attack's can't-see Disadvantage rows. An attack with no known attacker or target counts as seen.
func (c *attackCtx) attackerSeesTarget() bool {
	if c.attacker == 0 || c.target == 0 {
		return true
	}
	if hasCond(c.attackerConds, "blinded") && !blindsightReaches(c.lobby, c.attacker, c.distanceFeet()) {
		return false
	}
	return !c.targetInvisibleToAttacker() && !c.lightOrAreaHidesTarget()
}

// targetInvisibleToAttacker: the target is Invisible (or hidden: SRD 5.2.1 Hide, "While hidden, you have the Invisible condition";
// ledger SRD-GL-Hide-3) and the attacker has no sense that perceives it.
// targetCantSeeAttacker: the target can't see the attacker - an Invisible or hidden attacker its senses don't pierce, or one an area
// or the dark hides. The one reading for the Advantage of an unseen attacker and for the Dodge's "if you can see the attacker".
func (c *attackCtx) targetCantSeeAttacker() bool {
	return (hasCond(c.attackerConds, "invisible") || hasCond(c.attackerConds, "hidden")) && !seesUnseen(c.lobby, c.target, c.distanceFeet()) ||
		c.target != 0 && c.lobby > 0 && (areaBlocksSight(c.lobby, c.target, c.attacker) ||
			!creatureSeesInLighting(c.lobby, c.target, monsterLightingAt(c.lobby, c.attacker), c.distanceFeet()))
}

func (c *attackCtx) targetInvisibleToAttacker() bool {
	return (hasCond(c.targetConds, "invisible") || hasCond(c.targetConds, "hidden")) && !seesUnseen(c.lobby, c.attacker, c.distanceFeet())
}

// lightOrAreaHidesTarget: an opaque area (Magical Darkness, fog, ink: either endpoint inside, or the line crossing it) or the light on
// the target's square leaves the target unseen - for a monster attacker too, with its senses and the map distance.
func (c *attackCtx) lightOrAreaHidesTarget() bool {
	return lightOrAreaHides(c.lobby, c.attacker, c.target, c.distanceFeet())
}

// lightOrAreaHides: viewer can't see target for the light on the target's square or an area that blocks sight (an opaque emanation,
// Magical Darkness, a Heavily Obscured area), with the viewer's senses at that distance. The one reading for an attack roll and for
// an Opportunity Attack's "a creature that you can see" (reactorSees).
func lightOrAreaHides(lobby, viewer, target, distFeet int) bool {
	if viewer == 0 || lobby <= 0 {
		return false
	}
	if areaBlocksSight(lobby, viewer, target) { // obscured_areas_2024.go
		return true
	}
	return !creatureSeesInLighting(lobby, viewer, monsterLightingAt(lobby, target), distFeet)
}

func (c *attackCtx) monsterKey(id int) string {
	if id >= 0 {
		return ""
	}
	if e, _, ok := monsterCombatant(c.lobby, id); ok {
		return fmt.Sprint(e["monster_key"])
	}
	return ""
}

// attackSource is one thing that gives an attack roll Advantage or Disadvantage.
type attackSource struct {
	adv     bool                              // true: Advantage; false: Disadvantage
	why     string                            // the words shown for it
	applies func(c *attackCtx) (bool, string) // whether it applies to this attack; a non-empty string replaces why
}

func yes(b bool) (bool, string) { return b, "" }

// attackSources: every source of Advantage and Disadvantage on an attack roll (SRD 5.2.1). Each row decides from the attacker,
// the target and the kind of attack whether it applies; a row that is used up by the attack (Help, a GM's grant, Sap) is used
// up here and nowhere else.
var woundedTargetAdvantage = regexp.MustCompile(`(?i)\bwith Advantage if the target doesn['’]t have all its Hit Points\b`)

// targetMissingHitPoints reads current and maximum Hit Points from the target's
// owner. Temporary Hit Points do not count toward either amount.
func targetMissingHitPoints(lobby, target int) bool {
	switch {
	case isCompanionCombatID(target):
		c, ok := activeCompanionInCampaign(lobby, target)
		return ok && c.MaxHP > 0 && c.HP < c.MaxHP
	case target < 0:
		v := monsterEntryVitals(lobby, target)
		return v.Max > 0 && v.HP < v.Max
	case target > 0:
		var hp, maximum int
		err := db.QueryRow(`SELECT hp,max_hp FROM characters WHERE id=$1 AND lobby_id=$2`, target, lobby).Scan(&hp, &maximum)
		return err == nil && maximum > 0 && hp < maximum
	}
	return false
}

var attackSources = []attackSource{
	{true, "target is missing Hit Points", func(c *attackCtx) (bool, string) {
		header, _, _ := strings.Cut(c.statBlockAttack, "Hit:")
		return yes(woundedTargetAdvantage.MatchString(header) && targetMissingHitPoints(c.lobby, c.target))
	}},
	// ---- Advantage: the attacker's traits
	{true, "Pack Tactics", func(c *attackCtx) (bool, string) { // an ally of the monster, not Incapacitated, within 5 feet of the target
		return yes(c.attacker < 0 && monsterHasTrait(c.lobby, c.attacker, "Pack Tactics") && allyNextToTarget(c.lobby, c.attacker, c.target, c.allySaid))
	}},
	{true, "its own rider (Advantage on the next attack roll it makes this turn)", func(c *attackCtx) (bool, string) {
		return yes(c.attacker != 0 && c.lobby > 0 && takeCondMarker(c.lobby, c.attacker, "adv_next_attack"))
	}},
	// ---- Advantage: the target's state
	{true, "", func(c *attackCtx) (bool, string) { // Blinded, Paralyzed, Petrified, Restrained, Stunned, Unconscious; Prone within 5 feet
		var why []string
		for _, cond := range []string{"blinded", "paralyzed", "petrified", "restrained", "stunned", "unconscious"} {
			if hasCond(c.targetConds, cond) {
				why = append(why, titleCase(cond))
			}
		}
		if hasCond(c.targetConds, "prone") && c.withinFive() {
			why = append(why, "Prone")
		}
		return len(why) > 0, "the target is " + strings.Join(why, ", ")
	}},
	{true, "the target attacked recklessly", func(c *attackCtx) (bool, string) { return yes(hasCond(c.targetConds, "reckless")) }}, // Reckless Attack
	{true, "Faerie Fire", func(c *attackCtx) (bool, string) { // "Advantage if the attacker can see it" (SRD 5.2.1 Faerie Fire)
		return yes(c.target != 0 && outlined(c.lobby, c.target) && c.attackerSeesTarget())
	}},
	{true, "Help", func(c *attackCtx) (bool, string) { // the Help action: the next attack roll against the creature by an ally of the helper
		took, _ := c.take(c.target, "assisted", c.attacker)
		return yes(took)
	}},
	{true, "the target is exposed", func(c *attackCtx) (bool, string) { // a saved Stunning Strike, Guiding Bolt: the next attack roll against it
		if c.target == 0 {
			return false, ""
		}
		took, origin := c.take(c.target, "exposed", 0)
		return took, effectReason(origin, "the target is exposed")
	}},
	// ---- Advantage: the attacker's state
	{true, "the target can't see the attacker", func(c *attackCtx) (bool, string) { return yes(c.targetCantSeeAttacker()) }},
	{true, "a granted Advantage", func(c *attackCtx) (bool, string) { // an ally's attached ally_grant (monster_mechanics_2024.go: allyGrant)
		w := grantedAdvantage(c.lobby, c.attacker, advAttacksMarker)
		return w != "", w
	}},
	{true, "Aura of Authority", func(c *attackCtx) (bool, string) { // Hobgoblin Captain, or an attached ally_aura (allyAuraFor)
		name := allyAuraFor(c.lobby, c.attacker, "advantage", "")
		return name != "", name
	}},
	{true, "", func(c *attackCtx) (bool, string) { // Blood Frenzy, Bloodied Fury, Bloodied Frenzy: the attacker's own trait (rollTraitAdvantage)
		if c.attacker == 0 || (c.attacker > 0 && !isCompanionCombatID(c.attacker)) {
			return false, ""
		}
		name := rollTraitAdvantage(c.lobby, c.attacker, false, c.melee, c.target)
		return name != "", name
	}},
	{true, "it is attached to the target", func(c *attackCtx) (bool, string) { // "While attached to a target, it ... has Advantage on its attack rolls" (the attach owner's rider, monster_attach_2024.go)
		if c.attacker == 0 || c.target == 0 {
			return false, ""
		}
		tid, ok := attachOnlyTarget(c.lobby, c.attacker)
		return yes(ok && tid == c.target)
	}},
	{true, "Foresight", func(c *attackCtx) (bool, string) { return yes(c.attacker > 0 && buffAttackAdvantage(c.attacker)) }},
	{true, "the Jester card", func(c *attackCtx) (bool, string) {
		if c.attacker <= 0 {
			return false, ""
		}
		a, _ := deckD20(c.attacker)
		return yes(a)
	}},
	{true, "the GM's ruling", func(c *attackCtx) (bool, string) { // POST /api/campaigns/{id}/gm/grant-advantage: the character's next attack roll
		took, _ := c.take(max(c.attacker, 0), "gm_advantage", 0)
		return yes(took)
	}},
	// ---- Advantage: a character's features and items
	{true, "Vex", func(c *attackCtx) (bool, string) { // the Vex mastery: the next attack roll against the creature it hit
		if c.attacker <= 0 {
			return false, ""
		}
		if v, ok := vexMarks.Load(c.attacker); ok && v.(vexMark).Target == c.target {
			vexMarks.Delete(c.attacker)
			return true, ""
		}
		return false, ""
	}},
	{true, "Reckless Attack", func(c *attackCtx) (bool, string) { // Barbarian: Advantage on attack rolls using Strength until the start of its next turn (the "reckless" marker, declareReckless)
		return yes(c.strength && hasCond(c.attackerConds, "reckless"))
	}},
	{true, "Steady Aim", func(c *attackCtx) (bool, string) { return yes(c.attacker > 0 && takeSteadyAim(c.attacker)) }},     // Rogue: the next attack roll this turn
	{true, "Precise Hunter", func(c *attackCtx) (bool, string) { return yes(c.attacker > 0 && preciseHunter(c.attacker)) }}, // Ranger 17: against the creature marked by Hunter's Mark
	{true, "Grappler", func(c *attackCtx) (bool, string) { return yes(c.attacker > 0 && grapplerAdvantage(c.attacker)) }},   // the feat: against a creature the attacker has Grappled
	{true, "Ring of Elemental Command", func(c *attackCtx) (bool, string) { // the wearer attacks an Elemental of the ring's plane
		return yes(c.attacker > 0 && c.target < 0 && elementalBane(c.attacker, c.monsterKey(c.target)))
	}},
	{true, "the Oathbow's sworn enemy", func(c *attackCtx) (bool, string) {
		a, _ := c.oathbow()
		return yes(a)
	}},

	// ---- Disadvantage: the attacker's state
	{false, "", func(c *attackCtx) (bool, string) { // Blinded, Frightened, Poisoned, Prone, Restrained
		var why []string
		for _, cond := range []string{"blinded", "frightened", "poisoned", "prone", "restrained"} {
			if !hasCond(c.attackerConds, cond) {
				continue
			}
			if cond == "frightened" { // SRD 5.2.1: "while the source of fear is within line of sight" (frightened_sight_2024.go)
				if f := frightenedReason(c.lobby, c.attacker); f != "" {
					why = append(why, f)
				}
				continue
			}
			why = append(why, titleCase(cond))
		}
		return len(why) > 0, "the attacker is " + strings.Join(why, ", ")
	}},
	{false, "the attacker can't see in this light", func(c *attackCtx) (bool, string) {
		// The unseen-target leg of the shared model: the opaque emanation (either endpoint inside,
		// or the line crossing it) or the light on the target's square leaves the target unseen -
		// for a monster attacker too, with its senses and the map distance (creatureSeesInLighting).
		// The matching unseen-attacker Advantage lives above, so two creatures unable to see each
		// other cancel to a straight roll (SRD 5.2.1 "Blinded").
		return yes(c.lightOrAreaHidesTarget())
	}},
	{false, "Sunlight Sensitivity", func(c *attackCtx) (bool, string) { // the attacker's own light trait, in its light (creature_senses_2024.go)
		p := lightPenaltyNow(c.lobby, c.attacker)
		return p.Attacks, p.Trait
	}},
	{false, "the attacker is Grappled by another creature", func(c *attackCtx) (bool, string) {
		return yes(c.attacker != 0 && c.target != 0 && grappledAttackPenalty(c.lobby, c.attacker, c.target))
	}},
	{false, "Disadvantage on its next attack roll", func(c *attackCtx) (bool, string) { // the Sap mastery, Vicious Mockery, the GM's rider: named by what gave it
		if c.attacker == 0 {
			return false, ""
		}
		took, origin := c.take(c.attacker, "sap", 0)
		return took, effectReason(origin, "Disadvantage on its next attack roll")
	}},
	{false, "a Disadvantage rider on its next attack roll", func(c *attackCtx) (bool, string) { // "Disadvantage on the next attack roll it makes before the end of its next turn": used up
		return yes(c.attacker != 0 && c.lobby > 0 && takeCondMarker(c.lobby, c.attacker, "disadv_next_attack"))
	}},
	{false, "a Disadvantage rider on its attack rolls", func(c *attackCtx) (bool, string) { // "Disadvantage on attack rolls until the end of its next turn"
		return yes(c.attacker != 0 && c.lobby > 0 && hasCondMarker(c.lobby, c.attacker, "disadv_attacks"))
	}},
	{false, "", func(c *attackCtx) (bool, string) {
		reason := damageDisadvantageForAttack(c.lobby, c.attacker)
		return reason != "", reason
	}},
	{false, "armor the attacker isn't trained in", func(c *attackCtx) (bool, string) { // any D20 Test that uses Strength or Dexterity
		return yes(c.attacker > 0 && c.weapon && isWearingNonProficientArmor(c.attacker))
	}},
	{false, "the Fool card", func(c *attackCtx) (bool, string) {
		if c.attacker <= 0 {
			return false, ""
		}
		_, d := deckD20(c.attacker)
		return yes(d)
	}},
	{false, "the GM's ruling", func(c *attackCtx) (bool, string) {
		took, _ := c.take(max(c.attacker, 0), "gm_disadvantage", 0)
		return yes(took)
	}},
	{false, "another weapon while the Oathbow's sworn enemy lives", func(c *attackCtx) (bool, string) {
		_, d := c.oathbow()
		return yes(d)
	}},
	{false, "underwater", func(c *attackCtx) (bool, string) { // a weapon attack underwater: ranged, or melee without Piercing damage or a Swim Speed
		if c.attacker <= 0 || !c.weapon || !isUnderwaterCombat(c.lobby) {
			return false, ""
		}
		return yes(!c.melee || (!c.piercing && !hasSwimSpeed(c.attacker)))
	}},
	// ---- Disadvantage: range
	{false, "long range", func(c *attackCtx) (bool, string) { return yes(c.longRange) }},
	{false, "a ranged attack with an enemy within 5 feet", func(c *attackCtx) (bool, string) {
		switch {
		case c.melee:
			return false, ""
		case c.attacker < 0:
			return yes(characterAdjacentToMonster(c.lobby, c.attacker))
		case c.attacker > 0:
			return yes(c.closeRange || enemyWithinFive(c.lobby, c.attacker, c.desc))
		}
		return false, ""
	}},
	// ---- Disadvantage: the target's state and defenses
	{false, "the attacker can't see the target", func(c *attackCtx) (bool, string) {
		return yes(c.targetInvisibleToAttacker())
	}},
	{false, "the target is Prone and more than 5 feet away", func(c *attackCtx) (bool, string) {
		return yes(hasCond(c.targetConds, "prone") && !c.withinFive())
	}},
	{false, "the target is Dodging", func(c *attackCtx) (bool, string) { // the Dodge action (dodge_2024.go): only against an attacker the dodger can see (SRD-GL-Dodge-1)
		return yes(c.target > 0 && dodgeActive(c.target) && !c.targetCantSeeAttacker())
	}},
	{false, "", func(c *attackCtx) (bool, string) { // Blurred Form: the target's own trait (attackedWithDisadvantage)
		if c.lobby <= 0 || c.target == 0 {
			return false, ""
		}
		name := attackedWithDisadvantage(c.lobby, c.target, c.targetConds)
		return name != "", name
	}},
	{false, "Foresight", func(c *attackCtx) (bool, string) {
		if c.target <= 0 {
			return false, ""
		}
		_, ok := buffEffect(c.lobby, c.target, "foresight")
		return yes(ok)
	}},
	{false, "Blur", func(c *attackCtx) (bool, string) {
		if c.target <= 0 {
			return false, ""
		}
		_, ok := buffEffect(c.lobby, c.target, "blur")
		return yes(ok && !seesUnseen(c.lobby, c.attacker, c.distanceFeet())) // Blindsight and Truesight see through it
	}},
	{false, "Holy Aura", func(c *attackCtx) (bool, string) {
		if c.target <= 0 {
			return false, ""
		}
		ok, _ := holyAuraOn(c.lobby, c.target)
		return yes(ok)
	}},
	{false, "Protection from Evil and Good", func(c *attackCtx) (bool, string) {
		if c.target <= 0 || c.attacker >= 0 {
			return false, ""
		}
		_, ok := buffEffect(c.lobby, c.target, "protection_from_evil_and_good")
		return yes(ok && evilGoodTypes[strings.ToLower(monsterTypeOf(c.lobby, c.attacker))])
	}},
	{false, "Magic Circle", func(c *attackCtx) (bool, string) {
		if c.target <= 0 {
			return false, ""
		}
		ok, _ := moreAttackDisadvantage(c.lobby, c.attacker, c.target)
		return yes(ok)
	}},
	{false, "Robe of Scintillating Colors", func(c *attackCtx) (bool, string) { return yes(c.target > 0 && robeDazzle(c.lobby, c.target)) }},
	{false, "Cloak of Displacement", func(c *attackCtx) (bool, string) { return yes(c.target > 0 && cloakOfDisplacement(c.lobby, c.target)) }},
	{false, "Ring of Elemental Command", func(c *attackCtx) (bool, string) { // an Elemental attacks the wearer with Disadvantage
		return yes(c.target > 0 && c.attacker < 0 && elementalBane(c.target, c.monsterKey(c.attacker)))
	}},
	{false, "Escape the Horde", func(c *attackCtx) (bool, string) { // Hunter: Opportunity Attacks against you have Disadvantage
		return yes(c.opportunity && c.target > 0 && hunterDefense(c.target) == "escape_the_horde")
	}},
	{false, "Multiattack Defense", func(c *attackCtx) (bool, string) { // Hunter: a creature that hit you has Disadvantage on its other attack rolls against you this turn
		return yes(c.target > 0 && c.attacker != 0 && multiattackDefenseApplies(c.target, c.attacker))
	}},
}

// distanceFeet: the map distance between attacker and target, 0 when the combat has no map (the
// vision helpers then count any positive range, the pre-existing convention).
func (c *attackCtx) distanceFeet() int {
	m, ok := activeEncounterMap(c.lobby)
	if !ok {
		return 0
	}
	a, okA := m.token(c.attacker)
	b, okB := m.token(c.target)
	if !okA || !okB {
		return 0
	}
	return tokenDistanceFeet(a, b)
}

// gather collects everything the attack rule needs: both sides' conditions, the Armor Class, every source of Advantage and
// Disadvantage, what is added to the roll, and whether a hit is automatically a Critical Hit.
func (c *attackCtx) gather() game.AttackRoll {
	if c.attacker > 0 && c.target < 0 { // some feature helpers (Precise Hunter, Grappler, the Oathbow) read the attacked monster from here
		if prev, had := attackTargets.Load(c.attacker); !had || prev != c.target {
			attackTargets.Store(c.attacker, c.target)
			if had {
				defer attackTargets.Store(c.attacker, prev)
			} else {
				defer attackTargets.Delete(c.attacker)
			}
		}
	}
	if c.attacker != 0 {
		c.attackerConds = creatureConditions(c.lobby, c.attacker)
	}
	if c.target != 0 {
		c.targetConds = creatureConditions(c.lobby, c.target)
	}
	a := game.AttackRoll{Bonus: c.bonus, CritFrom: c.critFrom, AutoHit: c.autoHit}
	switch {
	case c.ac != nil:
		a.AC = *c.ac
	case c.target != 0:
		a.AC = armorClassOf(c.lobby, c.target)
	}
	for _, s := range attackSources {
		ok, why := s.applies(c)
		if !ok {
			continue
		}
		if why == "" {
			why = s.why
		}
		if s.adv {
			a.Advantage = append(a.Advantage, why)
		} else {
			a.Disadvantage = append(a.Disadvantage, why)
		}
	}
	a.Advantage = append(a.Advantage, c.extraAdv...)
	a.Disadvantage = append(a.Disadvantage, c.extraDis...)
	if c.attacker != 0 && c.strength && weakenedOn(c.lobby, c.attacker) { // Weakening Breath: Disadvantage on Strength-based D20 Tests
		a.Disadvantage = append(a.Disadvantage, "weakened (a Strength-based D20 Test)")
	}
	// Elusive (Rogue 18): no attack roll has Advantage against the Rogue unless the Rogue is Incapacitated
	if c.target > 0 && len(a.Advantage) > 0 && hasElusive(c.target) && !isIncapacitated(c.target) {
		a.Advantage = nil
	}
	if c.forgoAdvantage {
		a.Advantage = nil
	}
	// what is added to the roll: Bless and Bane on the attacker, and a character's Exhaustion (2 per level on every D20 Test)
	if c.attacker != 0 {
		if adj, note := spellRollAdjust(c.lobby, c.attacker, "attack"); note != "" {
			a.Adjust = append(a.Adjust, game.RollAdjust{Amount: adj, Why: strings.Trim(note, " []")})
		}
	}
	if c.attacker != 0 {
		if n, why := d20MinusRoll(c.lobby, c.attacker); n > 0 { // Giggling Magic: a die subtracted from each attack roll
			a.Adjust = append(a.Adjust, game.RollAdjust{Amount: -n, Why: why})
		}
	}
	if c.attacker != 0 { // every D20 Test: 2 per Exhaustion level, whatever the attacker's kind (exhaustion_any_2024.go)
		if p := game.ExhaustionD20Penalty(exhaustionLevelOfAny(c.lobby, c.attacker)); p > 0 {
			a.Adjust = append(a.Adjust, game.RollAdjust{Amount: -p, Why: fmt.Sprintf("Exhaustion -%d", p)})
		}
	}
	if c.attacker > 0 {
		if c.weapon && c.target < 0 {
			if n := maceOfSmitingAttack(c.attacker, c.monsterKey(c.target)); n != 0 { // +3 in all against a Construct
				a.Adjust = append(a.Adjust, game.RollAdjust{Amount: n, Why: fmt.Sprintf("Mace of Smiting +%d against a Construct", n)})
			}
		}
	}
	if took, _ := c.take(c.target, "sundering", c.attacker); took { // Sundering Blow: the next attack roll against it by another creature
		a.Adjust = append(a.Adjust, game.RollAdjust{Amount: 5, Why: "Sundering Blow +5"})
	}
	// a hit on a Paralyzed or Unconscious creature is a Critical Hit when the attacker is within 5 feet
	a.AutoCrit = (hasCond(c.targetConds, "paralyzed") || hasCond(c.targetConds, "unconscious")) && c.withinFive()
	return a
}

// blocked: the attack can't be made at this target. lost says the attack is used up (a failed save against Sanctuary); note
// is the reason, or what to add to the result when the attack goes ahead (a Sanctuary save that succeeded).
func (c *attackCtx) blocked() (lost bool, note string) {
	if c.target == 0 {
		return false, ""
	}
	if why := etherealBlock(c.lobby, c.target); why != "" {
		return true, why
	}
	if why := totalCoverRefusal(c.lobby, c.target); why != "" { // declared Total Cover (cover_2024.go); the usual paths refuse it earlier
		return true, why
	}
	if why := charmBlocks(c.lobby, c.attacker, c.target, "attack"); why != "" { // Charmed: can't attack the charmer (charm_2024.go)
		return true, why
	}
	if c.attacker != 0 && c.target > 0 { // any attacker, a character too: the spell's ward (before Dec 2 a character read an old condition entry no cast writes)
		return sanctuaryBlocks(c.lobby, c.attacker, c.attackerName(), c.target)
	}
	return false, ""
}

func (c *attackCtx) attackerName() string {
	if c.attacker != 0 {
		return creatureName(c.lobby, c.attacker)
	}
	return "The attacker"
}

// roll makes the attack roll. It returns the roll as gathered, its outcome, and a note for anything that changed the die.
func (c *attackCtx) roll() (game.AttackRoll, game.AttackOutcome, string) {
	chargeAtRoll(c.lobby, c.attacker, c.target) // the attacker's move right before this attack (a charge; creature_movement_2024.go)
	a := c.gather()
	o := a.Roll()
	note := ""
	if c.attacker > 0 && o.Natural == 1 && !o.AutoHit { // Halfling Luck: reroll a 1 on the d20 of a D20 Test, and use the new roll
		if rerolled, used, was := applyHalflingLucky(o.Natural, c.attacker); used {
			o = a.Judge(rerolled)
			note = fmt.Sprintf(" 🍀[Lucky: %d→%d]", was, rerolled)
		}
	}
	if c.spell && c.attacker > 0 && !o.Hit && !o.AutoHit { // Seeking Spell: the cast's first missed spell attack roll is rerolled, and the new roll is used
		if _, seeking := seekingSpell.LoadAndDelete(c.attacker); seeking {
			o = a.Judge(game.RollDie(20))
			note += " (Seeking Spell: the miss is rerolled)"
		}
	}
	if c.attacker > 0 && !o.AutoHit { // Heroic Inspiration (SRD 5.2.1: reroll any die right after rolling it)
		outcome := "miss"
		if o.Hit {
			outcome = "hit"
		}
		asked, reroll := askInspiration(c.attacker, "attack roll with "+c.name, o.Natural, o.Total, fmt.Sprintf("AC %d", a.AC), outcome) // the player decides now (inspiration_prompt_2024.go)
		_, standing := inspiredAttack.LoadAndDelete(c.attacker)                                                                          // else use_inspiration on the action: a miss is rerolled
		if !asked && standing && !o.Hit {
			reroll = true
		}
		reroll = reroll && spendHeroicInspiration(c.attacker)
		if reroll {
			was := o.Natural
			o = a.RerollOne(o, game.RollDie(20)) // one d20, the lower of two (game.RerollOneD20)
			note += fmt.Sprintf(" (Heroic Inspiration spent: the %d is rerolled, now %d)", was, o.Natural)
		}
	}
	if c.attacker != 0 && hasCond(c.attackerConds, "hidden") { // the attack roll gave its Advantage; now the attacker is found (hide_2024.go)
		endHidden(c.lobby, c.attacker)
	}
	if o.Hit && c.target > 0 && c.attacker != 0 && hasMultiattackDefense(c.target) {
		recordMultiattackDefenseHit(c.target, c.attacker) // its other attack rolls against the Hunter this turn have Disadvantage
	}
	return a, o, note
}

// characterSpellAttackBonus: a character's spell attack bonus: Proficiency Bonus, the spellcasting ability modifier and magic
// items (Wand of the War Mage, staffs, Robe of the Archmagi). A Spell Scroll being read uses its own bonus instead.
func characterSpellAttackBonus(charID, charLevel, spellMod int) int {
	if v, ok := itemCastAttack.Load(charID); ok {
		return v.(int)
	}
	return spellAttackWith(charID, charLevel, spellMod) // the spell DC owner (spell_dc_owner_2024.go)
}

// spellAttackIsMelee: the spell's attack is made within reach (Touch or 5 feet), not at range.
func spellAttackIsMelee(rangeText string) bool {
	ft := spellRangeFeet(rangeText)
	return ft >= 0 && ft <= 5
}

// characterWeaponAttack describes a character's attack with a weapon or an Unarmed Strike at whatever it is attacking (the
// monster chosen with target_id). Every weapon attack a character makes starts here: the main attack, the off-hand attack,
// Horde Breaker, a Monk's strikes, Cleave, an Opportunity Attack, Retaliation. bonus is the attack bonus with that weapon.
func characterWeaponAttack(charID, bonus int, w SRDWeapon, hasWeapon bool, weaponKey, description string) attackCtx {
	lobby := lobbyOfChar(charID)
	c := attackCtx{lobby: lobby, attacker: charID, name: "Attack", bonus: bonus, weapon: true, desc: description, weaponKey: weaponKey}
	c.melee = !(hasWeapon && usedAsRanged(w, description)) // a ranged weapon, or a thrown one, is a ranged attack
	c.piercing = hasWeapon && strings.EqualFold(w.DamageType, "piercing")
	d := strings.ToLower(description)
	c.closeRange = strings.Contains(d, "close range") || strings.Contains(d, "in melee") || strings.Contains(d, "within 5") ||
		strings.Contains(d, "point blank") || strings.Contains(d, "point-blank")
	if _, mid, ok := attackedMonster(charID); ok {
		c.target = mid
		c.longRange = hasWeapon && w.Type == "ranged" && attackAtLongRange(lobby, charID, mid, description)
	}
	if _, oa := oaAttackNow.Load(charID); oa && c.melee {
		// SRD-GL-OpportunityAttacks-3: the attack occurs right before the creature leaves the reach, so the distance is the one it had
		// then, not where the GM has since moved it: within 5 feet unless the weapon has Reach (it left a 10-foot reach from there)
		r, _, _ := weaponReach(w, hasWeapon, false)
		beside := r <= 5
		c.within5 = &beside
	}
	c.critFrom = characterCritFrom(charID)
	return c
}

// characterCritFrom: the lowest natural roll that is a Critical Hit for the character's weapon attacks and Unarmed Strikes (a
// Champion's Improved and Superior Critical).
func characterCritFrom(charID int) int {
	var subclass string
	var level int
	db.QueryRow(`SELECT COALESCE(subclass,''), COALESCE(level,1) FROM characters WHERE id = $1`, charID).Scan(&subclass, &level)
	return game.CriticalHitRange(subclass, level)
}

// critNoTarget: with no target the server knows, the GM judges the hit; the damage dice are doubled for a natural roll in the
// character's critical range.
func (c *attackCtx) critNoTarget(o game.AttackOutcome) bool {
	from := c.critFrom
	if from <= 0 {
		from = 20
	}
	return o.Natural != 1 && o.Natural >= from
}

// critDice: the dice as rolled for the text of a result: doubled in number on a Critical Hit ("3d6" -> "6d6").
func critDice(dice string, crit bool) string {
	if !crit {
		return dice
	}
	n, sides, flat, err := game.DiceTerms(dice) // the one dice parser
	if err != nil || n <= 0 {
		return dice + " doubled"
	}
	if flat != 0 {
		return fmt.Sprintf("%dd%d%+d", 2*n, sides, flat)
	}
	return fmt.Sprintf("%dd%d", 2*n, sides)
}
