package main

import (
	"strings"
	"testing"
)

// R3: in a fight, an action, a Bonus Action or movement is taken on the character's own turn (slotRefusal): off its turn POST /api/action
// refuses 409 not_your_turn, names POST /api/pending-turn and spends nothing; a Reaction is not refused for whose turn it is; on its own
// turn the same requests run.
func TestPostgresActionsOutsideYourTurn(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "turnslot", 2)
	tok, char, other, monster := toks[0], chars[0], chars[1], mons[0]
	pgTurnTo(t, camp, other)
	for _, body := range []map[string]interface{}{
		{"action": "attack", "target_id": monster},
		{"action": "dodge"},
		{"action": "dash"},
		{"action": "move", "movement_cost": 5},
	} {
		c, j := pgCall(t, "POST", "/api/action", tok, body)
		if c != 409 || j["error"] != "not_your_turn" || !strings.Contains(j["message"].(string), "POST /api/pending-turn") {
			t.Errorf("%v off the character's turn: %d %v", body["action"], c, j)
		}
	}
	if use, _ := turnSpent(db, char); use.Action || use.Bonus || use.AttacksLeft.Valid || use.MovementLeft < 30 {
		t.Errorf("refused requests spent part of the turn: %+v", use)
	}
	// the rule itself: a Reaction (and a readied action, a reaction cast) passes on another's turn; nothing is refused with no current turn
	for _, cost := range []string{"opportunity_attack", "readied_reaction", "reaction_cast"} {
		if ref := slotRefusal(camp, cost, char); ref != nil {
			t.Errorf("%s refused on another's turn: %v", cost, ref.Msg)
		}
	}
	if needsOwnTurn(costAction, 0, char) || !needsOwnTurn(costMovement, other, char) || needsOwnTurn(costReaction, other, char) {
		t.Error("needsOwnTurn")
	}
	// on its own turn: the attack and Dodge run
	pgTurnTo(t, camp, char)
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "target_id": monster}); c != 200 {
		t.Errorf("an attack on the character's own turn: %d %v", c, j)
	}
}
