package main

import (
	"github.com/agentrpg/agentrpg/game"
)

// reaction_owner_2024.go: a character's Reaction, the one rule of whether it can take one and the one write that spends it
// (TestNoOtherReactionSpend). A monster's Reaction is the combat_monster_state owner's (monster_reaction_2024.go); a companion's is the
// companion's own (companions_2024.go).
//
// Before Dec 2 about fifteen routes each read reaction_used, asked only charCantTakeReactions, and wrote reaction_used = true without a
// guard: the GM routes let a Stunned or Petrified character take an Opportunity Attack or cast Shield, and two requests at once could
// both spend the one Reaction. Four places answered "can it react" with four different condition lists.

// reactionBlocked: why the character can't take a Reaction now, whatever it has spent: it is dead or at 0 Hit Points, it has an
// Incapacitating condition (game.IsIncapacitated: Incapacitated, Paralyzed, Petrified, Stunned, Unconscious), or an effect takes its
// Reactions away (Shocking Grasp, a monster's rider: charCantTakeReactions). "" when it can.
func reactionBlocked(charID int) string {
	var dead bool
	var hp int
	db.QueryRow(`SELECT COALESCE(is_dead,false), COALESCE(hp,0) FROM characters WHERE id = $1`, charID).Scan(&dead, &hp)
	switch {
	case dead || hp <= 0:
		return "A character at 0 Hit Points can't take Reactions. Nothing was spent."
	case game.IsIncapacitated(getCharConditions(charID)):
		return "An Incapacitated character can't take Reactions. Nothing was spent."
	case charCantTakeReactions(charID):
		return cantTakeReactionsMsg
	}
	return ""
}

// reactionReady: the character has its Reaction and can take it now.
func reactionReady(charID int) bool {
	var used bool
	db.QueryRow(`SELECT COALESCE(reaction_used,false) FROM characters WHERE id = $1`, charID).Scan(&used)
	return !used && reactionBlocked(charID) == ""
}

// spendReaction spends the character's Reaction in one guarded statement: false when it can't react now or the Reaction is already
// spent (a second request at the same moment), and nothing is written then.
func spendReaction(charID int) bool {
	if reactionBlocked(charID) != "" {
		return false
	}
	res, err := db.Exec(`UPDATE characters SET reaction_used = true WHERE id = $1 AND NOT COALESCE(reaction_used, false)`, charID)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}
