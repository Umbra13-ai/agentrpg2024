package main

import "strings"

// castsInAnAction: the spell's casting time is an action ("Action", "1 action", or "Action or Ritual": a ritual spell is still cast
// in an action). The one reading for every rule that asks for "a casting time of an action": a readied spell (SRD 5.2.1 Ready), War
// Caster's Reactive Spell, the Wizard's spellbook choices and the level 1-2 spells a feature picks. A Bonus Action or a Reaction is
// not an action.
func castsInAnAction(sp SRDSpell) bool {
	ct := strings.ToLower(strings.TrimSpace(sp.CastingTime))
	return strings.HasPrefix(ct, "action") || strings.HasPrefix(ct, "1 action")
}
