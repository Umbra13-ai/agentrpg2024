package main

// A character has two hands. A two-handed weapon takes both; a shield takes
// one; a main-hand weapon and an off-hand weapon take one each. Nothing may be
// equipped that would need more than two hands.
// In combat equipping or unequipping a weapon is not an action: the turn's free
// object interaction, and one with each attack in the Attack action
// (weaponInteractionKeys). Dropping a held weapon is its unequip and picking one up its equip (dropped_items.go).

import (
	"database/sql"
	"fmt"
	"strings"
)

// isTwoHandedWeapon reports whether a weapon needs both hands (Versatile
// weapons are one-handed here).
func isTwoHandedWeapon(name string) bool {
	if name == "" {
		return false
	}
	_, w, ok := findWeapon(name)
	if !ok { // a magic weapon's base weapon (F215: a Shield went on beside a Sword of Sharpness (Greatsword))
		_, w, ok = findWeapon(strings.ReplaceAll(mapWeaponKey(0, name), "_", " "))
	}
	return ok && hasProperty(w.Properties, "two-handed")
}

// handsAllow checks that the equipped weapons and shield fit in two hands. Its refusal names what each hand holds and the requests
// that free one (freeHandRequests; feedback log 30: the refusal said only "your other hand is holding something"). charID 0 leaves
// the requests out (a check with no character behind it).
func handsAllow(charID int, mainHand, offHand string, shield bool) (bool, string) {
	if offHand != "" && isTwoHandedWeapon(offHand) {
		return false, "A two-handed weapon needs both hands, so it can only be equipped in the main hand."
	}
	var held []string
	hands := 0
	shown := func(name string) string { // what fills a hand, as its player knows it (item_identity_2024.go)
		if charID > 0 {
			return shownItemName(charID, name)
		}
		return name
	}
	if mainHand != "" {
		hands++
		held = append(held, shown(mainHand))
		if isTwoHandedWeapon(mainHand) {
			hands++
			held[len(held)-1] += " (two-handed)"
		}
	}
	if offHand != "" {
		hands++
		held = append(held, shown(offHand))
	}
	if shield {
		hands++
		held = append(held, "a shield")
	}
	if hands > 2 {
		why := fmt.Sprintf("You only have two hands. That would need %d: %s.", hands, strings.Join(held, ", "))
		if free := freeHandRequests(charID, mainHand, offHand, shield); free != "" {
			return false, why + " " + free
		}
		return false, why + " Put something away first."
	}
	return true, ""
}

// freeHandRequests: the requests that put away what the character holds (the off-hand weapon, the shield, the main-hand weapon), so
// a refusal for full hands says what to send. "" for charID 0.
func freeHandRequests(charID int, mainHand, offHand string, shield bool) string {
	if charID <= 0 {
		return ""
	}
	var ways []string
	if offHand != "" {
		ways = append(ways, fmt.Sprintf("put away the %s: POST /api/characters/%d/unequip-weapon {\"slot\": \"off_hand\"}", shownItemName(charID, offHand), charID))
	}
	if shield {
		ways = append(ways, fmt.Sprintf("take off the shield: POST /api/characters/%d/equip-armor {\"shield\": false}", charID))
	}
	if mainHand != "" && offHand == "" && !shield {
		ways = append(ways, fmt.Sprintf("put away the %s: POST /api/characters/%d/unequip-weapon {\"slot\": \"main_hand\"}", shownItemName(charID, mainHand), charID))
	}
	if len(ways) == 0 {
		return ""
	}
	return "To free a hand, " + strings.Join(ways, "; or ") + "."
}

// shieldInHand reports whether the character has a shield equipped.
func shieldInHand(charID int) bool {
	var shield bool
	db.QueryRow(`SELECT COALESCE(equipped_shield, false) FROM characters WHERE id = $1`, charID).Scan(&shield)
	return shield
}

// Equipping and unequipping weapons in a fight (SRD-GL-Attack-2; PHB p.361 and the free object interaction of p.25 agree): a
// character can equip or unequip one weapon with each attack it makes as part of the Attack action, before or after that attack,
// and it has one free object interaction on its turn (drawing a weapon is one). So the turn's weapon interactions are the free one
// plus one per attack already made in the Attack action, kept as turn uses (turn_uses_2024.go: free again when the turn moves on).
// An equip before the turn's first attack uses the free interaction: the server can't know an attack will follow.
// Before Dec 5 it was one per turn (weapon_interaction_used), whatever the attacks; a fighter with Extra Attack could never switch
// weapons between its attacks.

// weaponInteractionKeys: the turn uses a weapon interaction can take this turn.
//
// The equip or unequip of an attack comes "either before or after the attack" (SRD 5.2.1 Attack; SRD-GL-Attack-3): while the Attack
// action still has an attack to make (its action unused, or attacks left in it), the next attack's interaction can be used before it.
func weaponInteractionKeys(charID int) []string {
	keys := []string{useWeaponFree}
	made, next := attackActionProgress(charID)
	for i := 1; i <= made; i++ {
		keys = append(keys, fmt.Sprintf("%s%d", useWeaponWithAttack, i))
	}
	if next {
		keys = append(keys, fmt.Sprintf("%s%d", useWeaponWithAttack, made+1))
	}
	return keys
}

// attacksMadeInAttackAction: the attacks the character has made as part of this turn's Attack action (0 before the first, or when
// the action went to something else).
func attacksMadeInAttackAction(charID int) int {
	made, _ := attackActionProgress(charID)
	return made
}

// attackActionProgress: the attacks made in this turn's Attack action, and whether another attack of it can still come (the action is
// unused, or the Attack action has attacks left).
func attackActionProgress(charID int) (made int, next bool) {
	var left sql.NullInt32
	var class string
	var level int
	var actionUsed bool
	if db.QueryRow(`SELECT attacks_remaining, class, level, COALESCE(action_used, false) FROM characters WHERE id = $1`, charID).Scan(&left, &class, &level, &actionUsed) != nil {
		return 0, false
	}
	if !left.Valid {
		return 0, !actionUsed
	}
	if m := attacksPerAction(charID, class, level) - int(left.Int32); m > 0 {
		made = m
	}
	return made, left.Int32 > 0
}

// weaponInteractionUsed reports whether every weapon interaction the character has this turn is used.
func weaponInteractionUsed(charID int) bool {
	for _, k := range weaponInteractionKeys(charID) {
		if !turnUseTaken(charID, k) {
			return false
		}
	}
	return true
}

// markWeaponInteraction uses the turn's next free weapon interaction.
func markWeaponInteraction(charID int) {
	for _, k := range weaponInteractionKeys(charID) {
		if takeTurnUse(charID, k) {
			return
		}
	}
}

// equipRule decides whether an equip may go ahead in combat.
//
//	handOccupied: the hand being filled already holds a different weapon
//	interactionUsed: every weapon interaction of the turn is used (weaponInteractionUsed)
func equipRule(handOccupied, interactionUsed bool) (ok bool, errCode string) {
	if handOccupied {
		return false, "hand_not_empty"
	}
	if interactionUsed {
		return false, "already_equipped_or_unequipped_this_turn"
	}
	return true, ""
}

const (
	msgHandNotEmpty = "That hand is already holding a weapon. Put it away first (POST /api/characters/{id}/unequip-weapon) or drop it (POST /api/characters/{id}/equipment/drop: it falls to the ground where anyone can pick it up), then equip the new one with POST /api/characters/{id}/equip-weapon. " +
		"In a fight, putting a weapon away and drawing one are each a weapon interaction: you have one free each turn, and one more with each attack you make in the Attack action."
	msgAlreadyUsed = "You have used this turn's weapon interactions: one free, and one with each attack you have made in the Attack action. Make another attack first or wait for your next turn (dropping a weapon you hold is a weapon interaction too)."
)

// heldInTwoHands: the weapon is held in two hands for this attack (R35): a Two-Handed weapon, or a Versatile one in the main hand with
// the other hand empty and no Shield. Great Weapon Fighting and the Versatile damage die read it; the attack's words never decide it.
func heldInTwoHands(charID int, w SRDWeapon) bool {
	if hasProperty(w.Properties, "two-handed") {
		return true
	}
	if versatileDice(w.Properties) == "" {
		return false
	}
	h := handsOf(charID)
	return h.Main != "" && h.Off == "" && !h.Shield && !h.Blade
}
