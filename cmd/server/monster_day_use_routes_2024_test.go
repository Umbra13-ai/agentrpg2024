package main

import (
	"fmt"
	"testing"
	"time"
)

// R22: a limited-use attack's day use is settled by what the request made, the same on every target route: an attack made against a
// companion, a monster or a character counts (it may miss); a stop before any roll gives the use back. D17: the ledger fails closed: a
// reservation whose row can't be read (a lock held past the lock timeout) is refused, never granted.
func TestPostgresLimitedAttackCountsOnEveryTargetRoute(t *testing.T) {
	f := reviewConcentrationSetup(t, func(m *srdMonster2024) {
		m.Actions = append(m.Actions, srdMonsterEntry{Name: "Venom Spit (1/Day)", Text: "Ranged Attack Roll: +60, range 30/120 ft. Hit: 7 (2d6) Poison damage."})
	})
	key, _ := monsterDayUse(srdMonsterEntry{Name: "Venom Spit (1/Day)", Text: "Ranged Attack Roll: +60, range 30/120 ft. Hit: 7 (2d6) Poison damage."}, "")
	spit := func(target string) (int, map[string]interface{}) {
		newMonsterTurn(f.camp) // each monster action here stands for a turn of its own
		return pgCall(t, "POST", "/api/gm/narrate", f.gm, map[string]interface{}{"campaign_id": f.camp, "narration": "It spits.",
			"monster_action": map[string]interface{}{"monster": fmt.Sprintf("#%d", f.caster), "action": "Venom Spit", "target": target}})
	}
	reset := func() { pgExec(t, `DELETE FROM monster_day_uses WHERE campaign_id = $1`, f.camp) }
	pets := campaignCompanions(f.camp)
	if len(pets) == 0 {
		t.Fatal("the fixture has no companion")
	}
	opponent := monsterIDsByKeyOrName(f.camp, "Opponent")[0]
	for what, target := range map[string]string{"a companion": fmt.Sprint(pets[0].CombatID), "a monster": fmt.Sprint(opponent), "a character": fmt.Sprint(f.char)} {
		reset()
		if c, j := spit(target); c != 200 {
			t.Errorf("the 1/Day attack at %s: %d %v", what, c, j)
		}
		if n := loadDayUses(f.camp, f.caster)[key]; n != 1 {
			t.Errorf("the 1/Day attack made at %s counted %d uses, want 1", what, n)
		}
	}
	// a stop before any roll (the monster is Stunned) gives the use back
	reset()
	applyCondition(f.camp, f.caster, "stunned", "test", 10, "", 0)
	if c, _ := spit(fmt.Sprint(f.char)); c != 409 {
		t.Errorf("a Stunned monster's 1/Day attack: %d", c)
	}
	if n := loadDayUses(f.camp, f.caster)[key]; n != 0 {
		t.Errorf("a refused 1/Day attack kept %d use(s)", n)
	}

	// D17: the row held by another transaction past the lock timeout: refused, with the error
	reset()
	if ok, err := reserveDayUse(f.camp, f.caster, "test:locked", 3); !ok || err != nil {
		t.Fatalf("the first reservation: %v %v", ok, err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	tx.Exec(`SET LOCAL lock_timeout = 0`)
	tx.QueryRow(`SELECT 1 FROM monster_day_uses WHERE campaign_id = $1 FOR UPDATE`, f.camp).Scan(new(int))
	done := make(chan error, 1)
	go func() {
		ok, err := reserveDayUse(f.camp, f.caster, "test:locked", 3)
		if ok {
			err = fmt.Errorf("granted")
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || err.Error() == "granted" {
			t.Errorf("a reservation behind a held lock: %v (want a refusal with the database error)", err)
		}
	case <-time.After(30 * time.Second):
		t.Error("the reservation never returned")
	}
}
