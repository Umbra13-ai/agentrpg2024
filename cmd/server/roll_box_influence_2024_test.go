package main

import "testing"

// An Influence rolled with the attitude the GM recorded reads as one row. One stored before Dec 13, rolled for every attitude before the
// GM ruled one, has no box: the GM never chose its total (owner, Dec 13: the story shows only the dice that matter, once the GM rules).
func TestRollBoxReadsInfluence(t *testing.T) {
	if b := readRollBox("🗣️ Influence (Persuasion/CHA) (proficient): 7 if the creature is Indifferent, 8 if Friendly (Advantage), 11 if Hostile (Disadvantage) (d20s: d20(5); d20(2,6→6) [Advantage: a Friendly creature]; d20(9,14→9) [Disadvantage: a Hostile creature], + 0 CHA + 2 prof). If the creature is hesitant, the GM compares..."); b != nil {
		t.Fatalf("a stored three-way Influence has no box: %+v", b)
	}
	one := readRollBox("🗣️ Influence (Persuasion/CHA) (proficient) on Bram, who is Friendly (the attitude the GM recorded for Bram; Friendly gives Advantage, Hostile Disadvantage): 14 (d20(9,12→12) [Advantage: a Friendly creature] + 0 CHA + 2 prof). If Bram is hesitant...")
	if one == nil || len(one.Rows) != 1 || one.Rows[0].Math != "Roll 12 + 2 (prof) = 14" || one.Rows[0].Who != "Bram is Friendly, with Advantage" {
		t.Fatalf("one %+v", one)
	}
}
