package main

// A character in a creature's form (owner, Dec 1: "whole stat block"): which stat block a character is in, and what of it replaces the
// character's, is answered here once, for every reader. The form itself is kept by the character form owner (wild_shape_2024.go:
// characters.wild_shape_form, takeForm / enterFormStats / leaveFormIn); its kind is kept in wild_shape_saved ("kind"). SRD 5.2.1:
//   - Wild Shape: "Your game statistics are replaced by the Beast's stat block, but you retain your creature type, Hit Points, Hit Point
//     Dice, Intelligence, Wisdom, and Charisma scores, class features, languages, and feats. You also retain your skill and saving throw
//     proficiencies ... If a skill or saving throw modifier in the Beast's stat block is higher than yours, use the one in the stat block."
//   - Polymorph: "The target's game statistics are replaced by the stat block of the chosen Beast, but the target retains its alignment,
//     personality, creature type, Hit Points, and Hit Point Dice." Every score, the saves and skills are the stat block's.
//   - A curse of lycanthropy: "it instead becomes a Werewolf under the GM's control and has 10 Hit Points": the creature whole, its type too;
//     only the Hit Points are the curse's.
// Every kind takes the stat block's Speed, senses, damage and condition defenses and attacks (readers: characterBaseSpeed, hasSwimSpeed,
// the flying check, getCharacterVision, applyDamageResistance, the condition immunity table, the attack plan formAttackPlan); the scores,
// saves, skills and type follow the kind (enterFormStats, saveModifier, checkBonus, characterCreatureType).

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// formKind: what of the stat block replaces the character's (stored as a number in wild_shape_saved's "kind").
type formKind int

const (
	formWildShape formKind = iota // keeps its Intelligence, Wisdom, Charisma, proficiencies (the higher modifier) and creature type
	formPolymorph                 // every score, save and skill is the stat block's; keeps its creature type
	formBecomes                   // the creature whole (a curse of lycanthropy), its type too
)

// charForm: the stat block a character is in.
type charForm struct {
	Key  string
	Kind formKind
}

// allScores: the stat block's six scores replace the character's (else only Strength, Dexterity and Constitution).
func (f charForm) allScores() bool { return f.Kind != formWildShape }

// ownProficiencies: the character's skill and save proficiencies still count, with the stat block's modifier when higher.
func (f charForm) ownProficiencies() bool { return f.Kind == formWildShape }

// takesType: the creature type is the stat block's.
func (f charForm) takesType() bool { return f.Kind == formBecomes }

// characterForm: the form a character is in, ok false when it is in none.
func characterForm(charID int) (charForm, bool) {
	if db == nil || charID <= 0 || isCompanionCombatID(charID) {
		return charForm{}, false
	}
	var key string
	var saved []byte
	if db.QueryRow(`SELECT COALESCE(wild_shape_form,''), COALESCE(wild_shape_saved,'{}') FROM characters WHERE id = $1`, charID).Scan(&key, &saved) != nil || key == "" {
		return charForm{}, false
	}
	var s map[string]int
	json.Unmarshal(saved, &s)
	return charForm{Key: key, Kind: formKind(s["kind"])}, true
}

// formStats: the parts of a stat block the readers of a form ask for (an SRD or a compendium stat block: monsterQueryRow).
type formStats struct {
	Speed                         int
	SpeedText, Senses             string
	Resist, Immune, Vulnerable    string
	ConditionImmune, CreatureType string
}

func formStatsOf(key string) (formStats, bool) {
	var s formStats
	err := monsterQueryRow(`SELECT COALESCE(speed,0), COALESCE(speed_text,''), COALESCE(senses,''), COALESCE(damage_resistances,''), COALESCE(damage_immunities,''),
		COALESCE(damage_vulnerabilities,''), COALESCE(condition_immunities,''), COALESCE(type,'') FROM monsters WHERE slug = $1`, key).
		Scan(&s.Speed, &s.SpeedText, &s.Senses, &s.Resist, &s.Immune, &s.Vulnerable, &s.ConditionImmune, &s.CreatureType)
	return s, err == nil
}

// characterFormStats: the stat block of the form a character is in.
func characterFormStats(charID int) (charForm, formStats, bool) {
	f, ok := characterForm(charID)
	if !ok {
		return f, formStats{}, false
	}
	s, ok := formStatsOf(f.Key)
	return f, s, ok
}

// characterFormSpeed: the form's Speed line ("" when the character is in no form).
func characterFormSpeed(charID int) string {
	if _, s, ok := characterFormStats(charID); ok {
		return s.SpeedText
	}
	return ""
}

// formVision: the form's senses as ranges (ok false when the character is in no form): its senses replace the character's.
func formVision(charID int) (darkvision, blindsight, truesight int, ok bool) {
	_, s, ok := characterFormStats(charID)
	if !ok {
		return 0, 0, 0, false
	}
	for _, m := range monsterVisionRe.FindAllStringSubmatch(s.Senses, -1) {
		n, _ := strconv.Atoi(m[2])
		switch strings.ToLower(m[1]) {
		case "darkvision":
			darkvision = max(darkvision, n)
		case "blindsight":
			blindsight = max(blindsight, n)
		case "truesight":
			truesight = max(truesight, n)
		}
	}
	return darkvision, blindsight, truesight, true
}

// formDamageDefense: the form's own defense against a damage type (the stat block's Immunities, Resistances, Vulnerabilities: the
// defenses reader, monster_defenses_2024.go).
func formDamageDefense(charID int, damageType string) (immune, resist, vulnerable bool) {
	_, s, ok := characterFormStats(charID)
	if !ok || damageType == "" {
		return false, false, false
	}
	return defendsAgainst(s.Immune, damageType), defendsAgainst(s.Resist, damageType), defendsAgainst(s.Vulnerable, damageType)
}

// formConditionImmune: the form's stat block is immune to the condition (catalogConditionImmune, the stat block reader every creature uses).
func formConditionImmune(charID int, cond string) bool {
	f, ok := characterForm(charID)
	return ok && catalogConditionImmune(f.Key, cond)
}

// formCreatureType: the creature type a form gives ("" when the character keeps its own).
func formCreatureType(charID int) string {
	if f, ok := characterForm(charID); ok && f.takesType() {
		return catalogCreatureType(f.Key)
	}
	return ""
}

// formAttackPlan: the attacks a character's Attack action makes in a form (Wild Shape, Polymorph, a curse's creature), read by the one
// Multiattack reader (readMultiattack, monster_multiattack_form_2024.go), as a monster's are. The attacks the description names, with their
// counts ("two Scratch attacks", "Scratch and Bite"), are the composition, checked against the Multiattack's text (a part of it is allowed:
// a creature may make fewer); none named: the text's plan, or the choice it leaves is asked for. Without a Multiattack, one attack: the one
// named, else the first.
func formAttackPlan(form, description string) ([]monsterActionRow, string) {
	meta := monsterMetaFor(form)
	if meta == nil {
		return nil, "your form's stat block can't be read."
	}
	rows, multi := monsterActionRows(meta)
	attackNames := maEntryNames(rows, true)
	if len(attackNames) == 0 {
		return nil, "your form has no attack in its stat block."
	}
	names := append(append([]string{}, attackNames...), maEntryNames(rows, false)...)
	sort.SliceStable(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	low := strings.ToLower(description)
	var claimed [][2]int
	var declared []string
	for _, fd := range maFind(low, names, &claimed) {
		n := 1
		if c, ok := maCountBefore(low, fd.At); ok && c > 0 {
			n = c
		}
		for k := 0; k < n && len(declared) <= maxMultiattackAttacks; k++ {
			declared = append(declared, fd.Name)
		}
	}
	row := func(n string) (monsterActionRow, bool) {
		for _, r := range rows {
			if strings.ToLower(stripUsage(r.Name)) == n {
				return r, true
			}
		}
		return monsterActionRow{}, false
	}
	if multi == "" {
		for _, d := range declared {
			if containsStr(attackNames, d) {
				r, _ := row(d)
				return []monsterActionRow{r}, ""
			}
		}
		r, _ := row(attackNames[len(attackNames)-1])
		for _, a := range rows { // the stat block's first attack
			if containsStr(attackNames, strings.ToLower(stripUsage(a.Name))) {
				r = a
				break
			}
		}
		return []monsterActionRow{r}, ""
	}
	f := readMultiattack(multi, rows)
	if len(declared) == 0 {
		if f.choice() != "" {
			return nil, fmt.Sprintf("your form's Multiattack leaves a choice (%s): name the attacks in description (\"two Scratch attacks\", \"Scratch and Bite\").", strings.TrimSpace(multi))
		}
		return f.plan(rows, multi)
	}
	attacks, subs, uses, unknown := f.splitParts(declared, rows)
	switch {
	case unknown != "":
		return nil, fmt.Sprintf("your form's Multiattack doesn't make %q.", unknown)
	case len(uses) > 0:
		return nil, fmt.Sprintf("%s isn't an attack: describe it for the GM (a declare).", titleCaseList(uses))
	}
	if why := f.partsFit(attacks, subs, nil, false); why != "" {
		return nil, why
	}
	var plan []monsterActionRow
	for _, d := range declared {
		if r, ok := row(d); ok {
			plan = append(plan, r)
		}
	}
	return plan, ""
}
