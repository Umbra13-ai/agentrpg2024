package game

import (
	"testing"
)

func TestDivineSmiteDice(t *testing.T) {
	tests := []struct {
		name            string
		slotLevel       int
		isUndeadOrFiend bool
		isCrit          bool
		expected        int
	}{
		{"1st level slot", 1, false, false, 2},
		{"2nd level slot", 2, false, false, 3},
		{"3rd level slot", 3, false, false, 4},
		{"4th level slot", 4, false, false, 5},
		{"5th level slot", 5, false, false, 6},
		{"9th level slot (no maximum)", 9, false, false, 10},

		// Undead/Fiend bonus
		{"1st level vs undead", 1, true, false, 3},
		{"5th level vs fiend", 5, true, false, 7},

		// Critical hits
		{"1st level crit", 1, false, true, 4},
		{"3rd level crit", 3, false, true, 8},
		{"5th level crit vs undead", 5, true, true, 14},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := DivineSmiteDice(tt.slotLevel, tt.isUndeadOrFiend, tt.isCrit)
			if result != tt.expected {
				t.Errorf("DivineSmiteDice(%d, %v, %v) = %d, want %d",
					tt.slotLevel, tt.isUndeadOrFiend, tt.isCrit, result, tt.expected)
			}
		})
	}
}
