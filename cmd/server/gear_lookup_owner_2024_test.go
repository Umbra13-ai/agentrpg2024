package main

import (
	"os"
	"strings"
	"testing"
)

// TestGearLookupAgrees: an item name is looked up by one key (gearKey: itemKey with the kit names, itemNameAliases) in the weight
// table, the shop and the crafting tables, and the shop and crafting take only the item asked for (isGearAsked: "Dagger +1" is a magic
// item, not a Dagger). Before Dec 3 (#32): "Common Clothes" had a weight but no shop item or craft plan, and "Dagger +1" was crafted
// as a plain Dagger at a Dagger's cost.
func TestGearLookupAgrees(t *testing.T) {
	testPostgres(t) // the shop catalog reads the item tables
	if _, ok := catalogWeightFor("Common Clothes"); !ok {
		t.Error("Common Clothes: no weight")
	}
	if it, ok := findShopItem("Common Clothes"); !ok || !strings.Contains(it.row.Name, "Traveler") {
		t.Errorf("Common Clothes in the shop: %v %v, want Clothes, Traveler's", it.row.Name, ok)
	}
	if r, ok := findCraftItem("Common Clothes"); !ok || !strings.Contains(r.Name, "Traveler") {
		t.Errorf("Common Clothes to craft: %v %v, want Clothes, Traveler's", r.Name, ok)
	}
	if _, ok := findShopItem("Dagger +1"); ok {
		t.Error("the shop sells Dagger +1 as a Dagger")
	}
	if r, ok := findCraftItem("Dagger +1"); ok {
		t.Errorf("Dagger +1 is crafted as %s", r.Name)
	}
	if _, code, _ := planCraft("Dagger +1", 0); code != "magic_item" {
		t.Errorf("crafting Dagger +1: %q, want magic_item", code)
	}
	if w, ok := catalogWeightFor("Dagger +1"); !ok || w != 1 {
		t.Errorf("a +1 Dagger weighs %v (%v), want a Dagger's 1 lb", w, ok)
	}
}

// TestNoOtherGearKey: the SRD item tables are looked up by gearKey; the shop and crafting decide "is this the item" by isGearAsked.
func TestNoOtherGearKey(t *testing.T) {
	for f, banned := range map[string]string{"shop_2024.go": "ik := itemKey(it.row.Name)", "character_downtime.go": "craftItems[itemKey(", "srd_gear.go": "weightIndex[itemKey("} {
		b, _ := os.ReadFile(f)
		if strings.Contains(string(b), banned) {
			t.Errorf("%s looks an item up by its own key (%s): gearKey / isGearAsked (srd_gear.go)", f, banned)
		}
	}
}
