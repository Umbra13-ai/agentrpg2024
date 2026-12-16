package main

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// TestFocusKindOfAnItem: which kind of Spellcasting Focus an item is (itemFocusKinds; PHB 2024 Adventuring Gear): a focus named by its
// kind is that kind alone; a plain Quarterstaff is a weapon, not a focus (the focus staffs can be used as Quarterstaffs, not the other
// way round); a kit item's kind (focusKindOf) is read the same way. Before Dec 3 (#32) "Quarterstaff" was an Arcane and Druidic Focus
// to the cast and none to the shop.
func TestFocusKindOfAnItem(t *testing.T) {
	kinds := func(name string) []string { return itemFocusKinds(map[string]interface{}{"name": name}) }
	for name, want := range map[string][]string{
		"Quarterstaff": nil, "Arcane Focus, Staff": {focusArcane}, "Druidic Focus, Wooden Staff": {focusPrimal},
		"Holy Symbol, Amulet": {focusDivine}, "Arcane Focus (Quarterstaff)": {focusArcane}, "Component Pouch": {"any"},
	} {
		if got := kinds(name); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
	for name, want := range map[string]string{"Arcane Focus, Crystal": focusArcane, "Druidic Focus, Yew Wand": focusPrimal,
		"Holy Symbol, Emblem": focusDivine, "Lute": focusInstrument, "Quarterstaff": "", "Component Pouch": ""} {
		if got := focusKindOf(name); got != want {
			t.Errorf("focusKindOf(%q) = %q, want %q", name, got, want)
		}
	}
	for class, want := range map[string]string{"bard": "Musical Instrument", "cleric": "Holy Symbol", "ranger": "Druidic Focus", "warlock": "Arcane Focus", "fighter": ""} {
		if got := startingSpellcastingFocus(class); got != want {
			t.Errorf("starting focus of a %s: %q, want %q", class, got, want)
		}
	}
}

// TestNoOtherFocusTable: the focus a class casts with is classFocusKind's, and the kind of an item itemFocusKinds' (spell_focus.go):
// the shop and the starting kit read them, never a list of their own.
func TestNoOtherFocusTable(t *testing.T) {
	for f, banned := range map[string]string{"campaign_shops_2024.go": `"pan flute", "shawm"`, "character_handlers.go": `return "Druidic Focus"`} {
		b, _ := os.ReadFile(f)
		if strings.Contains(string(b), banned) {
			t.Errorf("%s keeps its own focus table (%s): classFocusKind / itemFocusKinds (spell_focus.go)", f, banned)
		}
	}
}
