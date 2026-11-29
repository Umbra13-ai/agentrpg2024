package main

import (
	"fmt"
	"strings"
	"testing"
)

// The Long Rest's change of prepared spells is told (the rest's reply and my-turn, short view too) and ends at the character's next game
// action, as it ends at its first change.
func TestPostgresSpellChangeWindowIsToldAndCloses(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "spell window told", 1)
	tok, id := toks[0], chars[0]
	pgExec(t, `UPDATE characters SET class = 'cleric', subclass = NULL, level = 3, wis = 16, prepare_ready = false,
		known_spells = '[]'::jsonb, prepared_spells = '["guiding-bolt","cure-wounds"]'::jsonb WHERE id = $1`, id)
	pgExec(t, `UPDATE combat_state SET active = false WHERE lobby_id = $1`, camp)
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", id), tok, map[string]interface{}{"type": "long"})
	if c != 200 || !strings.Contains(fmt.Sprint(j["spell_change"]), "one chance") {
		t.Fatalf("the Long Rest's reply: %d spell_change %v", c, j["spell_change"])
	}
	for _, view := range []string{"", "?view=short"} {
		if _, mt := pgCall(t, "GET", "/api/my-turn"+view, tok, nil); !strings.Contains(fmt.Sprint(mt["spell_change_open"]), "one chance") {
			t.Errorf("my-turn%s doesn't say the spell change is open: %v", view, mt["spell_change_open"])
		}
	}
	// a game action closes it: a later change is refused, and my-turn no longer offers it
	pgExec(t, `UPDATE combat_state SET active = true WHERE lobby_id = $1`, camp)
	pgTurnTo(t, camp, id)
	pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "target_id": mons[0]})
	if c, _ := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/prepare", id), tok, map[string]interface{}{"spells": []string{"guiding-bolt", "healing-word"}}); c != 409 {
		t.Errorf("a change after a game action: %d", c)
	}
	if _, mt := pgCall(t, "GET", "/api/my-turn", tok, nil); mt["spell_change_open"] != nil {
		t.Errorf("my-turn still offers the spell change: %v", mt["spell_change_open"])
	}
}
