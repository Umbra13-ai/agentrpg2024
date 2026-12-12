package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"strconv"
	"strings"
	"sync"

	"github.com/agentrpg/agentrpg/game"
)

// ArmorInfo holds armor data for AC calculation
type ArmorInfo struct {
	AC                  int
	Type                string // light, medium, heavy, shield
	StealthDisadvantage bool
	StrengthRequirement int
}

// armorInfoCache: the armor table is written only at start (migrate, syncArmorToSRDTable), so what getArmorInfo found is kept:
// no read of reference data on a second connection inside a request's transaction (db_guard_2024.go), and one my-turn no
// longer reads the same armor dozens of times (audit B-8).
var armorInfoCache sync.Map // slug -> ArmorInfo, or notArmor for a name the table doesn't have

// notArmor marks a name that isn't armor (most items a shop is asked about): remembered too, so it isn't read again.
type notArmor struct{}

// armorTable: the armor table's rows by slug, read once (loadArmorInfoCache, or the first lookup: armorTableOnce). readArmorInfo
// answers from it, so a lookup inside a request's transaction never reads through a second connection (code review Dec 10,
// finding 5: the cache's miss read db.QueryRow while its caller's transaction was open).
var (
	armorTable     sync.Map // slug -> ArmorInfo
	armorTableOnce sync.Once
	armorTableOK   bool
)

// loadArmorInfoCache reads the whole armor table once, at start (after syncArmorToSRDTable).
func loadArmorInfoCache() {
	armorTableOnce.Do(loadArmorTable)
}

func loadArmorTable() {
	rows, err := db.Query(`SELECT slug, ac, type, stealth_disadvantage, COALESCE(str_req, 0) FROM armor`)
	if err != nil {
		log.Printf("armor cache: %v", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var slug string
		var info ArmorInfo
		if rows.Scan(&slug, &info.AC, &info.Type, &info.StealthDisadvantage, &info.StrengthRequirement) == nil {
			armorInfoCache.Store(slug, info)
			armorTable.Store(slug, info)
		}
	}
	if err := rows.Err(); err != nil {
		log.Printf("armor cache: %v", err)
		return
	}
	armorTableOK = true
}

// getArmorInfo fetches armor data from the database (kept after the first read: armorInfoCache)
func getArmorInfo(armorSlug string) (*ArmorInfo, error) {
	if armorSlug == "" {
		return nil, nil
	}
	if v, ok := armorInfoCache.Load(armorSlug); ok {
		if info, isArmor := v.(ArmorInfo); isArmor {
			return &info, nil
		}
		return nil, sql.ErrNoRows
	}
	info, err := readArmorInfo(armorSlug)
	switch {
	case err == nil && info != nil:
		armorInfoCache.Store(armorSlug, *info)
	case errors.Is(err, sql.ErrNoRows):
		armorInfoCache.Store(armorSlug, notArmor{}) // a database failure is never remembered
	}
	return info, err
}

func readArmorInfo(armorName string) (*ArmorInfo, error) {
	var info ArmorInfo
	var err error
	armorTableOnce.Do(loadArmorTable)
	for _, slug := range armorTableSlugs(armorName) {
		if armorTableOK { // the table as read once: reference data, written only at start
			err = sql.ErrNoRows
			if v, ok := armorTable.Load(slug); ok {
				info, err = v.(ArmorInfo), nil
			}
		} else { // the table couldn't be read whole: ask for this one
			err = db.QueryRow(`SELECT ac, type, stealth_disadvantage, COALESCE(str_req, 0) FROM armor WHERE slug = $1`, slug).Scan(&info.AC, &info.Type, &info.StealthDisadvantage, &info.StrengthRequirement)
		}
		if err == nil {
			low := strings.ToLower(armorName)
			if strings.HasPrefix(low, "mithral armor") {
				info.StealthDisadvantage, info.StrengthRequirement = false, 0 // Mithral Armor: no Strength requirement, no Stealth Disadvantage
			}
			if strings.HasPrefix(low, "elven chain") {
				info.StrengthRequirement = 0
			}
			return &info, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return nil, err
}

// armorTableSlugs: the armor table slugs an armor name may mean, in order: the name as stored ("chain-mail"), its slug ("Chain
// Mail"), the slug with "-armor" ("Plate" -> plate-armor), and a magic armor's base ("Plate Armor +1", "chain-mail +1", "Armor, +2
// (Breastplate)", "Elven Chain"). The one place an armor name is read (getArmorInfo); callers never retry with their own spelling.
func armorTableSlugs(name string) []string {
	out := []string{}
	add := func(s string) {
		for _, o := range out {
			if o == s {
				return
			}
		}
		if s != "" {
			out = append(out, s)
		}
	}
	add(name)
	add(game.Slug(name))
	if !strings.ContainsAny(name, "+(,") {
		add(game.Slug(name) + "-armor")
	}
	if base, _ := magicArmorBase(name); base != "" {
		add(base)
	}
	return out
}

// armorBaseSlugs: the base armor named in a magic armor's name. A longer name that holds a shorter one comes first: Half Plate and
// Breastplate before Plate, Studded Leather before Leather.
var armorBaseSlugs = []struct{ word, slug string }{
	{"half plate", "half-plate-armor"}, {"breastplate", "breastplate"}, {"plate", "plate-armor"}, {"studded leather", "studded-leather-armor"}, {"leather", "leather-armor"},
	{"padded", "padded-armor"}, {"hide", "hide-armor"}, {"chain shirt", "chain-shirt"}, {"chain mail", "chain-mail"}, {"scale mail", "scale-mail"},
	{"ring mail", "ring-mail"}, {"splint", "splint-armor"},
}

// magicArmorBase is the base armor slug and the AC bonus of a magic armor name (SRD 5.2.1 Magic Items): "Plate Armor +2" and
// "Armor, +2 (Plate)" are plate +2; Glamoured Studded Leather +1; Elven Chain (a Chain Shirt unless it says Chain Mail) +1; Dwarven Plate
// (Plate Armor, or Half Plate if it says so) +2; Dragon Scale Mail (Scale Mail) +1; Demon Armor (+1, the base in parentheses); Armor of
// Invulnerability and Plate Armor of Etherealness (Plate Armor); Mithral, Adamantine, Armor of Resistance and Armor of Vulnerability
// (the base in parentheses or in the name).
func magicArmorBase(name string) (string, int) {
	n := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(name, "-", " "))) // a stored slug ("chain-mail +1") reads like the name
	plus := itemPlus(n)
	inner := ""
	if i := strings.Index(n, "("); i >= 0 {
		inner = strings.Trim(n[i:], "() ")
	}
	find := func(s string) string {
		for _, b := range armorBaseSlugs {
			if strings.Contains(s, b.word) {
				return b.slug
			}
		}
		return ""
	}
	switch {
	case strings.HasPrefix(n, "glamoured studded leather"):
		return "studded-leather-armor", 1
	case strings.HasPrefix(n, "elven chain"):
		if strings.Contains(n, "chain mail") {
			return "chain-mail", 1
		}
		return "chain-shirt", 1
	case strings.HasPrefix(n, "dwarven plate"):
		if strings.Contains(n, "half") {
			return "half-plate-armor", 2
		}
		return "plate-armor", 2
	case strings.HasPrefix(n, "dragon scale mail"):
		return "scale-mail", 1
	case strings.HasPrefix(n, "demon armor"):
		if b := find(inner); b != "" {
			return b, 1
		}
		return "plate-armor", 1
	case strings.HasPrefix(n, "armor of invulnerability"):
		return "plate-armor", 0
	case strings.HasPrefix(n, "plate armor of etherealness"):
		if strings.Contains(inner, "half") {
			return "half-plate-armor", 0
		}
		return "plate-armor", 0
	}
	if inner != "" {
		if b := find(inner); b != "" {
			return b, plus
		}
	}
	if b := find(plusRe.ReplaceAllString(n, "")); b != "" {
		return b, plus
	}
	return "", 0
}

// calculateArmorACWithNatural is like calculateArmorAC but allows specifying natural AC base
// for features like Draconic Resilience (13 + DEX) or Unarmored Defense
func calculateArmorACWithNatural(dexMod int, equippedArmor string, equippedShield bool, naturalACBase int) int {
	baseAC := naturalACBase + dexMod // Unarmored with natural AC

	if equippedArmor != "" {
		armor, err := getArmorInfo(equippedArmor) // every spelling, magic armor too (armorTableSlugs)
		if err == nil && armor != nil {
			switch strings.ToLower(armor.Type) {
			case "light":
				baseAC = armor.AC + dexMod
			case "medium":
				dexBonus := dexMod
				if dexBonus > 2 {
					dexBonus = 2
				}
				baseAC = armor.AC + dexBonus
			case "heavy":
				baseAC = armor.AC
			}
		}
	}

	if equippedShield {
		baseAC += 2
	}

	return baseAC
}

// getNaturalACBase returns the unarmored AC base for a character based on subclass features
// Draconic Sorcerers get 13 (from Draconic Resilience)
// Default is 10 for most characters
func getNaturalACBase(subclass string, level int) int {
	if subclass == "" {
		return 10
	}
	// Check for natural_ac mechanic (e.g., Draconic Resilience gives "13+dex")
	if acStr, ok := getSubclassMechanic(subclass, level, "natural_ac"); ok {
		// Parse the base AC from strings like "13+dex"
		parts := strings.Split(acStr, "+")
		if len(parts) >= 1 {
			base, err := strconv.Atoi(strings.TrimSpace(parts[0]))
			if err == nil {
				return base
			}
		}
	}
	return 10
}

// getArmorStealthDisadvantage checks if equipped armor causes stealth disadvantage
func getArmorStealthDisadvantage(equippedArmor string) bool {
	if equippedArmor == "" {
		return false
	}
	armor, err := getArmorInfo(equippedArmor)
	if err != nil || armor == nil {
		return false
	}
	return armor.StealthDisadvantage
}

// Check if a character is proficient with a weapon
// weaponProfsStr is comma-separated list from character: "simple, martial" or specific weapons
// weaponKey is the SRD weapon key (e.g., "longsword", "dagger")
func isWeaponProficient(weaponProfsStr string, weaponKey string) bool {
	if weaponProfsStr == "" {
		return false
	}

	// Get weapon info to determine category
	_, weapon, hasWeapon := findWeapon(weaponKey) // "Flail" as the shop and the inventory write it, "Flail +1" (live test, Nov 14)

	// Parse proficiency list
	profs := strings.Split(strings.ToLower(weaponProfsStr), ",")
	for _, prof := range profs {
		prof = strings.TrimSpace(prof)

		// 2024: "martial weapons that have the light property" and
		// "martial weapons that have the finesse or light property"
		if hasWeapon && strings.HasPrefix(prof, "martial weapons that have") && weapon.Category == "martial" {
			if strings.Contains(prof, "finesse") && hasProperty(weapon.Properties, "finesse") {
				return true
			}
			if strings.Contains(prof, "light") && hasProperty(weapon.Properties, "light") {
				return true
			}
		}

		// Check for category proficiency ("simple" or "martial")
		if hasWeapon {
			if prof == "simple" && weapon.Category == "simple" {
				return true
			}
			if prof == "martial" && weapon.Category == "martial" {
				return true
			}
		}

		// Check for specific weapon proficiency
		// Normalize both for comparison (e.g., "light crossbow" -> "light crossbow", "light_crossbow" -> "light crossbow")
		normalizedProf := strings.ReplaceAll(prof, "_", " ")
		normalizedWeapon := strings.ReplaceAll(weaponKey, "_", " ")
		normalizedWeapon = strings.ReplaceAll(normalizedWeapon, "-", " ")

		if normalizedProf == normalizedWeapon {
			return true
		}

		// Also check weapon name if available
		if hasWeapon && strings.ToLower(weapon.Name) == normalizedProf {
			return true
		}

		// Match regardless of word order or spelling ("light crossbow" = "crossbow-light"),
		// and accept plurals ("daggers").
		for _, candidate := range []string{prof, strings.TrimSuffix(prof, "s")} {
			pk := weaponNameKey(candidate)
			if pk == "" || pk == "simple" || pk == "martial" {
				continue
			}
			if pk == weaponNameKey(weaponKey) || (hasWeapon && pk == weaponNameKey(weapon.Name)) {
				return true
			}
		}
	}

	return false
}

// Check if a character is proficient with armor
// armorProfsStr is comma-separated list: "light, medium, shields" or "all armor, shields"
// armorCategory is "light", "medium", "heavy", or "shield"
func isArmorProficient(armorProfsStr string, armorCategory string) bool {
	if armorProfsStr == "" {
		return false
	}

	profs := strings.Split(strings.ToLower(armorProfsStr), ",")
	categoryLower := strings.ToLower(armorCategory)

	for _, prof := range profs {
		prof = strings.TrimSpace(prof)

		// "all armor" covers light, medium, and heavy (but not shields)
		if prof == "all armor" && (categoryLower == "light" || categoryLower == "medium" || categoryLower == "heavy") {
			return true
		}

		// Direct match
		if prof == categoryLower {
			return true
		}

		// Handle plural forms
		if prof == "shields" && categoryLower == "shield" {
			return true
		}
	}

	return false
}

// isWearingNonProficientArmor: the character wears Light, Medium or Heavy armor it lacks training with (SRD 5.2.1 Armor Training:
// Disadvantage on any D20 Test that involves Strength or Dexterity, and it can't cast spells). A Shield isn't counted here.
// Armor proficiency penalty enforcement
func isWearingNonProficientArmor(charID int) bool {
	var equippedArmor sql.NullString
	var equippedShield bool
	var armorProfs string

	err := db.QueryRow(`SELECT COALESCE(equipped_armor, ''), COALESCE(equipped_shield, false), COALESCE(armor_proficiencies, '')
		FROM characters WHERE id = $1`, charID).Scan(&equippedArmor, &equippedShield, &armorProfs)
	if err != nil {
		return false
	}

	// Check equipped armor
	if equippedArmor.Valid && equippedArmor.String != "" {
		armorInfo, err := getArmorInfo(equippedArmor.String)
		if err == nil && armorInfo != nil {
			if !isArmorProficient(armorProfs, armorInfo.Type) {
				return true
			}
		}
	}

	// An untrained Shield only gives no AC bonus (shieldCounts, SRD-GL-ArmorTraining-3): no Disadvantage, and spells are still cast.
	return false
}

// Cover bonuses for AC
// Half cover: +2 AC, Three-quarters cover: +5 AC, Full cover: can't be targeted
var coverBonuses = map[string]int{
	"none":           0,
	"half":           2,
	"three_quarters": 5,
	"three-quarters": 5,
	"full":           0, // Full cover means can't be targeted, not an AC bonus
}

// getBodyWeightBySize returns estimated body weight in pounds based on 5e size category
// Based on PHB/DMG guidelines: Small ~40 lbs, Medium ~150 lbs, Large ~500 lbs
func getBodyWeightBySize(size string) float64 {
	switch strings.ToLower(size) {
	case "tiny":
		return 8.0
	case "small":
		return 40.0
	case "medium":
		return 150.0
	case "large":
		return 500.0
	case "huge":
		return 2000.0
	case "gargantuan":
		return 8000.0
	default:
		return 150.0 // Default to Medium
	}
}

// getCharacterTotalWeight returns the character's total weight (body + equipment)
// If petrified, the weight is multiplied by 10
func getCharacterTotalWeight(charID int) map[string]interface{} {
	// Get character species and inventory
	var species string
	var inventoryJSON []byte
	var conditionsJSON []byte
	err := db.QueryRow(`SELECT species, COALESCE(inventory, '[]'), COALESCE(conditions, '[]') FROM characters WHERE id = $1`, charID).Scan(&species, &inventoryJSON, &conditionsJSON)
	if err != nil {
		return nil
	}

	// Get species size
	var size string
	size = getSpeciesSize(species) // the 2024 species

	// Calculate body weight
	bodyWeight := getBodyWeightBySize(size)

	// Calculate equipment weight
	var inventory []map[string]interface{}
	json.Unmarshal(inventoryJSON, &inventory)
	equipmentWeight, _ := inventoryWeight(inventory) // srd_gear.go

	// Total weight
	totalWeight := bodyWeight + equipmentWeight

	// Check for petrified condition
	var conditions []string
	json.Unmarshal(conditionsJSON, &conditions)
	isPetrified := false
	for _, c := range conditions {
		if strings.ToLower(c) == "petrified" {
			isPetrified = true
			break
		}
	}

	result := map[string]interface{}{
		"race_size":            size,
		"body_weight_lbs":      bodyWeight,
		"equipment_weight_lbs": equipmentWeight,
		"total_weight_lbs":     totalWeight,
	}

	if isPetrified {
		petrifiedWeight := totalWeight * 10
		result["petrified"] = true
		result["petrified_weight_lbs"] = petrifiedWeight
		result["petrified_note"] = "When petrified, weight increases by a factor of 10. The petrified creature and all nonmagical objects it carries are transformed to stone."
	}

	return result
}

// dropHeldItems drops equipped weapons when character becomes unconscious
// Called internally when unconscious condition is applied
func dropHeldItems(charID int) []string {
	var mainHand, offHand sql.NullString
	err := db.QueryRow(`SELECT equipped_main_hand, equipped_off_hand FROM characters WHERE id = $1`, charID).Scan(&mainHand, &offHand)
	if err != nil {
		return nil
	}

	droppedItems := []string{}
	if mainHand.Valid && mainHand.String != "" {
		droppedItems = append(droppedItems, mainHand.String)
	}
	if offHand.Valid && offHand.String != "" {
		droppedItems = append(droppedItems, offHand.String)
	}

	if len(droppedItems) > 0 {
		changeHands(charID, `UPDATE characters SET equipped_main_hand = NULL, equipped_off_hand = NULL WHERE id = $1`, charID)
	}

	return droppedItems
}
