package main

// The one owner of a character's spell save DC and spell attack bonus (Dec 2, 2026). SRD 5.2.1 Spellcasting: spell save DC =
// 8 + the spellcasting ability modifier + Proficiency Bonus; spell attack modifier = the modifier + Proficiency Bonus. Worn items
// add to them (Robe of the Archmagi +2 to both; Wand of the War Mage, the staffs and the Talismans to the attack), and Innate Sorcery
// adds 1 to a Sorcerer's DC while it is active. Before Dec 2 the formula was copied in nine places, each adding a different part of
// that (repeated saves, the GM's Counterspell and spell route and my-turn left out the Robe). Guard: TestNoOtherSpellDCFormula.

import (
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// spellDCWith is the character's spell save DC with a given spellcasting modifier (the class's, or a lineage or feat spell's own).
func spellDCWith(charID int, class string, level, mod int) int {
	return game.SpellSaveDC(level, mod) + innateSorceryDC(charID, class) + magicSpellDCBonus(charID)
}

// spellAttackWith is the character's spell attack bonus with a given spellcasting modifier.
func spellAttackWith(charID, level, mod int) int {
	return game.ProficiencyBonus(level) + mod + magicSpellAttackBonus(charID)
}

// spellModFor is the spellcasting modifier a cast of the spell uses: the class's spellcasting ability (srdClasses; 0 for a class
// without one), or an origin spell's own ability (originSpellMod: a species lineage or Magic Initiate spell, the class's when its list
// has the spell and that is better). The cast, a scribed scroll and the character sheet's cantrip rows read it.
func spellModFor(charID int, spellKey, class string, intl, wis, cha int) int {
	classKey := strings.ToLower(class)
	mod := map[string]int{"INT": game.Modifier(intl), "WIS": game.Modifier(wis), "CHA": game.Modifier(cha)}[strings.ToUpper(srdClasses[classKey].Spellcasting)]
	if m, isOrigin := originSpellMod(charID, spellKey, classKey, intl, wis, cha, mod); isOrigin {
		mod = m
	}
	return mod
}

// classSpellMod is the modifier of the character's class spellcasting ability (srdClasses; Charisma for a class without one, as
// spellModScore), with its class and level.
func classSpellMod(charID int) (class string, level, mod int) {
	db.QueryRow(`SELECT class, level FROM characters WHERE id = $1`, charID).Scan(&class, &level)
	return strings.ToLower(class), level, game.Modifier(spellModScore(charID))
}

// spellSaveDCOf is a character's spell save DC with its class spellcasting ability.
func spellSaveDCOf(charID int) int {
	class, level, mod := classSpellMod(charID)
	return spellDCWith(charID, class, level, mod)
}

// characterSpellAttack is a character's spell attack bonus with its class spellcasting ability.
func characterSpellAttack(charID int) int {
	_, level, mod := classSpellMod(charID)
	return spellAttackWith(charID, level, mod)
}

// featureSaveDC is the save DC of a class or species feature that sets its own: 8 + the ability's modifier + Proficiency Bonus
// (Cunning Strike and a thrown flask: Dexterity; Intimidating Presence: Strength; a Breath Weapon: Constitution). ability is
// str, dex, con, int, wis or cha.
func featureSaveDC(charID int, ability string) int {
	col := map[string]string{"str": "str", "dex": "dex", "con": "con", "int": "intl", "intl": "intl", "wis": "wis", "cha": "cha"}[strings.ToLower(ability)]
	if col == "" {
		col = "con"
	}
	var score, level int
	db.QueryRow(`SELECT `+col+`, level FROM characters WHERE id = $1`, charID).Scan(&score, &level)
	return 8 + game.Modifier(score) + game.ProficiencyBonus(level)
}

// focusSaveDC is a Monk's Focus save DC (PHB 2024 Monk's Focus): 8 + Wisdom modifier + Proficiency Bonus, for every feature that
// spends Focus Points (Stunning Strike, Deflect Attacks' redirect, Open Hand Technique, Quivering Palm).
func focusSaveDC(charID int) int { return featureSaveDC(charID, "wis") }
