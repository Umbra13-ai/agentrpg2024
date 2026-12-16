package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresSummonedMonsterUsesItsInitiative: every monster that joins a fight rolls Initiative with its stat block's Initiative
// modifier (monsterInitiativeMod). The Tarrasque's is +18 with a Dexterity of 11; before Dec 2 a monster summoned into the fight
// (addMonstersToFight) and a familiar with its own turn used the Dexterity modifier.
func TestPostgresSummonedMonsterUsesItsInitiative(t *testing.T) {
	testPostgres(t)
	_, _, camp, _, _ := pgFightWith(t, "summoninit", 1)
	if mod, _, ok := monsterInitiativeMod("tarrasque"); !ok || mod != 18 {
		t.Fatalf("the Tarrasque's Initiative modifier: %d %v", mod, ok)
	}
	for i := 0; i < 3; i++ {
		ids := addMonstersToFight(camp, "tarrasque", "Tarrasque", 1, 0, nil)
		if len(ids) != 1 {
			t.Fatalf("summon: %v", ids)
		}
		_, e := mustFight(t, camp).entry(ids[0])
		if in := asInt(e["initiative"]); in < 19 || in > 38 {
			t.Errorf("a summoned Tarrasque's Initiative %d, want d20 + 18", in)
		}
	}
}

// TestNoOtherMonsterInitiative: a monster's Initiative roll uses monsterInitiativeMod (the stat block's modifier); nothing rolls a
// d20 plus a Dexterity modifier by hand for a monster or a companion. Characters roll through initiativeBonus.
func TestNoOtherMonsterInitiative(t *testing.T) {
	re := regexp.MustCompile(`RollDie\(20\)\s*\+\s*game\.Modifier\(|RollInitiative\(game\.Modifier\(`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) {
				t.Errorf("%s:%d rolls Initiative with a Dexterity modifier by hand: monsterInitiativeMod (monster_initiative_2024.go)", f, n+1)
			}
		}
	}
}
