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

// AttackModifiers represents advantage/disadvantage state for an attack.
type AttackModifiers struct {
	HasAdvantage    bool
	HasDisadvantage bool
	Reasons         []string // Explanations for why each modifier applies
}
