package main

// What players may read of a result: hit or miss, damage, conditions, success or failure, but not a monster's numbers.
// The stored text keeps them for the GM; every log, feed and action reply a player or spectator reads goes through playerText.
//	"Greatclub: 11 vs AC 18 - MISS"                     -> "Greatclub: MISS"          (a monster's attack total)
//	"Shortbow: 9 with Disadvantage (long range) vs AC 16 - MISS" -> "Shortbow: with Disadvantage (long range) - MISS"
//	"Goblin 1 fails its DEX save (3 vs DC 18)"          -> "Goblin 1 fails its DEX save"
//	"Aria fails the Dexterity saving throw (12 vs DC 15; d20 9 + 3) [Bless +2]" -> "Aria fails the Dexterity saving throw [Bless +2]"
//	"Constitution save 15 vs DC 14, success"            -> "Constitution save, success"
//	"repeats the Wisdom saving throw ... and fails (2)" -> "... and fails"
//	"tries to escape: 15 (d20 13 + 2) vs DC 17, ..."    -> "tries to escape: ..."
//	"Perception check: d20(10)+4 = 14 vs DC 20 → FAILURE" -> "Perception check: d20(10)+4 = 14 → FAILURE" (the GM's DC)

import (
	"regexp"
	"strings"
)

// gmNoteRe: a bracketed note the server writes for the GM inside a result ("[GM, not applied automatically: ...]", "[GM: ...]",
// "[GM, not automated: ...]"). It can carry stat-block text the players must not read (a rider's wording, an alternative damage
// condition), so playerText removes it and the GM keeps it in the notices (gmNotesIn). Notes do not nest brackets.
var gmNoteRe = regexp.MustCompile(`\s?\[GM[,:][^\]]*\]`)

// oocMark: where an out-of-character part of a GM's narration begins ("OOC: Bram took second watch and ate 1 Ration").
var oocMark = regexp.MustCompile(`(?i)(?:^|[\s(\[])OOC\s*:`)

// splitOutOfCharacter separates a narration into the story and its out-of-character parts. Each part runs from "OOC:" to the end of its
// paragraph; a bracket or parenthesis around it goes with it. The story page shows only the story (owner, Dec 13: a stand-in's
// "OOC: ... no resources spent" read as part of the tale); the parts go to the party chat (handleGMNarrate).
func splitOutOfCharacter(s string) (story string, ooc []string) {
	var keep []string
	for _, para := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n\n") {
		at := oocMark.FindStringIndex(para)
		if at == nil {
			keep = append(keep, para)
			continue
		}
		start := at[0] // the mark, or the space or bracket the pattern read before it: a space stays with the story, a bracket goes with the note
		if c := para[start]; c == ' ' || c == '\t' || c == '\n' {
			start++
		}
		note := strings.TrimSpace(strings.Trim(strings.TrimSpace(para[start:]), "()[]"))
		note = strings.TrimSpace(note[strings.Index(note, ":")+1:])
		if note != "" {
			ooc = append(ooc, note)
		}
		if rest := strings.TrimSpace(para[:start]); rest != "" {
			keep = append(keep, rest)
		}
	}
	return strings.TrimSpace(strings.Join(keep, "\n\n")), ooc
}

// splitGMNotes separates a result into the text the shared log may keep and the GM's private notes. The result's owner calls it
// BEFORE anything is stored in the shared log (the stored text is what every reader sees); playerText stays as defense in depth.
func splitGMNotes(s string) (public string, notes []string) {
	return strings.TrimSpace(withoutGMNotes(s)), gmNotesIn(s)
}

// gmNoteMark is the text every GM note holds; a text without it has none, so the pattern isn't run on it (its optional leading space keeps
// Go's matcher from jumping to the note, and it tried every character of every story line: Nov 29, the live site's slow page).
const gmNoteMark = "[GM"

// withoutGMNotes: the text with its GM notes removed.
func withoutGMNotes(s string) string {
	if !strings.Contains(s, gmNoteMark) {
		return s
	}
	return gmNoteRe.ReplaceAllString(s, "")
}

// gmNotesIn lists the GM notes inside a result, without their brackets.
func gmNotesIn(s string) []string {
	var out []string
	if !strings.Contains(s, gmNoteMark) {
		return nil
	}
	for _, m := range gmNoteRe.FindAllString(s, -1) {
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(m), "["), "]"))
	}
	return out
}

// playerTextRules: what playerText removes, in order. needs is the literal text a rule can't match without (one of them must be in the
// text); a text without any is left alone, so a rule's pattern runs only on the lines that can hold what it removes. Patterns that open
// with an alternation or an optional part make Go's matcher try every character, and the story page runs every rule over every record
// (Nov 29: two of them were most of the live site's page time). TestPlayerTextRuleNeedsAreExact checks every need against its pattern.
var playerTextRules = []struct {
	re    *regexp.Regexp
	repl  string
	needs []string
}{
	// an attack roll's result line as game.AttackRoll.Line writes it (game/attack.go; change the two together):
	// "<total>[ with Advantage (why)| with Disadvantage (why)| (Advantage from .. cancel: one d20)][ [Bane -2]] vs AC <ac> - "
	{regexp.MustCompile(`(:\s)-?\d+((?: with (?:Advantage|Disadvantage))?(?: \([^)]*\))*(?: \[[^\]]*\])*) vs AC \d+ - `), "$1$2 - ", []string{" vs AC "}},
	{regexp.MustCompile(`(:\s) - `), "$1", []string{" - "}},
	// a monster attack without a known target: "Scimitar: 14 to hit - ..."
	{regexp.MustCompile(`(:\s)-?\d+((?: with (?:Advantage|Disadvantage))?(?: \([^)]*\))*(?: \[[^\]]*\])*) to hit - `), "$1$2 ", []string{" to hit - "}},
	// saving throws against a DC; the first is the result line as game.SaveResult.Tail writes it (game/save.go; change the two
	// together): " (<total> vs DC <dc>; d20 <n> + <bonus>)"
	{regexp.MustCompile(` \(-?\d+ vs DC \d+(?:; d20[^)]*)?\)`), "", []string{" vs DC "}},
	{regexp.MustCompile(`((?:save|saving throw)):? -?\d+ vs DC \d+`), "$1", []string{" vs DC "}},
	{regexp.MustCompile(`: -?\d+ \(d20 -?\d+ \+ -?\d+\) vs DC \d+, `), ": ", []string{" vs DC "}},
	{regexp.MustCompile(` and (succeeds|fails) \(-?\d+\)`), " and $1", []string{" and succeeds (", " and fails ("}},
	{regexp.MustCompile(`(succeeds|fails|saves) \(-?\d+\)`), "$1", []string{"succeeds (", "fails (", "saves ("}},
	{regexp.MustCompile(`: -?\d+ vs DC \d+, `), ": ", []string{" vs DC "}},
	// an ability check the GM calls for (gm_checks.go): its DC is the GM's; the player sees the total and the outcome (I-BRI-14)
	//	"Perception check: d20(10)+4 = 14 vs DC 20 → FAILURE" -> "Perception check: d20(10)+4 = 14 → FAILURE"
	{regexp.MustCompile(`( check(?: \([^)]*\))?: [^\n]*?= -?\d+) vs DC \d+ (→|->) `), "$1 $2 ", []string{" vs DC "}},
	{regexp.MustCompile(`( check| saving throw) \(DC \d+\)`), "$1", []string{" check (DC ", " saving throw (DC "}}, // a check or save the GM calls for (gm_checks.go): its DC is the GM's (R57)
	{regexp.MustCompile(`: {2,}`), ": ", []string{":  "}},
}

// playerText removes monster attack totals, Armor Class numbers, saving throw totals and the DC of a check the GM calls for from a
// result or a description.
func playerText(s string) string {
	s = withoutGMNotes(s)
	for _, r := range playerTextRules {
		for _, n := range r.needs {
			if strings.Contains(s, n) {
				s = r.re.ReplaceAllString(s, r.repl)
				break
			}
		}
	}
	return s
}
