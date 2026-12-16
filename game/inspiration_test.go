package game

import "testing"

// Heroic Inspiration rerolls one die of two, never both (PHB p.11), and the lower one: SRD-GL-HeroicInspiration-1.
func TestRerollOneD20(t *testing.T) {
	cases := []struct {
		mode    string
		dice    [2]int
		fresh   int
		natural int
		after   [2]int
	}{
		{"", [2]int{4, 0}, 17, 17, [2]int{17, 0}},
		{"advantage", [2]int{3, 9}, 15, 15, [2]int{9, 15}},      // the 3 is rerolled; the 9 stays
		{"advantage", [2]int{3, 9}, 2, 9, [2]int{9, 2}},         // a worse fresh die: the 9 still counts
		{"disadvantage", [2]int{3, 18}, 12, 12, [2]int{18, 12}}, // the 3 that counted is rerolled; the lower of 18 and 12 counts
		{"disadvantage", [2]int{18, 3}, 20, 18, [2]int{18, 20}},
		{"cancelled", [2]int{6, 0}, 11, 11, [2]int{11, 0}},
	}
	for _, c := range cases {
		n, after := RerollOneD20(c.mode, c.dice, c.fresh)
		if n != c.natural || after != c.after {
			t.Errorf("%s %v, fresh %d: %d %v, want %d %v", c.mode, c.dice, c.fresh, n, after, c.natural, c.after)
		}
	}
}
