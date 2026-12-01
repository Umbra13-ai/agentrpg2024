package main

// A monster's Reaction and its Haste attack (code review R7, R23, Nov 29). A creature has one Reaction, back at the start of its own turn
// (SRD 5.2.1); it was an in-memory round number in five files, so it came back when the round number changed, before the monster's turn,
// and a restart forgot it. Both are kept on combat_monster_state beside the Bonus Action (reaction_used, haste_used), cleared at the start
// of the monster's turn (resetMonsterTurnUses, in monsterFeaturesTurnStart) and with the fight (clearMonsterStates deletes the rows).
// monsterReactionRefusal is the one answer to "may this monster react now": Incapacitated, an effect that bars Reactions (cantTakeReactions),
// a Reaction already used, and for an Opportunity Attack an effect that bars those (opportunityBarringEffects: Shocking Grasp's and
// the Monk's addled, Brutal Strike's staggering). Every route asks it: the battle map's Opportunity Attacks, the GM's opportunity-attack
// request, narrate's Reaction entries; markMonsterReaction records one used.

import (
	"fmt"
)

// opportunityBarringEffects: the combat effects whose text says the creature can't make Opportunity Attacks (effectText).
var opportunityBarringEffects = []string{"addled", "staggering"}

// monsterReactionSpent: the monster has used its Reaction since the start of its last turn.
func monsterReactionSpent(lobbyID, id int) bool {
	var used bool
	if db == nil || db.QueryRow(`SELECT reaction_used FROM combat_monster_state WHERE lobby_id = $1 AND monster_id = $2`, lobbyID, id).Scan(&used) != nil {
		return false
	}
	return used
}

// monsterReactionRefusal: why the monster can't take a Reaction now ("" when it can); opportunity: the Reaction is an Opportunity Attack.
func monsterReactionRefusal(lobbyID, id int, opportunity bool) string {
	name := creatureName(lobbyID, id)
	if monsterIncapacitated(lobbyID, id) {
		return name + " is Incapacitated and can't take Reactions."
	}
	if cantTakeReactions(lobbyID, id) {
		return fmt.Sprintf("%s can't take Reactions until the end of its next turn (a hit or failed save gave it that); nothing was used.", name)
	}
	if monsterReactionSpent(lobbyID, id) {
		return fmt.Sprintf("%s has already used its Reaction (it comes back at the start of its turn).", name)
	}
	if opportunity {
		for _, e := range combatEffectsOn(lobbyID, id) {
			for _, k := range opportunityBarringEffects {
				if e.Kind == k {
					return fmt.Sprintf("%s can't make Opportunity Attacks: %s.", name, effectText[k])
				}
			}
		}
	}
	return ""
}

// markMonsterReaction records that the monster used its Reaction.
func markMonsterReaction(lobbyID, id int) {
	if db != nil {
		db.Exec(`INSERT INTO combat_monster_state (lobby_id, monster_id, reaction_used) VALUES ($1, $2, true)
			ON CONFLICT (lobby_id, monster_id) DO UPDATE SET reaction_used = true`, lobbyID, id)
	}
}

// monsterHasteAttack: a Hasted monster's extra action, one attack, on its own turn only (never for a Reaction, an Opportunity Attack or a
// Legendary Action, which come on another creature's turn). A preview (apply false) only reads it; an attack that applies takes it in one
// statement, so it is had once a turn.
func monsterHasteAttack(lobbyID, id int, apply bool) bool {
	if !hasSpellEffect(lobbyID, id, "hasted") || currentTurnID(lobbyID) != id || db == nil {
		return false
	}
	if !apply {
		var used bool
		db.QueryRow(`SELECT haste_used FROM combat_monster_state WHERE lobby_id = $1 AND monster_id = $2`, lobbyID, id).Scan(&used)
		return !used
	}
	var took bool
	err := db.QueryRow(`INSERT INTO combat_monster_state (lobby_id, monster_id, haste_used) VALUES ($1, $2, true)
		ON CONFLICT (lobby_id, monster_id) DO UPDATE SET haste_used = true WHERE combat_monster_state.haste_used = false RETURNING true`, lobbyID, id).Scan(&took)
	return err == nil && took
}

// resetMonsterTurnUses: a new turn of the monster begins: its Action (and the Multiattack parts made of it), Bonus Action, Reaction and Haste
// attack are back.
func resetMonsterTurnUses(lobbyID, id int) {
	if db != nil {
		db.Exec(`UPDATE combat_monster_state SET action_used = 0, multi_parts = '', bonus_used = 0, reaction_used = false, haste_used = false, optional_used = false WHERE lobby_id = $1 AND monster_id = $2`, lobbyID, id)
	}
}
