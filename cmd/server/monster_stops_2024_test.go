package main

import (
	"fmt"
	"testing"
)

// R5: a monster action stopped before anything was rolled is a refusal on every route: narrate answers 409 and posts nothing (the attack
// of an Incapacitated monster, a Recharge attack that can't be made keeps its Recharge), and a Legendary Action that makes an attack with no
// target spends no Legendary use.
func TestPostgresMonsterStopsBeforeTheRollAreRefusals(t *testing.T) {
	f := reviewConcentrationSetup(t, func(m *srdMonster2024) {
		m.Actions = append(m.Actions,
			srdMonsterEntry{Name: "Rend", Text: "Melee Attack Roll: +60, reach 10 ft. Hit: 20 (3d8 + 7) Slashing damage."},
			srdMonsterEntry{Name: "Rock (Recharge 6)", Text: "Ranged Attack Roll: +60, range 30/90 ft. Hit: 20 (3d8 + 7) Bludgeoning damage."})
		m.Legendary = append(m.Legendary, srdMonsterEntry{Name: "Pounce", Text: "The caster makes one Rend attack."})
	})
	records := func() int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1`, f.camp).Scan(&n)
		return n
	}
	narrate := func(action string) (int, map[string]interface{}) {
		return pgCall(t, "POST", "/api/gm/narrate", f.gm, map[string]interface{}{"campaign_id": f.camp, "narration": "The caster strikes.",
			"monster_action": map[string]interface{}{"monster": fmt.Sprintf("#%d", f.caster), "action": action, "target": fmt.Sprint(f.char)}})
	}

	// a Legendary Action that makes an attack, sent with no target: refused, no Legendary use spent
	state := loadMonsterState(f.camp, f.caster)
	state.LAUsed, state.LAWindow = 0, ""
	saveMonsterState(f.camp, f.caster, state)
	setLastTurnEnded(f.camp, "1:2", f.char)
	if c, j := pgCall(t, "POST", "/api/gm/legendary-action", f.gm, map[string]interface{}{"campaign_id": f.camp, "combatant_id": f.caster, "action": "Pounce"}); c == 200 {
		t.Errorf("a Legendary attack with no target was answered as done: %v", j)
	}
	if s := loadMonsterState(f.camp, f.caster); s.LAUsed != 0 {
		t.Errorf("a Legendary attack with no target spent %d use(s)", s.LAUsed)
	}

	// an Incapacitated monster's attack and its Recharge attack: refused, nothing posted, the Recharge kept
	applyCondition(f.camp, f.caster, "stunned", "test", 10, "", 0)
	before := records()
	for _, action := range []string{"Rend", "Rock"} {
		c, j := narrate(action)
		if c != 409 || j["narration_recorded"] != false {
			t.Errorf("%s by a Stunned monster: %d %v", action, c, j)
		}
	}
	if n := records(); n != before {
		t.Errorf("refused monster actions posted %d record(s)", n-before)
	}
	if s := loadMonsterState(f.camp, f.caster); len(s.RechargeSpent) != 0 {
		t.Errorf("a refused Recharge attack spent its Recharge: %v", s.RechargeSpent)
	}
}
