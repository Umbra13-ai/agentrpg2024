package main

import (
	"strings"
	"testing"
)

// rollShown writes a line's roll parts as the test reads them: "Attack 12+" (a face, + the one that counted), "Save 9- 16+" (Advantage),
// "Check d20" (the plain die), "Cast" (no die); parts separated by " | ".
func rollShown(parts []rollPart) string {
	var out []string
	for _, p := range parts {
		s := p.Label
		for _, d := range p.Dice {
			face := strings.TrimSuffix(strings.TrimPrefix(d.Src, "/assets/d20-"), ".webp")
			if d.Src == "/assets/d20.webp" {
				s += " d20"
				continue
			}
			if d.Kept {
				s += " " + face + "+"
			} else {
				s += " " + face + "-"
			}
		}
		out = append(out, s)
	}
	return strings.Join(out, " | ")
}

// TestRollParts: every form the server writes a d20 in, each roll named by its own words (Attack, Save, Check), both dice for Advantage
// or Disadvantage in the order rolled, a label and die for each d20 a line rolled, the plain die for one it can't read, no die for a line
// that rolled none (Cast for a spell, else Roll).
func TestRollParts(t *testing.T) {
	for _, c := range []struct{ kind, line, want string }{
		{"attack", "Attack with Longsword: 17 to hit (d20 12 + 5). HIT", "Attack 12+"},
		{"attack", "Attack with Longsword: 22 to hit (d20s 17 and 4: 17 + 5) with Advantage (Help)", "Attack 17+ 4-"},
		{"attack", "Attack: 12 to hit (d20s 3 and 15 with Disadvantage (Poisoned): 3 + 9)", "Attack 3+ 15-"},
		{"attack", "Natural 1! Attack: 5 to hit (d20 1 + 4). MISS", "Attack 1+"},
		{"cast", "Cast Fire Bolt! 17 to hit (d20 12 + 5). HIT", "Attack 12+"},
		{"gm", "Dexterity saving throw: d20(5)+3 = 8 vs DC 15 → FAILURE", "Save 5+"},
		{"gm", "Strength save: d20(9,16→16) +3", "Save 9- 16+"},
		{"gm", "Wisdom save: d20(20) +2 = 22 vs DC 13", "Save 20+"},
		{"death_save", "Death Saving Throw: d20 12. Success", "Save 12+"},
		{"hide", "Tamsin: Dexterity (Stealth) 19 (d20: 14 +5). Hidden", "Check 14+"},
		{"study", "Study (Arcana/INT) (proficient): 21 (d20: 18 + 1 INT + 2 prof)", "Check 18+"},
		{"gm", "Perception check: d20(10)+4 = 14 → FAILURE", "Check 10+"},
		{"influence", "Influence (Persuasion/CHA) on the guard, who is Indifferent (Advantage (Help), d20s 6 and 14): 20 (d20: 14 + 2 CHA + 2 prof). If the guard is hesitant, ...", "Check 6- 14+"},
		{"influence", "Influence (Intimidation/CHA) on the guard, who is Hostile (Disadvantage (Hostile), d20s 6 and 14): 10 (d20: 6 + 2 CHA + 2 prof).", "Check 6+ 14-"},
		{"gm", "Initiative: d20 15 + 2 = 17", "Check 15+"},
		{"gm", "tries to escape: 15 (d20 13 + 2) vs DC 17", "Check 13+"},
		// two rolls: both labels, both dice
		{"gm", "Bite: 15 to hit (d20 10 + 5). HIT, 7 Piercing damage; Tamsin fails the Constitution saving throw (8 vs DC 13; d20 6 + 2) and has the Poisoned condition", "Attack 10+ | Save 6+"},
		{"gm", "Claw: 15 to hit (d20 10 + 5). HIT. Bite: 9 to hit (d20s 4 and 2: 4 + 5). MISS", "Attack 10+ | Attack 4+ 2-"},
		{"cast", "Cast Ice Knife! 14 to hit (d20 9 + 5). HIT. Each creature within 5 feet: Dexterity saving throw: d20(3)+1 = 4 vs DC 13 → FAILURE", "Attack 9+ | Save 3+"},
		// a d20 the reader can't read for certain: the plain die
		{"gm", "Halfling Luck: Dexterity save: d20(1→14 Lucky) +2", "Save d20"},
		{"gm", "Glibness: Persuasion check: d20(4→10) +3", "Check d20"},
		{"influence", "Influence (Persuasion/CHA): 12 if Indifferent (d20s: 9; 14; 3, + 2 Charisma + 2 prof)", "Check d20"},
		// no d20
		{"cast", "Cast Mage Hand! A spectral, floating hand appears at a point you choose", "Cast"},
		{"cast", "Cast Sleep! (DC 13) Each creature of your choice in a 5-foot-radius Sphere", "Cast"},
		{"move", "Movement", "Roll"},
		{"action", "Bardic Inspiration: d8 = 5. Add 5 to the d20 of the failed test.", "Roll"},
	} {
		if got := rollShown(rollParts(c.kind, c.line)); got != c.want {
			t.Errorf("%s %q:\n got %q\nwant %q", c.kind, c.line, got, c.want)
		}
	}
}
