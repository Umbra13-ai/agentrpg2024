package main

// A saving throw a stat block writes as prose (the older books' layout, which GMs import: owner, Nov 25): "Any creature in that area
// must succeed on a DC 10 Constitution saving throw or be Blinded until the end of its next turn"; "... must make a DC 11 Constitution
// saving throw. On a failed save, the creature takes 7 (2d6) Radiant damage and is Blinded until the end of its next turn. On a
// successful save, the creature takes half as much damage". proseSaveForm writes it in the 2024 layout the save owner reads
// ("Constitution Saving Throw: DC 11, ... Failure: ... Success: Half damage."), at the top of parseSaveEffect, so every route that reads
// a save effect (an action, a trait, a death trigger, an aura) reads either layout (I-ALDENQA-40: the darklings' death traits rolled
// nothing). A radius "from it" is its Emanation.

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	// proseSaveSucceedRe: "must succeed on a DC 10 Constitution saving throw or be Blinded ..." (group 3: what a failure does)
	proseSaveSucceedRe = regexp.MustCompile(`(?i)\bmust succeed on a DC (\d+) ([A-Za-z]+) saving throw or ([^.]+)\.`)
	// proseSaveMakeRe: "must make a DC 11 Constitution saving throw" (its results in the sentences after it)
	proseSaveMakeRe = regexp.MustCompile(`(?i)\bmust make a DC (\d+) ([A-Za-z]+) saving throw\b`)
	// proseFailedRe, proseSuccessRe: "On a failed save, ..." and "On a successful save, ..."
	proseFailedRe  = regexp.MustCompile(`(?i)\bOn a failed save, ([^.]+)\.`)
	proseSuccessRe = regexp.MustCompile(`(?i)\bOn a successful save, ([^.]+)\.`)
	// proseRadiusRe: "in a 10-foot radius", the area around its creature (an Emanation), never a sphere at a point
	proseRadiusRe = regexp.MustCompile(`(?i)\b(\d+)-foot radius\b`)
	// proseIsCondRe: "and is Blinded", "be Blinded": the condition a failure gives, in the 2024 words
	proseIsCondRe = regexp.MustCompile(`(?i)\b(and )?(?:is|be) (blinded|charmed|deafened|frightened|grappled|incapacitated|paralyzed|petrified|poisoned|prone|restrained|stunned|unconscious)\b`)
	// proseTakesRe: "the creature takes " before a failure's damage
	proseTakesRe = regexp.MustCompile(`(?i)^(?:the creature|the target|it) takes `)
)

// proseSaveForm: the text with a prose saving throw written in the 2024 layout; the text as it is when it has none (or is already in it).
func proseSaveForm(text string) string {
	if mfxSaveRe.MatchString(text) {
		return text
	}
	var dc, ability, fail, succ string
	at := -1
	if m := proseSaveSucceedRe.FindStringSubmatchIndex(text); m != nil {
		dc, ability, fail, at = text[m[2]:m[3]], text[m[4]:m[5]], proseFailure(text[m[6]:m[7]]), m[0]
	} else if m := proseSaveMakeRe.FindStringSubmatchIndex(text); m != nil {
		dc, ability, at = text[m[2]:m[3]], text[m[4]:m[5]], m[0]
		if f := proseFailedRe.FindStringSubmatch(text); f != nil {
			fail = proseFailure(f[1])
		}
		if s := proseSuccessRe.FindStringSubmatch(text); s != nil {
			if low := strings.ToLower(s[1]); strings.Contains(low, "half as much damage") || strings.Contains(low, "half damage") {
				succ = "Half damage"
			}
		}
	}
	if at < 0 || fail == "" || !isAbilityName(ability) {
		return text
	}
	head := fmt.Sprintf("%s Saving Throw: DC %s", titleCase(strings.ToLower(ability)), dc)
	if r := proseRadiusRe.FindStringSubmatch(text); r != nil && !mfxEmanRe.MatchString(text) && !strings.Contains(strings.ToLower(text), "sphere") {
		head += fmt.Sprintf(", each creature in a %s-foot Emanation originating from it", r[1])
	}
	preface := text[:at]
	if i := strings.LastIndexAny(preface, ".!?"); i >= 0 { // the sentences before the save's ("When the darkling dies, ...")
		preface = preface[:i+1]
	} else {
		preface = ""
	}
	out := strings.TrimSpace(preface + " " + head + ". Failure: " + fail + ".")
	if succ != "" {
		out += " Success: " + succ + "."
	}
	return out
}

// proseFailure: what a prose failure does, in the 2024 words ("the creature takes 7 (2d6) Radiant damage and is Blinded until the end
// of its next turn" → "7 (2d6) Radiant damage, and the target has the Blinded condition until the end of its next turn").
func proseFailure(s string) string {
	s = proseTakesRe.ReplaceAllString(strings.TrimSpace(s), "")
	s = proseIsCondRe.ReplaceAllStringFunc(s, func(m string) string {
		p := proseIsCondRe.FindStringSubmatch(m)
		cond := titleCase(strings.ToLower(p[2]))
		if p[1] != "" {
			return ", and the target has the " + cond + " condition"
		}
		return "the target has the " + cond + " condition"
	})
	s = strings.ReplaceAll(s, " , and", ", and")
	if s != "" {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	return s
}

// isAbilityName: one of the six abilities, as a stat block names it.
func isAbilityName(s string) bool {
	switch strings.ToLower(s) {
	case "strength", "dexterity", "constitution", "intelligence", "wisdom", "charisma":
		return true
	}
	return false
}

// proseSaveSentence: a sentence of a prose saving throw (the verdict: the save owner reads it through proseSaveForm).
func proseSaveSentence(s string) bool {
	return proseSaveSucceedRe.MatchString(s) || proseSaveMakeRe.MatchString(s) || proseFailedRe.MatchString(s) || proseSuccessRe.MatchString(s)
}
