// Package game provides the core game rules (SRD 5.2.1).
// spells.go - Spell mechanics, cantrip scaling, prepared spells, spell slots
package game

import (
	"strings"
)

// ScaledCantripDamage returns the scaled damage dice for a cantrip based on character level.
// damageAtCharLevel is a map from character level thresholds to damage dice (e.g., {"1": "1d10", "5": "2d10"}).
// Returns empty string if no damage data is available.
func ScaledCantripDamage(damageAtCharLevel map[string]string, charLevel int) string {
	// Find the highest threshold that doesn't exceed the character's level
	// Cantrips scale at levels 1, 5, 11, 17 (SRD 5.2.1)
	thresholds := []int{17, 11, 5, 1}
	for _, threshold := range thresholds {
		if charLevel >= threshold {
			key := intToString(threshold)
			if dice, ok := damageAtCharLevel[key]; ok {
				return dice
			}
		}
	}
	// Fallback to level 1 damage if no match found
	if dice, ok := damageAtCharLevel["1"]; ok {
		return dice
	}
	return "" // No damage data available
}

// intToString converts an int to a string without using fmt
func intToString(n int) string {
	if n == 0 {
		return "0"
	}
	if n < 0 {
		return "-" + intToString(-n)
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// MaxPreparedSpells returns the maximum number of spells a prepared caster can have prepared.
// Returns 0 for known casters (Bard, Sorcerer, Ranger, Warlock) as they don't prepare spells.
// Uses the class's spellcasting ability modifier in the calculation.
func MaxPreparedSpells(class string, level, intl, wis, cha int) int {
	if !IsPreparedCaster(class) {
		return 0
	}

	// 2024: the number of prepared spells is printed in the class's Features table
	if n := PreparedSpells2024(class, level); n > 0 {
		return n
	}

	mod := SpellcastingAbilityMod(class, intl, wis, cha)
	classLower := strings.ToLower(class)

	var preparedCount int
	switch classLower {
	case "paladin":
		// Paladins prepare: paladin level / 2 (round down) + CHA modifier
		halfLevel := level / 2
		if halfLevel < 1 {
			halfLevel = 1
		}
		preparedCount = halfLevel + mod
	case "cleric", "druid", "wizard":
		// Full casters prepare: class level + spellcasting modifier
		preparedCount = level + mod
	default:
		preparedCount = level + mod
	}

	// Minimum of 1 spell prepared
	if preparedCount < 1 {
		preparedCount = 1
	}
	return preparedCount
}

// SlotRecoveryAbility returns information about a class's spell slot recovery ability.
// Returns the ability name, maximum combined slot levels to recover, and maximum slot level.
// Returns empty values if the class/subclass doesn't have a slot recovery ability.
// Abilities:
//   - Wizard Arcane Recovery: all wizards, level 1+
//   - Druid Natural Recovery (Circle of the Land, level 6) is the server's: its action table row is who has it (slot_recovery_2024.go)
func SlotRecoveryAbility(class, subclass string, level int) (abilityName string, maxCombined int, maxSlotLevel int) {
	classLower := strings.ToLower(class)

	// Wizard's Arcane Recovery - all wizards get this at level 1
	// Recover slots with combined level ≤ half wizard level (rounded up), max 5th level
	if classLower == "wizard" {
		maxCombined = (level + 1) / 2 // Round up
		return "arcane_recovery", maxCombined, 5
	}

	return "", 0, 0
}

// LandCircleSpells returns the circle spells for a Circle of the Land druid.
// Circle spells are unlocked at druid levels 3, 5, 7, 9 (for 2nd, 3rd, 4th, 5th level spells).
// Returns nil if landType is not recognized.
func LandCircleSpells(landType string, level int) []string {
	// 2024 Circle of the Land (SRD 5.2.1): the Circle Spells of the four land types
	circleSpells := map[string]map[int][]string{
		"arid": {
			3: {"blur", "burning-hands", "fire-bolt"},
			5: {"fireball"},
			7: {"blight"},
			9: {"wall-of-stone"},
		},
		"polar": {
			3: {"fog-cloud", "hold-person", "ray-of-frost"},
			5: {"sleet-storm"},
			7: {"ice-storm"},
			9: {"cone-of-cold"},
		},
		"temperate": {
			3: {"misty-step", "shocking-grasp", "sleep"},
			5: {"lightning-bolt"},
			7: {"freedom-of-movement"},
			9: {"tree-stride"},
		},
		"tropical": {
			3: {"acid-splash", "ray-of-sickness", "web"},
			5: {"stinking-cloud"},
			7: {"polymorph"},
			9: {"insect-plague"},
		},
	}

	landSpells, ok := circleSpells[strings.ToLower(landType)]
	if !ok {
		return nil
	}

	var spells []string
	for spellLevel, spellList := range landSpells {
		if level >= spellLevel {
			spells = append(spells, spellList...)
		}
	}
	return spells
}
