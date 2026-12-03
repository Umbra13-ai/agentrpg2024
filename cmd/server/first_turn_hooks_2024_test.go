package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestPostgresFirstTurnOfAFightRunsTheStartHooks: the creature that takes the first turn of a fight starts that turn like every other
// turn (turnStartHooks, through advanceTurn's first-turn mode). Before Dec 3 only a turn change ran them, so a dying character first
// in the turn order rolled no Death Saving Throw at the start of round 1.
func TestPostgresFirstTurnOfAFightRunsTheStartHooks(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "first turn", 1)
	char := chars[0]
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `UPDATE characters SET hp = 0, death_save_successes = 0, death_save_failures = 0, is_stable = false, is_dead = false WHERE id = $1`, char)
	clearUses(char, deathSaveTurnKey)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/start", camp), gm, map[string]interface{}{}); c != 200 {
		t.Fatalf("combat start: %d %v", c, j)
	}
	var hp, succ, fail int
	var stable bool
	db.QueryRow(`SELECT hp, death_save_successes, death_save_failures, COALESCE(is_stable,false) FROM characters WHERE id = $1`, char).Scan(&hp, &succ, &fail, &stable)
	if hp == 0 && succ+fail == 0 && !stable {
		t.Error("a dying character takes the first turn of the fight and rolls no Death Saving Throw")
	}
	if succ > 1 || fail > 2 || (succ == 1 && fail > 0) { // one roll: a success, a failure, or a natural 1's two failures
		t.Errorf("the first turn rolled more than one Death Saving Throw (%d successes, %d failures): one at the start of the turn", succ, fail)
	}
}

// TestNoOtherTurnStart: the turn-start hooks run only in advanceTurn (turn_advance_2024.go), for a turn change and for a fight's
// first turn (turnHow.first); combat start doesn't run any of them itself.
func TestNoOtherTurnStart(t *testing.T) {
	b, _ := os.ReadFile("combat_handlers.go")
	s := string(b)
	i := strings.Index(s, "func handleCombatStart(")
	if i < 0 {
		t.Fatal("handleCombatStart not found")
	}
	body := s[i:]
	if j := strings.Index(body[1:], "\nfunc "); j > 0 {
		body = body[:j+1]
	}
	for _, hook := range []string{"startTurnEffects(", "rollDeathSave(", "moreTurnHooks(", "survivorRegen(", "drainDeathTriggers("} {
		if strings.Contains(body, hook) {
			t.Errorf("handleCombatStart runs %s itself: the first turn's hooks are openFirstTurn's (turnStartHooks)", hook)
		}
	}
	if !strings.Contains(body, "openFirstTurn(") {
		t.Error("handleCombatStart doesn't open the first turn (openFirstTurn): the first creature gets no turn-start hooks")
	}
	add := s[strings.Index(s, "func handleCombatAdd("):]
	if j := strings.Index(add[1:], "\nfunc "); j > 0 {
		add = add[:j+1]
	}
	if !strings.Contains(add, "openFirstTurn(") {
		t.Error("handleCombatAdd doesn't open the first turn of a fight that had no one in it (openFirstTurn)")
	}
}
