package main

// A spell that adds damage to its caster's hits on the creatures in its Emanation (SRD 5.2.1 Conjure Minor Elementals: "Until the spell ends,
// any attack you make deals an extra 2d8 damage when you hit a creature in the Emanation. This damage is Acid, Cold, Fire, or Lightning (your
// choice when you make the attack)"; owner, Nov 30). Which spells do it is read from their text (emanationRiderRe), never a list of names.
// The cast records it as a spell effect on its caster (kind emanationRiderKind, detail "dice|type": the slot's dice and the type the cast
// named), which ends with the caster's Concentration as every such effect does; hitRiderRules' row adds it to every attack route of the
// character: the target within the Emanation on the battle map (creatureDistance; without a map nothing is assumed and the cast says the GM
// adds it), the type the attack's words name (attackWords, set by handleAction), else the one the cast named.

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
)

const emanationRiderKind = "emanation_rider"

var (
	emanationRiderRe      = regexp.MustCompile(`(?i)any attack you make deals an extra (\d+d\d+) damage when you hit a creature in the Emanation`)
	emanationRiderTypesRe = regexp.MustCompile(`This damage is ((?:[A-Z][a-z]+, )+or [A-Z][a-z]+) \(your choice when you make the attack\)`)
)

// attackWords: the words of the request a character's attack is made in (handleAction scopes it), for a choice made "when you make the attack".
var attackWords sync.Map

// emanationRiderTypes: the damage types the spell offers on each hit (nil for a spell that isn't one).
func emanationRiderTypes(sp SRDSpell) []string {
	if !emanationRiderRe.MatchString(sp.Description) {
		return nil
	}
	m := emanationRiderTypesRe.FindStringSubmatch(sp.Description)
	if m == nil {
		return nil
	}
	var out []string
	for _, t := range regexp.MustCompile(`, or |, | or `).Split(m[1], -1) {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// castEmanationRider records the spell's rider on its caster as the cast is made; the cast's note ("" for a spell that isn't one).
func castEmanationRider(charID int, sp SRDSpell, slotLevel int, description string) string {
	types := emanationRiderTypes(sp)
	if types == nil {
		return ""
	}
	dice := emanationRiderRe.FindStringSubmatch(sp.Description)[1]
	if d, ok := sp.DamageAtSlotLevel[fmt.Sprint(slotLevel)]; ok {
		dice = d
	}
	chosen := typeNamedIn(description, types)
	addSpellEffect(lobbyOfChar(charID), charID, charID, sp.Name, emanationRiderKind, dice+"|"+chosen, 100, "", 0)
	how := fmt.Sprintf(" Each attack of yours that hits a creature within %d feet of you deals an extra %s damage of the type its words name (%s)", sp.AoESize, dice, strings.Join(types, ", "))
	if chosen != "" {
		how += ", else " + chosen
	} else {
		how += "; an attack that names none adds nothing"
	}
	return how + ". The server measures the distance on the battle map; without one, the GM adds it."
}

// emanationRiderDice: the rider of the attacker's hit on targetID ("" when it has none, the target is out of the Emanation or no map says).
func emanationRiderDice(attackerID, targetID int) (string, string) {
	lobby := lobbyOfChar(attackerID)
	var spell, detail string
	if db.QueryRow(`SELECT spell, COALESCE(detail,'') FROM spell_effects WHERE caster_id = $1 AND target_id = $1 AND kind = $2 ORDER BY id DESC LIMIT 1`,
		attackerID, emanationRiderKind).Scan(&spell, &detail) != nil {
		return "", ""
	}
	sp, ok := srdSpellsMemory[normalizeSpellSlug(spell)]
	if !ok {
		return "", ""
	}
	feet, known := creatureDistance(lobby, attackerID, targetID)
	if !known || feet > sp.AoESize {
		return "", ""
	}
	dice, chosen, _ := strings.Cut(detail, "|")
	words, _ := attackWords.Load(attackerID)
	if t := typeNamedIn(fmt.Sprint(words), emanationRiderTypes(sp)); t != "" {
		chosen = t
	}
	if dice == "" || chosen == "" {
		return "", ""
	}
	return dice, chosen
}
