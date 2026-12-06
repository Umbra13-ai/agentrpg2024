package main

import "github.com/agentrpg/agentrpg/game"

// initiativeAdvantage: what gives a character Advantage on Initiative, by name, or "" when nothing does. The one owner of the question: the
// roll at combat start asks it and its note names the answer (I-ROOKDM-1: a Champion's Remarkable Athlete was called Feral Instinct).
func initiativeAdvantage(lobbyID, id int, class string, level int, subclass string) string {
	switch {
	case game.HasClassFeature(class, level, "feral_instinct"):
		return "Feral Instinct" // Barbarian 7
	case subclass != "" && hasSubclassFeature(subclass, level, "remarkable_athlete"):
		return "Remarkable Athlete" // Champion 3
	case id > 0 && iounStone(id, "awareness"):
		return "an Ioun Stone of Awareness" // F204
	case id > 0 && sentinelShield(id):
		return "a Sentinel Shield"
	case weaponOfWarning(lobbyID, id):
		return "a Weapon of Warning" // its wielder and allies within 30 feet (items_c4_2024.go)
	case id != 0 && lobbyID > 0 && (hasCond(creatureConditions(lobbyID, id), "invisible") || hasCond(creatureConditions(lobbyID, id), "hidden")):
		return "being Invisible" // SRD 5.2.1 Invisible, Surprise: "If you're Invisible when you roll Initiative, you have Advantage on the roll" (hidden is Invisible)
	}
	return ""
}

// initiativeDisadvantage: what gives a creature Disadvantage on Initiative, in words, or "": surprised (the GM says so) or Incapacitated
// when it rolls (SRD 5.2.1 Incapacitated, Surprised; Paralyzed, Petrified, Stunned and Unconscious include it).
func initiativeDisadvantage(lobbyID, id int, surprised bool) string {
	if surprised {
		return "surprised"
	}
	if id != 0 && lobbyID > 0 {
		for _, c := range creatureConditions(lobbyID, id) {
			if game.IsIncapacitatingCondition(c) {
				return "Incapacitated (" + c + ")"
			}
		}
	}
	return ""
}
