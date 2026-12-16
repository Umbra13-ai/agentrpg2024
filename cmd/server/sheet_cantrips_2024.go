package main

// The character sheet's damage cantrips (owner, Dec 14 2026: the sheet's "Weapons & Damage Cantrips" list shows the character's damage
// cantrips before its weapons, on the phone and the desktop). Every number is the one a cast uses: the spell modifier (spellModFor),
// the attack bonus and save DC (spellAttackWith, spellDCWith), the damage at the character's level (game.ScaledCantripDamage),
// Eldritch Blast's beams (beamPlan) and what features add to each damage roll (potentSpellcastingBonus, agonizingBlastBonus,
// spellOneRollBonus).

import (
	"fmt"
	"html"
	"sort"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// damageCantripActions: the cantrips the character has (spellsHeld) that deal damage when cast, as sheet rows, by name, escaped for
// the page. The tag beside "Cantrip" is the beam count, or where an origin cantrip comes from ("Infernal legacy").
func damageCantripActions(charID int) []previewAction {
	var class string
	var level, intl, wis, cha int
	if db.QueryRow(`SELECT class, level, intl, wis, cha FROM characters WHERE id = $1`, charID).Scan(&class, &level, &intl, &wis, &cha) != nil {
		return nil
	}
	origins := originSpellsOf(charID)
	var out []previewAction
	for slug := range spellsHeld(charID) {
		sp, ok := srdSpellsMemory[slug]
		if !ok || sp.Level != 0 || sp.DamageDice == "" || castDealsNoDamage(slug) {
			continue
		}
		mod := spellModFor(charID, slug, class, intl, wis, cha)
		dice := sp.DamageDice
		if len(sp.DamageAtCharLevel) > 0 {
			dice = game.ScaledCantripDamage(sp.DamageAtCharLevel, level)
		}
		flat := potentSpellcastingBonus(charID, class, level, 0) + agonizingBlastBonus(charID, slug)
		note := ""
		if beams, beamDice, _ := beamPlan(slug, 0, 0, level); beams > 0 {
			dice = beamDice
			if beams > 1 {
				note = fmt.Sprintf("%d beams", beams)
			}
		} else {
			flat += spellOneRollBonus(charID, slug, sp).Total() // a spell of beams adds it to one beam only, so the row leaves it out
		}
		if os, isOrigin := origins[slug]; isOrigin && note == "" {
			note = os.Source
		}
		dmg := dice
		if flat > 0 {
			dmg += fmt.Sprintf(" + %d", flat)
		}
		dmg = strings.TrimSpace(dmg + " " + strings.ToLower(sp.DamageType))
		hit, detail := "", ""
		switch {
		case isSpellAttack(sp):
			hit = signedBonus(spellAttackWith(charID, level, mod))
			detail = fmt.Sprintf("Spell attack: spellcasting modifier %s, proficiency %s", signedBonus(mod), signedBonus(game.ProficiencyBonus(level)))
		case sp.SavingThrow != "":
			key := saveAbilityKey(sp.SavingThrow)
			ab := strings.ToUpper(key[:1]) + key[1:]
			hit = fmt.Sprintf("DC %d %s", spellDCWith(charID, class, level, mod), ab)
			detail = fmt.Sprintf("The target makes a %s saving throw against your spell save DC, spellcasting modifier %s", ab, signedBonus(mod))
		}
		rng := strings.Replace(sp.Range, " feet", " ft.", 1) // "120 feet" as the weapon rows say it, "120 ft."
		if rng != "" {
			detail += " · range " + rng
		}
		e := html.EscapeString
		out = append(out, previewAction{Name: e(sp.Name), Hit: e(hit), Detail: e(detail), Dmg: e(dmg), Range: e(rng), Notes: e(note), Cantrip: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
