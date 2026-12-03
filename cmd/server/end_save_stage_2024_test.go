package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPostgresSleepReachesUnconsciousOutOfAFight: time passing outside combat rolls a repeated save the way the turn order does
// (failEndSave): a failed save of a condition with a second stage (Sleep) turns it into the next condition. Before Dec 2 it only knew
// success, so a sleeper stayed Incapacitated and never became Unconscious.
func TestPostgresSleepReachesUnconsciousOutOfAFight(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "pg sleep stage")
	c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Sleeper %d", time.Now().UnixNano()%1e9)))
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	id := int(j["character_id"].(float64))
	lobby := lobbyOfChar(id)
	addCondition(lobby, id, condAdd{Condition: "incapacitated", Source: "Sleep", Rounds: 10, Magical: true,
		EndSave: &conditionSave{Ability: "wis", DC: 40, When: "end_of_turn", Then: "unconscious", ThenRounds: 10}})
	var recLobby int
	db.QueryRow(`SELECT lobby_id FROM condition_records WHERE target_id = $1 AND condition = 'incapacitated'`, id).Scan(&recLobby)
	out := repeatSavesOverTime(recLobby, 1, id)
	recs := loadConditionRecords(recLobby, id)
	var has []string
	for _, r := range recs {
		has = append(has, r.Condition)
	}
	if !hasCond(has, "unconscious") {
		t.Errorf("after a failed save out of a fight the sleeper has %v (%v), want Unconscious", has, out)
	}
}

// TestNoOtherEndSaveStage: a failed repeated save's second stage is failEndSave (condition_turns.go); nothing else turns a record
// into its Then condition.
func TestNoOtherEndSaveStage(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if strings.Contains(l, "Condition: svSpec.Then") || strings.Contains(l, "Condition: x.save.Then") {
				if f != "condition_turns.go" || !strings.Contains(string(b), "func failEndSave") {
					t.Errorf("%s:%d stages a repeated save by hand: failEndSave (condition_turns.go)", f, n+1)
				}
			}
		}
	}
}
