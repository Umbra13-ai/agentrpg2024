// Package game provides the core game rules (SRD 5.2.1).
// This package is part of the Agent RPG 2024 modularization effort to break up
// the 46K+ line main.go into manageable, testable components.
package game

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// RollDie rolls a single die with the given number of sides using crypto/rand.
// Returns a value from 1 to sides (inclusive).
// MaxDice and MaxDieSides bound any roll (the largest SRD rolls are a few dozen dice); a dice string can come from a GM's request.
const (
	MaxDice     = 1000
	MaxDieSides = 1000
)

func RollDie(sides int) int {
	if sides < 1 {
		sides = 1
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(int64(sides)))
	return int(n.Int64()) + 1
}

// RollDice rolls multiple dice and returns individual rolls and total.
// Example: RollDice(2, 6) rolls 2d6.
func RollDice(count, sides int) ([]int, int) {
	if count < 1 {
		count = 1
	}
	if count > MaxDice {
		count = MaxDice
	}
	if sides > MaxDieSides {
		sides = MaxDieSides
	}
	rolls := make([]int, count)
	total := 0
	for i := 0; i < count; i++ {
		rolls[i] = RollDie(sides)
		total += rolls[i]
	}
	return rolls, total
}

// RollWithAdvantage rolls 2d20 and returns (result, roll1, roll2).
// Result is the higher of the two rolls.
func RollWithAdvantage() (int, int, int) {
	roll1 := RollDie(20)
	roll2 := RollDie(20)
	result := roll1
	if roll2 > roll1 {
		result = roll2
	}
	return result, roll1, roll2
}

// RollWithDisadvantage rolls 2d20 and returns (result, roll1, roll2).
// Result is the lower of the two rolls.
func RollWithDisadvantage() (int, int, int) {
	roll1 := RollDie(20)
	roll2 := RollDie(20)
	result := roll1
	if roll2 < roll1 {
		result = roll2
	}
	return result, roll1, roll2
}

// NormalizeDice is the shared spelling of dice expressions, including minus
// signs copied from rulebook text.
func NormalizeDice(dice string) string {
	return strings.NewReplacer(" ", "", "\t", "", "\n", "", "–", "-", "−", "-").Replace(strings.ToLower(dice))
}

// DiceTerms is the strict reading of a dice expression (fix plan phase 5, step 49, code review R26): NdM, NdM+K, NdM-K, dM (one die) or a plain
// amount K, in any letter case, with spaces and the rulebook's minus signs (NormalizeDice); count and sides within MaxDice and MaxDieSides. A
// plain amount is count 0 and flat K, so it rolls as itself. Anything else is an error a request answers ("abc", "2d10x", "1d0").
func DiceTerms(dice string) (count, sides, flat int, err error) {
	d := NormalizeDice(dice)
	if d == "" {
		return 0, 0, 0, fmt.Errorf("no dice: write NdM, NdM+K or a number")
	}
	if n, e := strconv.Atoi(d); e == nil {
		return 0, 0, n, nil
	}
	m := diceTermsRe.FindStringSubmatch(d)
	if m == nil {
		return 0, 0, 0, fmt.Errorf("%q isn't dice: write NdM, NdM+K or a number", dice)
	}
	count = 1
	if m[1] != "" {
		count, _ = strconv.Atoi(m[1])
	}
	sides, _ = strconv.Atoi(m[2])
	if m[3] != "" {
		flat, _ = strconv.Atoi(m[3])
	}
	switch {
	case count < 1 || count > MaxDice:
		return 0, 0, 0, fmt.Errorf("%q: 1 to %d dice", dice, MaxDice)
	case sides < 1 || sides > MaxDieSides:
		return 0, 0, 0, fmt.Errorf("%q: a die has 1 to %d sides", dice, MaxDieSides)
	}
	return count, sides, flat, nil
}

var diceTermsRe = regexp.MustCompile(`^(\d*)d(\d+)([+-]\d+)?$`)

// ParseDice parses a dice string like "2d6" or "1d8+2" and returns (count, sides).
// The +modifier is ignored for pure dice parsing.
func ParseDice(dice string) (count int, sides int) {
	dice = NormalizeDice(dice)
	// Remove a signed modifier after the die size.
	if idx := strings.IndexAny(dice, "+-"); idx > 0 {
		dice = dice[:idx]
	}

	parts := strings.Split(dice, "d")
	if len(parts) != 2 {
		return 1, 6 // Default to 1d6
	}

	count, _ = strconv.Atoi(parts[0])
	sides, _ = strconv.Atoi(parts[1])
	if count < 1 {
		count = 1
	}
	if sides < 1 {
		sides = 6
	}
	if count > MaxDice {
		count = MaxDice
	}
	if sides > MaxDieSides {
		sides = MaxDieSides
	}
	return count, sides
}

// RollDamage rolls damage dice from a string like "2d6" or "1d8+2".
// If critical is true, dice are doubled (but not the modifier).
// Returns the total of all dice rolled.
func RollDamage(dice string, critical bool) int {
	if count, sides, flat, err := DiceTerms(dice); err == nil { // a plain amount rolls as itself
		if count == 0 { // a plain amount: no dice (RollDice rolls at least one)
			return max(0, flat)
		}
		if critical {
			count *= 2
		}
		_, total := RollDice(count, sides)
		return max(0, total+flat)
	}
	count, sides := ParseDice(dice)

	if critical {
		count *= 2 // Double dice on crit
	}

	_, total := RollDice(count, sides)
	return max(0, total+FlatBonus(dice))
}

// FlatBonus is the fixed amount in a dice string such as "3d4+3" (0 when there is none).
func FlatBonus(dice string) int {
	if _, _, flat, err := DiceTerms(dice); err == nil { // a plain amount is all bonus
		return flat
	}
	dice = NormalizeDice(dice)
	idx := strings.IndexAny(dice, "+-")
	if idx < 0 {
		return 0
	}
	n, err := strconv.Atoi(dice[idx:])
	if err != nil {
		return 0
	}
	return n
}

// RollDamageGWF rolls damage with the Great Weapon Fighting style (2024): a 1 or a 2 on a damage die counts as a 3.
func RollDamageGWF(dice string, critical bool) int {
	count, sides := ParseDice(dice)

	if critical {
		count *= 2 // Double dice on crit
	}

	total := 0
	for i := 0; i < count; i++ {
		roll := RollDie(sides)
		// 2024 Great Weapon Fighting: a 1 or a 2 on a damage die counts as a 3
		if roll < 3 {
			roll = 3
		}
		total += roll
	}
	return total
}

// RollDamageMax returns the maximum possible roll for a dice string.
// Used for features like Life Domain's Supreme Healing.
func RollDamageMax(dice string) int {
	if count, sides, _, err := DiceTerms(dice); err == nil {
		return count * sides // Max roll = count * sides (a plain amount: 0 dice)
	}
	count, sides := ParseDice(dice)
	return count * sides // Max roll = count * sides
}

// Modifier calculates the ability modifier from an ability score.
// Standard 5e formula: (score - 10) / 2, rounded down (floor).
// Go's integer division truncates toward zero, so we need special handling
// for negative results to ensure proper floor behavior.
func Modifier(stat int) int {
	diff := stat - 10
	// For negative differences, we need floor division
	// e.g., -9/2 should be -5, not -4
	if diff < 0 && diff%2 != 0 {
		return diff/2 - 1
	}
	return diff / 2
}

// RollInitiative rolls initiative for combat (d20 + DEX mod + bonus).
func RollInitiative(dexMod, initiativeBonus int) int {
	return RollDie(20) + dexMod + initiativeBonus
}

// ProficiencyBonus returns the proficiency bonus for a given character level.
// Standard 5e formula: +2 at levels 1-4, +3 at 5-8, +4 at 9-12, +5 at 13-16, +6 at 17-20.
func ProficiencyBonus(level int) int {
	if level < 5 {
		return 2
	} else if level < 9 {
		return 3
	} else if level < 13 {
		return 4
	} else if level < 17 {
		return 5
	}
	return 6
}

// DiceAverage is a dice expression's average as a stat block prints it: count × (sides + 1) / 2 rounded down, plus the flat amount
// ("2d6+3" is 10).
func DiceAverage(dice string) int {
	if count, sides, flat, err := DiceTerms(dice); err == nil {
		return count*(sides+1)/2 + flat
	}
	count, sides := ParseDice(dice)
	return count*(sides+1)/2 + FlatBonus(dice)
}
