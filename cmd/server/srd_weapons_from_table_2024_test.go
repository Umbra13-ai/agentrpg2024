package main

import (
	"reflect"
	"testing"
)

// TestSRDWeaponsAreTheTable: every weapon of the SRD 5.2.1 table, and nothing else, from the table alone, in the spelling the attack code
// reads (fix plan phase 4, step 41: D18): the 38 weapons (with the underscore spelling of a multi-word name saved characters use), the
// properties the hand-written map had, ranges map_rules.go reads, Mastery and cost; the universe lookup finds a weapon the old table lacked.
func TestSRDWeaponsAreTheTable(t *testing.T) {
	names := map[string]bool{}
	for _, w := range srdWeapons {
		names[w.Name] = true
	}
	if len(names) != 38 || len(srdWeaponTable()) != 38 {
		t.Fatalf("%d weapons (%d in the table), want 38", len(names), len(srdWeaponTable()))
	}
	for key, want := range map[string][]string{ // the properties the hand-written map gave
		"dagger": {"finesse", "light", "thrown (20/60)"}, "longsword": {"versatile (1d10)"}, "shortbow": {"ammunition (80/320)", "two-handed"},
		"light-crossbow": {"ammunition (80/320)", "loading", "two-handed"}, "light_crossbow": {"ammunition (80/320)", "loading", "two-handed"},
		"longbow": {"ammunition (150/600)", "heavy", "two-handed"}, "mace": {}, "blowgun": {"ammunition (25/100)", "loading"},
		"javelin": {"thrown (30/120)"}, "lance": {"heavy", "reach", "two-handed (unless mounted)"},
	} {
		_, w, ok := findWeapon(key)
		if !ok || !reflect.DeepEqual(w.Properties, want) {
			t.Errorf("%s: %v (found %v), want %v", key, w.Properties, ok, want)
		}
	}
	if _, w, _ := findWeapon("War Pick"); w.Mastery != "Sap" || w.Category != "martial" || w.Damage != "1d8" {
		t.Errorf("war pick: %+v", w)
	}
	if _, w, _ := findWeapon("javelin"); true {
		if m := rangeRe.FindStringSubmatch(w.Properties[0]); m == nil || m[1] != "30" || m[2] != "120" {
			t.Errorf("javelin's range doesn't read: %v", w.Properties)
		}
	}
	if _, w, _ := findWeapon("pistol"); w.Cost != "250 gp" || w.Weight != 3 {
		t.Errorf("pistol: cost %q weight %v", w.Cost, w.Weight)
	}
	if item, kind, err := getUniverseItem("longsword"); err != nil || kind != "weapon" || item["damage"] != "1d8" {
		t.Errorf("the universe's longsword: %v %q %v", item, kind, err)
	}
	if item, kind, err := getUniverseItem("war-pick"); err != nil || kind != "weapon" {
		t.Errorf("the universe's war pick: %v %q %v", item, kind, err)
	}
}
