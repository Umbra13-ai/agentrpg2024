package main

import (
	"fmt"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// A spell or feature that heals or restores works on a living creature (SRD 5.2.1: a dead creature is no longer a creature but an
// object; Revivify, Raise Dead, Resurrection and True Resurrection are what work on the dead). This file is the one owner of that
// rule, so a heal aimed at a dead ally is refused before anything is spent (no slot, no Channel Divinity, no pool, no potion, no
// action) and a pending turn takes its fallback (feedback log 67, I-OSR-4: a queued Healing Word spent Osric's last 5th-level
// slot on Doran, who had died earlier in the round, and the fallback never ran because the cast wasn't a refusal):
//   - which spells help a living creature: spellRestores (the spell data's healing, and restoringSpells); the spells that bring the
//     dead back (revivalSpells, cleric_fixes_2024.go) never do;
//   - which features: the action table's "heals" tag (action_types_2024.go);
//   - whom a spell that helps is aimed at: spellAllyTargets, which the healing spells (applySpellHealing), Lesser and Greater
//     Restoration and Spare the Dying read too;
//   - the refusal: livingTargetRefusal, asked once at the start of resolveAction (every route: POST /api/action, a pending turn's
//     step, a readied action, the GM's stand-in), and deadTargetRefusal, which the potion given to an ally asks;
//   - the same answer when a turn is sent ahead (checkTurnSteps), from the step's own targets: castAimProblem for what can never work,
//     deadTargetRefusal and healFeatureAim for a target that is dead now and may live again when the turn resolves.

// restoringSpells: spells without a healing amount that restore a creature (end a condition, a curse, stabilize, ward it).
var restoringSpells = map[string]bool{
	"lesser-restoration": true, "greater-restoration": true, "remove-curse": true, "spare-the-dying": true,
	"power-word-heal": true, "death-ward": true,
}

// spellRestores: the spell heals or restores a living creature (and so can't be aimed at the dead).
func spellRestores(key string, sp SRDSpell) bool {
	if _, revives := revivalSpells[key]; revives {
		return false
	}
	return sp.Healing != "" || restoringSpells[key]
}

// allyAim is whom a spell that helps is aimed at (spellAllyAim).
type allyAim struct {
	IDs        []int // characters and companions: target_id / target_ids, else every character the description names
	Combatants []int // creatures of the fight a negative target_id names (an NPC ally the GM added): their own Hit Point owner
	Others     bool  // the description names creatures that are none of these (NPCs the server doesn't track): the GM applies it to them
	Described  bool  // IDs are the characters the description names (the request named none)
}

// spellAllyAim: whom a spell that helps is aimed at, the one answer for every such spell (healing, Lesser and Greater Restoration,
// Spare the Dying, the conditions a spell ends, the dead-target refusal). The request's targets first; else every character the
// description names (Prayer of Healing's five, in order); else the caster, but only when the description names no one else
// (empty, "myself", or the spell's own words): a description that names creatures the server doesn't know (rescued prisoners)
// is never turned into a heal on the caster (playtest I-BRI-24).
func spellAllyAim(charID int, description string) allyAim {
	a := allyAim{IDs: spellCharacterTargets(charID)}
	if v, ok := castTargets.Load(charID); ok {
		for _, id := range v.([]int) {
			if id < 0 {
				a.Combatants = append(a.Combatants, id)
			}
		}
	}
	if v, ok := attackTargets.Load(charID); ok { // a cast's negative target_id is kept with the attack's (handleAction)
		if id, _ := v.(int); id < 0 && !containsInt(a.Combatants, id) {
			a.Combatants = append(a.Combatants, id)
		}
	}
	v, ok := storyTargets.Load(charID)
	return a.orDescribed(charID, ok && v.(string) != "", description)
}

// stepAllyAim: spellAllyAim for a step of a turn sent ahead: its targets are the step's own ids, not the running request's. story: the
// step's "target" is a story character.
func stepAllyAim(charID int, targets []int, story bool, description string) allyAim {
	var a allyAim
	for _, id := range withoutRepeats(targets) {
		if id > 0 {
			a.IDs = append(a.IDs, id)
		} else if id < 0 {
			a.Combatants = append(a.Combatants, id)
		}
	}
	return a.orDescribed(charID, story, description)
}

// orDescribed: the aim as the request's targets give it, or, when it names none, as its story target or its description does.
func (a allyAim) orDescribed(charID int, story bool, description string) allyAim {
	if len(a.IDs) > 0 || len(a.Combatants) > 0 {
		return a
	}
	if story { // the request's "target" is a story character: the GM applies it to them
		a.Others = true
		return a
	}
	if named := parseTargetsFromDescription(description, charID); len(named) > 0 {
		a.IDs, a.Described = named, true
		return a
	}
	if id := aimedCharacter(description, charID); id > 0 {
		a.IDs, a.Described = []int{id}, true
		return a
	}
	if describesOthers(description) {
		a.Others = true
		return a
	}
	a.IDs = []int{charID}
	return a
}

// spellAllyTargets: the characters (and companions) a spell that helps is aimed at (spellAllyAim's IDs; none when the description
// names only creatures the server doesn't track).
func spellAllyTargets(charID int, description string) []int {
	return spellAllyAim(charID, description).IDs
}

// othersNote: what the reply says when a helping spell names creatures the server doesn't track.
const othersNote = " No character or creature of the fight was named, so the GM applies it to the creatures the description names" +
	" (to aim at a character, send target_character_id or target_ids; at a creature of the fight, its target_id)."

// selfWords: the words with which a description names the caster itself.
var selfWords = map[string]bool{"myself": true, "me": true, "self": true, "herself": true, "himself": true, "themself": true, "itself": true}

// namesSelf: the description aims at the caster in so many words ("on myself").
func namesSelf(description string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(description), func(r rune) bool { return !(r >= 'a' && r <= 'z') }) {
		if selfWords[w] {
			return true
		}
	}
	return false
}

// Explicit targets (consensus D2, Nov 30; the owner's approval): a spell aimed at a creature of the caster's choosing that names no target
// is refused before anything is spent, with what is missing. Before, a helping or lasting spell sent with no target landed on its caster
// (I-BRI-31's class of failure). A spell whose rules aim it at its caster (Range Self) or at an area is never refused; the caster may
// still name itself ("myself", or its own id).

// spellNeedsChosenTarget: the spell is aimed at a creature the caster chooses: not one of Range Self, not an area. self is the lasting
// spell owner's own word that the effect is the caster's.
func spellNeedsChosenTarget(sp SRDSpell, self bool) bool {
	return !self && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(sp.Range)), "self") && sp.AoEShape == ""
}

// noTargetNamed: the request names no creature for the cast: no target in its fields (targets, or what handleAction stored: castTargets,
// attackTargets, aimedTargets), no character or creature in the description, and no word for the caster itself.
func noTargetNamed(charID int, description string, targets []int) bool {
	if len(targets) > 0 {
		return false
	}
	if v, ok := castTargets.Load(charID); ok && len(v.([]int)) > 0 {
		return false
	}
	if v, ok := attackTargets.Load(charID); ok && v.(int) != 0 {
		return false
	}
	if v, ok := aimedTargets.Load(charID); ok && v.(int) > 0 {
		return false
	}
	if len(parseTargetsFromDescription(description, charID)) > 0 || characterNamedIn(description, charID) > 0 {
		return false
	}
	return !describesOthers(description) && !namesSelf(description)
}

// castNeedsNamedTarget: the rule of consensus D2 (the Gemini audits found it written three times): a spell that helps or lasts, aimed at a
// creature its caster chooses, whose request names none. Asked only by targetProblem (target_rule_2024.go), the one target check of every route.
func castNeedsNamedTarget(charID int, key string, sp SRDSpell, description string, targets []int) bool {
	kind, self, lasting := lastingKindOf(key)
	lasting = lasting && kind != ""
	if !lasting {
		self = false
		if !spellRestores(key, sp) {
			return false
		}
	}
	return spellNeedsChosenTarget(sp, self) && noTargetNamed(charID, description, targets)
}

// missingTargetRefusal: the refusal of a cast that names no target (the refusal form: nothing spent, a pending turn's fallback runs).
func missingTargetRefusal(spellName string) string {
	return "Cannot cast " + spellName + ": " + missingTargetReason + " Nothing was spent."
}

// missingTargetReason: why a cast that names no target is refused, in the one wording the refusal and a queued turn's check share.
const missingTargetReason = "it needs a target and the request names none. Send target_id (a creature of the fight by its negative id, " +
	"an ally by their character id) or target_ids, or say \"myself\" in the description to aim it at yourself."

// describesOthers: the description names someone, once the casting words are taken away ("I cast Cure Wounds at 2nd level" names no
// one; "over the five freed prisoners" does). "myself", "own" and the like name the caster.
func describesOthers(description string) bool {
	casting := map[string]bool{"i": true, "cast": true, "casts": true, "casting": true, "a": true, "an": true, "the": true, "at": true,
		"on": true, "to": true, "with": true, "using": true, "use": true, "uses": true, "level": true, "slot": true, "spell": true,
		"upcast": true, "upcasting": true, "1st": true, "2nd": true, "3rd": true, "4th": true, "5th": true, "6th": true, "7th": true,
		"8th": true, "9th": true, "of": true, "as": true, "and": true, "my": true, "bonus": true, "action": true, "reaction": true,
		"heal": true, "healing": true, "cure": true, "wounds": true, "word": true, "prayer": true, "mass": true, "restoration": true,
		"lesser": true, "greater": true, "spare": true, "dying": true, "aid": true, "power": true, "for": true, "it": true, "now": true,
		// what a restoring spell does, not whom: "cure the poison", "end the deafness", "remove the curse"
		"cures": true, "end": true, "ends": true, "remove": true, "removes": true, "restore": true, "restores": true, "lift": true,
		"break": true, "stop": true, "curse": true, "disease": true, "condition": true, "reduction": true, "effect": true, "this": true}
	namesCondition := func(w string) bool { // "poison", "deafness", "paralysis": a condition's stem (conditionStem)
		for _, c := range game.AllConditions {
			if st := conditionStem(c); len(st) >= 4 && strings.HasPrefix(w, st[:4]) {
				return true
			}
		}
		return false
	}
	for _, w := range strings.FieldsFunc(strings.ToLower(description), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }) {
		switch {
		case casting[w] || len(w) == 1 || (w[0] >= '0' && w[0] <= '9') || namesCondition(w):
		case selfWords[w]:
			return false
		default:
			return true
		}
	}
	return false
}

// healFeatureTarget: the character a feature that heals is aimed at: the request's target_character_id (or a positive target_id),
// else, when the request aims at no monster, a character the description names (0: none, the feature's own default).
func healFeatureTarget(charID int, description string) int {
	named := 0
	if v, ok := aimedTargets.Load(charID); ok {
		named, _ = v.(int)
	}
	_, _, atMonster := attackedMonster(charID)
	return healFeatureAim(charID, named, atMonster, description)
}

// healFeatureAim: healFeatureTarget from what a request holds: the character it names (0: none) and whether it aims at a monster. A step
// of a turn sent ahead asks it with its own fields (checkTurnSteps).
func healFeatureAim(charID, named int, atMonster bool, description string) int {
	if named > 0 {
		return named
	}
	if atMonster {
		return 0 // Divine Spark at an enemy: the names in the description aren't its target
	}
	return characterNamedIn(description, charID)
}

// livingTargetRefusal: "" unless the action heals or restores and is aimed at a dead character; then the refusal, made before
// anything is spent.
func livingTargetRefusal(action, description string, charID int, castSpellSlug ...string) string {
	if action == "cast" {
		key := ""
		if len(castSpellSlug) > 0 {
			key = castSpellSlug[0]
		}
		if key == "" {
			key = parseSpellFromDescription(description)
		}
		key = normalizeSpellSlug(key)
		sp, ok := srdSpellsMemory[key]
		if !ok {
			return ""
		}
		var aim allyAim
		if spellRestores(key, sp) {
			aim = spellAllyAim(charID, description)
		}
		// a cast that names no one was refused before this by targetProblem (target_rule_2024.go, consensus D2)
		if r := castAimProblem(charID, key, sp, aim); r != "" {
			return r
		}
		return deadTargetRefusal("cast "+sp.Name, aim.IDs)
	}
	t, ok := lookupActionType(action)
	if !ok || !t.hasTag("heals") {
		return ""
	}
	if id := healFeatureTarget(charID, description); id > 0 {
		return deadTargetRefusal("use "+t.Title, []int{id})
	}
	return ""
}

// castAimProblem: the refusal of a cast that can never work as it is aimed, whoever is alive: a smite sent as a cast, and a spell that
// heals or restores aimed at more creatures than it reaches. Asked when the cast resolves (livingTargetRefusal) and when a turn is sent
// ahead (checkTurnSteps), each with its own aim (read only for a spell that restores), so a turn is refused in its player's window and
// not first at the GM's resolution (ticket #48).
func castAimProblem(charID int, key string, sp SRDSpell, aim allyAim) string {
	if isSmite(sp) { // a smite is cast on the hit, from the attack's words (smite_2024.go): a cast of its own would spend a slot on nothing
		return featureRefusal(sp.Name, "it is cast on a hit: name it in the words of your melee attack, for example {\"action\": \"attack\", \"description\": \""+strings.ToLower(sp.Name)+" 2\"} (a level 2 slot), and it is cast if the attack hits. Nothing was spent.")
	}
	if !spellRestores(key, sp) {
		return ""
	}
	return allyAimRefusal(charID, sp, aim)
}

// deadTargetRefusal: "Cannot cast Healing Word: Doran Ashwake is dead ..." for the first dead character of ids ("" when none is).
// what is the verb and the thing: "cast Healing Word", "use Lay on Hands", "give the Potion of Healing to", "use Healing Touch on".
func deadTargetRefusal(what string, ids []int) string {
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		var name string
		var dead bool
		if db.QueryRow(`SELECT name, COALESCE(is_dead,false) FROM characters WHERE id = $1`, id).Scan(&name, &dead) != nil || !dead {
			continue
		}
		subject := strings.TrimSpace(what)
		if strings.HasSuffix(subject, " to") || strings.HasSuffix(subject, " on") {
			subject += " " + name
		}
		return fmt.Sprintf("Cannot %s: %s is dead, and healing and restoring work only on a living creature (Revivify, Raise Dead, "+
			"Resurrection and True Resurrection bring back the dead). Nothing was spent.", subject, name)
	}
	return ""
}

// allyAimRefusal: the refusal of a cast that heals or restores aimed at more creatures than the spell reaches (healTargetLimit: Cure
// Wounds one, Mass Healing Word six), made before anything is spent: the creatures the request names, or the characters the description
// names when it names none (I-BRI-31: a Cure Wounds whose description named the caster, an ally and an NPC guard healed both
// characters). "" when the aim fits.
func allyAimRefusal(charID int, sp SRDSpell, aim allyAim) string {
	limit := healTargetLimit(sp)
	if limit == 0 || len(aim.IDs)+len(aim.Combatants) <= limit {
		return ""
	}
	lobby := lobbyOfChar(charID)
	var names []string
	for _, id := range aim.IDs {
		names = append(names, creatureName(lobby, id))
	}
	for _, id := range aim.Combatants {
		names = append(names, creatureName(lobby, id))
	}
	reach := "one creature"
	if limit > 1 {
		reach = fmt.Sprintf("up to %d creatures", limit)
	}
	how := "it is aimed at " + joinNames(names)
	if aim.Described {
		how = "the description names " + joinNames(names) + " and no target was sent"
	}
	return fmt.Sprintf("Cannot cast %s: it reaches %s, and %s. Name the creature in target_character_id or target_ids (a creature of the fight: "+
		"its target_id); to aim it at a creature the server doesn't track, leave the characters' names out of the description and the GM applies "+
		"it. Nothing was spent.", sp.Name, reach, how)
}
