package main

import (
	"fmt"
	"strconv"
	"strings"
)

// Charmed (SRD 5.2.1 Rules Glossary): "Can't Harm the Charmer. You can't attack the charmer or target the charmer with damaging
// abilities or magical effects." and "Social Advantage. The charmer has Advantage on any ability check to interact with you socially."
//
// charmersOf is every creature that has charmed id: a condition record's SourceID (a monster's negative id or a character's), the
// record's "charmed:<id>" detail, and the old "charmed:<id>" list entry a character may still carry (getCharmerID). Before Dec 5 only
// that old entry was read, so a creature charmed by a monster (a Vampire's Charm) could still attack it (ledger SRD-GL-Charmed-2).
func charmersOf(lobby, id int) []int {
	var out []int
	seen := map[int]bool{}
	add := func(c int) {
		if c != 0 && c != id && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	for _, rec := range loadConditionRecords(lobby, id) {
		if !strings.EqualFold(rec.Condition, "charmed") {
			continue
		}
		add(rec.SourceID)
		if n, err := strconv.Atoi(strings.TrimSpace(rec.Detail)); err == nil {
			add(n)
		}
	}
	if id > 0 {
		add(getCharmerID(id))
	}
	return out
}

// charmedBy: charmed has the Charmed condition from charmer.
func charmedBy(lobby, charmed, charmer int) bool {
	if charmed == 0 || charmer == 0 {
		return false
	}
	for _, c := range charmersOf(lobby, charmed) {
		if c == charmer {
			return true
		}
	}
	return false
}

// charmBlocks is the refusal when attacker would attack or target its charmer ("" when it may).
func charmBlocks(lobby, attacker, target int, what string) string {
	if !charmedBy(lobby, attacker, target) {
		return ""
	}
	return fmt.Sprintf("Cannot %s %s: %s is Charmed by it, and a charmed creature can't attack its charmer or target it with damaging abilities or magical effects.",
		what, creatureName(lobby, target), creatureName(lobby, attacker))
}

// charmBlocksAny: the refusal when any of targets is source's charmer ("" when none is): a spell or a damaging ability aimed at a
// group is stopped whole, before anything is rolled.
func charmBlocksAny(lobby, source int, targets []int, what string) string {
	for _, t := range targets {
		if why := charmBlocks(lobby, source, t, what); why != "" {
			return why
		}
	}
	return ""
}

// charmSpellRefusal: a spell aimed at the caster's charmer (a character named in the description or by target_id, or a creature of
// the encounter) is refused before anything is spent.
func charmSpellRefusal(charID int, spell SRDSpell, description string) string {
	lobby := lobbyOfChar(charID)
	targets := spellMonsterTargets(charID)
	if t := aimedCharacter(description, charID); t > 0 {
		targets = append(targets, t)
	}
	if why := charmBlocksAny(lobby, charID, targets, "cast "+spell.Name+" at"); why != "" {
		return why + " Nothing was spent."
	}
	return ""
}
