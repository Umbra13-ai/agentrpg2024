package main

// roll_box_2024.go: the Chronicle's Server Roll box as the owner drew it (Dec 6): a heading that names what was rolled ("Server Roll:
// Survival Check"), then one row per d20, its die (or both dice with Advantage or Disadvantage) and its sum in plain numbers ("Roll 11 + 2
// (prof) = 13"), with the DC and the outcome when the line has them. A contest is one box ("Server Roll: Contest") with a row per side
// and who won.
//
// readRollBox reads the result lines the server writes (the forms below, each written by one function), and only those. It checks every
// sum against the total the line printed and that it has read every d20 the line rolled: when anything doesn't add up, or the line is in
// another form, it returns nil and the page shows the roll line as before. It never guesses a number.

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
)

// rollBox is the box: its heading's title, a row per d20, and (for an attack) what came of it.
type rollBox struct {
	Title  string    `json:"title"`
	Rows   []rollRow `json:"rows"`
	Result string    `json:"result,omitempty"` // a contest's winner
	Intro  string    `json:"intro,omitempty"`  // why the roll isn't one plain d20, under the heading (owner, Dec 6: an Influence check's three totals)
}

// rollRow is one d20: whose it is (a contest's side, one of several saves), its dice, its sum and its outcome.
type rollRow struct {
	Who    string   `json:"who,omitempty"`
	Dice   []d20Die `json:"dice"`
	Math   string   `json:"math"`
	Result string   `json:"result,omitempty"`
}

// rollAdd is one number added to the d20, with its short label ("WIS", "prof", "Bless"; "" for a bonus the line gives as one number).
type rollAdd struct {
	N     int
	Label string
}

// the d20 as the lines write it ("d20(11)", "d20(15,4→15)", "d20: 10", "d20 7", "d20s 12 and 7: 12"), then the notes in square brackets
// that follow it ("[Advantage: travel pace]", "[Bless +1]").
const (
	rbDice  = `(d20\(\d{1,2}\)|d20\(\d{1,2},\d{1,2}→\d{1,2}\)|d20:? \d{1,2}|d20s \d{1,2} and \d{1,2}: \d{1,2})`
	rbNotes = `((?: \[[^\]]*\])*)`
	rbAbil  = `(Strength|Dexterity|Constitution|Intelligence|Wisdom|Charisma)`
)

var (
	// a player's Search or Study (actions_checks_2024.go): "Search (Survival/WIS) (proficient): 13 (d20(11) + 0 WIS + 2 prof). No DC..."
	rbPlayerCheck = regexp.MustCompile(`^\W*(?:(?:Search|Study) )?\(([A-Z][A-Za-z' ]+)/([A-Z]{3})\)(?: \((?:proficient|expertise|Jack of All Trades)\))?: (-?\d+) \(` +
		rbDice + rbNotes + ` \+ (-?\d+) ([A-Z]{3}) \+ (\d+) prof(?: \+ (\d+) Guidance)?\)`)
	// an Influence check with the attitude unknown (actions_checks_2024.go): the check rolled for each attitude, "Influence (Persuasion/CHA)
	// (proficient): 7 if the creature is Indifferent, 8 if Friendly (Advantage), 12 if Hostile (Disadvantage) (d20s: d20(5); d20(2,6→6)
	// [Advantage: a Friendly creature]; d20(10,14→10) [...], + 0 CHA + 2 prof)" (owner, Dec 6: the line was "not clear at all")
	rbInfluence = regexp.MustCompile(`^\W*Influence \(([A-Z][A-Za-z' ]+)/([A-Z]{3})\)(?: \((?:proficient|expertise|Jack of All Trades)\))?: (-?\d+) if the creature is Indifferent, ` +
		`(-?\d+) if Friendly \(Advantage\), (-?\d+) if Hostile \(Disadvantage\) \(d20s: ` + rbDice + rbNotes + `; ` + rbDice + rbNotes + `; ` + rbDice + rbNotes +
		`, \+ (-?\d+) ([A-Z]{3}) \+ (\d+) prof(?: \+ (\d+) Guidance)?\)`)
	// an Influence check on a creature whose attitude the GM recorded: "Influence (Persuasion/CHA) (proficient) on Bram, who is Friendly
	// (the attitude ...): 14 (d20(9,12→12) [...] + 0 CHA + 2 prof)"
	rbInfluenceOn = regexp.MustCompile(`^\W*Influence \(([A-Z][A-Za-z' ]+)/([A-Z]{3})\)(?: \((?:proficient|expertise|Jack of All Trades)\))? on (.+?), who is ([A-Z][a-z]+) \([^)]*\): (-?\d+) \(` +
		rbDice + rbNotes + ` \+ (-?\d+) ([A-Z]{3}) \+ (\d+) prof(?: \+ (\d+) Guidance)?\)`)
	// the GM's check or tool check (gm_checks.go): "Perception check: d20(12)+2 = 14 vs DC 15 → SUCCESS"
	rbGMCheck = regexp.MustCompile(`^([A-Z][A-Za-z' ]*?) check((?: \([^)]*\))*): ` + rbDice + rbNotes + `([+-]\d+)(\+d\d+\((\d+)\))? = (-?\d+)(?: vs DC (\d+))? → (SUCCESS|FAILURE)`)
	// a save as its saver reads it (game.SaveResult.ForSaver): "Dexterity saving throw with Advantage (x): d20(9,14→14)+3 [Bless +2] = 19 vs DC 15 → SUCCESS"
	rbSaveFor = regexp.MustCompile(`^` + rbAbil + ` saving throw(?: \(proficient\))?(?: with (?:Advantage|Disadvantage) \([^)]*\)| \(Advantage from [^)]* cancel: one d20\))?: ` +
		rbDice + `([+-]\d+)` + rbNotes + ` = (-?\d+) vs DC (\d+) → (SUCCESS|FAILURE)`)
	// a save in another creature's line (game.SaveResult.Line): "Aria fails the Dexterity saving throw (12 vs DC 15; d20 9 + 3) with Disadvantage (x) [cover +2]"
	rbSaveLine = regexp.MustCompile(`([A-Z][^.;:()!?\[\]]*?) (succeeds on|fails) the ` + rbAbil + ` saving throw(?: against DC \d+)? \((-?\d+) vs DC (\d+); ` +
		rbDice + `(?: ([+-]) (\d+))?\)((?: with (?:Advantage|Disadvantage) \([^)]*\)| \(Advantage from [^)]* cancel: one d20\))?)` + rbNotes)
	// an attack as its attacker reads it (game.AttackRoll.HeadForAttacker): "Attack with Greatsword: 12 to hit (d20 7 + 5). MISS"
	rbAttack = regexp.MustCompile(`(?:Attack with )?([A-Za-z][^:.!?\[\]]*?)(?:: (?:melee|ranged) spell attack)?: (-?\d+) to hit \(` + rbDice + `(?: ([+-]) (\d+))?\)((?: with (?:Advantage|Disadvantage) \([^)]*\)| \(Advantage from [^)]* cancel: one d20\))?)` +
		rbNotes)
	// an attack's outcome, after what may stand between it and the roll ("(Archery +2).", "RECKLESS!.")
	rbAttackOutcome = regexp.MustCompile(`\b(CRITICAL HIT|HIT|MISS)\b[!.]*`)
	// what an attack's result keeps: its damage, a defeat, how the target looks
	rbAttackKeeps = regexp.MustCompile(`\bdamage\b|\bdefeated\b|\blooks (?:healthy|wounded|bloodied|critical)`)
	// where a feature's rules start in a result ("Vex: you have Advantage...")
	rbFeatureProse = regexp.MustCompile(`\s[A-Z][A-Za-z' ]{2,40}: `)
	// a contest (gm_checks.go handleGMContestedCheck): "Contested athletics vs acrobatics: A (d20(14) +5 = 19) vs B (d20(9) +2 = 11) → initiator wins by 8"
	rbContest = regexp.MustCompile(`^Contested (.+?): (.+?) \(` + rbDice + rbNotes + ` ([+-]\d+) = (-?\d+)\) vs (.+?) \(` + rbDice + rbNotes +
		` ([+-]\d+) = (-?\d+)\) → (?:(initiator|defender) wins by (\d+)|tie)`)
	// a signed adjustment in square brackets ("[Bless +2]", "[Aura of Protection +3 (Aldren)]", "[Exhaustion -2]")
	rbAdjust   = regexp.MustCompile(`\[([^\]]*?):? ([+-]\d+)(?: \([^)]*\))?\]`)
	rbBrackets = regexp.MustCompile(`\s*\[[^\]]*\]`)
)

// readRollBox reads a story line's roll into the box, or nil when the line isn't one the box reads for certain.
func readRollBox(line string) *rollBox {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}
	rolled := len(d20Mention.FindAllStringIndex(line, -1))
	if rolled == 0 {
		return nil
	}
	for _, read := range []func(string) *rollBox{rbReadContest, rbReadInfluence, rbReadPlayerCheck, rbReadGMCheck, rbReadSaveFor, rbReadAttacks, rbReadSaveLines} {
		if b := read(line); b != nil {
			if len(b.Rows) != rolled { // a d20 the box didn't read: show the line as it is
				return nil
			}
			return b
		}
	}
	return nil
}

// rbKept: the dice the box shows and the d20 that counted, from the dice as the line wrote them.
func rbKept(dice string) ([]d20Die, int, bool) {
	faces, kept, ok := readD20s(dice)
	if !ok || kept >= len(faces) {
		return nil, 0, false
	}
	return rollDice(dice), faces[kept], true
}

// rbMath: "Roll 11 + 2 (prof) = 13", the zeros left out; false when the numbers don't make the total.
func rbMath(d20 int, adds []rollAdd, total int) (string, bool) {
	sum, s := d20, fmt.Sprintf("Roll %d", d20)
	for _, a := range adds {
		if a.N == 0 {
			continue
		}
		sum += a.N
		sign, n := "+", a.N
		if n < 0 {
			sign, n = "-", -n
		}
		s += fmt.Sprintf(" %s %d", sign, n)
		if a.Label != "" {
			s += " (" + a.Label + ")"
		}
	}
	if sum != total {
		return "", false
	}
	return s + fmt.Sprintf(" = %d", total), true
}

// rbAdjusts: the signed adjustments in a run of bracketed notes ("[Bless +2]"), labelled by their names; notes without a number
// ("[Advantage: travel pace]") add nothing.
func rbAdjusts(notes string) []rollAdd {
	var out []rollAdd
	for _, m := range rbAdjust.FindAllStringSubmatch(notes, -1) {
		out = append(out, rollAdd{N: rbAtoi(m[2]), Label: strings.TrimSpace(m[1])})
	}
	return out
}

func rbAtoi(s string) int { n, _ := strconv.Atoi(strings.TrimPrefix(s, "+")); return n }

// rbSigned: " + 5" or " - 1" read as a number (0 when absent).
func rbSigned(sign, n string) int {
	if n == "" {
		return 0
	}
	if sign == "-" {
		return -rbAtoi(n)
	}
	return rbAtoi(n)
}

// rbSkill: a skill or tool name as the SRD writes it ("Sleight of Hand", "Animal Handling", "Thieves' Tools").
func rbSkill(s string) string {
	words := strings.Fields(strings.ToLower(s))
	for i, w := range words {
		if i > 0 && (w == "of" || w == "and") {
			continue
		}
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// rbOutcome: "SUCCESS" → "Success" and the like.
func rbOutcome(s string) string {
	switch s {
	case "SUCCESS":
		return "Success"
	case "FAILURE":
		return "Failure"
	case "CRITICAL HIT":
		return "Critical Hit"
	case "HIT":
		return "Hit"
	case "MISS":
		return "Miss"
	}
	return s
}

func rbReadPlayerCheck(line string) *rollBox {
	m := rbPlayerCheck.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	dice, d20, ok := rbKept(m[4])
	if !ok || m[2] != m[7] {
		return nil
	}
	adds := []rollAdd{{rbAtoi(m[6]), m[2]}, {rbAtoi(m[8]), "prof"}}
	if m[9] != "" {
		adds = append(adds, rollAdd{rbAtoi(m[9]), "Guidance"})
	}
	math, ok := rbMath(d20, adds, rbAtoi(m[3]))
	if !ok {
		return nil
	}
	return &rollBox{Title: rbSkill(m[1]) + " Check", Rows: []rollRow{{Dice: dice, Math: math}}}
}

// rbReadInfluence: an Influence check, a row for each attitude the GM may judge the creature to have (the GM uses the one that fits), or
// one row when the GM recorded the creature's attitude.
func rbReadInfluence(line string) *rollBox {
	if m := rbInfluenceOn.FindStringSubmatch(line); m != nil {
		dice, d20, ok := rbKept(m[6])
		if !ok || m[2] != m[9] {
			return nil
		}
		adds := []rollAdd{{rbAtoi(m[8]), m[2]}, {rbAtoi(m[10]), "prof"}}
		if m[11] != "" {
			adds = append(adds, rollAdd{rbAtoi(m[11]), "Guidance"})
		}
		math, ok := rbMath(d20, adds, rbAtoi(m[5]))
		if !ok {
			return nil
		}
		note := map[string]string{"Friendly": ", with Advantage", "Hostile": ", with Disadvantage"}[m[4]]
		return &rollBox{Title: rbSkill(m[1]) + " Check", Rows: []rollRow{{Who: html.EscapeString(m[3]) + " is " + m[4] + note, Dice: dice, Math: math}}}
	}
	m := rbInfluence.FindStringSubmatch(line)
	if m == nil || m[2] != m[13] {
		return nil
	}
	b := &rollBox{Title: rbSkill(m[1]) + " Check", Intro: "Why three totals: a Friendly creature gives Advantage and a Hostile one Disadvantage, and the GM hasn't said yet how this creature feels. So the server rolled two d20s once: the first counts if it is Indifferent, the higher if Friendly, the lower if Hostile. The GM uses the total that fits."}
	for i, who := range []string{"If the creature is Indifferent", "If Friendly: with Advantage", "If Hostile: with Disadvantage"} {
		dice, d20, ok := rbKept(m[6+2*i])
		if !ok {
			return nil
		}
		adds := []rollAdd{{rbAtoi(m[12]), m[2]}, {rbAtoi(m[14]), "prof"}}
		if m[15] != "" {
			adds = append(adds, rollAdd{rbAtoi(m[15]), "Guidance"})
		}
		math, ok := rbMath(d20, adds, rbAtoi(m[3+i]))
		if !ok {
			return nil
		}
		b.Rows = append(b.Rows, rollRow{Who: who, Dice: dice, Math: math})
	}
	return b
}

func rbReadGMCheck(line string) *rollBox {
	m := rbGMCheck.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	dice, d20, ok := rbKept(m[3])
	if !ok {
		return nil
	}
	adds := []rollAdd{{rbAtoi(m[5]), ""}}
	if m[7] != "" {
		adds = append(adds, rollAdd{rbAtoi(m[7]), "Peerless Skill"})
	}
	math, ok := rbMath(d20, adds, rbAtoi(m[8]))
	if !ok {
		return nil
	}
	result := rbOutcome(m[10])
	if m[9] != "" {
		result = "DC " + m[9] + ": " + result
	}
	return &rollBox{Title: rbSkill(m[1]) + " Check", Rows: []rollRow{{Dice: dice, Math: math, Result: result}}}
}

func rbReadSaveFor(line string) *rollBox {
	m := rbSaveFor.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	dice, d20, ok := rbKept(m[2])
	if !ok {
		return nil
	}
	adds := append([]rollAdd{{rbAtoi(m[3]), ""}}, rbAdjusts(m[4])...)
	math, ok := rbMath(d20, adds, rbAtoi(m[5]))
	if !ok {
		return nil
	}
	return &rollBox{Title: m[1] + " Saving Throw", Rows: []rollRow{{Dice: dice, Math: math, Result: "DC " + m[6] + ": " + rbOutcome(m[7])}}}
}

// rbReadSaveLines: every save in a line (a spell or a monster's feature on several creatures), a row each with the saver's name.
func rbReadSaveLines(line string) *rollBox {
	all := rbSaveLine.FindAllStringSubmatch(line, -1)
	if len(all) == 0 {
		return nil
	}
	b := &rollBox{}
	abilities := map[string]bool{}
	for _, m := range all {
		dice, d20, ok := rbKept(m[6])
		if !ok {
			return nil
		}
		adds := append([]rollAdd{{rbSigned(m[7], m[8]), ""}}, rbAdjusts(m[10])...)
		math, ok := rbMath(d20, adds, rbAtoi(m[4]))
		if !ok {
			return nil
		}
		outcome := "Success"
		if m[2] == "fails" {
			outcome = "Failure"
		}
		abilities[m[3]] = true
		b.Rows = append(b.Rows, rollRow{Who: strings.TrimSpace(m[1]), Dice: dice, Math: math, Result: "DC " + m[5] + ": " + outcome})
	}
	b.Title = "Saving Throws"
	if len(abilities) == 1 {
		b.Title = all[0][3] + " Saving Throw"
	}
	return b
}

// rbReadAttacks: every attack in a line, a row each; a row's result is its hit or miss and what came of it, up to the next attack.
func rbReadAttacks(line string) *rollBox {
	at := rbAttack.FindAllStringSubmatchIndex(line, -1)
	if len(at) == 0 {
		return nil
	}
	b := &rollBox{}
	names := map[string]bool{}
	for i, ix := range at {
		g := func(n int) string {
			if ix[2*n] < 0 {
				return ""
			}
			return line[ix[2*n]:ix[2*n+1]]
		}
		dice, d20, ok := rbKept(g(3))
		if !ok {
			return nil
		}
		adds := append([]rollAdd{{rbSigned(g(4), g(5)), ""}}, rbAdjusts(g(7))...)
		math, ok := rbMath(d20, adds, rbAtoi(g(2)))
		if !ok {
			return nil
		}
		end := len(line)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		result := rbAttackResult(line[ix[1]:end])
		name := strings.TrimSpace(g(1))
		if name != "" {
			name = strings.ToUpper(name[:1]) + name[1:]
		}
		names[name] = true
		b.Rows = append(b.Rows, rollRow{Who: name, Dice: dice, Math: math, Result: result})
	}
	if len(names) == 1 {
		b.Title = b.Rows[0].Who + " Attack"
		for i := range b.Rows {
			b.Rows[i].Who = ""
		}
	} else {
		b.Title = "Attacks"
	}
	return b
}

// rbReadContest: both sides of a contest, a row each ("Brannick, Athletics"), and who won.
func rbReadContest(line string) *rollBox {
	m := rbContest.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	skillA, skillB := "", ""
	if a, bb, ok := strings.Cut(m[1], " vs "); ok && rbIsSkill(a) && rbIsSkill(bb) {
		skillA, skillB = rbSkill(a), rbSkill(bb)
	}
	side := func(name, skill, diceText, mod, total string) (rollRow, bool) {
		dice, d20, ok := rbKept(diceText)
		if !ok {
			return rollRow{}, false
		}
		math, ok := rbMath(d20, []rollAdd{{rbAtoi(mod), ""}}, rbAtoi(total))
		if !ok {
			return rollRow{}, false
		}
		who := strings.TrimSpace(name)
		if skill != "" {
			who += ", " + skill
		}
		return rollRow{Who: who, Dice: dice, Math: math}, true
	}
	a, ok1 := side(m[2], skillA, m[3], m[5], m[6])
	d, ok2 := side(m[7], skillB, m[8], m[10], m[11])
	if !ok1 || !ok2 {
		return nil
	}
	winner := strings.TrimSpace(m[2])
	if m[12] == "defender" {
		winner = strings.TrimSpace(m[7])
	}
	result := winner + " wins"
	if m[12] == "" || m[13] == "0" { // a tie (older logs wrote "defender wins by 0")
		result = "A tie: nothing changes"
	}
	return &rollBox{Title: "Contest", Rows: []rollRow{a, d}, Result: result}
}

// rbIsSkill: a skill or ability the contest line names ("athletics", "sleight of hand", "strength").
func rbIsSkill(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "strength", "dexterity", "constitution", "intelligence", "wisdom", "charisma",
		"athletics", "acrobatics", "sleight of hand", "stealth", "arcana", "history", "investigation", "nature", "religion",
		"animal handling", "insight", "medicine", "perception", "survival", "deception", "intimidation", "performance", "persuasion":
		return true
	}
	return false
}

// escaped: the box with its words made safe for the page (the numbers and the dice's pictures need nothing).
func (b *rollBox) escaped() *rollBox {
	if b == nil {
		return nil
	}
	e := html.EscapeString
	out := &rollBox{Title: e(b.Title), Result: e(b.Result)}
	for _, r := range b.Rows {
		out.Rows = append(out.Rows, rollRow{Who: e(r.Who), Dice: r.Dice, Math: e(r.Math), Result: e(r.Result)})
	}
	return out
}

// rbAttackResult: an attack's outcome ("Hit", "Miss (a natural 1)") and what it did (its damage, a defeat, how the target looks), without
// the notes between the roll and the outcome or the rules of the features that followed; "" when the outcome isn't there.
func rbAttackResult(rest string) string {
	loc := rbAttackOutcome.FindStringSubmatchIndex(rest)
	if loc == nil {
		return ""
	}
	out := rbOutcome(rest[loc[2]:loc[3]])
	after := rbBrackets.ReplaceAllString(rest[loc[1]:], "")
	if j := strings.Index(after, "["); j >= 0 { // a note the story line was cut inside ("[Savage Attacker: s…")
		after = after[:j]
	}
	after = strings.TrimSpace(after)
	if strings.HasPrefix(after, "(") { // "MISS (a natural 1)"
		if j := strings.Index(after, ")"); j > 0 {
			out += " " + after[:j+1]
			after = strings.TrimSpace(strings.TrimLeft(after[j+1:], ".! "))
		}
	}
	var kept []string
	for _, sentence := range strings.Split(after, ". ") {
		sentence = strings.TrimSpace(strings.TrimRight(sentence, ".…"))
		if f := rbFeatureProse.FindStringIndex(sentence); f != nil {
			sentence = strings.TrimSpace(sentence[:f[0]])
		}
		if sentence != "" && rbAttackKeeps.MatchString(sentence) {
			kept = append(kept, sentence)
		}
	}
	if len(kept) > 0 {
		out += ". " + strings.Join(kept, ". ")
	}
	return out
}
