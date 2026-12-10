package main

import "testing"

// Ticket #12 (Calla, Dec 9): a declaration that says no spell was used doesn't read like a spell.
func TestDeclaredSpellNegation(t *testing.T) {
	for _, c := range []struct {
		text string
		want bool
	}{
		{"She spends no spell slots and hums a quiet tune.", false},
		{"She spends no coin, spell slot, ration, or Hit Die.", false},
		{"Without casting anything, she watches the road.", false},
		{"She doesn’t spend a spell slot on it.", false},
		{"She spends a spell slot to bless the bread.", true},
		{"She spends nothing, then spends a spell slot anyway.", true},
		{"No time to waste: she spends a spell slot.", true},
	} {
		if got, _, _ := declaredSpell(c.text); got != c.want {
			t.Errorf("declaredSpell(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}
