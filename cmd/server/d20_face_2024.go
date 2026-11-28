package main

// d20_face_2024.go: the rolls a story line's roll box shows (owner, Nov 28: "whatever d20 value is rolled, it shows a die with that value";
// "attack for attack rolls, save for saving throws, and check for ability checks, still using cast for when a spell is cast without a d20
// roll"; "if there's more than one d20 roll, we should have both labels and both rolls"). One reader, rollParts, cuts a line at each d20 it
// rolled (game.AttackRoll and game.SavingThrow's "d20 12" and "d20s 12 and 7: 12", the checks' "d20: 12", the older "d20(12)" and
// "d20(12,7→12)"), names each by the words in front of it (rollKind) and gives its dice: the faces rolled (data/site_assets/d20-<n>.webp),
// both for Advantage or Disadvantage with the one that counted marked, or the plain d20 (/assets/d20.webp) for a die it can't read for
// certain (a Lucky reroll, a floor, an Influence check's three): never a guessed face. A line with no d20 is one part with no die: "Cast"
// for a spell, "Roll" for anything else.

import (
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
)

// d20Twos: the forms of a roll of two d20s (Advantage or Disadvantage) and the die that counted: "d20s 12 and 7: 12", "d20s 12 and 7
// with Advantage (Help): 12", "d20(12,7→12)", and "Advantage (Help), d20s 12 and 7", where the kept die follows from the kind.
var (
	d20TwoKept   = regexp.MustCompile(`\bd20s (\d{1,2}) and (\d{1,2})(?: with (?:Advantage|Disadvantage) \([^)]*\))?: (\d{1,2})\b`)
	d20TwoArrow  = regexp.MustCompile(`\bd20\((\d{1,2}),(\d{1,2})→(\d{1,2})\)`)
	d20TwoByKind = regexp.MustCompile(`\b(Advantage|Disadvantage) \([^)]*\), d20s (\d{1,2}) and (\d{1,2})\b`)
)

// d20Ones: the forms of a roll of one d20: "d20(12)", "d20 12", "d20: 12".
var d20Ones = []*regexp.Regexp{
	regexp.MustCompile(`\bd20\((\d{1,2})\)`),
	regexp.MustCompile(`\bd20:? (\d{1,2})\b`),
}

// d20Unclear: forms whose dice are not plain (a reroll, a floor, several d20s listed with no kept one).
var d20Unclear = regexp.MustCompile(`\bd20\([^)]*(Lucky|→10\))|\bd20s: `)

// d20Mention: a d20 the line rolled, its number following ("d20 12", "d20(9,16→16)", "d20: 14", "d20s 3 and 15"); never prose about a d20
// ("add it to the d20 of the failed test").
var d20Mention = regexp.MustCompile(`\bd20s?(?:\(|: ?| )\d`)

// rollWords: what kind of roll the words in front of a d20 make it; the nearest wins ("Dexterity saving throw" is a save, "Attack ... to
// hit" an attack, "Dexterity (Stealth)" a check; Initiative is a Dexterity check).
var rollWords = []struct {
	label string
	re    *regexp.Regexp
}{
	{"Attack", regexp.MustCompile(`(?i)\bto hit\b|\battack(?: roll)?\b`)},
	{"Save", regexp.MustCompile(`(?i)\bsav(?:e|es|ing throws?)\b`)},
	{"Check", regexp.MustCompile(`(?i)\bchecks?\b|\binitiative\b|\bescape\b|\b(?:athletics|acrobatics|sleight of hand|stealth|arcana|history|investigation|nature|religion|animal handling|insight|medicine|perception|survival|deception|intimidation|performance|persuasion)\b`)},
}

// rollKind: the label of a d20 from the words in front of it; "Roll" when they name no kind.
func rollKind(before string) string {
	label, at := "Roll", -1
	for _, w := range rollWords {
		for _, m := range w.re.FindAllStringIndex(before, -1) {
			if m[0] > at {
				label, at = w.label, m[0]
			}
		}
	}
	return label
}

// rollPart: one roll of a roll box, its label and its dice (none for a line that rolled no d20).
type rollPart struct {
	Label string   `json:"label"`
	Dice  []d20Die `json:"dice,omitempty"`
}

// d20Die is one die the roll box shows: its face's picture and whether it is the one that counted.
type d20Die struct {
	Src  string `json:"src"`
	Kept bool   `json:"kept"`
}

// rollParts is the one reader of a story line's rolls: each d20 the line rolled, in its order, with its label and dice. kind is the line's
// record type ("cast" names a spell that rolled no d20 "Cast").
func rollParts(kind, line string) []rollPart {
	at := d20Mention.FindAllStringIndex(line, -1)
	if len(at) == 0 {
		if kind == "cast" || strings.HasPrefix(line, "Cast ") {
			return []rollPart{{Label: "Cast"}}
		}
		return []rollPart{{Label: "Roll"}}
	}
	out := make([]rollPart, 0, len(at))
	from := 0
	for i, m := range at {
		to := len(line)
		if i+1 < len(at) {
			to = at[i+1][0]
		}
		part := rollPart{Label: rollKind(line[from:m[0]]), Dice: rollDice(line[from:to])}
		from = m[0] + 3
		if n := len(out); n > 0 && restates(out[n-1], part) {
			continue
		}
		out = append(out, part)
	}
	return out
}

// restates: a d20 with no words of its own that repeats the die that counted in the roll just before it is that roll's total told again,
// not a roll ("Influence (Persuasion/CHA) on the guard, who is Indifferent (Advantage (Help), d20s 6 and 14): 20 (d20: 14 + ...)").
func restates(before, part rollPart) bool {
	if part.Label != "Roll" || len(part.Dice) != 1 || len(before.Dice) != 2 {
		return false
	}
	for _, d := range before.Dice {
		if d.Kept && d.Src == part.Dice[0].Src {
			return true
		}
	}
	return false
}

// rollDice: the dice of the one roll a piece of a line holds (the faces, or the plain d20 when they can't be read for certain).
func rollDice(piece string) []d20Die {
	plain := []d20Die{{Src: "/assets/d20.webp", Kept: true}}
	dice, kept, ok := readD20s(piece)
	if !ok {
		return plain
	}
	out := make([]d20Die, 0, len(dice))
	for i, n := range dice {
		name := fmt.Sprintf("d20-%d.webp", n)
		if _, err := fs.Stat(siteAssets, "data/site_assets/"+name); err != nil {
			return plain
		}
		out = append(out, d20Die{Src: "/assets/" + name, Kept: i == kept})
	}
	return out
}

// readD20s: the dice of one roll (one die, or two for Advantage or Disadvantage) and which one counted, when its form says, or its kind
// shows, which die counted.
func readD20s(piece string) (dice []int, kept int, ok bool) {
	if d20Unclear.MatchString(piece) {
		return nil, 0, false
	}
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	two := func(a, b, k int) ([]int, int, bool) {
		for i, d := range []int{a, b} {
			if d == k && d >= 1 && d <= 20 && a >= 1 && a <= 20 && b >= 1 && b <= 20 {
				return []int{a, b}, i, true
			}
		}
		return nil, 0, false
	}
	if m := d20TwoKept.FindStringSubmatch(piece); m != nil {
		return two(num(m[1]), num(m[2]), num(m[3]))
	}
	if m := d20TwoArrow.FindStringSubmatch(piece); m != nil {
		return two(num(m[1]), num(m[2]), num(m[3]))
	}
	if m := d20TwoByKind.FindStringSubmatch(piece); m != nil {
		a, b := num(m[2]), num(m[3])
		k := max(a, b)
		if m[1] == "Disadvantage" {
			k = min(a, b)
		}
		return two(a, b, k)
	}
	for _, re := range d20Ones {
		if m := re.FindStringSubmatch(piece); m != nil {
			if n := num(m[1]); n >= 1 && n <= 20 {
				return []int{n}, 0, true
			}
			return nil, 0, false
		}
	}
	return nil, 0, false
}
