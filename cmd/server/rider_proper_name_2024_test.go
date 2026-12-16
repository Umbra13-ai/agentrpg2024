package main

import (
	"fmt"
	"strings"
	"testing"
)

// The Steel report: a rider's duration that names its creature by a proper name ("until the start of Strongheart's next turn") ends at
// the start of that creature's turn, as "the <creature>'s" does; "its" and "the target's" stay the target's.
func TestRiderEndOfAProperName(t *testing.T) {
	for text, want := range map[string]riderEnd{
		"the target has the Blinded condition until the start of Test Valor's next turn": riderEndSourceTurnStart,
		"until the end of Test Valor's next turn":                                        riderEndSourceTurnEnd,
		"until the start of the test valor's next turn":                                  riderEndSourceTurnStart,
		"until the end of its next turn":                                                 riderEndTargetTurnEnd,
		"until the end of the target's next turn":                                        riderEndTargetTurnEnd,
	} {
		if got := readRiderEnd(text); got != want {
			t.Errorf("readRiderEnd(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestPostgresProperNameRiderLastsToItsTurn(t *testing.T) {
	testPostgres(t)
	gm, _, camp, hero, valor := earlyRulesFixture(t, "Test Valor", []srdMonsterEntry{
		{Name: "Gleaming Blade", Text: "Melee Attack Roll: +60, reach 5 ft. Hit: 5 (1d6) Slashing damage, and the target has the Blinded condition until the start of Test Valor's next turn."}})
	for try := 0; try < 20 && len(recordsOf(camp, hero, "blinded")) == 0; try++ {
		newMonsterTurn(camp) // each try is a turn of its own
		_, r := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The blade flashes.",
			"monster_action": map[string]interface{}{"monster": fmt.Sprintf("#%d", valor), "action": "Gleaming Blade", "target": fmt.Sprint(hero), "confirm_targeting": true}})
		if s := fmt.Sprint(r["monster_action_result"]); !strings.Contains(s, "HIT") && !strings.Contains(s, "MISS") {
			t.Fatalf("the attack: %s", s)
		}
	}
	recs := recordsOf(camp, hero, "blinded")
	if len(recs) == 0 || recs[0].Notes != notesUntilStartOfSourceTurn {
		t.Fatalf("Blinded until the start of Test Valor's next turn: %+v", recs)
	}
}
