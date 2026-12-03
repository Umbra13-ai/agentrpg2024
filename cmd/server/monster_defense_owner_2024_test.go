package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresPetrifiedResistsEveryDamageRoute: a Petrified creature has Resistance to all damage (SRD 5.2.1 Petrified) on every
// route that damages a monster (monsterDefendedDamage, monster_hp_2024.go). Before Dec 2 the extra damage a weapon hit carries
// (a magic weapon's rider, Divine Strike: adjustMonsterExtra) and the riders of a lasting effect (adjustRiders) dealt it in full.
func TestPostgresPetrifiedResistsEveryDamageRoute(t *testing.T) {
	testPostgres(t)
	_, _, camp, _, mons := pgFightWith(t, "petrifiedroutes", 1)
	mon := mons[0]
	at := monsterAt{camp, mon, "goblin-warrior"}
	if r := addCondition(camp, mon, condAdd{Condition: "petrified", Source: "test"}); r.Err != nil {
		t.Fatalf("petrified: %+v", r)
	}
	if d, how := adjustMonsterExtra(at, "fire", 10); d != 5 || how != "resistant" {
		t.Errorf("a weapon hit's extra fire damage on a Petrified monster: %d %q, want 5 resistant", d, how)
	}
	if total, _, _ := adjustRiders(at, map[string]int{"fire": 10}); total != 5 {
		t.Errorf("a rider's fire damage on a Petrified monster: %d, want 5", total)
	}
}

// TestPostgresKnockedOutMephitDoesNotExplode: "When an attacker reduces a creature to 0 Hit Points with a melee attack, the attacker
// can instead reduce the creature to 1 Hit Point" (SRD 5.2.1 Knocking Out a Creature). The creature never reaches 0, so a trait that
// acts when it dies (the Magma Mephit's Death Burst) doesn't. Before Dec 2 the hit was saved at 0 Hit Points (recording the death
// trigger) and then set to 1.
func TestPostgresKnockedOutMephitDoesNotExplode(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "knockmephit", 1)
	tok, rogue, mon := toks[0], chars[0], mons[0]
	if _, err := changeFight(camp, func(f *fight) error {
		_, e := f.entry(mon)
		e["monster_key"], e["name"], e["hp"], e["max_hp"], e["ac"] = "magma-mephit", "Magma Mephit", 1, 18, 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	pgArm(t, rogue, `[{"name":"Dagger","quantity":1}]`, "Dagger", "")
	hit, res := false, ""
	for try := 0; try < 10 && !hit; try++ {
		pgTurnTo(t, camp, rogue)
		pgExec(t, `UPDATE characters SET action_used = false, attacks_remaining = NULL WHERE id = $1`, rogue)
		c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "target_id": mon, "description": "knock it out with my dagger"})
		if c != 200 {
			t.Fatalf("attack: %d %v", c, j)
		}
		res = fmt.Sprint(j)
		hit = strings.Contains(fmt.Sprint(j["result"]), "knocked out")
	}
	if !hit {
		t.Skip("ten misses in a row")
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM pending_death_triggers WHERE lobby_id = $1 AND monster_id = $2`, camp, mon).Scan(&n)
	if n != 0 || strings.Contains(res, "Death Burst") {
		t.Errorf("a knocked-out Magma Mephit recorded %d death triggers: %s", n, res)
	}
	if _, e := mustFight(t, camp).entry(mon); asInt(e["hp"]) != 1 {
		t.Errorf("the knocked-out Mephit has %v Hit Points, want 1", e["hp"])
	}
}

func mustFight(t *testing.T, camp int) *fight {
	t.Helper()
	f, err := readFight(db, camp)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestNoOtherMonsterDefenseRule: how much of a damage a monster takes (its resistances, immunities and vulnerabilities, Petrified,
// fire underwater) is decided only by monsterDefendedDamage (monster_hp_2024.go). The classification probe of a stat block
// (monster_mechanics_2024.go) and a character's underwater fire (hit_points_2024.go) are the other callers.
func TestNoOtherMonsterDefenseRule(t *testing.T) {
	allowed := map[string]bool{"monster_hp_2024.go": true, "small_groups_2024.go": true}
	callers := map[string]map[string]bool{
		"adjustMonsterDamage": {"monster_mechanics_2024.go": true},
		"petrifiedDamage":     {},
		"underwaterFire":      {"hit_points_2024.go": true},
	}
	files, _ := filepath.Glob("*.go")
	for fn, ok := range callers {
		re := regexp.MustCompile(`\b` + fn + `\(`)
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") || allowed[f] || ok[f] {
				continue
			}
			b, _ := os.ReadFile(f)
			for n, l := range strings.Split(string(b), "\n") {
				if re.MatchString(l) && !strings.Contains(l, "func "+fn) && !strings.HasPrefix(strings.TrimSpace(l), "//") {
					t.Errorf("%s:%d calls %s: ask monsterDefendedDamage (monster_hp_2024.go)", f, n+1, fn)
				}
			}
		}
	}
}
