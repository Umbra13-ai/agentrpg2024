package main

// Targets by name (F249, Nov 11): the action's "target" field ("Kobold 4", as my-turn's situation.enemies shows it, or "-4", or a
// character's name) resolves to an id; a damage spell cast in combat with no target is refused (nothing spent) instead of printing
// damage it never applied.

import (
	"fmt"
	"strings"
)

// resolveTargetName: the id of the creature of this campaign called t (0 if none: campaignCreature, campaign_creature_2024.go), and
// the names of the fight's creatures for a refusal.
func resolveTargetName(lobbyID, charID int, t string) (int, []string) {
	names := combatantNames(lobbyID)
	if c, ok := campaignCreature(lobbyID, t); ok {
		return c.ID, names
	}
	return 0, names
}

// needsCreatureTarget: a damage spell aimed at one creature (an attack or a save), not an area, self or a weapon it creates.
func needsCreatureTarget(sp SRDSpell) bool {
	if sp.DamageDice == "" || sp.Healing != "" || sp.AoEShape != "" || strings.HasPrefix(strings.ToLower(sp.Range), "self") {
		return false
	}
	if spellsPlacedNotAimed[normalizeSpellSlug(sp.Name)] { // a weapon or an area it creates (target_rule_2024.go)
		return false
	}
	d := strings.ToLower(sp.Description)
	return sp.SavingThrow != "" || strings.Contains(d, "spell attack")
}

// combatantNamedIn: the monster the description names (the longest name that appears, so "Kobold 10" isn't "Kobold 1"); 0 if none.
func combatantNamedIn(lobbyID int, desc string) int {
	d := strings.ToLower(desc)
	best, bestLen := 0, 0
	for _, e := range combatEntries(lobbyID) {
		if m, _ := e["is_monster"].(bool); !m {
			continue
		}
		nm := strings.ToLower(fmt.Sprint(e["name"]))
		if nm != "" && len(nm) > bestLen && wordIn(d, nm) {
			best, bestLen = asInt(e["id"]), len(nm)
		}
	}
	return best
}

// wordIn: s appears in d as whole words.
func wordIn(d, s string) bool {
	for from := 0; ; {
		i := strings.Index(d[from:], s)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(s)
		okL := i == 0 || !isAlnum(d[i-1])
		okR := end >= len(d) || !isAlnum(d[end])
		if okL && okR {
			return true
		}
		from = i + 1
	}
}

func isAlnum(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }

// storyTarget: outside a fight a cast's "target" that names no creature of the campaign is a story NPC (Carlon, ticket #18): the
// name is kept as free text in the description, "(target: Carlon)", for the GM to rule on, as a cast with the NPC named in its
// description always was. A description that already names it is left as it is.
func storyTarget(desc, t string) string {
	t = strings.TrimSpace(t)
	if t == "" || strings.Contains(strings.ToLower(desc), strings.ToLower(t)) {
		return desc
	}
	return strings.TrimSpace(desc + " (target: " + t + ")")
}

// takesStoryTarget: the actions whose "target" may name a story character outside a fight (no combatant by that name): a spell cast at
// an NPC (ticket #18), and every act aimed at a creature (an Influence urging "the travelers", an attack on a bandit; owner, Dec 13).
// The name goes to the GM in the description.
func takesStoryTarget(action string) bool {
	a := canonicalAction(action)
	t, _ := lookupActionType(a)
	return a == "cast" || t.Target // every act aimed at a creature: outside a fight a story character is one (target_rule_2024.go)
}

// noTargetHere: the refusal of a "target" that names no creature, with the names there are, or, with none (no fight), the form
// that works: name who in description.
func noTargetHere(t string, names []string) string {
	if len(names) == 0 {
		return fmt.Sprintf("no creature called %q here: nobody is in a fight now. Leave target out and name who in description", t)
	}
	return fmt.Sprintf("no creature called %q in this fight (%s)", t, strings.Join(names, ", "))
}

// casterNameAimed: the text before the caster's own name aims the spell at it: "on", "to", "at", "upon", "for", "target:", "targets",
// "and", "heal", "bless" or a list's comma just before it. At a sentence's start, or after anything else, the name is the one
// acting ("Brisa climbs up beside him"), not the target (ticket #19).
func casterNameAimed(before string) bool {
	b := strings.TrimRight(before, " ")
	if strings.HasSuffix(b, ",") || strings.HasSuffix(b, "&") {
		return true
	}
	b = strings.TrimRight(b, ":")
	f := strings.Fields(b)
	if len(f) == 0 {
		return false
	}
	switch f[len(f)-1] {
	case "on", "to", "at", "for", "upon", "onto", "target", "targets", "targeting", "and", "heal", "heals", "healing", "bless", "blesses", "aid", "including":
		return true
	}
	return false
}
