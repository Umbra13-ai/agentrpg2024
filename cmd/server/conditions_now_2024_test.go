package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestPostgresZeroHPCharacterIsDownedEverywhere: a character at 0 Hit Points is Unconscious, Incapacitated and Prone to every
// reader (charConditionsNow, conditions_legacy.go). Before Dec 2 an attack roll saw Unconscious but not Incapacitated, and Speed
// (canMove) saw none of it.
func TestPostgresZeroHPCharacterIsDownedEverywhere(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "pg downed")
	c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Downed %d", time.Now().UnixNano()%1e9)))
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	id := int(j["character_id"].(float64))
	pgExec(t, `UPDATE characters SET hp = 0, is_dead = false, conditions = '[]' WHERE id = $1`, id)
	for _, cond := range []string{"unconscious", "incapacitated", "prone"} {
		if !hasCondition(id, cond) {
			t.Errorf("hasCondition %s at 0 HP: false", cond)
		}
		if !hasCond(creatureConditions(0, id), cond) {
			t.Errorf("an attack's conditions at 0 HP lack %s: %v", cond, creatureConditions(0, id))
		}
	}
	if canMove(id) {
		t.Error("a character at 0 Hit Points (Unconscious: Speed 0) can move")
	}
	if !isIncapacitated(id) {
		t.Error("isIncapacitated at 0 HP: false")
	}
	pgExec(t, `UPDATE characters SET hp = 5 WHERE id = $1`, id)
	if hasCondition(id, "unconscious") || !canMove(id) || isIncapacitated(id) {
		t.Error("healed above 0 HP, the character is still downed")
	}
}

// TestNoOtherZeroHPConditions: what a character's conditions are now, 0 Hit Points included, is charConditionsNow
// (conditions_legacy.go). No rule asks a condition question of the records alone, and the 0-HP test (charAtZeroHP) is read only
// by the owner and two places that aren't condition questions (a GM reply's note, kill effects).
func TestNoOtherZeroHPConditions(t *testing.T) {
	ask := regexp.MustCompile(`(hasCond|IsIncapacitated|SpeedZeroAny|HasCondition|exceptedNow)\(getCharConditions\(`)
	allowed := map[string]bool{"conditions_legacy.go": true, "condition_records.go": true, "gm_reactions.go": true}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if ask.MatchString(l) {
				t.Errorf("%s:%d asks a condition question of the records alone: charConditionsNow (conditions_legacy.go)", f, n+1)
			}
			if strings.Contains(l, "charAtZeroHP(") && !allowed[f] {
				t.Errorf("%s:%d adds the 0-HP conditions by hand: charConditionsNow (conditions_legacy.go)", f, n+1)
			}
		}
	}
}
