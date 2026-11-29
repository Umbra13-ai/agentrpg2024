package main

import "testing"

// I-ALDENQA-6: Evasion in a trait's own words is read by its meaning, in every phrasing (invented sentences).
func TestEvasionInWords(t *testing.T) {
	for text, want := range map[string]bool{
		"If the test beast is subjected to an effect that allows it to make a saving throw to take only half damage, it instead takes no damage if it succeeds on the saving throw and only half damage if it fails.":     true,
		"If the test beast is subjected to an effect that allows it to make a saving throw to take only half damage, the test beast instead takes no damage if it succeeds on the save and only half damage if it fails.": true,
		"The test beast takes no damage on a successful save and half damage on a failed one.":                                                                                                                            true,
		"The test beast takes no damage from falling.":                                           false,
		"The test beast takes half damage if it succeeds on the save and no damage if it fails.": false,
		"Each creature in the area takes half damage on a successful save.":                      false,
	} {
		if got := evasionInWords(text); got != want {
			t.Errorf("evasionInWords(%q) = %v, want %v", text, got, want)
		}
	}
}
