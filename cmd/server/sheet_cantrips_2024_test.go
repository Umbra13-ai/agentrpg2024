package main

import (
	"strings"
	"testing"
)

// The sheet's damage cantrips (owner, Dec 14 2026) come first in the list, with the numbers a cast uses. A level 5 Warlock with
// Charisma 18 (+4) and Proficiency Bonus +3: spell attack +7, save DC 15; level 5 cantrip damage is two dice (SRD 5.2.1 Cantrip
// Upgrade); Eldritch Blast is two 1d10 beams at level 5, and Agonizing Blast adds the Charisma modifier to each beam's damage.
// A cantrip that deals no damage and a levelled spell are not rows; the weapons follow the cantrips.
func TestPostgresSheetDamageCantrips(t *testing.T) {
	testPostgres(t)
	_, _, _, chars, _ := pgFightWith(t, "sheetcantrips", 1)
	char := chars[0]
	pgExec(t, `UPDATE characters SET class = 'warlock', subclass = NULL, level = 5, cha = 18,
		known_spells = '["eldritch-blast","chill-touch","sacred-flame","mage-hand","hex"]',
		eldritch_invocations = '["agonizing-blast"]', invocation_cantrips = '{"agonizing-blast":["eldritch-blast"]}' WHERE id = $1`, char)
	rows := cardActions(char)
	byName := map[string]previewAction{}
	firstWeapon := -1
	for i, a := range rows {
		byName[a.Name] = a
		if !a.Cantrip && firstWeapon < 0 {
			firstWeapon = i
		}
		if a.Cantrip && firstWeapon >= 0 {
			t.Errorf("cantrip %q after a weapon row: %+v", a.Name, rows)
		}
	}
	want := map[string]previewAction{
		"Eldritch Blast": {Hit: "+7", Dmg: "1d10 + 4 force", Range: "120 ft.", Notes: "2 beams"},
		"Chill Touch":    {Hit: "+7", Dmg: "2d10 necrotic", Range: "Touch"},
		"Sacred Flame":   {Hit: "DC 15 Dex", Dmg: "2d8 radiant", Range: "60 ft."},
	}
	for name, w := range want {
		a, ok := byName[name]
		if !ok || !a.Cantrip || a.Hit != w.Hit || a.Dmg != w.Dmg || a.Range != w.Range || a.Notes != w.Notes {
			t.Errorf("%s: got %+v, want %+v", name, a, w)
		}
	}
	for _, name := range []string{"Mage Hand", "Hex"} {
		if _, ok := byName[name]; ok {
			t.Errorf("%s is a row of the damage list: %+v", name, rows)
		}
	}
	if firstWeapon < 0 || !strings.Contains(rows[len(rows)-1].Name, "Unarmed Strike") {
		t.Errorf("the weapon rows don't follow the cantrips: %+v", rows)
	}

	// without the invocation, Eldritch Blast's beam is the plain die
	pgExec(t, `UPDATE characters SET eldritch_invocations = '[]', invocation_cantrips = '{}' WHERE id = $1`, char)
	for _, a := range cardActions(char) {
		if a.Name == "Eldritch Blast" && a.Dmg != "1d10 force" {
			t.Errorf("Eldritch Blast without Agonizing Blast: %+v", a)
		}
	}
}
