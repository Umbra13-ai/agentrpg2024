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
