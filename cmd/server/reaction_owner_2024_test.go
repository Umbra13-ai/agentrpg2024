package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPostgresStunnedCharacterTakesNoReaction: a Stunned character can't take a Reaction on any route; the GM's opportunity attack for it
// is refused (it checked only whether the Reaction was spent or taken away by an effect). The Reaction is spent once: a second spend fails.
func TestPostgresStunnedCharacterTakesNoReaction(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "stunreact", 2)
	char, other := chars[0], chars[1] // the GM route's target is a character (the one provoking)
	pgExec(t, `UPDATE characters SET reaction_used = false WHERE id = $1`, char)
	if r := addCondition(camp, char, condAdd{Condition: "stunned", Source: "test"}); r.Err != nil || !r.Added {
		t.Fatalf("Stunned: %+v", r)
	}
	c, j := pgCall(t, "POST", "/api/gm/opportunity-attack", gm, map[string]interface{}{"campaign_id": camp, "attacker_id": char, "target_id": other})
	if c != 400 || j["error"] != "no_reaction" {
		t.Errorf("a Stunned character's opportunity attack: %d %v", c, j)
	}
	if spendReaction(char) {
		t.Error("a Stunned character's Reaction was spent")
	}
	removeConditionsWhere(camp, char, func(r conditionRecord) bool { return r.Condition == "stunned" })
	if !spendReaction(char) || spendReaction(char) {
		t.Error("the Reaction is spent exactly once")
	}
}

// TestNoOtherReactionSpend: a character's Reaction is spent only by spendReaction (reaction_owner_2024.go), which asks reactionBlocked and
// writes in one guarded statement. Slow's "can't take Reactions" mark (spell_effects_2024.go) is the one other write.
func TestNoOtherReactionSpend(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "reaction_owner_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		n := strings.Count(string(b), "reaction_used = true")
		allowed := 0
		if f == "spell_effects_2024.go" {
			allowed = 1 // Slow
		}
		if f == "monster_reaction_2024.go" {
			allowed = 1 // the monster's own table (combat_monster_state)
		}
		if n > allowed {
			t.Errorf("%s writes reaction_used = true %d times: spend a character's Reaction with spendReaction", f, n)
		}
	}
}
