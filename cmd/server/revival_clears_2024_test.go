package main

import "testing"

// SRD-GL-Dead-5 (PHB p.365: the same): a revived creature keeps the conditions, magical contagions and curses it died with unless the
// spell says otherwise. Raise Dead and Resurrection neutralize poisons; True Resurrection neutralizes any poison, cures all magical
// contagions and lifts curses; Revivify and Reincarnate clear none of them.
func TestPostgresRevivalClearsOnlyWhatItsTextSays(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "revclears", 2)
	caster, ally := chars[0], chars[1]
	has := func(cond string) bool {
		for _, r := range loadConditionRecords(camp, ally) {
			if r.Condition == cond {
				return true
			}
		}
		return false
	}
	count := func(q string, args ...interface{}) int {
		n := 0
		db.QueryRow(q, args...).Scan(&n)
		return n
	}
	for _, c := range []struct {
		key                      string
		poison, curse, contagion bool // still there after the revival
	}{
		{"revivify", true, true, true},
		{"reincarnate", true, true, true},
		{"raise-dead", false, true, true},
		{"resurrection", false, true, true},
		{"true-resurrection", false, false, false},
	} {
		spell, ok := srdSpellsMemory[c.key]
		if !ok {
			t.Fatalf("no spell %s", c.key)
		}
		pgExec(t, `UPDATE characters SET hp = max_hp, is_dead = false WHERE id = $1`, ally)
		removeConditionsWhere(camp, ally, func(conditionRecord) bool { return true })
		pgExec(t, `DELETE FROM curses WHERE target_id = $1`, ally)
		pgExec(t, `DELETE FROM contagions WHERE target_id = $1`, ally)
		if _, err := killCharacter(ally); err != nil {
			t.Fatal(err)
		}
		addCondition(camp, ally, condAdd{Condition: "poisoned", Source: "test", Force: true})
		pgExec(t, `INSERT INTO curses (lobby_id, target_id, description, source) VALUES ($1, $2, 'test curse', 'test')`, curseKey(camp, ally), ally)
		pgExec(t, `INSERT INTO contagions (lobby_id, target_id, contagion, onset) VALUES ($1, $2, 'sewer_plague', false)`, camp, ally)
		if !has("poisoned") {
			t.Fatalf("%s: the Poisoned condition wasn't set on the dead ally: the scenario cannot run", c.key)
		}
		line := reviveSpell(caster, camp, c.key, spell, []int{ally})
		var dead bool
		db.QueryRow(`SELECT COALESCE(is_dead,false) FROM characters WHERE id = $1`, ally).Scan(&dead)
		if dead {
			t.Fatalf("%s didn't revive the ally: %s", c.key, line)
		}
		if got := has("poisoned"); got != c.poison {
			t.Errorf("%s: Poisoned after the revival %v, want %v (%s)", c.key, got, c.poison, line)
		}
		if got := count(`SELECT COUNT(*) FROM curses WHERE target_id = $1`, ally) > 0; got != c.curse {
			t.Errorf("%s: cursed after the revival %v, want %v (%s)", c.key, got, c.curse, line)
		}
		if got := count(`SELECT COUNT(*) FROM contagions WHERE target_id = $1`, ally) > 0; got != c.contagion {
			t.Errorf("%s: contagion after the revival %v, want %v (%s)", c.key, got, c.contagion, line)
		}
	}
}
