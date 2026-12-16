package main

import (
	"strings"
	"testing"
)

// A martial character with no spellcasting has no Spellcasting section on its sheet (owner, Nov 23): the phone sheet (Dec 14) shows its
// Spells tab only when the model has spellcasting, and the model has it only for a character with spells.
func TestSheetHasNoSpellcastingSectionForANonCaster(t *testing.T) {
	if strings.Contains(phoneSheetHTML, "non-caster combatant") {
		t.Error("the sheet still says 'Martial / non-caster combatant.'")
	}
	if !strings.Contains(phoneSheetHTML, "sc ? ['spells', 'Spells', sc.spells.length] : null") {
		t.Error("the phone sheet's Spells tab is made outside the spellcasting check")
	}
	if !strings.Contains(sheetModelJS, "const spellcasting = spells.length ? {") {
		t.Error("the sheet model gives spellcasting to a character with no spells")
	}
}
