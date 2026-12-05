package main

// The one owner of a character's once-a-turn uses (one-owner map #24, Dec 3 2026): characters.turn_uses, a key per use and the
// turn of the fight it was used on (combatTurnMarker: round, place in the order, when the turn started, so the next fight's same
// turn is a new one). A use is free again when the turn moves on; nothing has to clear it.
//
// Before Dec 3 these uses lived in three stores: columns reset at the start of the character's own turn (sneak_attack_used ...),
// keys cleared by resetTurnFlags, and eleven maps in the server's memory. A restart mid-turn gave back the memory ones (Divine
// Strike, Colossus Slayer, Disengage ...), and the columns made "once per turn" mean "once between two of your turns": a Rogue who
// Sneak Attacked on its own turn had none for an Opportunity Attack on the enemy's turn.
//
// Two kinds of rule:
//   - "once per turn" (Sneak Attack, Colossus Slayer, Savage Attacker, Stunning Strike, Cleave ...): takeTurnUse, any turn;
//   - "once on each of your turns" (Horde Breaker, Primal Strike, Frenzy ...): takeOwnTurnUse, refused on another creature's turn.
// Out of a fight every use is its own turn: allowed, nothing kept.
// Uses that last "until the start of your next turn" (Boon of Combat Prowess, the turn's Death Saving Throw) are a different rule:
// clearUses in resetTurnFlags.

// turn-use keys
const (
	useSneakAttack    = "sneak_attack"
	useSavageAttacker = "savage_attacker"
	useStunningStrike = "stunning_strike"
	useCleave         = "cleave"
	useNick           = "nick"
	useHordeBreaker   = "horde_breaker"
	usePrimalStrike   = "primal_strike"
	useFrenzy         = "frenzy"
	useDivineStrike   = "divine_strike"
	useColossusSlayer = "colossus_slayer"
	useHuntersPrey    = "superior_hunters_prey"
	useLifedrinker    = "lifedrinker"
	useDefenderFirst  = "defender_first_attack"
	useHasteAction    = "haste_action"
	useJumpSpell      = "jump_spell"
	useStepOfTheWind  = "step_of_the_wind_bonus"
	useFleetStep      = "fleet_step"
	useDisengaged     = "disengaged"
	useResistance     = "resistance" // the creature benefits from Resistance once per turn, however many it has
	// equipping or unequipping a weapon (hands.go, SRD-GL-Attack-2): the turn's free object interaction, then one with each attack
	// made in the Attack action (useWeaponWithAttack + the attack's number)
	useWeaponFree       = "weapon_interaction"
	useWeaponWithAttack = "weapon_with_attack_"
)

// turnUseMarker is the turn of the character's fight now ("" out of a fight) and whether it is the character's own turn.
func turnUseMarker(charID int) (marker string, own bool) {
	lobby := lobbyOfChar(charID)
	marker = combatTurnMarker(lobby)
	if marker == "" {
		return "", true
	}
	return marker, currentTurnID(lobby) == charID
}

// takeTurnUse claims a "once per turn" use: true when it was free this turn (it is now used), false when it was already used.
// One statement, so two requests can't both take it.
func takeTurnUse(charID int, key string) bool {
	m, _ := turnUseMarker(charID)
	return claimTurnUseAt(charID, key, m)
}

// takeOwnTurnUse claims a "once on each of your turns" use: false on another creature's turn as well.
func takeOwnTurnUse(charID int, key string) bool {
	m, own := turnUseMarker(charID)
	if !own {
		return false
	}
	return claimTurnUseAt(charID, key, m)
}

func claimTurnUseAt(charID int, key, marker string) bool {
	if marker == "" {
		return true
	}
	res, err := db.Exec(`UPDATE characters SET turn_uses = COALESCE(turn_uses, '{}'::jsonb) || jsonb_build_object($2::text, $3::text)
		WHERE id = $1 AND COALESCE(turn_uses->>$2, '') <> $3`, charID, key, marker)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// turnUseTaken is whether the use was already taken this turn (false out of a fight).
func turnUseTaken(charID int, key string) bool {
	m, _ := turnUseMarker(charID)
	if m == "" {
		return false
	}
	var at string
	db.QueryRow(`SELECT COALESCE(turn_uses->>$2, '') FROM characters WHERE id = $1`, charID, key).Scan(&at)
	return at == m
}

// markTurnUse records the use for this turn whether or not it was free (a Disengage taken, Step of the Wind's Bonus Action).
func markTurnUse(charID int, key string) {
	if m, _ := turnUseMarker(charID); m != "" {
		db.Exec(`UPDATE characters SET turn_uses = COALESCE(turn_uses, '{}'::jsonb) || jsonb_build_object($2::text, $3::text) WHERE id = $1`, charID, key, m)
	}
}

// giveBackTurnUse returns a use (the attack that used it missed).
func giveBackTurnUse(charID int, key string) {
	db.Exec(`UPDATE characters SET turn_uses = COALESCE(turn_uses, '{}'::jsonb) - $2::text WHERE id = $1`, charID, key)
}
