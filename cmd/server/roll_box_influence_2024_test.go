package main

import "testing"

// The Influence line, rolled for each attitude, reads as a row per attitude (owner, Dec 6: the line was "not clear at all").
func TestRollBoxReadsInfluence(t *testing.T) {
	b := readRollBox("🗣️ Influence (Persuasion/CHA) (proficient): 7 if the creature is Indifferent, 8 if Friendly (Advantage), 11 if Hostile (Disadvantage) (d20s: d20(5); d20(2,6→6) [Advantage: a Friendly creature]; d20(9,14→9) [Disadvantage: a Hostile creature], + 0 CHA + 2 prof). If the creature is hesitant, the GM compares...")
	if b == nil || len(b.Rows) != 3 || b.Title != "Persuasion Check" {
		t.Fatalf("box %+v", b)
	}
	for i, want := range []string{"Roll 5 + 2 (prof) = 7", "Roll 6 + 2 (prof) = 8", "Roll 9 + 2 (prof) = 11"} {
		if b.Rows[i].Math != want {
			t.Errorf("row %d: %q, want %q", i, b.Rows[i].Math, want)
		}
	}
	one := readRollBox("🗣️ Influence (Persuasion/CHA) (proficient) on Bram, who is Friendly (the attitude the GM recorded for Bram; Friendly gives Advantage, Hostile Disadvantage): 14 (d20(9,12→12) [Advantage: a Friendly creature] + 0 CHA + 2 prof). If Bram is hesitant...")
	if one == nil || len(one.Rows) != 1 || one.Rows[0].Math != "Roll 12 + 2 (prof) = 14" || one.Rows[0].Who != "Bram is Friendly, with Advantage" {
		t.Fatalf("one %+v", one)
	}
}
