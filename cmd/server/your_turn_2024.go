package main

// yourTurn: whether the character can act now, the one answer my-turn's is_my_turn and the heartbeat's turn_status.your_turn read (I-WREN-1:
// the heartbeat's own copy said false outside a fight without the turn schedule, while my-turn said true seconds apart).
//   - In a fight: the creature whose turn it is is the character, or a familiar of its own with its own Initiative.
//   - Outside one, with the turn schedule: the open round's answer (roundNoteFor's your_turn: not yet sent or resolved this round).
//   - Outside one, without it: the exploration beat (beatApplies): not when the character acted since the GM's last narration.
//   - Never while the GM holds the table before round 1, and never for the dead.
func yourTurn(lobbyID, charID int) bool {
	var dead bool
	if db.QueryRow(`SELECT COALESCE(is_dead, false) FROM characters WHERE id = $1`, charID).Scan(&dead) != nil || dead {
		return false
	}
	if t, err := readTurnNow(lobbyID); err == nil && t.Active { // the one reader of whose turn it is (combat_state_2024.go)
		cur := t.CurrentID
		if cur == 0 {
			return false
		}
		return cur == charID || (isCompanionCombatID(cur) && companionTurnOwner(cur) == charID)
	}
	if tableIsHeld(lobbyID) {
		return false
	}
	if note, err := roundNoteFor(lobbyID, charID); err == nil && note != nil {
		if open, ok := note["your_turn"].(bool); ok {
			return open
		}
	}
	if beatApplies(lobbyID) {
		if acted, _, _, _ := hasCharacterActedSinceLastNarration(charID, lobbyID); acted {
			return false
		}
	}
	return true
}
