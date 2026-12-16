package main

import (
	"strings"
	"testing"
)

// The Server Roll box (roll_box_2024.go) over lines the server wrote (the first ones are from the live campaign's Chronicle).
func TestRollBoxReadsTheServersLines(t *testing.T) {
	cases := []struct {
		line, title string
		rows        []string // "who|math|result" per row
		result      string
	}{
		{"Search (Survival/WIS) (proficient): 13 (d20(11) + 0 WIS + 2 prof). No DC was applied: the GM sets it (SRD 5.2.1: Easy 10, Medium 15, Hard 20) and says what the total finds",
			"Survival Check", []string{"|Roll 11 + 2 (prof) = 13|"}, ""},
		{"Search (Insight/WIS) (proficient): 15 (d20: 10 + 3 WIS + 2 prof)", "Insight Check", []string{"|Roll 10 + 3 (WIS) + 2 (prof) = 15|"}, ""},
		{"Search (Perception/WIS) (proficient): 17 (d20(15,4→15) [Advantage: travel pace] + 0 WIS + 2 prof)", "Perception Check", []string{"|Roll 15 + 2 (prof) = 17|"}, ""},
		{"Search (Medicine/WIS) (Jack of All Trades): 5 (d20: 4 + 0 WIS + 1 prof)", "Medicine Check", []string{"|Roll 4 + 1 (prof) = 5|"}, ""},
		{"🔍 Search (Sleight of Hand/DEX) (proficient): 14 (d20(7) [Guidance +2] + 3 DEX + 2 prof + 2 Guidance). No DC was applied", "Sleight of Hand Check",
			[]string{"|Roll 7 + 3 (DEX) + 2 (prof) + 2 (Guidance) = 14|"}, ""},
		{"Perception check: d20(12)+2 = 14 → SUCCESS", "Perception Check", []string{"|Roll 12 + 2 = 14|Success"}, ""},
		{"Nature check (proficient): d20(9)+5 = 14 vs DC 15 → FAILURE", "Nature Check", []string{"|Roll 9 + 5 = 14|DC 15: Failure"}, ""},
		{"Dexterity saving throw: d20(9)+3 = 12 vs DC 15 → FAILURE", "Dexterity Saving Throw", []string{"|Roll 9 + 3 = 12|DC 15: Failure"}, ""},
		{"Dexterity saving throw with Advantage (Danger Sense): d20(9,14→14)+3 [Bless +2] = 19 vs DC 15 → SUCCESS", "Dexterity Saving Throw",
			[]string{"|Roll 14 + 3 + 2 (Bless) = 19|DC 15: Success"}, ""},
		{"Attack with Greatsword: 12 to hit (d20 7 + 5). MISS. Graze: Langdedrosa Cyanwrath still takes 3 slashing damage", "Greatsword Attack",
			[]string{"|Roll 7 + 5 = 12|Miss. Graze: Langdedrosa Cyanwrath still takes 3 slashing damage"}, ""},
		{"Attack with Longsword: 17 to hit (d20s 12 and 7: 12 + 5) with Advantage (Help). HIT", "Longsword Attack", []string{"|Roll 12 + 5 = 17|Hit"}, ""},
		{"Attack with Longbow: 12 to hit (d20 1 + 11) (Archery +2). MISS (a natural 1)", "Longbow Attack", []string{"|Roll 1 + 11 = 12|Miss (a natural 1)"}, ""},
		{"Attack with Greataxe: 24 to hit (d20 15 + 9). RECKLESS! HIT! Affliction Devil QA takes 13 slashing damage [Savage Attacker: se…", "Greataxe Attack",
			[]string{"|Roll 15 + 9 = 24|Hit. Affliction Devil QA takes 13 slashing damage"}, ""},
		{"Attack with Shortsword: 15 to hit (d20 10 + 5). HIT! Kettlesteam takes 8 piercing damage. Kettlesteam looks wounded. Vex: you have Advantage on your next attack roll", "Shortsword Attack",
			[]string{"|Roll 10 + 5 = 15|Hit. Kettlesteam takes 8 piercing damage. Kettlesteam looks wounded"}, ""},
		{"Cast Spiritual Weapon! Spiritual Weapon: A spectral force. Spiritual Weapon: melee spell attack: 15 to hit (d20 4 + 11). HIT! Spell Target", "Spiritual Weapon Attack",
			[]string{"|Roll 4 + 11 = 15|Hit"}, ""},
		{"Aria fails the Dexterity saving throw (12 vs DC 15; d20 9 + 3) with Disadvantage (Restrained). Bram succeeds on the Dexterity saving throw (16 vs DC 15; d20 14 + 2)",
			"Dexterity Saving Throw", []string{"Aria|Roll 9 + 3 = 12|DC 15: Failure", "Bram|Roll 14 + 2 = 16|DC 15: Success"}, ""},
		{"Contested athletics vs acrobatics: Brannick Vell (d20(14) +5 = 19) vs Goblin 1 (d20(9) +2 = 11) → initiator wins by 8", "Contest",
			[]string{"Brannick Vell, Athletics|Roll 14 + 5 = 19|", "Goblin 1, Acrobatics|Roll 9 + 2 = 11|"}, "Brannick Vell wins"},
		{"Contested athletics vs athletics: A (d20(10) +3 = 13) vs B (d20(11) +2 = 13) → defender wins by 0", "Contest",
			[]string{"A, Athletics|Roll 10 + 3 = 13|", "B, Athletics|Roll 11 + 2 = 13|"}, "A tie: nothing changes"},
		{"Contested athletics vs athletics: A (d20(10) +3 = 13) vs B (d20(11) +2 = 13) → tie: the situation stays as it was", "Contest",
			[]string{"A, Athletics|Roll 10 + 3 = 13|", "B, Athletics|Roll 11 + 2 = 13|"}, "A tie: nothing changes"},
	}
	for _, c := range cases {
		b := readRollBox(c.line)
		if b == nil {
			t.Errorf("no box for %q", c.line)
			continue
		}
		if b.Title != c.title || b.Result != c.result || len(b.Rows) != len(c.rows) {
			t.Errorf("%q: title %q result %q rows %d", c.line, b.Title, b.Result, len(b.Rows))
			continue
		}
		for i, r := range b.Rows {
			if got := r.Who + "|" + r.Math + "|" + r.Result; got != c.rows[i] {
				t.Errorf("%q row %d: %q, want %q", c.line, i, got, c.rows[i])
			}
			if len(r.Dice) == 0 {
				t.Errorf("%q row %d: no dice", c.line, i)
			}
		}
	}
}

// A line the box can't read for certain keeps the old roll line: never a guessed number.
func TestRollBoxFallsBackRatherThanGuess(t *testing.T) {
	for _, line := range []string{
		"Attack with Greatsword: 14 to hit [Bless +1] [Mastery Graze: if this attack misses, the target takes 3 slashing damage (your ability modifier)]. HIT! Kobold 2 takes 12 slashing damage",
		"Influence (Persuasion/CHA) (expertise): 12 if the creature is Indifferent, 12 if Friendly (Advantage), 9 if Hostile (Disadvantage) (d20s: 5 and 2, + 3 CHA + 4 prof)",
		"Search (Insight/WIS) (proficient): 16 (d20: 10 + 3 WIS + 2 prof)", // doesn't add up (an unshown penalty): no box
		"Second Wind! Rolled 1d10 (10) + 2 (level) = 12 healing. HP: 9 → 21 (1 use(s) left)",
		"Cast Fire Bolt! You hurl a mote of fire at a creature",
		"Perception check: d20(12)+2 = 14 → SUCCESS. Then a Stealth check: d20(3)+1 = 4", // a second d20 the box didn't read
	} {
		if b := readRollBox(line); b != nil {
			t.Errorf("box for %q: %+v", line, b)
		}
	}
	if b := readRollBox(`Search (Survival/WIS) (proficient): 13 (d20(11) + 0 WIS + 2 prof)`).escaped(); b == nil || !strings.HasPrefix(b.Rows[0].Dice[0].Src, "/assets/d20-11") {
		t.Errorf("the die's face: %+v", b)
	}
}
