package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestPostgresGrazeEndsAPolymorph: a Graze that drops a polymorphed monster's beast form to 0 Hit Points ends the Polymorph (its
// Temporary Hit Points are gone, PHB 2024): the creature returns to its true form with the extra damage carried over, as from a hit.
// monsterDropSteps (monster_hp_2024.go) is the one sequence of what happens at 0 (the Polymorph's form, then Undead Fortitude). Before
// Dec 3 the Graze ran only the Zombie step itself (the saved hit ended the form later, so the outcome was already right).
func TestPostgresGrazeEndsAPolymorph(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "graze poly", 1)
	tok, hero, mon := toks[0], chars[0], mons[0]
	pgExec(t, `UPDATE characters SET class = 'fighter', subclass = NULL, level = 5, str = 18, dex = 10, weapon_masteries = '["greatsword"]' WHERE id = $1`, hero)
	pgArm(t, hero, `[{"name":"Greatsword","quantity":1}]`, "Greatsword", "")
	var seen []string // what each attack said, for a failure
	for try := 0; try < 10; try++ {
		if _, err := changeFight(camp, func(f *fight) error {
			_, e := f.entry(mon)
			e["monster_key"], e["hp"], e["max_hp"], e["ac"] = "wolf", 2, 11, 100 // every roll but a natural 20 misses
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		db.Exec(`DELETE FROM spell_effects WHERE lobby_id = $1 AND target_id = $2`, camp, mon)
		addSpellEffect(camp, mon, hero, "Polymorph", "polymorph", fmt.Sprintf(`m|%d|{"key":"goblin-warrior","ac":15,"max_hp":10,"hp":10}`, camp), 600, "", 0)
		pgExec(t, `UPDATE characters SET action_used = false, attacks_remaining = NULL WHERE id = $1`, hero)
		pgTurnTo(t, camp, hero)
		c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "target_id": mon, "description": "greatsword"})
		if c != 200 {
			t.Fatalf("attack: %d %v", c, j)
		}
		res := fmt.Sprint(j["result"])
		if !strings.Contains(res, "Graze") {
			seen = append(seen, res)
			continue // a natural 20 hit: try again for a miss
		}
		if _, ok := buffEffect(camp, mon, "polymorph"); ok {
			t.Errorf("the Graze dropped the beast form to 0 and the Polymorph still runs: %s", res)
		}
		if _, e := mustFight(t, camp).entry(mon); e["monster_key"] != "goblin-warrior" || asInt(e["hp"]) <= 0 {
			t.Errorf("after the Graze: %v at %v Hit Points, want its true form (goblin-warrior) alive: %s", e["monster_key"], e["hp"], res)
		}
		return
	}
	t.Fatalf("no Graze in ten attacks against AC 100: %q", seen)
}

// TestNoOtherMonsterDropSteps: what happens when a monster drops to 0 Hit Points (a Polymorph's form, Undead Fortitude) runs through
// monsterDropSteps only.
func TestNoOtherMonsterDropSteps(t *testing.T) {
	files, _ := os.ReadDir(".")
	for _, f := range files {
		n := f.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(n)
		s := string(b)
		for _, call := range []string{"polymorphDrop(lobby", "monsterDropRescue(lobby"} {
			want := 0
			if n == "monster_hp_2024.go" {
				want = 1
			}
			if got := strings.Count(s, call) - strings.Count(s, "func "+call); got != want {
				t.Errorf("%s calls %s %d times, want %d: monsterDropSteps (monster_hp_2024.go) runs the drop steps", n, call, got, want)
			}
		}
	}
}
