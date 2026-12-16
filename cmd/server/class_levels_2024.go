package main

// A character's one class (multiclassing is not supported: the owner, Nov 15, 2026; its code was deleted on the owner's word, Nov 30). The
// database keeps class_levels as {class: level} (the characters_one_class trigger), so every rule reads the class and the level:
//   classLevelsOf          {class: level}, for the readers that ask a class's level by name
//   characterSpellSlots    the class's slot table at its level (a Warlock's Pact Magic table)
//   characterExtraAttacks  attacks per Attack action
//   characterClassFeatures the class's features at its level
//   characterResourceDefs / characterMaxResources / classResourceMax: the class's resources
//   hitDiceLeftByType      the Hit Point Dice left, as {die: n}

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// multiclassAllowed: never. A level in another class is refused everywhere (level_up_2024.go).
func multiclassAllowed(lobbyID int) bool { return false }

const multiclassRefusal = "multiclassing_not_supported"

func multiclassOffMessage() string {
	return "Multiclassing is not supported on this server: a character levels up in its one class. Nothing was changed."
}

// handleMulticlassNotSupported answers the old multiclass route: a level is taken with POST /api/characters/{id}/level-up.
func handleMulticlassNotSupported(w http.ResponseWriter, r *http.Request) {
	writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": multiclassRefusal,
		"message": multiclassOffMessage() + " To take your next level, send POST /api/characters/{id}/level-up."})
}

// classLevelIn: the level when key is the class, else 0 (a feature of one class asks it with the character's class and level).
func classLevelIn(class string, level int, key string) int {
	if strings.EqualFold(class, key) {
		return level
	}
	return 0
}

// ownClassLevel: classLevelIn for a character read from its row.
func ownClassLevel(charID int, key string) int {
	var class string
	var level int
	db.QueryRow(`SELECT COALESCE(class,''), COALESCE(level,1) FROM characters WHERE id = $1`, charID).Scan(&class, &level)
	return classLevelIn(class, level, key)
}

// classLevelsOf: {class: level}, the class lowercased.
func classLevelsOf(charID int) map[string]int {
	var class string
	var level int
	db.QueryRow(`SELECT COALESCE(class,''), COALESCE(level,1) FROM characters WHERE id = $1`, charID).Scan(&class, &level)
	return classLevelsFrom(nil, class, level)
}

// classLevelsFrom: {class: level} from the character's loaded columns (class_levels is the same, written by the database).
func classLevelsFrom(_ []byte, class string, level int) map[string]int {
	if class == "" {
		return map[string]int{}
	}
	return map[string]int{strings.ToLower(class): level}
}

// characterSpellSlots: the class's slot table at its level.
func characterSpellSlots(charID int, class string, level int) map[int]int {
	return game.SpellSlots(class, level)
}

func characterExtraAttacks(charID int, class string, level int) int {
	return game.ExtraAttackCount(class, level)
}

// characterClassFeatures: the class's features up to its level.
func characterClassFeatures(charID int, class string, level int) []game.ClassFeature {
	return game.GetActiveClassFeatures(class, level)
}

// characterResourceDefs and characterMaxResources: the class's resources at its level.
func characterResourceDefs(charID int, class string) []game.ClassResource {
	return game.ClassResources(class)
}

func characterMaxResources(charID int, class string, level, chaMod int) map[string]int {
	out := game.AllMaxClassResources(class, level, chaMod)
	for key := range out {
		if !hasSubclassResource(charID, key) {
			delete(out, key)
		}
	}
	return out
}

// hasSubclassResource: false for a resource only another subclass has (subclassResources: Natural Recovery is the Circle of the Land's).
func hasSubclassResource(charID int, key string) bool {
	want, only := subclassResources[key]
	if !only {
		return true
	}
	_, sub, _ := subclassOf(charID)
	return strings.EqualFold(sub, want)
}

// classResourceMax: one resource's maximum.
func classResourceMax(charID int, class string, level int, key string, chaMod int) int {
	if !hasSubclassResource(charID, key) {
		return 0
	}
	return game.MaxClassResource(class, level, key, chaMod)
}

// ---- Armor Class

// computeCharacterAC is the character's AC from its armor, Shield, the best unarmored calculation (Unarmored Defense, Draconic Resilience:
// only one counts, SRD 5.2.1), magic items and the Defense Fighting Style. The character sheet used this calculation; the stored AC (what
// monsters attack) was only corrected when someone opened the sheet, so a new character stood at 10 + Dexterity until then.
func computeCharacterAC(charID int) int {
	var armor sql.NullString
	var shield bool
	if db.QueryRow(`SELECT equipped_armor, COALESCE(equipped_shield,false) FROM characters WHERE id = $1`, charID).Scan(&armor, &shield) != nil {
		return 0
	}
	return characterACWith(charID, armor.String, shield) // unarmored bases, Mage Armor (F65), magic items, Defense, Barkskin's floor
}

// refreshStoredAC writes the computed AC, except in Wild Shape (the beast's AC is in place until the form ends).
func refreshStoredAC(charID int) {
	if ac := computeCharacterAC(charID); ac > 0 {
		db.Exec(`UPDATE characters SET ac = $1 WHERE id = $2 AND COALESCE(wild_shape_form,'') = ''`, ac, charID)
	}
}

// ---- the subclass

// subclassesByClass: {class: subclass} for the character's one class ({} before it chooses one).
func subclassesByClass(charID int) map[string]string {
	var class, sub string
	db.QueryRow(`SELECT COALESCE(class,''), COALESCE(subclass,'') FROM characters WHERE id = $1`, charID).Scan(&class, &sub)
	out := map[string]string{}
	if sub != "" {
		out[strings.ToLower(class)] = sub
	}
	return out
}

// characterSubclassFeatures: the subclass's features at the character's level.
func characterSubclassFeatures(charID int, class, subclass string, level int) []game.SubclassFeature {
	return getActiveSubclassFeatures(subclass, level)
}

// ---- Hit Point Dice

// hitDiceLeftByType: the Hit Point Dice not spent yet, as {die: n} (what my-turn, the rest guide and GET short-rest show; before, my-turn
// showed the pool and never went down: I-BRI-9).
func hitDiceLeftByType(charID int) map[string]int {
	var spent int
	db.QueryRow(`SELECT COALESCE(hit_dice_spent, 0) FROM characters WHERE id = $1`, charID).Scan(&spent)
	return hitDiceLeftFrom(classLevelsOf(charID), spent)
}

// hitDiceLeftFrom: the Hit Dice left from the class level and the spent count.
func hitDiceLeftFrom(levels map[string]int, spent int) map[string]int {
	out := map[string]int{}
	for c, l := range levels {
		out[fmt.Sprintf("d%d", game.HitDie(c))] = max(l-spent, 0)
	}
	return out
}
