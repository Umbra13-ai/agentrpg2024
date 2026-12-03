package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresPounceNeedsACreatureThatCanMove: Instinctive Pounce (Barbarian 7) adds half the Speed as part of entering the Rage, through
// the Speed owner's grantMovement: a Restrained Barbarian (Speed 0) gets none (a behaviour lock for the move onto the owner; the old code also
// gave 0, because the Speed it halved was already the effective one).
func TestPostgresPounceNeedsACreatureThatCanMove(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "pounce", 1)
	tok, char := toks[0], chars[0]
	pgExec(t, `UPDATE characters SET class = 'barbarian', subclass = NULL, level = 7, bonus_action_used = false, class_resources_used = '{}'::jsonb WHERE id = $1`, char)
	pgTurnTo(t, camp, char)
	if r := addCondition(camp, char, condAdd{Condition: "restrained", Source: "test"}); r.Err != nil || !r.Added {
		t.Fatalf("Restrained: %+v", r)
	}
	pgExec(t, `UPDATE characters SET movement_remaining = 0 WHERE id = $1`, char)
	c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "rage"})
	if res := j["result"]; c != 200 || !strings.Contains(fmt.Sprint(res), "Instinctive Pounce: 0 feet") {
		t.Errorf("a Restrained Barbarian's Rage: %d %v", c, res)
	}
}

// TestNoOtherMovementWriter: this turn's movement is added, spent and stopped only by the Speed owner (speed_owner_2024.go: grantMovement,
// spendMovement, stopMovement, settleMovement, setMovementBudget). The other writes set the whole budget in a statement of their own and are
// frozen per file: the Dash spends (with the action), the battle map's move (its transaction), mounting, the Long Rest, the turn reset.
func TestNoOtherMovementWriter(t *testing.T) {
	allowed := map[string]int{"actions.go": 1, "resources_2024.go": 1, "battle_map.go": 1, "character_gear.go": 2, "combat_handlers.go": 1, "weapon_mastery_effects.go": 1}
	re := regexp.MustCompile(`movement_remaining\s*=`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "speed_owner_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		if n := len(re.FindAllString(string(b), -1)); n > allowed[f] {
			t.Errorf("%s writes movement_remaining %d times (allowed %d): use grantMovement, spendMovement or stopMovement", f, n, allowed[f])
		}
	}
}
