package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresBadTurnIndexIsNoOnesTurn: a stored turn index outside the order is no one's turn for every reader (readTurnNow,
// combat_state_2024.go). Before Dec 2 each reader checked the bounds its own way; the combat status, my-turn and the campaign flow
// checked only the upper bound, so a negative index made them index the order at -1.
func TestPostgresBadTurnIndexIsNoOnesTurn(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "badturn", 1)
	for _, idx := range []int{-1, 99} {
		pgExec(t, `UPDATE combat_state SET current_turn_index = $2 WHERE lobby_id = $1`, camp, idx)
		c, b := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/combat", camp), toks[0], nil)
		if c != 200 || b["current_turn"] != "" || asInt(b["current_turn_id"]) != 0 {
			t.Errorf("index %d: combat status %d %v / %v", idx, c, b["current_turn"], b["current_turn_id"])
		}
		if c, b := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d", chars[0]), toks[0], nil); c != 200 {
			t.Errorf("index %d: my-turn %d %v", idx, c, b)
		}
		if id := currentTurnID(camp); id != 0 {
			t.Errorf("index %d: currentTurnID %d", idx, id)
		}
		if _, cur, ok := combatRoundOf(camp); !ok || cur != 0 {
			t.Errorf("index %d: combatRoundOf current %d ok %v", idx, cur, ok)
		}
	}
	pgExec(t, `UPDATE combat_state SET current_turn_index = 0 WHERE lobby_id = $1`, camp)
}

// TestNoOtherTurnReader: whose turn it is (current_turn_index) is read only by the fight owner (combat_state_2024.go: readTurnNow
// for a read, readFight / lockFight for a change) and the battle map, which reads it in its own locked transaction.
func TestNoOtherTurnReader(t *testing.T) {
	allowed := map[string]bool{"combat_state_2024.go": true, "battle_map.go": true, "database_init.go": true}
	sel := regexp.MustCompile(`(?is)SELECT\b[^;` + "`" + `]*?current_turn_index[^` + "`" + `]*?\bFROM\b`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || allowed[f] {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, m := range sel.FindAllStringIndex(string(b), -1) {
			t.Errorf("%s:%d reads current_turn_index: read whose turn it is through readTurnNow (combat_state_2024.go)", f, strings.Count(string(b[:m[0]]), "\n")+1)
		}
	}
}
