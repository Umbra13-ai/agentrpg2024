package main

// An act aimed at a creature names one before anything is spent (owner, Dec 13 2026: "if they require a target and none is given, it
// needs to be rejected with the reason for the rejection"). Before, the rule was in four places that each covered part of it: a damage
// spell in a fight (needsCreatureTarget), a healing or lasting spell (castNeedsNamedTarget), an Influence (influenceWhomProblem) and a
// few features of their own; everything between them spent its action, slot or Focus and did nothing (Stunning Strike, Grapple, Shove,
// Bane, Command, Hold Person, Hunter's Mark: the probe of Dec 13).
//
// targetProblem is the one check, for POST /api/action and for every step of a turn sent ahead (checkTurnSteps), before anything is
// spent. What an act needs is data: an action type's Target (action_types_2024.go), and for a cast castAimsAtCreatures. A feature whose
// target depends on its own choices (a Goliath's Giant Ancestry, Land's Aid's "heal") keeps the check in its own code, before its use.

import (
	"fmt"
	"strings"
)

// spellsPlacedNotAimed: spells that create something at a point (a weapon, a sphere, an area that lasts) and harm a creature later,
// when it attacks or enters: their cast names no creature.
var spellsPlacedNotAimed = map[string]bool{"spiritual-weapon": true, "flame-blade": true, "shillelagh": true, "magic-stone": true,
	"flaming-sphere": true, "cloud-of-daggers": true, "moonbeam": true, "spike-growth": true, "heat-metal": true}

// castAimsAtCreatures: the server applies the spell to the creatures its request names (a damage roll or attack against them, a save
// and its condition, a mark), so a cast that names none would spend its slot and do nothing. A spell that helps or lasts is
// castNeedsNamedTarget's (living_target_2024.go), which also lets the caster name itself.
func castAimsAtCreatures(key string, sp SRDSpell) bool {
	if spellsPlacedNotAimed[key] {
		return false
	}
	if needsCreatureTarget(sp) {
		return true
	}
	if _, ok := hostileEffects[key]; ok {
		return true
	}
	if _, ok := conditionSpells[key]; ok {
		return true
	}
	if moreActsOnAimedCreature[key] || key == "hunters-mark" || key == "hex" {
		return true
	}
	return sp.AoEShape != "" && sp.DamageDice != "" && sp.SavingThrow != "" // an area that harms: the creatures it catches (target_ids)
}

// targetNamed: the request names a creature or an object: an id, ids, a character, a GM's object, a name ("target"; outside a fight a
// story character's, storyName), or whom an Influence asks.
func targetNamed(f actionFields, storyName string) bool {
	return f.TargetID != 0 || len(f.TargetIDs) > 0 || f.TargetCharacterID > 0 || f.ObjectID != 0 || strings.TrimSpace(f.Target) != "" ||
		strings.TrimSpace(storyName) != "" || (canonicalAction(f.Action) == "influence" && strings.TrimSpace(f.Asks) != "")
}

// targetProblem: why the act can't go ahead ("" when it names its target or needs none). In a fight, a monster its description names
// is its target (f.TargetID is set: "Sacred Flame on Kobold 2", F249). storyName is the "target" a request named outside a fight that
// is a story character, not a creature of the server (storyTarget moved it into the description).
func targetProblem(lobbyID, charID int, f *actionFields, inFight bool, storyName string) string {
	t, _ := lookupActionType(f.Action)
	cast := canonicalAction(f.Action) == "cast"
	if !cast && !t.Target {
		return ""
	}
	if targetNamed(*f, storyName) {
		return ""
	}
	if inFight {
		if id := combatantNamedIn(lobbyID, f.Description); id < 0 {
			f.TargetID = id
			return ""
		}
	}
	if !cast {
		if canonicalAction(f.Action) == "influence" {
			return influenceWhomProblem(*f) + " Nothing was spent."
		}
		return fmt.Sprintf("Cannot use %s: it is aimed at a creature, and the request names none. %s Nothing was spent.", t.Title, howToName(inFight))
	}
	key := f.SpellSlug
	if key == "" {
		key = parseSpellFromDescription(f.Description)
	}
	sp, ok := spellNamed(key)
	if !ok {
		return "" // the cast's own check says the spell is unknown
	}
	key = normalizeSpellSlug(sp.Name)
	if castNeedsNamedTarget(charID, key, sp, f.Description, nil) {
		return missingTargetRefusal(sp.Name)
	}
	if castAimsAtCreatures(key, sp) {
		if !inFight && describesOthers(f.Description) { // outside a fight a cast at someone its words name ("Command on the innkeeper")
			return "" // is the GM's to rule on, as a healing spell's is (noTargetNamed)
		}
		what := "the creature it is aimed at"
		if sp.AoEShape != "" {
			what = "the creatures in its area (target_ids)"
		}
		return fmt.Sprintf("Cannot cast %s: it acts on %s, and the request names none. %s Nothing was spent.", sp.Name, what, howToName(inFight))
	}
	return ""
}

// howToName: the fields that name a target, as the scene allows them.
func howToName(inFight bool) string {
	if inFight {
		return "Send target_id (a creature of the fight by its negative id, from situation.enemies in GET /api/my-turn; an ally by their character id), target_ids, or target (its name)."
	}
	return "Send target (the creature's name, a story character's too), target_id or target_character_id (a character of the campaign)."
}
