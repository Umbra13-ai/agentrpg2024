package main

import (
	"regexp"
	"strconv"
	"strings"
)

// dashKindRe: the special speed a Dash names ("dash flying", "Dash with my swim speed", "climb-dash up the cliff").
var dashKindRe = regexp.MustCompile(`(?i)\b(fly|flying|flies|swim|swimming|climb|climbing)\b`)

// dashSpeedKind: "fly", "swim" or "climb" when the Dash's words name that speed, else "" (the Speed).
func dashSpeedKind(desc string) string {
	m := dashKindRe.FindStringSubmatch(desc)
	if m == nil {
		return ""
	}
	switch w := strings.ToLower(m[1]); {
	case strings.HasPrefix(w, "fl"):
		return "fly"
	case strings.HasPrefix(w, "sw"):
		return "swim"
	default:
		return "climb"
	}
}

// characterSpecialSpeed: the character's Fly, Swim or Climb Speed in feet, 0 when it has none: a form's stat block, spells (Fly 60,
// Gaseous Form 10, Spider Climb), worn items (Winged Boots, Ring of Swimming ...), Gift of the Depths, the Ring of Elemental Command
// (water) and Second-Story Work.
func characterSpecialSpeed(lobby, charID int, kind string) int {
	best := 0
	set := func(v int) {
		if v > best {
			best = v
		}
	}
	for _, m := range speedKindRe.FindAllStringSubmatch(characterFormSpeed(charID), -1) {
		if strings.EqualFold(m[1], kind) {
			n, _ := strconv.Atoi(m[2])
			set(n)
		}
	}
	switch kind {
	case "fly":
		if _, ok := buffEffect(lobby, charID, "fly"); ok {
			set(60)
		}
		if _, ok := buffEffect(lobby, charID, "winged_flight"); ok {
			set(30)
		}
		if _, ok := buffEffect(lobby, charID, "gaseous_form"); ok {
			set(10)
		}
	case "swim":
		if hasInvocation(charID, "gift-of-the-depths") {
			set(baseSpeed(charID))
		}
		if elementalSwim(charID) {
			set(60)
		}
		set(itemSpeeds(charID)["swim"])
	case "climb":
		set(itemSpeeds(charID)["climb"])
		if _, ok := buffEffect(lobby, charID, "spider_climb"); ok {
			set(baseSpeed(charID)) // Spider Climb: a Climb Speed equal to its Speed
		}
		if _, sub, level := subclassOf(charID); sub == "thief" && level >= 3 {
			set(baseSpeed(charID)) // Second-Story Work: a Climb Speed equal to its Speed
		}
	}
	return best
}

// dashSpeed: the feet a Dash adds (SRD 5.2.1 Dash: "If you have a special speed, such as a Fly Speed or Swim Speed, you can use that
// speed instead of your Speed when you take this action. You choose which speed to use each time you take it." SRD-GL-Dash-5/6). The
// Dash's words choose: one naming fly, swim or climb uses that speed when the character has it; otherwise the Speed. A Speed the
// character can't use (0) stays 0. The note says which speed was used, or why the named one wasn't.
func dashSpeed(lobby, charID, speed int, desc string) (int, string) {
	kind := dashSpeedKind(desc)
	if kind == "" || speed <= 0 {
		return speed, ""
	}
	special := characterSpecialSpeed(lobby, charID, kind)
	if special > 0 {
		special, _, _ = effectiveSpeed(lobby, charID, special) // the Speed's modifiers (halved, reduced ...) change this speed too
	}
	if special <= 0 {
		return speed, " (no " + titleCase(kind) + " Speed: the Dash uses your Speed)"
	}
	return special, " (your " + titleCase(kind) + " Speed)"
}
