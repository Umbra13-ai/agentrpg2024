package main

// What one Multiattack makes (owner, Nov 30: "fix it the right way"; one reader where there were two that disagreed: the plan read
// "one Bite attack and one Claw attack" right and older wording wrong, the declared-composition reader the reverse). readMultiattack reads
// the entry's text once into a maForm, in the 2024 layout and the older one GMs import ("three attacks: one with its bite and two with its
// claws", "two attacks with its claws", "attacks twice with its claws", "can use its Frightful Presence"):
//   - Slots: the attacks it makes, every slot made (AND). A slot is one named attack with its count, a choice where each option has its own
//     count ("one Bite attack or two Claw attacks", "two Slam attacks or two Bite attacks": one option, made its count), or a pool where the
//     options share one count ("two Bite or Slam attacks", "two attacks, using Bite or Claw in any combination", "makes two attacks" with no
//     name: any of them, mixed);
//   - Uses: the non-attack entries it uses ("uses Bite", "uses Antennae twice", "uses Pummel or Spellcasting", "can use Entangling Rope"),
//     each a slot of alternatives with a count; one that stands instead of the attacks ("three Radiant Sword attacks or uses Holy Burst twice")
//     is Instead;
//   - Replace: its replacement sentence ("It can replace one attack with a use of Roar"), read by replaceRuleOf, the one reader of it.
// plan is what a whole Multiattack the GM sends without a choice rolls; declared checks a composition the GM names (monster_action's
// attacks); fits says whether attacks and uses sent one by one so far are still parts of this one Multiattack (the turn's Action, owner).

import (
	"fmt"
	"sort"
	"strings"
)

// maOption: one attack (lower case, its usage note left out) and how many of it.
type maOption struct {
	Name  string
	Count int
}

// maSlot: one part of the attacks: Each (one option chosen, made its count) or Pool (Pool attacks, each any of Names).
type maSlot struct {
	Each  []maOption
	Pool  int
	Names []string
}

// maUse: a use of a non-attack entry: up to Count uses among Names (alternatives); Instead: it stands in place of every attack.
type maUse struct {
	Names   []string
	Count   int
	Instead bool
}

type maForm struct {
	Slots   []maSlot
	Uses    []maUse
	Replace replaceRule
	HasRepl bool
	Problem string // a count the server can't read or that is over the cap: nothing is rolled
}

// attackNames / useNames: the entries of each kind a Multiattack can name (lower case, usage note left out), longest first.
func maEntryNames(actions []monsterActionRow, attacks bool) []string {
	var out []string
	for _, a := range actions {
		n := strings.ToLower(stripUsage(a.Name))
		if n == "multiattack" {
			continue
		}
		if isAttack := a.DamageDice != "" || isAttackEntry(a.Desc); isAttack == attacks {
			out = append(out, n)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// maFound: a name found in the text, where, and the count word before it (0: none).
type maFound struct {
	Name       string
	At, End    int
	Count      int
	CountKnown bool
}

// maFind: every name of names in text (whole, and its plural: "claws"), outside spans already claimed, in text order.
func maFind(text string, names []string, claimed *[][2]int) []maFound {
	var out []maFound
	for _, n := range names {
		for _, form := range []string{n, n + "s", n + "es"} {
			for {
				i := wholeNameIndex(text, form, *claimed)
				if i < 0 {
					break
				}
				*claimed = append(*claimed, [2]int{i, i + len(form)})
				out = append(out, maFound{Name: n, At: i, End: i + len(form)})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out
}

// maCountBefore: the count word just before position at ("two Claw", "one with its bite", "2 claw"), stopping at a separator.
func maCountBefore(text string, at int) (int, bool) {
	words := strings.Fields(text[:at])
	for k := len(words) - 1; k >= 0 && k >= len(words)-4; k-- {
		w := strings.Trim(words[k], ",.:;")
		if w == "and" || w == "or" || strings.HasSuffix(words[k], ",") || strings.HasSuffix(words[k], ":") {
			if k == len(words)-1 || w == "and" || w == "or" {
				return 0, false
			}
		}
		if c, ok := multiattackCountWord(w); ok {
			return c, true
		}
		if w == "a" || w == "an" {
			return 1, true
		}
		if w != "with" && w != "its" && w != "his" && w != "her" && w != "their" && w != "the" {
			return 0, false
		}
	}
	return 0, false
}

// maStatedTotal: the total the text states ("makes three attacks", "makes two melee attacks", "attacks twice"), 0 when none.
func maStatedTotal(low string) int {
	if n := statedAttackTotal(low); n > 0 {
		return n
	}
	for _, kind := range []string{"melee ", "ranged ", "weapon ", "melee weapon ", "ranged weapon "} {
		for w, c := range countWords {
			if strings.Contains(low, "makes "+w+" "+kind+"attacks") {
				return c
			}
		}
	}
	for w, c := range map[string]int{"twice": 2, "three times": 3, "four times": 4} {
		if strings.Contains(low, "attacks "+w) {
			return c
		}
	}
	return 0
}

// readMultiattack reads a Multiattack's text against its stat block's actions.
func readMultiattack(desc string, actions []monsterActionRow) maForm {
	var f maForm
	f.Replace, f.HasRepl = replaceRuleOf(desc)
	low := strings.ToLower(withoutReplaceSentence(desc))
	attackNames, useNames := maEntryNames(actions, true), maEntryNames(actions, false)

	// the uses: a clause that starts with "uses" or "can use" and runs to the sentence's end or to "and makes"
	rest := low
	for _, lead := range []string{"uses ", "can use ", "use "} {
		for {
			i := wordIndex(rest, lead)
			if i < 0 {
				break
			}
			end := len(rest)
			for _, stop := range []string{".", ", and makes", " and makes", ", and it makes", " and then makes"} {
				if j := strings.Index(rest[i:], stop); j >= 0 && i+j < end {
					end = i + j
				}
			}
			clause := rest[i+len(lead) : end]
			var claimed [][2]int
			found := maFind(clause, useNames, &claimed)
			if len(found) > 0 {
				u := maUse{Count: 1}
				for _, fd := range found {
					u.Names = append(u.Names, fd.Name)
				}
				u.Count = f.useCount(clause[found[len(found)-1].End:], found[len(found)-1].Name)
				before := strings.TrimSpace(rest[:i])
				u.Instead = strings.HasSuffix(before, "attacks or") || strings.HasSuffix(before, "attack or")
				f.Uses = append(f.Uses, u)
			}
			rest = rest[:i] + strings.Repeat(" ", end-i) + rest[end:] // the clause is no attack
		}
	}

	// a use joined by "and" without its own verb ("makes one Bite attack and Swallow")
	for _, n := range useNames {
		if wordIndex(rest, "and "+n) >= 0 && !f.usesName(n) {
			f.Uses = append(f.Uses, maUse{Names: []string{n}, Count: 1})
			i := wordIndex(rest, "and "+n)
			rest = rest[:i] + strings.Repeat(" ", len("and "+n)) + rest[i+len("and "+n):]
		}
	}

	// the attacks
	var claimed [][2]int
	found := maFind(rest, attackNames, &claimed)
	stated := maStatedTotal(rest)
	for k := range found {
		found[k].Count, found[k].CountKnown = maCountBefore(rest, found[k].At)
		if words := strings.Fields(rest[:found[k].At]); len(words) > 0 && multiNumberRe.MatchString(strings.Trim(words[len(words)-1], ",.")) {
			if w := strings.Trim(words[len(words)-1], ",."); !found[k].CountKnown || found[k].Count < 1 || found[k].Count > maxMultiattackAttacks {
				f.Problem = fmt.Sprintf(multiattackOverCapProblem+"%s attacks of %s is refused. The GM must resolve it.", w, titleCase(found[k].Name))
			}
		}
	}
	if len(found) == 0 {
		if names := maOfKind(rest, attackNames, actions); stated > 0 && len(names) > 0 { // "makes two attacks": any of its attacks
			f.Slots = []maSlot{{Pool: stated, Names: names}}
		}
		return f.capped()
	}
	// group the names joined by "or" into one slot
	var groups [][]maFound
	for k, fd := range found {
		if k > 0 {
			between := rest[found[k-1].End:fd.At]
			if strings.Contains(" "+between+" ", " or ") && !strings.Contains(between, " and ") {
				groups[len(groups)-1] = append(groups[len(groups)-1], fd)
				continue
			}
		}
		groups = append(groups, []maFound{fd})
	}
	for _, g := range groups {
		allCounted := true
		for _, fd := range g {
			allCounted = allCounted && fd.CountKnown
		}
		if len(g) == 1 || allCounted {
			var s maSlot
			for _, fd := range g {
				c := fd.Count
				if !fd.CountKnown {
					c = 1
					if len(groups) == 1 && stated > 0 {
						c = stated // "makes two attacks with its claws": the one named attack makes them all
					}
				}
				s.Each = append(s.Each, maOption{fd.Name, c})
			}
			f.Slots = append(f.Slots, s)
			continue
		}
		s := maSlot{Pool: g[0].Count} // "two Bite or Slam attacks": the count is shared
		if !g[0].CountKnown {
			s.Pool = 1
			if len(groups) == 1 && stated > 0 {
				s.Pool = stated
			}
		}
		for _, fd := range g {
			s.Names = append(s.Names, fd.Name)
		}
		f.Slots = append(f.Slots, s)
	}
	// a total the text states that one named attack falls short of is that attack made the total times ("makes two attacks with its beak")
	if stated > 0 && len(f.Slots) == 1 && len(f.Slots[0].Each) == 1 && f.Slots[0].Each[0].Count < stated {
		f.Slots[0].Each[0].Count = stated
	}
	if stated > 0 && f.capacityMax() < stated {
		f.Problem = fmt.Sprintf("The Multiattack says %d attacks but names fewer (%d); the GM must make the attacks one by one by name. Nothing was rolled.", stated, f.capacityMax())
	}
	return f.capped()
}

// maOfKind: the attacks "makes two melee attacks" (or ranged) allows: those of that kind, else every one.
func maOfKind(low string, names []string, actions []monsterActionRow) []string {
	melee, ranged := strings.Contains(low, " melee "), strings.Contains(low, " ranged ")
	if melee == ranged {
		return names
	}
	var out []string
	for _, n := range names {
		for _, a := range actions {
			if strings.ToLower(stripUsage(a.Name)) == n && (rangedOnlyRe.MatchString(a.Desc) == ranged) {
				out = append(out, n)
				break
			}
		}
	}
	return out
}

// multiattackChosen: what a Multiattack request makes: the GM's declared composition (attacks), checked against the text before anything
// is rolled, else the text's plan. subs are the replacement options and uses the non-attack entries the declaration names. The one choice
// of every caller (the attack route, its preflight).
func multiattackChosen(desc string, actions []monsterActionRow, declared []string) (plan []monsterActionRow, subs, uses []string, problem string) {
	f := readMultiattack(desc, actions)
	if len(declared) == 0 {
		plan, problem = f.plan(actions, desc)
		return plan, nil, nil, problem
	}
	if len(declared) > maxMultiattackAttacks {
		return nil, nil, nil, multiattackOverCapProblem + "the declared composition is refused. The GM must resolve it."
	}
	attacks, subs, uses, unknown := f.splitParts(declared, actions)
	if unknown != "" {
		return nil, nil, nil, fmt.Sprintf("The Multiattack's text does not allow %q as one of its attacks. Nothing was rolled.", unknown)
	}
	if why := f.partsFit(attacks, subs, uses, true); why != "" {
		return nil, nil, nil, why + " Nothing was rolled."
	}
	if len(attacks) == 0 {
		return nil, nil, nil, "Those stand in place of the Multiattack's attacks: send each by its own name. Nothing was rolled."
	}
	for _, a := range attacks {
		for _, row := range actions {
			if strings.ToLower(stripUsage(row.Name)) == a {
				plan = append(plan, row)
				break
			}
		}
	}
	return plan, subs, uses, ""
}

// multiattackPlan: what a whole Multiattack sent without a declaration makes (readMultiattack's plan).
func multiattackPlan(desc string, actions []monsterActionRow) ([]monsterActionRow, string) {
	return readMultiattack(desc, actions).plan(actions, desc)
}

// useCount: how often a use is made, read from the words after its name ("twice", "thrice", "<word or digits> times"; none: once). A count
// that can't be read ("many times", "40 times", a bare "3") is the form's problem: nothing is rolled, the GM resolves it.
func (f *maForm) useCount(after, name string) int {
	words := strings.Fields(strings.Trim(after, " ,."))
	if len(words) == 0 {
		return 1
	}
	w := strings.Trim(words[0], ",.")
	switch w {
	case "twice":
		return 2
	case "thrice":
		return 3
	case "if", "and", "or", "to", "on":
		return 1
	}
	times := len(words) > 1 && strings.Trim(words[1], ",.") == "times"
	if c, ok := multiattackCountWord(w); ok && times && c >= 1 && c <= maxMultiattackAttacks {
		return c
	}
	if times || multiNumberRe.MatchString(w) {
		f.Problem = fmt.Sprintf("A Multiattack use count %q of %s is not readable; the GM must resolve it.", w, titleCase(name))
		return 0
	}
	return 1
}

// usesName: the form already uses entry n.
func (f maForm) usesName(n string) bool {
	for _, u := range f.Uses {
		if containsStr(u.Names, n) {
			return true
		}
	}
	return false
}

// wordIndex: where w stands in s at a word's start, -1 when nowhere.
func wordIndex(s, w string) int {
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], w)
		if i < 0 {
			return -1
		}
		i += from
		if i == 0 || !isNameByte(s[i-1]) {
			return i
		}
		from = i + 1
	}
	return -1
}

// capacityMax: the most attacks a reading of the slots makes.
func (f maForm) capacityMax() int {
	n := 0
	for _, s := range f.Slots {
		if s.Pool > 0 {
			n += s.Pool
			continue
		}
		most := 0
		for _, o := range s.Each {
			most = max(most, o.Count)
		}
		n += most
	}
	return n
}

func (f maForm) capped() maForm {
	if f.Problem == "" && f.capacityMax() > maxMultiattackAttacks {
		f.Problem = multiattackOverCapProblem + "the plan is refused. The GM must resolve it."
	}
	return f
}

// choice: the slot the GM has to choose ("" when the text leaves none). The same attack at two counts ("two Slam attacks, or ... three Slam
// attacks if it used Hasten") and a use instead of the attacks ("or uses Holy Burst twice") are no choice: the text's first reading is what a
// Multiattack sent whole makes, the other the GM names in attacks.
func (f maForm) choice() string {
	for _, s := range f.Slots {
		if (len(s.Each) > 1 && !s.oneName()) || (s.Pool > 0 && len(s.Names) > 1) {
			return "attacks"
		}
	}
	return ""
}

// oneName: every option of the slot is the same attack.
func (s maSlot) oneName() bool {
	for _, o := range s.Each {
		if o.Name != s.Each[0].Name {
			return false
		}
	}
	return len(s.Each) > 0
}

// plan: the attacks a whole Multiattack rolls when the GM names none: refused when the text leaves a choice of attacks (the GM declares it
// in attacks, or makes them one by one by name).
func (f maForm) plan(actions []monsterActionRow, desc string) ([]monsterActionRow, string) {
	if f.Problem != "" {
		return nil, f.Problem
	}
	if f.choice() != "" {
		return nil, "The Multiattack offers a choice between attacks (" + strings.TrimSpace(desc) + "); name the attacks in attacks, or make them one by one by name. Nothing was rolled."
	}
	var plan []monsterActionRow
	for _, row := range actions { // the stat block's order
		n := strings.ToLower(stripUsage(row.Name))
		for _, s := range f.Slots {
			count := 0
			if s.Pool > 0 && len(s.Names) == 1 && s.Names[0] == n {
				count = s.Pool
			}
			if len(s.Each) > 0 && s.oneName() && s.Each[0].Name == n {
				count = s.Each[0].Count // the text's first reading
			}
			for k := 0; k < count; k++ {
				plan = append(plan, row)
			}
		}
	}
	return plan, ""
}

// partsFit: attacks (names), substitutes (replacement options used) and uses (names) are, together, all or part of one reading of the
// Multiattack; exact asks for a whole reading (a declaration) rather than a part of one (attacks sent one by one).
func (f maForm) partsFit(attacks, subs, uses []string, exact bool) string {
	// the uses: each counted in a use slot; an Instead slot leaves no attack
	used := map[int]int{}
	instead := false
	for _, u := range uses {
		ok := false
		for k, slot := range f.Uses {
			if containsStr(slot.Names, u) && used[k] < slot.Count {
				used[k]++
				ok, instead = true, instead || slot.Instead
				break
			}
		}
		if !ok {
			return fmt.Sprintf("The Multiattack doesn't use %s (or not that many times).", titleCase(u))
		}
	}
	if instead {
		if len(attacks)+len(subs) > 0 {
			return "The Multiattack uses that instead of its attacks: it can't do both."
		}
		return ""
	}
	if f.HasRepl && len(subs) > f.Replace.Count {
		return fmt.Sprintf("The Multiattack can replace only %d of its attacks.", f.Replace.Count)
	}
	if !f.HasRepl && len(subs) > 0 {
		return "The Multiattack has no replacement."
	}
	// the attacks: some choice in each slot holds them (with the replaced ones taken out of the slots that hold the replaced attack)
	need := map[string]int{}
	for _, a := range attacks {
		need[a]++
	}
	var try func(k int, need map[string]int, room, subRoom int) bool
	try = func(k int, need map[string]int, room, subRoom int) bool {
		if k == len(f.Slots) {
			for _, c := range need {
				if c > 0 {
					return false
				}
			}
			if exact {
				return room == len(subs)
			}
			return room >= len(subs) && subRoom >= len(subs)
		}
		s := f.Slots[k]
		take := func(name string, count int) bool {
			n := copyCounts(need)
			got := min(n[name], count)
			n[name] -= got
			replaceable := count
			if f.Replace.Replaced != "" && !strings.EqualFold(f.Replace.Replaced, name) {
				replaceable = 0
			}
			left := count - got
			if exact && left > 0 && min(left, replaceable) < left {
				return false // a declaration names every attack the reading makes, but for the replaced ones
			}
			return try(k+1, n, room+left, subRoom+min(left, replaceable))
		}
		if s.Pool > 0 {
			n := copyCounts(need)
			got := 0
			for _, name := range s.Names {
				g := min(n[name], s.Pool-got)
				n[name] -= g
				got += g
			}
			left := s.Pool - got
			if exact && left > 0 && f.Replace.Replaced != "" {
				return false
			}
			return try(k+1, n, room+left, subRoom+left)
		}
		for _, o := range s.Each {
			if take(o.Name, o.Count) {
				return true
			}
		}
		return false
	}
	if !try(0, need, 0, 0) {
		if exact {
			return "The declared attacks are not one way the Multiattack can be made."
		}
		return "That attack is not a further part of the Multiattack this turn."
	}
	return ""
}

func copyCounts(m map[string]int) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// splitParts: names a request names, sorted into the Multiattack's attacks, its replacement options and its uses (unknown: the first not
// found, refused by the caller).
func (f maForm) splitParts(names []string, actions []monsterActionRow) (attacks, subs, uses []string, unknown string) {
	attackNames, useNames := maEntryNames(actions, true), maEntryNames(actions, false)
	for _, raw := range names {
		n := strings.ToLower(strings.TrimSpace(stripUsage(withoutIfAvailable(raw))))
		switch {
		case f.HasRepl && f.replaceNames(n):
			subs = append(subs, n)
		case containsStr(attackNames, n):
			attacks = append(attacks, n)
		case containsStr(useNames, n):
			uses = append(uses, n)
		default:
			if unknown == "" {
				unknown = raw
			}
		}
	}
	return
}

// replaceNames: n names one of the replacement's options (replaceRule.option, the one matcher of a "use").
func (f maForm) replaceNames(n string) bool {
	_, ok := f.Replace.option(nil, n)
	return ok
}
