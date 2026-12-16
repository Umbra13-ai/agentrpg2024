package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresPowerWordKillEndsAPolymorph: a polymorphed creature that dies reverts to its true form, dead (the Polymorph ends),
// whatever kills it: slayMonster (monster_hp_2024.go) is the one death without damage. Before Dec 2 Power Word Kill (and the six
// other routes: Exhaustion 6, a Sphere, a Vorpal Sword, a monster's instant kill ...) set the beast form to 0 Hit Points and left the
// Polymorph running on the corpse.
func TestPostgresPowerWordKillEndsAPolymorph(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, mons := pgFightWith(t, "pwkpoly", 1)
	mon := mons[0]
	if _, err := changeFight(camp, func(f *fight) error {
		_, e := f.entry(mon)
		e["monster_key"], e["hp"], e["max_hp"], e["ac"] = "wolf", 11, 11, 12
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	addSpellEffect(camp, mon, chars[0], "Polymorph", "polymorph", fmt.Sprintf(`m|%d|{"key":"goblin-warrior","ac":15,"max_hp":10,"hp":10}`, camp), 600, "", 0)
	out := powerWordOn(camp, "power-word-kill", mon, 15)
	if _, ok := buffEffect(camp, mon, "polymorph"); ok {
		t.Errorf("the Polymorph still runs on the dead creature: %s", out)
	}
	if _, e := mustFight(t, camp).entry(mon); e["monster_key"] != "goblin-warrior" || asInt(e["hp"]) != 0 {
		t.Errorf("after Power Word Kill: %v at %v Hit Points, want goblin-warrior at 0", e["monster_key"], e["hp"])
	}
}

// TestNoOtherMonsterSlay: a monster killed without damage (set to 0 Hit Points) dies through slayMonster (monster_hp_2024.go).
func TestNoOtherMonsterSlay(t *testing.T) {
	re := regexp.MustCompile(`setMonsterHP\([^,]+,[^,]+,\s*0\s*\)`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "monster_hp_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) {
				t.Errorf("%s:%d sets a monster to 0 Hit Points: slayMonster (monster_hp_2024.go)", f, n+1)
			}
		}
	}
}
