package main

import "testing"

// TestPostgresBookSpellNamesFindTheSRDSpell: a player may write a spell's 2024 Player's Handbook name; lookupSpell finds the SRD 5.2.1
// spell (the owner's decision, Dec 3 2026). Before, "Bigby's Hand" was no spell (the SRD calls it Arcane Hand).
func TestPostgresBookSpellNamesFindTheSRDSpell(t *testing.T) {
	testPostgres(t)
	for book, srd := range map[string]string{"Bigby's Hand": "arcane-hand", "Mordenkainen's Sword": "arcane-sword",
		"Nystul's Magic Aura": "arcanists-magic-aura", "Tasha's Hideous Laughter": "hideous-laughter", "Melf's Acid Arrow": "acid-arrow"} {
		if s, ok := lookupSpell(book); !ok || s != srd {
			t.Errorf("%q: %q %v, want %s", book, s, ok, srd)
		}
	}
	if c := spellCandidatesFromDescription("I cast Bigby's Hand at the ogre"); len(c) != 1 || c[0] != "arcane-hand" {
		t.Errorf("an action's words naming Bigby's Hand: %v, want arcane-hand", c)
	}
	for book, srd := range bookSpellNames {
		if srdSpellsMemory[srd].Name == "" {
			t.Errorf("bookSpellNames[%s] = %s, which is no SRD spell", book, srd)
		}
	}
}
