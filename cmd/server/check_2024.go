package main

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// check_2024.go: the one owner of what gives an ability check Advantage or Disadvantage (SRD 5.2.1), for a character, a monster or a
// companion, as saveSources owns a saving throw's and attackSources an attack's. A route builds a checkCtx, asks sources() and rolls
// with rollCheckD20; it never decides Advantage or Disadvantage itself and never rolls a check's d20 anywhere else
// (TestNoOtherCheckRoll). The bonus of a skill stays checkBonus's (actions_checks_2024.go), Exhaustion's -2 per level
// game.ExhaustionD20Penalty (checkExhaustion), Reliable Talent and the rolls' other adjustments the routes' own.
//
// Reading the sources USES UP what one check uses up (an ally's Help), as attackSources does for Help and Sap.

// checkCtx is one ability check as the sources see it.
type checkCtx struct {
	lobby   int    // the campaign (0: a character's own, found from its row)
	who     int    // the creature that rolls: a character (> 0), a monster (< 0) or a companion (its combat id)
	ability string // "str" or "strength", ...
	skill   string // the skill the check uses ("" for a bare ability check)
	help    string // what an ally's Help names (the skill, or the tool), default the skill
	// passive: the sources of a passive score (Passive Perception): nothing is used up (an ally's Help is for a check rolled)
	passive bool
	// obscured: a Wisdom (Perception) check to see something in a Lightly Obscured space (Dim Light, Darkness seen with Darkvision, a
	// lightly obscuring area), in words: Disadvantage (SRD 5.2.1 Lightly Obscured, Dim Light, Darkvision)
	obscured string
	// from the request (a character's check): the GM's own ruling, a target of a Charisma check, a move of at most half Speed
	gmAdvantage, gmDisadvantage bool
	targetID                    int
	halfSpeedMovement           bool
	// toolAndSkill: proficiency in both the tool and the skill a tool check uses (SRD 5.2.1: Advantage)
	toolAndSkill bool
	// advFrom: an Advantage the route itself knows the rule of (the Talisman of the Sphere on its Arcana check), named in the reply
	advFrom string
	// attitude: the creature an Influence check is aimed at, as the GM recorded it ("friendly": Advantage, "hostile": Disadvantage)
	attitude string
	// escape: the check ends a Grappled condition; holder is the creature holding it (0 when not known)
	escape bool
	holder int
	// dice: two d20s already rolled (0: roll them here). An Influence check whose creature's attitude the GM hasn't recorded is one roll
	// of two dice read three ways (owner, Dec 6): the first alone without Advantage or Disadvantage, the higher with Advantage, the lower with
	// Disadvantage
	dice [2]int
}

// checkWhy: every source that applied, in words (a reply says them, and says when Advantage and Disadvantage cancel).
type checkWhy struct {
	Adv, Dis []string
	Notes    string // the bracketed notes of the buff and item sources ("[Advantage: Foresight]")
	Minus    string // a die subtracted from the check (Giggling Magic): note() says it
	Penalty  int    // what comes off the total: Exhaustion's -2 per level and that die (rolled here: reading the sources of a check uses it up)
	Floor    int    // the d20 counts as at least this (Glibness: a Charisma check's roll can be replaced with a 15); 0 for none
	FloorWhy string
}

// floored is the d20 of the check after its floor (Glibness), and the note that says so when it raised it ("" when it didn't). Every route that rolls a
// check with its sources takes the d20 through it.
func (w checkWhy) floored(d20 int) (int, string) {
	if w.Floor > 0 && d20 < w.Floor {
		return w.Floor, fmt.Sprintf(" [%s: the d20's %d counts as %d]", w.FloorWhy, d20, w.Floor)
	}
	return d20, ""
}

func (w *checkWhy) adv(why string) { w.Adv = append(w.Adv, why) }
func (w *checkWhy) dis(why string) { w.Dis = append(w.Dis, why) }
func (w checkWhy) hasAdv(why string) bool {
	for _, a := range w.Adv {
		if a == why {
			return true
		}
	}
	return false
}
func (w checkWhy) hasDis(why string) bool {
	for _, d := range w.Dis {
		if d == why {
			return true
		}
	}
	return false
}

// Advantage and Disadvantage: whether the roll has either, once the sources say (they cancel to a normal roll in rollCheckD20).
func (w checkWhy) Advantage() bool    { return len(w.Adv) > 0 }
func (w checkWhy) Disadvantage() bool { return len(w.Dis) > 0 }

// escapeDisadvRe: a holder's own words that make escaping its grapple harder ("Ability checks made to escape this grapple have
// Disadvantage": SRD 5.2.1 Mimic).
var escapeDisadvRe = regexp.MustCompile(`(?i)Ability checks made to escape this grapple have Disadvantage`)

// sources decides Advantage and Disadvantage for the check. The rows common to every creature come first (conditions, riders,
// Sunlight Sensitivity, the holder's words); a character's own (class, subclass, species, items, spells, armor, Help, travel pace)
// follow.
func (c checkCtx) sources() checkWhy {
	var w checkWhy
	if c.gmAdvantage {
		w.adv("the GM's ruling")
	}
	if c.gmDisadvantage {
		w.dis("the GM's ruling")
	}
	lobby := c.lobby
	if lobby == 0 && c.who > 0 && !isCompanionCombatID(c.who) {
		lobby = lobbyOfChar(c.who)
	}
	w.Penalty = checkExhaustion(lobby, c.who)
	if c.who > 0 && !isCompanionCombatID(c.who) && checkIsCharisma(c.ability) && hasSpellEffect(lobby, c.who, "glibness") {
		w.Floor, w.FloorWhy = 15, "Glibness" // "when you make a Charisma check, you can replace the number you roll with a 15"
	}
	if n, what := d20MinusRoll(lobby, c.who); n > 0 { // Giggling Magic: a die subtracted from each ability check
		w.Penalty += n
		w.Minus = " [" + what + "]"
	}
	// ---- every creature
	conds := creatureConditions(lobby, c.who)
	if game.HasCondition(conds, game.ConditionPoisoned) {
		w.dis("Poisoned")
	}
	if game.HasCondition(conds, game.ConditionFrightened) {
		if why := frightenedReason(lobby, c.who); why != "" {
			w.dis(why)
		}
	}
	if w2 := grantedAdvantage(lobby, c.who, advChecksMarker); w2 != "" { // an ally's attached ally_grant (monster_mechanics_2024.go: allyGrant)
		w.adv(w2)
	}
	if lobby > 0 && hasCondMarker(lobby, c.who, "disadv_checks") { // "Disadvantage on ... ability checks until ..." (disadvantage_riders_2024.go)
		w.dis("a Disadvantage rider on its ability checks")
	}
	if lobby > 0 && hasCondMarker(lobby, c.who, damageDisadvantageMarker) { // "If it takes Fire damage, it has Disadvantage on attack rolls and ability checks until ..."
		if t, ok := creatureHasTraitText(lobby, c.who, damageDisadvantageRe); ok {
			if m := damageDisadvantageRe.FindStringSubmatch(t.Text); m != nil && m[2] != "" {
				w.dis(t.Name)
			}
		}
	}
	if lobby > 0 {
		if p := lightPenaltyNow(lobby, c.who); p.Checks { // Sunlight Sensitivity and the light traits a GM attached (creature_senses_2024.go)
			w.dis(p.Trait)
		}
	}
	if lobby > 0 && c.ability != "" && shortAbility(c.ability) == "str" && weakenedOn(lobby, c.who) { // Weakening Breath: Strength-based D20 Tests
		w.dis("weakened (a Strength-based D20 Test)")
	}
	if lobby > 0 && c.ability != "" && hexOnChecks(lobby, c.who, c.ability) { // Hex: Disadvantage on the chosen ability's checks
		w.dis("Hex")
	}
	if c.escape && lobby > 0 && c.holder != 0 && holderMakesEscapeHarder(lobby, c.holder) {
		w.dis("its holder's own words (escaping this grapple has Disadvantage)")
	}
	if c.advFrom != "" {
		w.adv(c.advFrom)
	}
	if c.toolAndSkill {
		w.adv("proficiency in the tool and the skill")
	}
	if c.obscured != "" && strings.EqualFold(c.skill, "perception") {
		w.dis(c.obscured)
	}
	switch c.attitude { // SRD 5.2.1 Influence: a Friendly creature gives Advantage, a Hostile one Disadvantage
	case "friendly":
		w.adv("a Friendly creature")
	case "hostile":
		w.dis("a Hostile creature")
	}
	if c.targetID != 0 && socialCheck(c.ability, c.skill) && charmedBy(lobby, c.targetID, c.who) { // Charmed: the charmer's social checks at the charmed (a monster charmer too; SRD-GL-Charmed-3)
		w.adv("Charmed target")
	}
	if c.who <= 0 || isCompanionCombatID(c.who) {
		return w
	}
	// ---- a character
	id := c.who
	ability := strings.ToLower(strings.TrimSpace(c.ability))
	skill := c.skill
	var subclass string
	var level int
	db.QueryRow(`SELECT COALESCE(subclass,''), COALESCE(level,1) FROM characters WHERE id=$1`, id).Scan(&subclass, &level)
	if skill == "athletics" && subclass != "" && hasSubclassFeature(subclass, level, "remarkable_athlete") { // Champion
		w.adv("Remarkable Athlete")
	}
	if skill == "stealth" && c.halfSpeedMovement && subclass != "" && hasSubclassFeature(subclass, level, "supreme_sneak") { // Thief
		w.adv("Supreme Sneak")
	}
	if bootsOfElvenkind(id, skill) { // F112 (rogue_fixes_2024.go)
		w.adv("Boots of Elvenkind / Cloak of the Bat")
	}
	if (ability == "str" || ability == "strength" || ability == "dex" || ability == "dexterity") && isWearingNonProficientArmor(id) {
		w.dis("armor without proficiency")
	}
	if skill == "stealth" && armorStealthDisadvantage(id) { // SRD 5.2.1 Armor, Stealth column
		w.dis("armor (Stealth Disadvantage)")
	}
	if largeFormAdvantage(id, ability) { // Goliath Large Form: Advantage on Strength checks
		w.adv("Large Form")
	}
	if c.escape && powerfulBuild(id) { // Goliath Powerful Build: Advantage on any check to end the Grappled condition
		w.adv("Powerful Build")
	}
	help := c.help
	if help == "" {
		help = skill
	}
	if !c.passive && takeHelpedCheck(id, help) { // an ally's Help (Assist an Ability Check): used up here
		w.adv("Help")
	}
	if pAdv, pDis, _ := travelPaceEffect(lobby, skill); pAdv { // Fast: Disadvantage on Perception, Survival, Stealth; Slow: Advantage on Perception, Survival
		w.adv("travel pace")
	} else if pDis {
		w.dis("travel pace")
	}
	if ok, why := itemSkillAdvantage(id, skill); ok { // Cloak of Elvenkind, Eyes of the Eagle, Robe of Eyes ... (F204)
		w.adv(why)
		w.Notes += " [Advantage: " + why + "]"
	}
	if ok, why := buffCheckAdvantage(id, ability); ok { // Foresight, Enhance Ability (buff_spells_2024.go)
		w.adv(why)
		w.Notes += " [Advantage: " + why + "]"
	}
	if dis, why := moreCheckDisadvantage(id, ability); dis { // Reduce (spells_more_2024.go)
		w.dis(why)
		w.Notes += " [Disadvantage: " + why + "]"
	}
	return w
}

// rollCheckD20 is the one d20 of an ability check: Advantage and Disadvantage cancel (SRD 5.2.1), final is the number that counts,
// r1 and r2 the dice rolled (r2 is 0 for a normal roll), kind says how it was rolled.
// rollD20Pair: two d20s rolled once, for a check read several ways (checkCtx.dice: an Influence check whose creature's attitude isn't recorded).
func rollD20Pair() [2]int { return [2]int{game.RollDie(20), game.RollDie(20)} }

func rollCheckD20(adv, dis bool) (final, r1, r2 int, kind string) {
	switch {
	case adv && !dis:
		final, r1, r2 = game.RollWithAdvantage()
		return final, r1, r2, "advantage"
	case dis && !adv:
		final, r1, r2 = game.RollWithDisadvantage()
		return final, r1, r2, "disadvantage"
	}
	final = game.RollDie(20)
	return final, final, 0, "normal"
}

// note says in words why the roll had Advantage or Disadvantage (or why they cancelled): the bracket every route's reply carries.
func (w checkWhy) note() string {
	return w.advNote() + w.Minus
}

// advNote is note() without the subtracted die.
func (w checkWhy) advNote() string {
	switch {
	case w.Advantage() && w.Disadvantage():
		return " [Advantage (" + strings.Join(w.Adv, ", ") + ") and Disadvantage (" + strings.Join(w.Dis, ", ") + ") cancel]"
	case w.Advantage():
		return " [Advantage: " + strings.Join(w.Adv, ", ") + "]"
	case w.Disadvantage():
		return " [Disadvantage: " + strings.Join(w.Dis, ", ") + "]"
	}
	return ""
}

// checkRoll is one check's d20 as the owner rolled it, with every source that applied.
type checkRoll struct {
	Final, R1, R2 int
	Kind          string // "normal", "advantage" or "disadvantage" (cancelled sources roll normally)
	Why           checkWhy
	Penalty       int // Exhaustion's -2 per level (checkExhaustion): the route takes it off the total
}

// roll asks the sources and rolls the check's one d20: the call of every route that has nothing to add to either.
func (c checkCtx) roll() checkRoll {
	why := c.sources()
	f, r1, r2, kind := rollCheckD20(why.Advantage(), why.Disadvantage())
	if c.dice[0] > 0 && c.dice[1] > 0 { // the dice already rolled, read the way this check's Advantage or Disadvantage reads them
		switch kind {
		case "advantage":
			f, r1, r2 = max(c.dice[0], c.dice[1]), c.dice[0], c.dice[1]
		case "disadvantage":
			f, r1, r2 = min(c.dice[0], c.dice[1]), c.dice[0], c.dice[1]
		default:
			f, r1, r2 = c.dice[0], c.dice[0], 0
		}
	}
	f, floorNote := why.floored(f) // Glibness
	why.Minus += floorNote
	return checkRoll{Final: f, R1: r1, R2: r2, Kind: kind, Why: why, Penalty: why.Penalty}
}

// spellcastingCheck is a caster's spellcasting ability check (Dispel Magic against a higher-level spell, a scroll above what it can cast):
// the roll the owner's with its after-roll stage, the modifier the route's. total is after everything; note says what changed the d20 and
// why it had Advantage or Disadvantage.
func spellcastingCheck(lobby, caster int, ability string, mod, dc int) (total, d20 int, note string) {
	cr := checkCtx{lobby: lobby, who: caster, ability: ability}.rollWith(checkAfter{Bonus: mod, DC: dc})
	return cr.Total, cr.D20, cr.afterNote()
}

// checkExhaustion: the penalty Exhaustion puts on a creature's check (SRD 5.2.1: -2 per level, a D20 Test), any kind of creature.
func checkExhaustion(lobby, who int) int {
	return game.ExhaustionD20Penalty(exhaustionLevelOfAny(lobby, who))
}

// frightenSourceInSight: a Frightened creature's source of fear is within line of sight (SRD 5.2.1 Frightened: Disadvantage on ability
// checks and attack rolls "while the source of fear is within line of sight"). The battle map decides when it can; otherwise the GM's
// ruling, and until the GM rules it is assumed in sight (frightened_sight_2024.go). The one reading for checks and attacks.
func frightenSourceInSight(lobby, who int) bool {
	return frightenSightOf(lobby, who) != fearOutOfSight
}

// holderMakesEscapeHarder: the creature that holds a grapple says escaping it has Disadvantage (read from its stat block's text).
func holderMakesEscapeHarder(lobby, holder int) bool {
	if holder >= 0 {
		return false
	}
	_, meta, ok := monsterCombatant(lobby, holder)
	if !ok || meta == nil {
		return false
	}
	for _, g := range [][]srdMonsterEntry{meta.Traits, meta.Actions, meta.BonusActions, meta.Reactions} {
		for _, e := range g {
			if escapeDisadvRe.MatchString(e.Text) {
				return true
			}
		}
	}
	return false
}

// powerfulBuild: a Goliath (SRD 5.2.1 Powerful Build: Advantage on any ability check to end the Grappled condition).
func powerfulBuild(charID int) bool {
	var raw []byte
	if db.QueryRow(`SELECT COALESCE(origin, '{}') FROM characters WHERE id = $1`, charID).Scan(&raw) != nil {
		return false
	}
	rec, ok := loadOriginRecord(raw)
	return ok && rec.Species.Key == "goliath"
}

// checkIsCharisma: the check's ability is Charisma ("cha", "charisma", any spelling game.AbilityKey reads).
func checkIsCharisma(ability string) bool {
	k, ok := game.AbilityKey(ability)
	return ok && k == "cha"
}

// ---------------------------------------------------------------- after the roll (fix plan phase 5, step 46, code review R18)

// checkAfter is what a check's route gives the after-roll stage.
type checkAfter struct {
	Bonus       int  // what the route adds to the d20: checkBonus's modifier and proficiency, Guidance, Pass without Trace, Peerless Skill
	DC          int  // the DC when the route knows it: Heroic Inspiration and the Luck Blade reroll only a check that fails it (0: unknown)
	Reliable    bool // Reliable Talent: a d20 of 9 or lower counts as 10 (checkBonus or toolCheckBonus says when it applies)
	Inspiration bool // the request spends Heroic Inspiration on a failure; the route refused it before anything when it isn't held
}

// checkResult is a check after every rule that changes its d20 or its total.
type checkResult struct {
	checkRoll                    // the d20s as first rolled and every source of Advantage or Disadvantage
	D20                 int      // the d20 that counts
	Total               int      // D20 + Bonus - Penalty, then Indomitable Might
	Changes             []string // what changed the d20 or the total, in order ("Halfling Luck: 1 → 14", "Reliable Talent: 7 → 10" ...)
	InspirationSpent    bool     // Heroic Inspiration was spent: the request asked for it and a d20 was rolled again
	InspirationRerolled bool     // ... the same: it is spent only on the reroll
}

// rollWith rolls the check and resolves it: the call of every route that rolls a character's (or any creature's) check with a bonus.
func (c checkCtx) rollWith(a checkAfter) checkResult {
	return c.roll().resolve(c, a)
}

// resolve is the one after-roll stage of an ability check, in the order saveCtx.roll applies a saving throw's (SRD 5.2.1): Halfling Luck
// (a 1 on the d20 is rolled again), Reliable Talent (9 or lower counts as 10), Heroic Inspiration (a failure's lower d20 is rolled
// again, and only then is it spent), the Luck Blade (an armed Luck rerolls a failure), then Indomitable Might last (a Strength check's total is at least the
// Strength score). Every d20 rolled again goes through Glibness's floor, Halfling Luck and Reliable Talent as the first did.
func (cr checkRoll) resolve(c checkCtx, a checkAfter) checkResult {
	res := checkResult{checkRoll: cr}
	settle := func(d int) int {
		if c.who > 0 && d == 1 {
			if re, used, was := applyHalflingLucky(1, c.who); used {
				res.Changes = append(res.Changes, fmt.Sprintf("Halfling Luck: %d → %d", was, re))
				d = re
			}
		}
		if a.Reliable && d <= 9 {
			res.Changes = append(res.Changes, fmt.Sprintf("Reliable Talent: %d → 10", d))
			d = 10
		}
		return d
	}
	total := func() int { return res.D20 + a.Bonus - cr.Penalty }
	failed := func() bool { return a.DC > 0 && res.Total < a.DC }
	reroll := func(why string) {
		d, floor := cr.Why.floored(game.RollDie(20))
		res.Changes = append(res.Changes, fmt.Sprintf("%s: the %d is rolled again, %d%s", why, res.D20, d, floor))
		res.D20 = settle(d)
		res.Total = total()
	}
	res.D20 = settle(cr.Final)
	res.Total = total()
	// Heroic Inspiration: one d20 is rolled again and the new roll is used (with two dice the lower one, game.RerollOneD20). It is
	// spent only when the reroll is made: on a failure, or when the route doesn't know the DC (the player asked for it).
	inspire := false
	if c.who > 0 && !c.passive {
		label := game.AbilityName(c.ability) + " check"
		if c.skill != "" {
			label = game.AbilityName(c.ability) + " (" + titleSkill(c.skill) + ") check"
		}
		against, outcome := "", ""
		if a.DC > 0 {
			against, outcome = fmt.Sprintf("DC %d", a.DC), "succeeds"
			if failed() {
				outcome = "fails"
			}
		}
		asked, yes := askInspiration(c.who, label, res.D20, res.Total, against, outcome) // the player decides now (inspiration_prompt_2024.go)
		if !asked {                                                                      // else the request's standing choice: a failure (or a check whose DC the route doesn't know) is rerolled
			yes = a.Inspiration && (a.DC == 0 || failed())
		}
		inspire = yes && spendHeroicInspiration(c.who)
	}
	if inspire {
		res.InspirationSpent, res.InspirationRerolled = true, true
		fresh, floor := cr.Why.floored(game.RollDie(20))
		n, dice := game.RerollOneD20(cr.Kind, [2]int{cr.R1, cr.R2}, fresh)
		n, _ = cr.Why.floored(n)
		was := res.D20
		res.D20 = settle(n)
		res.Total = total()
		if dice[1] != 0 {
			res.Changes = append(res.Changes, fmt.Sprintf("Heroic Inspiration: the lower die is rolled again, %d%s; the d20 is now %d (was %d)", fresh, floor, res.D20, was))
		} else {
			res.Changes = append(res.Changes, fmt.Sprintf("Heroic Inspiration: the %d is rolled again, %d%s", was, fresh, floor))
		}
	}
	if c.who > 0 && failed() && luckReroll(c.who, false) {
		reroll("Luck Blade")
	}
	if c.who > 0 {
		if t, note := indomitableMight(c.who, c.ability, res.Total); note != "" {
			res.Changes = append(res.Changes, fmt.Sprintf("Indomitable Might: the Strength score %d stands in for %d", t, res.Total))
			res.Total = t
		}
	}
	return res
}

// dice is the d20 as a reply shows it: "d20(12)" or "d20(4,15→15)", then what changed it ("[Reliable Talent: 7 → 10]") and why it had
// Advantage or Disadvantage (checkWhy.note).
func (res checkResult) dice() string {
	s := fmt.Sprintf("d20(%d)", res.Final)
	if res.Kind != "normal" {
		s = fmt.Sprintf("d20(%d,%d→%d)", res.R1, res.R2, res.Final)
	}
	if len(res.Changes) > 0 {
		s += " [" + strings.Join(res.Changes, "; ") + "]"
	}
	return s + res.Why.note()
}

// afterNote is what changed the d20 after the roll and why it had Advantage or Disadvantage, for a reply that shows the d20 itself.
func (res checkResult) afterNote() string {
	s := ""
	if len(res.Changes) > 0 {
		s = " [" + strings.Join(res.Changes, "; ") + "]"
	}
	return s + res.Why.note()
}

// rollWords is how the roll was made, in words: "normal", "advantage (Charmed target)", "disadvantage (poisoned)", or why the two cancelled.
func (res checkResult) rollWords() string {
	w := res.Why
	switch {
	case w.Advantage() && w.Disadvantage():
		return "normal (Advantage from " + strings.Join(w.Adv, ", ") + " and Disadvantage from " + strings.Join(w.Dis, ", ") + " cancel)"
	case w.Advantage():
		return "advantage (" + strings.Join(w.Adv, ", ") + ")"
	case w.Disadvantage():
		return "disadvantage (" + strings.ToLower(strings.Join(w.Dis, ", ")) + ")"
	}
	return "normal"
}

// spendHeroicInspiration spends a character's Heroic Inspiration, once: false when it isn't held (another request spent it).
func spendHeroicInspiration(charID int) bool {
	if db == nil || charID <= 0 {
		return false
	}
	r, err := db.Exec(`UPDATE characters SET inspiration = false WHERE id = $1 AND COALESCE(inspiration, false)`, charID)
	if err != nil {
		return false
	}
	n, _ := r.RowsAffected()
	return n == 1
}
