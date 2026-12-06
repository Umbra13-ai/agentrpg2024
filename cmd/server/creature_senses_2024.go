package main

// A creature's own senses and light-bound traits, read from its stat block's wording (monsters and companions:
// creatureTraitsAndVitals), each read by the owner it belongs to:
//   - Darkvision unimpeded by magical Darkness (the SRD 5.2.1 devils' Senses line: "Darkvision 120 ft. (unimpeded by magical
//     Darkness)"): its Darkvision sees into Magical Darkness, read by piercesMagicalDarknessWithin / piercesMagicalDarkness
//     (monster_darkness_2024.go), the one sight model of that darkness;
//   - Sunlight Sensitivity ("While in sunlight, the kobold has Disadvantage on ability checks and attack rolls"; the variant "on
//     D20 Tests" covers saving throws too): read by attackSources, saveSources and the monster Hide action, while the creature
//     stands in sunlight (inSunlight: the scene's lighting set to sunlight by the GM, POST /api/campaigns/{id}/gm/set-lighting {"lighting":
//     "sunlight"}, and not inside Magical Darkness);
//   - the traits that are communication or a sense the server has no state for (telepathy, ferrous-metal scent, a mind link):
//     rows of monsterTraitRules marked GM, so the GM's stat block says plainly that they are the GM's.

import (
	"regexp"
	"strings"
)

// unimpededDarkvisionRe: a Senses line whose Darkvision magical Darkness doesn't impede.
var unimpededDarkvisionRe = regexp.MustCompile(`(?i)\bDarkvision\s+\d+\s*ft\.?\s*\(unimpeded by magical Darkness\)`)

// sunlightRe: Sunlight Sensitivity in a stat block; group 1 "D20 Tests" for the variant that covers saving throws.
var sunlightRe = regexp.MustCompile(`(?i)While in sunlight, the [^,]+? has Disadvantage on (?:ability checks and attack rolls|(D20 Tests))`)

// creatureHasTraitText: a trait of the creature (a monster or companion in this fight) matches the wording.
func creatureHasTraitText(lobbyID, id int, re *regexp.Regexp) (srdMonsterEntry, bool) {
	if id == 0 || (id > 0 && !isCompanionCombatID(id)) {
		return srdMonsterEntry{}, false
	}
	traits, _ := creatureTraitsAndVitals(lobbyID, id)
	for _, t := range traits {
		if re.MatchString(t.Text) {
			return t, true
		}
	}
	return srdMonsterEntry{}, false
}

// creatureUnimpededDarkvision: the creature's Darkvision sees into Magical Darkness (its stat block's Senses say so; a monster or
// companion of the fight).
func creatureUnimpededDarkvision(lobbyID, id int) bool {
	meta := creatureMetaOf(lobbyID, id)
	return meta != nil && unimpededDarkvisionRe.MatchString(meta.Senses)
}

// inSunlight: the creature stands in sunlight: the scene is sunlit (the GM's lighting) and it isn't inside Magical Darkness.
func inSunlight(lobbyID, id int) bool {
	if lobbyID <= 0 || id == 0 || sceneLighting(lobbyID) != "sunlight" {
		return false
	}
	return !magicalDarknessAt(lobbyID, id)
}

// lightPenalty: the Disadvantage a creature's own trait gives it while it is in some light: Trait (its name, the reason a roll shows),
// Light ("sunlight": inSunlight; "bright": Bright Light at the creature, sunlight included), and the rolls it covers. Read from the SRD
// wording (textLightPenalty: Sunlight Sensitivity, "on D20 Tests" covering saving throws too) or from a light_penalty mechanic the GM
// attached to a trait (monster_mechanics_2024.go); asked by attackSources, checkCtx.sources, saveSources and the monster Hide through
// lightPenaltyNow only.
type lightPenalty struct {
	Trait, Light           string
	Attacks, Checks, Saves bool
}

// textLightPenalty: the SRD wording of a trait's words as the text rules read them.
func textLightPenalty(t srdMonsterEntry) (lightPenalty, bool) {
	m := sunlightRe.FindStringSubmatch(rulesText(t))
	if m == nil {
		return lightPenalty{}, false
	}
	return lightPenalty{Trait: t.Name, Light: "sunlight", Attacks: true, Checks: true, Saves: strings.TrimSpace(m[1]) != ""}, true
}

// lightHolds: the creature is in that light now.
func lightHolds(lobbyID, id int, light string) bool {
	if lobbyID <= 0 {
		return false
	}
	switch light {
	case "sunlight":
		return inSunlight(lobbyID, id)
	case "dim_or_darkness": // Dim Light or Darkness at the creature (magical Darkness too)
		return monsterLightingAt(lobbyID, id) != "bright"
	case "darkness":
		at := monsterLightingAt(lobbyID, id)
		return at == "darkness" || at == "magical darkness"
	}
	return monsterLightingAt(lobbyID, id) == "bright"
}

// lightDefenseNow: the defense ("resistance", "immunity" or "vulnerability"; "" for none) the creature's own trait gives it against a damage
// type in the light it stands in now (a light_resistance mechanic the GM attached, monster_mechanics_2024.go); the monster damage rule
// (adjustMonsterDamage) asks it for every damage route at a creature of a fight.
func lightDefenseNow(at monsterAt, dtype string) string {
	if at.ID == 0 || at.Lobby <= 0 || (at.ID > 0 && !isCompanionCombatID(at.ID)) {
		return ""
	}
	traits, _ := creatureTraitsAndVitals(at.Lobby, at.ID)
	out := ""
	for _, t := range traits {
		m, ok := t.mechanic("light_resistance")
		if !ok || !lightHolds(at.Lobby, at.ID, m.str("light")) {
			continue
		}
		for _, d := range m.list("damage_types") {
			if strings.EqualFold(d, dtype) {
				if def := m.str("defense"); out == "" || def == "immunity" {
					out = def
				}
			}
		}
	}
	return out
}

// lightPenaltyNow: what the creature's light traits give it now (the rolls of every one whose light holds, their names joined).
func lightPenaltyNow(lobbyID, id int) lightPenalty {
	var out lightPenalty
	if id == 0 || (id > 0 && !isCompanionCombatID(id)) {
		return out
	}
	traits, _ := creatureTraitsAndVitals(lobbyID, id)
	for _, t := range traits {
		ps := []lightPenalty{}
		if p, ok := textLightPenalty(t); ok {
			ps = append(ps, p)
		}
		if p, ok := mechanicLightPenalty(t); ok {
			ps = append(ps, p)
		}
		for _, p := range ps {
			if !lightHolds(lobbyID, id, p.Light) {
				continue
			}
			if out.Trait == "" {
				out.Trait = p.Trait
			} else if !strings.Contains(out.Trait, p.Trait) {
				out.Trait += ", " + p.Trait
			}
			out.Attacks, out.Checks, out.Saves = out.Attacks || p.Attacks, out.Checks || p.Checks, out.Saves || p.Saves
		}
	}
	return out
}
