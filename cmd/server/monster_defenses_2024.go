package main

// A stat block's defenses (code review R14, Nov 29): one reader of its Immunities, Resistances and Vulnerabilities lines. Damage defenses were
// a substring test ("piercing damage from weapons wielded by creatures under the effect of a bless spell" made the Rakshasa vulnerable to every
// Piercing hit; a capitalized type missed every defense) and a condition filed under damage immunities ("Charmed (except from its vampire
// master)", the Vampire Familiar) was never read as one. readDefenses splits a line into exact damage types, rules conditions and gated
// clauses (a type with words of when: applied only by an owner that can prove them, otherwise the GM's); monsterDefenseHow (the damage owners'
// adjustMonsterDamage, the Vorpal Sword) and catalogConditionImmune read it.

import (
	"fmt"
	"strings"
	"sync"
)

// damageTypeWords: the SRD 5.2.1 damage types.
var damageTypeWords = map[string]bool{"acid": true, "bludgeoning": true, "cold": true, "fire": true, "force": true, "lightning": true,
	"necrotic": true, "piercing": true, "poison": true, "psychic": true, "radiant": true, "slashing": true, "thunder": true}

// defenseEntry: one item of a defense line: a damage type, and the clause that gates it ("" when it always applies).
type defenseEntry struct {
	Type, Gate string
}

// readDefenses splits a defense line: types (exact, with a gate when the item says when it applies; "Bludgeoning, Piercing, and Slashing
// from nonmagical attacks" gates all three), and the rules conditions it names (a parenthetical qualifier kept for the GM).
func readDefenses(line string) (types []defenseEntry, conds []string) {
	for _, seg := range strings.Split(strings.ToLower(line), ";") {
		pieces := strings.FieldsFunc(strings.ReplaceAll(strings.ReplaceAll(seg, " and ", ","), " or ", ","), func(r rune) bool { return r == ',' })
		var segTypes []defenseEntry
		gate := ""
		for _, p := range pieces {
			p = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(p), "and "))
			if p == "" {
				continue
			}
			first := strings.Fields(p)[0]
			base := strings.TrimSpace(strings.SplitN(p, "(", 2)[0])
			switch {
			case damageTypeWords[first]:
				rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(p, first), " damage"))
				if rest != "" {
					gate = p
				}
				segTypes = append(segTypes, defenseEntry{Type: first})
			case isRuleCondition(base) || base == "exhaustion":
				conds = append(conds, base)
			default:
				types = append(types, defenseEntry{Gate: p}) // no damage type it names alone (a chosen type): the GM's
			}
		}
		for _, e := range segTypes {
			e.Gate = gate
			types = append(types, e)
		}
	}
	return types, conds
}

// defendsAgainst: the line holds an entry for the damage type that always applies.
func defendsAgainst(line, damageType string) bool {
	dt := strings.ToLower(strings.TrimSpace(damageType))
	types, _ := readDefenses(line)
	for _, e := range types {
		if e.Type == dt && e.Gate == "" {
			return true
		}
	}
	return false
}

// conditionsDefended: the rules conditions named in a stat block's condition immunities and, misfiled, its damage immunities.
func conditionsDefended(lines ...string) []string {
	var out []string
	for _, l := range lines {
		_, conds := readDefenses(l)
		out = append(out, conds...)
	}
	return out
}

// gatedDefensesFor: the gated clauses of a stat block's defenses that may bear on damage of this type: an entry gated on that type, or one
// that names no type alone (a type chosen for a trait).
func gatedDefensesFor(monsterKey, damageType string) []string {
	if monsterKey == "" || damageType == "" {
		return nil
	}
	var resist, immune, vuln string
	if monsterQueryRow(`SELECT COALESCE(damage_resistances,''), COALESCE(damage_immunities,''), COALESCE(damage_vulnerabilities,'') FROM monsters WHERE slug = $1`, monsterKey).
		Scan(&resist, &immune, &vuln) != nil {
		return nil
	}
	dt := strings.ToLower(strings.TrimSpace(damageType))
	var out []string
	for _, l := range []struct{ what, line string }{{"Immunities", immune}, {"Resistances", resist}, {"Vulnerabilities", vuln}} {
		types, _ := readDefenses(l.line)
		for _, e := range types {
			if e.Gate != "" && (e.Type == dt || e.Type == "") {
				out = append(out, l.what+": "+e.Gate)
			}
		}
	}
	return out
}

var gatedDefenseTold sync.Map // "lobby:monster:clause:round" -> true: told once a round

// noteGatedDefenses tells the GM (a GM notice: never in a player's reply) that the damage just dealt may meet a defense the server can't
// prove ("Piercing damage from weapons wielded by creatures under the effect of a Bless spell"), so it was dealt as plain damage; once a
// round per monster and clause.
func noteGatedDefenses(lobbyID, monsterID int, monsterKey, name, damageType string, dealt int) {
	for _, clause := range gatedDefensesFor(monsterKey, damageType) {
		key := fmt.Sprintf("%d:%d:%s:%d", lobbyID, monsterID, clause, currentRound(lobbyID))
		if _, told := gatedDefenseTold.LoadOrStore(key, true); told {
			continue
		}
		addGMNotice(lobbyID, fmt.Sprintf("%s took %d %s damage, dealt as plain damage. Its %s: the server can't tell whether that applies here. If it does, adjust the monster's Hit Points (POST /api/campaigns/{id}/gm/adjust-monster).",
			name, dealt, strings.ToLower(damageType), clause))
	}
}
