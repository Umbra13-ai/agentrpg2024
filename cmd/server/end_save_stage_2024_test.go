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

// TestPostgresRepeatingStageRollsTheRestOfThePass: when a failed save moves a condition to a stage that keeps the save (then_repeats,
// Paralyzing Breath), the rest of the rounds of that time passing roll the new stage's save too. Before Dec 3 they waited for the next
// time that passed. Here the first stage is Paralyzed (a Dexterity save it fails automatically) and the second Restrained, whose DC 1
// Dexterity save then succeeds.
func TestPostgresRepeatingStageRollsTheRestOfThePass(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "pg repeating stage")
	c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Breathed %d", time.Now().UnixNano()%1e9)))
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	id := int(j["character_id"].(float64))
	lobby := lobbyOfChar(id)
	addCondition(lobby, id, condAdd{Condition: "paralyzed", Source: "Test Breath", Rounds: 10, Magical: true,
		EndSave: &conditionSave{Ability: "dex", DC: 1, When: "end_of_turn", Then: "restrained", ThenRounds: 10, ThenRepeats: true}})
	var recLobby int
	db.QueryRow(`SELECT lobby_id FROM condition_records WHERE target_id = $1 AND condition = 'paralyzed'`, id).Scan(&recLobby)
	out := repeatSavesOverTime(recLobby, 3, id)
	var has []string
	for _, r := range loadConditionRecords(recLobby, id) {
		has = append(has, r.Condition)
	}
	if hasCond(has, "paralyzed") {
		t.Fatalf("control: the Paralyzed stage passed its automatic failure: %v", out)
	}
	if hasCond(has, "restrained") {
		t.Errorf("3 rounds passed, the Restrained stage's DC 1 save wasn't rolled in the rounds after the change: %v", out)
	}
}
