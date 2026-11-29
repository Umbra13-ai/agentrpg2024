// Package game provides the core game rules (SRD 5.2.1).
// combat.go - damage resolution, attack modifiers, and combat calculations
package game

// DamageModResult holds the result of damage resistance/immunity/vulnerability calculations.
type DamageModResult struct {
	FinalDamage     int
	Resistances     []string
	Immunities      []string
	Vulnerabilities []string
	WasHalved       bool
	WasDoubled      bool
	WasNegated      bool
}

// DivineSmiteDice is the number of d8s of Divine Smite (SRD 5.2.1 spell): 2d8, +1d8 for each spell slot level above 1
// (no maximum), +1d8 against a Fiend or an Undead; a Critical Hit doubles the dice.
func DivineSmiteDice(slotLevel int, isUndeadOrFiend, isCrit bool) int {
	if slotLevel < 1 {
		slotLevel = 1
	}
	numDice := 2 + (slotLevel - 1)
	if isUndeadOrFiend {
		numDice++
	}
	if isCrit {
		numDice *= 2
	}
	return numDice
}

// AttackModifiers represents advantage/disadvantage state for an attack.
type AttackModifiers struct {
	HasAdvantage    bool
	HasDisadvantage bool
	Reasons         []string // Explanations for why each modifier applies
}
