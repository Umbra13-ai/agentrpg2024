package main

import (
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// evasion_2024.go: which creature has Evasion (SRD 5.2.1: a Monk or Rogue of level 7 or more; a stat block's trait, the Assassin), for
// a Dexterity saving throw. What Evasion does to the damage is game.SaveDamage; every route that deals a saving throw's damage (a
// character's spell at a character or a monster, a stat block's save effect at a character, a monster or a companion, the GM's area
// cast) asks creatureEvasion and hands the answer to game.SaveDamage, so a creature has the same Evasion whoever makes it save.
// Go: TestSaveDamageAndEvasion, TestPostgresEvasionOnEverySaveRoute.

// creatureEvasion: the creature (a character id > 0, a fight monster id < 0) has Evasion and the save is a Dexterity saving throw.
func creatureEvasion(lobbyID, id int, ability string) bool {
	if id < 0 && evasionByWords(lobbyID, id, ability) {
		return true
	}
	if saveAbilityKey(ability) != "dex" {
		return false
	}
	switch {
	case id > 0:
		return hasEvasion(id)
	case id < 0:
		return monsterHasTrait(lobbyID, id, "Evasion") || traitMechanicOf(lobbyID, id, "evasion") // the SRD trait, or an attached evasion
	}
	return false
}

// evasionInWords: a trait in Evasion's words under another name (Avoidance: owner, Nov 25; I-ALDENQA-6): it says its creature takes no
// damage on a success and half damage on a failure, in that order, however it words them ("if it succeeds on the saving throw", "on the
// save", "on a successful save"; "if it fails", "on a failed one"). Read by its meaning, not one phrasing: the stat block GMs import
// worded it otherwise than the reader expected and nothing was applied.
func evasionInWords(text string) bool {
	low := strings.ToLower(text)
	i := strings.Index(low, "no damage")
	if i < 0 {
		return false
	}
	j := strings.Index(low[i:], "half damage")
	if j < 0 {
		return false
	}
	between, after := low[i:i+j], low[i+j:]
	return strings.Contains(between, "succe") && (strings.Contains(between, "sav") || strings.Contains(low, "saving throw")) && strings.Contains(after, "fail")
}

// evasionByWords: a monster's trait that is Evasion in its words for this saving throw.
func evasionByWords(lobbyID, id int, ability string) bool {
	meta := creatureMetaOf(lobbyID, id)
	if meta == nil {
		return false
	}
	for _, t := range meta.Traits {
		if !evasionInWords(t.Text) {
			continue
		}
		if conds, _ := traitExceptions(t.Text); exceptedNow(conds, creatureConditions(lobbyID, id)) { // "It can't use this trait if it has the Incapacitated condition"
			continue
		}
		named := false
		for _, a := range []string{"Strength", "Dexterity", "Constitution", "Intelligence", "Wisdom", "Charisma"} {
			if strings.Contains(t.Text, a+" saving throw") {
				named = true
				if saveAbilityKey(a) == saveAbilityKey(ability) {
					return true
				}
			}
		}
		if !named {
			return true
		}
	}
	return false
}

// saveDamageFor is the damage a creature takes from a saving throw's effect (fix plan phase 5, step 45, code review R16): full on a failure,
// half or none on a success as the effect says (halfOnSuccess), and Evasion for the creature that has it on a Dexterity saving throw (none on a
// success, half on a failure). Every route that deals a save's damage asks it: a spell's, a stat block's, an item's, a feature's, a companion's.
// The second answer says whether Evasion changed it. TestNoSaveDamageByHand fails on a halving of damage under a save's success outside it.
func saveDamageFor(lobbyID, id int, ability string, full int, saved, halfOnSuccess bool) (int, bool) {
	evasion := halfOnSuccess && creatureEvasion(lobbyID, id, ability)
	return game.SaveDamage(full, saved, halfOnSuccess, evasion), evasion
}
