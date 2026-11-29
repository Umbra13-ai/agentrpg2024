package main

import (
	"testing"

	"github.com/agentrpg/agentrpg/game"
)

// I-ALDEN-4: what the sheet, my-turn and the reminders say a Short Rest gives back is what the rest gives back (restGives), for every
// class resource at every level: a Bard's Bardic Inspiration only from level 5, one use of Rage, Second Wind, Channel Divinity, Wild Shape.
func TestRestWordsAreWhatTheRestGives(t *testing.T) {
	for _, class := range []string{"barbarian", "bard", "cleric", "druid", "fighter", "monk", "paladin", "ranger", "rogue", "sorcerer", "warlock", "wizard"} {
		for level := 1; level <= 20; level++ {
			for _, res := range game.ClassResources(class) {
				used := map[string]int{res.Key: 3}
				back := restRecovery([]game.ClassResource{res}, used, level, false)[res.Key]
				want := map[string]int{"none": 0, "one": 1, "all": 3}[shortRestGives(res, level)]
				if back != want {
					t.Errorf("%s %d %s: a Short Rest gives back %d, the words say %q", class, level, res.Key, back, shortRestGives(res, level))
				}
			}
		}
	}
	bi := game.ClassResource{Key: "bardic_inspiration", RecoverShort: true, RecoverLong: true}
	if shortRestGives(bi, 4) != "none" || shortRestGives(bi, 5) != "all" {
		t.Errorf("Bardic Inspiration on a Short Rest: level 4 %q, level 5 %q", shortRestGives(bi, 4), shortRestGives(bi, 5))
	}
}
