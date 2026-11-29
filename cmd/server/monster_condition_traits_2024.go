package main

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/agentrpg/agentrpg/game"
)

// A creature's own traits that change how other creatures act against it (SRD 5.2.1 Steam Mephit, Blurred Form), and the stat block
// of a monster or companion of the fight that those readers share.

// blurredFormRe: a creature's trait that makes attack rolls against it have Disadvantage ("Attack rolls against the mephit are made with
// Disadvantage unless the mephit has the Incapacitated condition": Steam Mephit, Blurred Form).
var blurredFormRe = regexp.MustCompile(`Attack rolls against the [a-z -]+ are made with Disadvantage(?: unless the [a-z -]+ has the Incapacitated condition)?\.?$`)

// blurredHaveRe: the same trait in the 2024 Monster Manual's and the adventures' words ("Attack rolls against the quickling have
// Disadvantage unless the quickling has the Incapacitated condition or its speed is 0": owner, Nov 25; I-ALDENQA-5, -6). Its exceptions
// are read from the trait's own words: the Incapacitated condition, a Speed of 0.
var blurredHaveRe = regexp.MustCompile(`(?i)^Attack rolls against (?:the [a-z' -]+|it) have Disadvantage\b`)

// speedZeroExceptRe: a trait's exception while its creature's Speed is 0 ("... or its speed is 0").
var speedZeroExceptRe = regexp.MustCompile(`(?i)\bits speed is 0\b`)

// attackedWithDisadvantage: the name of the target's trait that gives attack rolls against it Disadvantage now ("" when none): the SRD
// wording (blurredFormRe) or an attached attacked_with_disadvantage mechanic; the Incapacitated exception holds for every condition that
// includes Incapacitated. An attackSources row reads it.
func attackedWithDisadvantage(lobbyID, targetID int, targetConds []string) string {
	meta := creatureMetaOf(lobbyID, targetID)
	if meta == nil {
		return ""
	}
	for _, t := range meta.Traits {
		var excepted []string
		atSpeedZero := false
		if m, ok := t.mechanic("attacked_with_disadvantage"); ok { // a GM's attached mechanic (monster_mechanics_2024.go; GM doc B3)
			if b, set := m["unless_incapacitated"].(bool); !set || b {
				excepted = append(excepted, "incapacitated")
			}
			atSpeedZero, _ = m["unless_speed_zero"].(bool)
		} else if !isBlurTrait(t.Text) {
			continue
		}
		words, zero := traitExceptions(t.Text) // the trait's own words, whatever an attached mechanic says (I-ALDENQA-5, -45)
		excepted, atSpeedZero = append(excepted, words...), atSpeedZero || zero
		if exceptedNow(excepted, targetConds) {
			return ""
		}
		if atSpeedZero && creatureSpeedZero(lobbyID, targetID, targetConds) { // the speed owner's answer (speed_owner_2024.go)
			return ""
		}
		return t.Name
	}
	return ""
}

// isBlurTrait: a trait that gives attack rolls against its creature Disadvantage, in the SRD's words or the 2024 ones (the reader
// attackedWithDisadvantage applies; the stat block's verdict reads it through monsterTraitRules).
func isBlurTrait(text string) bool {
	first := strings.TrimSpace(entrySentencesFirst(text))
	return blurredHaveRe.MatchString(first) || blurredFormRe.MatchString(first)
}

// entrySentencesFirst: a text's first sentence.
func entrySentencesFirst(text string) string {
	if s := entrySentences(text); len(s) > 0 {
		return s[0]
	}
	return text
}

// traitExceptions: when a trait's own words stop it, read in any letter case: every rules condition named in a clause that excepts
// ("unless the quickling is incapacitated or restrained", "unless it has the Incapacitated condition", "This trait is suppressed while
// the displacer beast has the Incapacitated condition", "It can't use this trait if it has the Incapacitated condition": I-ALDENQA-5,
// -6, -45) and a Speed of 0 ("or its speed is 0"). The blur and the Evasion owners read it.
func traitExceptions(text string) (conds []string, speedZero bool) {
	low := strings.ToLower(text)
	for _, s := range entrySentences(low) {
		at := -1
		for _, marker := range []string{"unless", "suppressed", "can't use this trait", "can’t use this trait", "cannot use this trait"} {
			if k := strings.Index(s, marker); k >= 0 && (at < 0 || k < at) {
				at = k
			}
		}
		if at < 0 {
			continue
		}
		clause := s[at:]
		for _, w := range strings.FieldsFunc(clause, func(r rune) bool { return !unicode.IsLetter(r) }) {
			if ruleConditions[w] && !containsStr(conds, w) {
				conds = append(conds, w)
			}
		}
		speedZero = speedZero || speedZeroExceptRe.MatchString(clause)
	}
	return conds, speedZero
}

// exceptedNow: the creature has a condition the trait's words except it for (Incapacitated: every condition that includes it).
func exceptedNow(excepted, targetConds []string) bool {
	for _, ex := range excepted {
		for _, c := range targetConds {
			base, _ := splitConditionEntry(c)
			if base == ex || (ex == "incapacitated" && game.IsIncapacitatingCondition(base)) {
				return true
			}
		}
	}
	return false
}

// creatureMetaOf: the stat block of a monster of the fight or of an active companion (nil for a character).
func creatureMetaOf(lobbyID, id int) *monsterMeta {
	if isCompanionCombatID(id) {
		c, ok := activeCompanionInCampaign(lobbyID, id)
		if !ok {
			return nil
		}
		return monsterMetaFor(c.Form)
	}
	if id < 0 {
		_, meta, _ := monsterCombatant(lobbyID, id)
		return meta
	}
	return nil
}
