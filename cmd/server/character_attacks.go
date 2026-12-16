package main

// Combat lines for the character stat block, in the style of the premade
// level 10 sheets: Armor Class, Speed and Initiative notes, saving throw notes,
// and one attack line per weapon the character carries.

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

type combatInput struct {
	Class, Subclass, Species string
	Level                    int
	Str, Dex                 int // ability scores
	WeaponProfs              string
	Inventory                []invItem
	EquippedArmor            string
	Shield                   bool
	MainHand, OffHand        string
	BaseSpeed                int
	TraitNames               []string
	ExtraAttacks             int // attacks per Attack action when known; 0 = from Class and Level
	CharID                   int // the stored character (its Fighting Styles, magic weapons, Pact of the Blade); 0: the scores alone
}

var rangeInParens = regexp.MustCompile(`\((\d+/\d+)\)`)

func signedBonus(n int) string {
	if n >= 0 {
		return "+" + strconv.Itoa(n)
	}
	return "-" + strconv.Itoa(-n)
}

func diceWithMod(dice string, mod int) string {
	switch {
	case dice == "":
		return ""
	case mod > 0:
		return dice + " + " + strconv.Itoa(mod)
	case mod < 0:
		return dice + " - " + strconv.Itoa(-mod)
	}
	return dice
}

// setWeapon is the one way a weapon is stored in srdWeapons: its properties in one spelling (lower case, trimmed), whichever
// source it came from (the built-in table, the database, the SRD 5.2.1 tables).
func setWeapon(key string, w SRDWeapon) { putWeapon(srdWeapons, key, w) }

// putWeapon stores a weapon in a map with its properties in the one spelling (lower case, trimmed).
func putWeapon(m map[string]SRDWeapon, key string, w SRDWeapon) {
	props := make([]string, 0, len(w.Properties))
	for _, p := range w.Properties {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			props = append(props, p)
		}
	}
	w.Properties = props
	m[key] = w
}

// hasProperty: the weapon has the property (by its name: "finesse", "thrown", "two-handed").
func hasProperty(props []string, name string) bool {
	for _, p := range props {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(p)), name) {
			return true
		}
	}
	return false
}

func propertyRange(props []string, name string) string {
	for _, p := range props {
		lp := strings.ToLower(strings.TrimSpace(p))
		if strings.HasPrefix(lp, name) {
			if m := rangeInParens.FindStringSubmatch(lp); m != nil {
				return m[1]
			}
		}
	}
	return ""
}

func versatileDice(props []string) string {
	for _, p := range props {
		lp := strings.ToLower(strings.TrimSpace(p))
		if strings.HasPrefix(lp, "versatile") {
			if i := strings.Index(lp, "("); i >= 0 {
				return strings.TrimSuffix(lp[i+1:], ")")
			}
		}
	}
	return ""
}

// findWeapon is the one lookup of a weapon's data (srdWeapons): by its key, its name or how an inventory or a request writes
// it ("Light Hammer", "light-hammer", "light_hammer", "Longsword +1", "Dancing Sword (Rapier)"). Never index srdWeapons with a key built by hand, and
// never read a weapon's details from the weapons table: that table is a copy for the universe catalogue.
func findWeapon(name string) (string, SRDWeapon, bool) {
	if w, ok := srdWeapons[name]; ok {
		return name, w, true
	}
	key := weaponNameKey(plusRe.ReplaceAllString(name, ""))
	if key == "" {
		return "", SRDWeapon{}, false
	}
	slugs := make([]string, 0, len(srdWeapons))
	for slug := range srdWeapons {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	for _, slug := range slugs {
		w := srdWeapons[slug]
		if weaponNameKey(w.Name) == key || weaponNameKey(slug) == key {
			return slug, w, true
		}
	}
	// A named magic weapon written with its weapon in parentheses: "Dancing Sword (Rapier)", "Frost Brand (Scimitar)".
	if i, j := strings.Index(name, "("), strings.LastIndex(name, ")"); i >= 0 && j > i+1 {
		return findWeapon(strings.TrimSpace(name[i+1 : j]))
	}
	return "", SRDWeapon{}, false
}

// heldWeaponView is a held weapon on the character sheet: its details from the weapon data, or the name as held when it is not
// a weapon (a torch, a shield).
func heldWeaponView(held string) interface{} {
	slug, w, ok := findWeapon(held)
	if !ok {
		return held
	}
	return map[string]interface{}{
		"name": w.Name, "held_as": held, "slug": slug, "category": w.Category, "type": w.Type,
		"properties": strings.Join(w.Properties, ", "), "damage_dice": w.Damage, "damage_type": w.DamageType, "mastery": w.Mastery,
	}
}

// isMonkWeapon: SRD 5.2.1 Martial Arts works with Simple Melee weapons and Martial Melee weapons that have the Light property.
func isMonkWeapon(class string, w SRDWeapon) bool {
	if !strings.EqualFold(class, "monk") || w.Type != "melee" {
		return false
	}
	return strings.EqualFold(w.Category, "simple") || hasProperty(w.Properties, "light")
}

func weaponAttackEntry(in combatInput, key string, w SRDWeapon, qty int) sbEntry {
	ranged := w.Type == "ranged"
	thrown := propertyRange(w.Properties, "thrown")
	ammo := propertyRange(w.Properties, "ammunition")

	// the attack bonus and damage modifier are the attack's own (weapon_attack_2024.go: feedback log 38, Archery was left out here)
	mods := weaponAttackMods(weaponUse{charID: in.CharID, class: in.Class, level: in.Level, str: in.Str, dex: in.Dex, profs: in.WeaponProfs,
		key: key, weapon: w, hasWeapon: true, offHand: !sameWeapon(in.MainHand, key) && sameWeapon(in.OffHand, key)}).asPlayerKnows() // the sheet is a player's view
	mod := mods.Damage

	kind := "Melee Weapon Attack"
	reach := "reach 5 ft."
	if hasProperty(w.Properties, "reach") {
		reach = "reach 10 ft."
	}
	switch {
	case ranged:
		kind = "Ranged Weapon Attack"
		r := ammo
		if r == "" {
			r = thrown
		}
		reach = "range " + r + " ft."
	case thrown != "":
		kind = "Melee or Ranged Weapon Attack"
		reach += " or range " + thrown + " ft."
	}

	dmg := diceWithMod(w.Damage, mod)
	hit := dmg + " " + w.DamageType + " damage"
	if v := versatileDice(w.Properties); v != "" {
		hit += " (" + diceWithMod(v, mod) + " if used with two hands)"
	}
	if strings.EqualFold(in.Class, "barbarian") && !ranged && mods.UsesStrength {
		hit += " (or " + signedBonus(mod+game.RageDamageBonus(in.Level)) + " if raging)"
	}

	name := w.Name
	if qty > 1 {
		name += " (" + strconv.Itoa(qty) + ")"
	}
	rng := strings.NewReplacer("reach ", "", "range ", "").Replace(reach) // "5 ft.", "80/320 ft.", "5 ft. or 20/60 ft."
	mastery := ""
	if in.CharID > 0 && characterHasMastery(in.CharID, key, w) { // Weapon Mastery of this kind of weapon (weapon_mastery_effects.go)
		mastery = w.Mastery
	}
	return sbEntry{
		Name:        name,
		Description: kind + ": " + mods.toHit() + ", " + reach + ", one target. Hit: " + hit + ".",
		Kind:        "attack",
		line: &attackLine{Hit: signedBonus(mods.Attack), Detail: strings.Join(mods.Parts, ", ") + " · " + reach, Damage: dmg + " " + w.DamageType,
			Range: rng, Notes: strings.Join(w.Properties, ", "), Mastery: mastery},
	}
}

func unarmedStrikeEntry(in combatInput) sbEntry {
	mods := weaponAttackMods(weaponUse{charID: in.CharID, class: in.Class, level: in.Level, str: in.Str, dex: in.Dex}) // weapon_attack_2024.go
	mod := mods.Damage
	hit := ""
	if strings.EqualFold(in.Class, "monk") {
		hit = diceWithMod("1d"+strconv.Itoa(game.MartialArtsDie(in.Level)), mod) + " bludgeoning damage"
	} else {
		hit = strconv.Itoa(1+mod) + " bludgeoning damage"
	}
	return sbEntry{
		Name:        "Unarmed Strike",
		Description: "Melee Weapon Attack: " + mods.toHit() + ", reach 5 ft., one target. Hit: " + hit + ".",
		Kind:        "attack",
		line:        &attackLine{Hit: signedBonus(mods.Attack), Detail: strings.Join(mods.Parts, ", ") + " · reach 5 ft.", Damage: strings.TrimSuffix(hit, " damage"), Range: "5 ft."},
	}
}

// addCombatBlock adds attacks and the sheet notes to a stat block map.
func addCombatBlock(sb map[string]interface{}, in combatInput) {
	class := strings.ToLower(in.Class)
	byID := indexByID(in.Inventory)

	// ---- attacks: carried weapons, then equipped ones not in the pack, then Unarmed Strike
	type haveWeapon struct {
		key  string
		w    SRDWeapon
		qty  int
		held bool
	}
	var have []haveWeapon
	seen := map[string]int{}
	add := func(name string, qty int, held bool) {
		key, w, ok := findWeapon(name)
		if !ok {
			return
		}
		if i, dup := seen[key]; dup {
			if qty > have[i].qty {
				have[i].qty = qty
			}
			return
		}
		seen[key] = len(have)
		have = append(have, haveWeapon{key, w, qty, held})
	}
	// Every weapon the character has (owner, Nov 16: a player sees what each attack would be): the ones in hand first, then the
	// carried ones (not in a lost bag), marked "carried" (equip one to attack with it). The quantity comes from the inventory.
	qtyOf := func(name string) int {
		for _, it := range in.Inventory {
			if !isContainer(it) && !isLost(it, byID) && sameWeapon(itemStr(it, "name"), name) {
				return itemQty(it)
			}
		}
		return 1
	}
	for _, hand := range []string{in.MainHand, in.OffHand} {
		if hand != "" && !allMatchingLost(in.Inventory, hand) {
			add(hand, qtyOf(hand), true)
		}
	}
	for _, it := range in.Inventory {
		if !isContainer(it) && !isLost(it, byID) {
			add(itemStr(it, "name"), itemQty(it), false)
		}
	}

	attacks := []sbEntry{}
	for _, h := range have {
		e := weaponAttackEntry(in, h.key, h.w, h.qty)
		if !h.held {
			e.Name += " (carried)"
			e.Description += " Equip it to attack with it: POST /api/characters/{id}/equip-weapon."
		}
		attacks = append(attacks, e)
	}
	attacks = append(attacks, unarmedStrikeEntry(in))
	sb["attacks"] = attacks

	n := game.ExtraAttackCount(in.Class, in.Level)
	if in.ExtraAttacks > 0 {
		n = in.ExtraAttacks
	}
	if n > 1 {
		sb["attack_action"] = "You can attack " + attackCountPhrase(n) + " when you take this action, using the following:"
	} else {
		sb["attack_action"] = "You can make one attack when you take this action, using the following:"
	}

	// ---- Armor Class note
	noArmor := in.EquippedArmor == ""
	switch {
	case noArmor && (class == "barbarian" || class == "monk"):
		sb["armor_class_note"] = "Unarmored Defense"
	case noArmor && strings.EqualFold(in.Subclass, "draconic"):
		sb["armor_class_note"] = "Draconic Resilience"
	}

	// ---- Speed note
	speed := in.BaseSpeed
	heavyArmor := false
	if in.EquippedArmor != "" {
		if info, err := getArmorInfo(in.EquippedArmor); err == nil && info != nil {
			heavyArmor = strings.EqualFold(info.Type, "heavy")
		}
	}
	switch {
	case class == "barbarian" && in.Level >= 5 && !heavyArmor:
		speed += 10
		sb["speed_note"] = "Fast Movement"
	case class == "monk" && noArmor && !in.Shield && in.Level >= 2:
		speed += game.UnarmoredMovementBonus(in.Level)
		sb["speed_note"] = "Unarmored Movement"
	}
	sb["speed_feet"] = speed

	// ---- Initiative note
	if class == "barbarian" && in.Level >= 7 {
		sb["initiative_note"] = "advantage (Feral Instinct)"
	}

	// ---- saving throw notes
	notes := []string{}
	has := func(name string) bool {
		for _, t := range in.TraitNames {
			if strings.EqualFold(t, name) {
				return true
			}
		}
		return false
	}
	if has("Gnomish Cunning") {
		notes = append(notes, "Advantage on Intelligence, Wisdom and Charisma saving throws")
	}
	if has("Dwarven Resilience") {
		notes = append(notes, "advantage on saving throws against poison")
	}
	if has("Fey Ancestry") {
		notes = append(notes, "advantage on saving throws against being charmed")
	}
	if has("Brave") {
		notes = append(notes, "advantage on saving throws against being frightened")
	}
	if class == "barbarian" && in.Level >= 2 {
		notes = append(notes, "advantage on Dexterity saving throws against effects you can see (Danger Sense)")
	}
	if class == "monk" && in.Level >= 7 {
		notes = append(notes, "Evasion")
	}
	sb["save_notes"] = notes
}

func attackCountPhrase(n int) string {
	switch n {
	case 2:
		return "twice"
	case 3:
		return "three times"
	case 4:
		return "four times"
	}
	return strconv.Itoa(n) + " times"
}
