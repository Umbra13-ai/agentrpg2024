package main

// The SRD 5.2.1 weapons: srdWeapons is built from the printed table (data/srd521_weapons.json) and nothing else (fix plan phase 4, step 41:
// D18). Four copies used to disagree: a hand-written map of 20 weapons, the weapons table read at each start (which lacked 17 of the 38 and
// overwrote every weapon's properties), a list of corrected rows upserted into it, and a Mastery map; copy_from_universe "longsword" answered
// 404 because the universe lookup read the table. Every reader goes through findWeapon (character_attacks.go).

import (
	"regexp"
	"sort"
	"strings"
)

var nonAlnum = regexp.MustCompile(`[^a-z0-9 ]`)

// weaponNameKey makes names comparable across spellings:
// "Crossbow, hand" and "Hand Crossbow" give the same key.
func weaponNameKey(name string) string {
	n := nonAlnum.ReplaceAllString(strings.ToLower(strings.ReplaceAll(name, "-", " ")), " ")
	words := strings.Fields(n)
	sort.Strings(words)
	return strings.Join(words, " ")
}

// tableRangeRe: a range as the printed table writes it ("Thrown (Range 20/60)", "Ammunition (Range 80/320; Arrow)").
var tableRangeRe = regexp.MustCompile(`(?i)^(.+?) \(Range (\d+)/(\d+)(?:;[^)]*)?\)$`)

// weaponProperties: a printed Properties cell in the spelling the attack code reads ("thrown (20/60)", "ammunition (80/320)": map_rules.go's
// rangeRe; setWeapon lower-cases); "—" is none.
func weaponProperties(cell string) []string {
	out := []string{}
	for _, p := range strings.Split(cell, ",") {
		p = strings.TrimSpace(p)
		if p == "" || p == "—" || p == "-" {
			continue
		}
		if m := tableRangeRe.FindStringSubmatch(p); m != nil {
			p = m[1] + " (" + m[2] + "/" + m[3] + ")"
		}
		out = append(out, p)
	}
	return out
}

// srdWeaponsFromTable: every weapon of the printed table, under its slug ("light-crossbow") and, for a name of more than one word, the
// underscore spelling characters saved before (weapon_masteries, held weapons: "light_crossbow").
func srdWeaponsFromTable() map[string]SRDWeapon {
	out := map[string]SRDWeapon{}
	for _, row := range srdWeaponTable() {
		w := SRDWeapon{Name: row.Name, Category: "simple", Type: "melee", Damage: row.Damage, DamageType: strings.ToLower(row.DamageType),
			Properties: weaponProperties(row.Properties), Mastery: row.Mastery, Cost: strings.ToLower(row.Cost)}
		if strings.HasPrefix(row.Category, "Martial") {
			w.Category = "martial"
		}
		if strings.Contains(row.Category, "Ranged") {
			w.Type = "ranged"
		}
		if lb := weightPounds(row.Weight); lb >= 0 {
			w.Weight = lb
		}
		slug := strings.ToLower(strings.ReplaceAll(row.Name, " ", "-"))
		putWeapon(out, slug, w)
		if strings.Contains(slug, "-") {
			putWeapon(out, strings.ReplaceAll(slug, "-", "_"), w)
		}
	}
	return out
}
