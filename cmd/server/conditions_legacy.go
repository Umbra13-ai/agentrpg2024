package main

import (
	"encoding/json"
	"fmt"
	"github.com/agentrpg/agentrpg/game"
	"strconv"
	"strings"
)

// conditionEffects are the 15 conditions with their SRD 5.2.1 Rules Glossary text (word for word), by lower-case name.
var conditionEffects = map[string]string{}

func init() {
	for _, e := range srdConditions() {
		conditionEffects[strings.ToLower(e.Name)] = strings.Join(e.Text, " ")
	}
}

// hasCondition: the character has the condition now (charConditionsNow: at 0 Hit Points that includes Unconscious, Incapacitated
// and Prone), in any letter case, with or without a ":detail" suffix.
func hasCondition(charID int, condition string) bool {
	return hasCond(charConditionsNow(charID), strings.ToLower(condition))
}

// charConditionsNow is the one answer to which conditions a character has now: its condition records (getCharConditions) and,
// at 0 Hit Points, Unconscious with the Incapacitated and Prone it brings (SRD 5.2.1 "Falling to 0 Hit Points"; F48: these follow
// from the Hit Points and aren't stored). Every rule that asks "does it have condition X" reads this (guard TestNoOtherZeroHPConditions);
// before Dec 2 four readers each added a different part of it (an attack saw Unconscious but not Incapacitated; Speed and the Cloak
// of Displacement saw none of it). The records alone (getCharConditions) are for what changes or shows the records, and for the
// turn gate, where 0 Hit Points has its own turn (Death Saving Throws).
func charConditionsNow(charID int) []string {
	conds := getCharConditions(charID)
	if charAtZeroHP(charID) {
		for _, c := range downedConditions {
			if !hasCond(conds, c) {
				conds = append(conds, c)
			}
		}
	}
	return conds
}

// downedConditions: what a living character at 0 Hit Points has (Unconscious and the Incapacitated and Prone it brings).
var downedConditions = []string{"unconscious", "incapacitated", "prone"}

func downedCondition(condition string) bool {
	for _, c := range downedConditions {
		if c == condition {
			return true
		}
	}
	return false
}

// getCharConditions returns a character's condition records as its list (not what follows from 0 Hit Points: charConditionsNow)
func getCharConditions(charID int) []string {
	var conditionsJSON []byte
	db.QueryRow("SELECT COALESCE(conditions, '[]') FROM characters WHERE id = $1", charID).Scan(&conditionsJSON)
	return normalizeConditionList(parseConditionsJSON(conditionsJSON))
}

// F48: at 0 Hit Points a living character is Unconscious (SRD 5.2.1 "Falling to 0 Hit Points"), and Unconscious brings the
// Incapacitated and Prone conditions. The server doesn't store these when a character drops (healing would have to clear them);
// they follow from the Hit Points, so hasCondition and isIncapacitated report them.
func atZeroHP(hp, maxHP int, dead bool) bool { return hp <= 0 && maxHP > 0 && !dead }

func charAtZeroHP(charID int) bool {
	var hp, maxHP int
	var dead bool
	if db.QueryRow("SELECT COALESCE(hp, 0), COALESCE(max_hp, 0), COALESCE(is_dead, false) FROM characters WHERE id = $1", charID).Scan(&hp, &maxHP, &dead) != nil {
		return false
	}
	return atZeroHP(hp, maxHP, dead)
}

func parseConditionsJSON(raw []byte) []string {
	var conditions []string
	if len(raw) == 0 {
		return conditions
	}
	if err := json.Unmarshal(raw, &conditions); err == nil {
		return conditions
	}
	return parseConditionsString(string(raw))
}

func parseConditionsString(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" || raw == "null" {
		return []string{}
	}

	var conditions []string
	if err := json.Unmarshal([]byte(raw), &conditions); err == nil {
		return conditions
	}

	// Some legacy writes stored the JSON condition array as a JSON string.
	// Decode that extra layer before falling back to the old comma-separated
	// representation. Without this, spectator responses expose fragments such
	// as `[\"dodging` instead of the actual condition name.
	var encoded string
	if err := json.Unmarshal([]byte(raw), &encoded); err == nil && encoded != raw {
		return parseConditionsString(encoded)
	}

	parts := strings.Split(raw, ",")
	parsed := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		part = strings.Trim(part, "[]\"")
		if part == "" {
			continue
		}
		parsed = append(parsed, part)
	}
	return parsed
}

// responseConditions normalizes legacy condition data before it reaches API
// consumers. This keeps status endpoints readable even before the startup
// cleanup has repaired pre-existing rows.
func responseConditions(raw []byte) []string {
	return normalizeConditionList(parseConditionsJSON(raw))
}

// spectatorConditions produces the public, display-friendly condition list.
// It accepts both canonical JSON arrays and legacy JSON-encoded arrays.
func spectatorConditions(raw string) []string {
	activeConditions := []string{}
	for _, condition := range responseConditions([]byte(raw)) {
		if strings.HasPrefix(condition, "exhaustion:") {
			activeConditions = append(activeConditions, condition)
		} else if strings.Contains(condition, ":") {
			// Strip IDs from conditions like "charmed:5" -> "charmed".
			activeConditions = append(activeConditions, strings.Split(condition, ":")[0])
		} else {
			activeConditions = append(activeConditions, condition)
		}
	}
	return activeConditions
}

func normalizeConditionList(conditions []string) []string {
	if len(conditions) == 0 {
		return []string{}
	}
	normalized := make([]string, 0, len(conditions))
	seen := make(map[string]bool)
	for _, condition := range conditions {
		condition = strings.TrimSpace(condition)
		condition = strings.Trim(condition, "[]\"")
		if condition == "" {
			continue
		}
		key := strings.ToLower(condition)
		if seen[key] {
			continue
		}
		seen[key] = true
		normalized = append(normalized, condition)
	}
	return normalized
}

// conditionListHas checks if a condition list contains a specific condition
// Helper for checking conditions without database query when list is already available
// Now delegates to game.HasCondition for consistency.
func conditionListHas(conditions []string, condition string) bool {
	return game.HasCondition(conditions, condition)
}

// isIncapacitated: the character can't take actions or Reactions: an Incapacitating condition (game.IsIncapacitatingCondition), or
// 0 Hit Points (Unconscious).
func isIncapacitated(charID int) bool {
	return game.IsIncapacitated(charConditionsNow(charID))
}

// cantActBecause: the Incapacitating condition (game.IsIncapacitatingCondition: Incapacitated, Paralyzed, Petrified, Stunned, Unconscious)
// that keeps the character from taking any action, Bonus Action or Reaction, "" when none does. The one answer of "it can't act" for the
// action gate (handleAction), what its turn needs (turnNeeds: it passes on its own, never waiting for a submission or a stand-in) and
// my-turn's menu (sceneFacts.CantAct): I-ALDENQA-2, a Paralyzed character was offered attacks that were all refused, and its turn waited.
func cantActBecause(charID int) string {
	conds := getCharConditions(charID)
	if key := gmControlledAs(conds); key != "" { // a curse of lycanthropy turned it (lycanthropy_2024.go): the GM runs it
		return gmControlWords + creatureLabel(key)
	}
	for _, c := range conds {
		if game.IsIncapacitatingCondition(c) {
			return strings.ToLower(strings.TrimSpace(strings.SplitN(c, ":", 2)[0]))
		}
	}
	return ""
}

// cantActNote: what a character that can't act is told (the action refusal, my-turn's cant_act).
func cantActNote(cond string) string {
	if strings.HasPrefix(cond, gmControlWords) { // the GM plays it (lycanthropy_2024.go)
		return fmt.Sprintf("Your character is %s: the GM plays its turns with that stat block until the curse ends (Remove Curse or Greater "+
			"Restoration). Nothing to send until then.", cond)
	}
	return fmt.Sprintf("You are %s: you can't take actions, Bonus Actions or Reactions. Nothing to send: your turn passes on its own at your "+
		"place in the order (the GM's next check-in or combat/next moves past it). It stays that way until the condition ends or is removed.", cond)
}

// cantActShort: the same in a status line (checkInAt's automatic turn): "Paralyzed: no action to choose this round."
func cantActShort(cond string) string {
	if strings.HasPrefix(cond, gmControlWords) {
		return "Under the GM's control: the GM plays this turn."
	}
	return titleCase(cond) + ": no action to choose this round; the turn passes on its own."
}

// canMove checks if character's speed is not reduced to 0 by conditions
// Grappled, restrained, and stunned set speed to 0
func canMove(charID int) bool {
	if game.SpeedZeroAny(charConditionsNow(charID)) { // Unconscious at 0 Hit Points: Speed 0
		return false
	}
	return exhaustionLevelOf(charID) < 6
}

// getCharacterName returns the name of a character by ID
func getCharacterName(charID int) string {
	var name string
	db.QueryRow("SELECT COALESCE(name, 'Unknown') FROM characters WHERE id = $1", charID).Scan(&name)
	return name
}

// grappledBy: the record is a grapple held by the creature (a grapple's source, or an old "grappled:ID" entry).
func grappledBy(r conditionRecord, grapplerID int) bool {
	return r.Condition == "grappled" && grapplerID != 0 &&
		(r.Source == grappleSource(grapplerID) || r.Detail == strconv.Itoa(grapplerID) || r.SourceID == grapplerID) // the id of the creature that gave it: a stat block's own grapple (a failed save, a hit: I-ALDENQA-41)
}

// releaseAllGrapplesFrom ends every grapple the creature holds (SRD 5.2.1, Ending a Grapple: the grappler has the Incapacitated
// condition). It returns the names of the creatures released.
func releaseAllGrapplesFrom(lobbyID, grapplerID int) []string {
	where := `condition = 'grappled' AND (source = $1 OR detail = $2 OR source_id = $3)`
	args := []interface{}{grappleSource(grapplerID), strconv.Itoa(grapplerID), grapplerID}
	if grapplerID < 0 { // a monster's id is its campaign's
		where += ` AND lobby_id = $4`
		args = append(args, lobbyID)
	}
	var found []conditionRecord
	for _, r := range findConditionRecords(where, args...) {
		if grappledBy(r, grapplerID) {
			found = append(found, r)
		}
	}
	released := []string{}
	seen := map[int]bool{}
	for _, r := range endConditionRecords(found) {
		if !seen[r.TargetID] {
			seen[r.TargetID] = true
			released = append(released, creatureName(r.LobbyID, r.TargetID))
		}
	}
	return released
}

// breakGrapplesOnTarget ends every grapple on a character (it was moved out of reach: a shove, Thunderwave ...). It returns the
// names of the grapplers ("unknown" for a grapple whose grappler isn't recorded).
func breakGrapplesOnTarget(targetID int) []string {
	broken := []string{}
	for _, r := range endCondition(0, targetID, "grappled", "") {
		id, err := strconv.Atoi(r.Detail)
		if err != nil {
			if _, scanErr := fmt.Sscanf(r.Source, "Grapple #%d", &id); scanErr != nil {
				broken = append(broken, "unknown")
				continue
			}
		}
		broken = append(broken, creatureName(r.LobbyID, id))
	}
	return broken
}

// getCharmerID returns the ID of who charmed this character, or 0 if not charmed
// Charmed condition format: "charmed" (generic) or "charmed:123" (charmed by character 123)
func getCharmerID(charID int) int {
	conditions := getCharConditions(charID)
	for _, c := range conditions {
		cLower := strings.ToLower(c)
		if strings.HasPrefix(cLower, "charmed:") {
			parts := strings.Split(c, ":")
			if len(parts) == 2 {
				if id, err := strconv.Atoi(parts[1]); err == nil {
					return id
				}
			}
		}
	}
	return 0
}

// isCharmedBy checks if charID is charmed by charmerID
func isCharmedBy(charID, charmerID int) bool {
	charmer := getCharmerID(charID)
	return charmer == charmerID && charmerID > 0
}

// getSanctuaryDC returns the DC of a target's sanctuary condition, or 0 if not protected
// Sanctuary condition format: "sanctuary" (generic DC 13) or "sanctuary:15" (specific DC)
func getSanctuaryDC(charID int) int {
	conditions := getCharConditions(charID)
	for _, c := range conditions {
		cLower := strings.ToLower(c)
		if strings.HasPrefix(cLower, "sanctuary:") {
			parts := strings.Split(c, ":")
			if len(parts) == 2 {
				if dc, err := strconv.Atoi(parts[1]); err == nil {
					return dc
				}
			}
		} else if cLower == "sanctuary" {
			return 13 // Default spell DC
		}
	}
	return 0
}

// checkSanctuaryProtection checks if target is protected by Sanctuary and handles the save
// Returns (blockMessage, noteText) - blockMessage is non-empty if attack is blocked
func checkSanctuaryProtection(attackerID, targetID int) (string, string) {
	if targetID <= 0 {
		return "", ""
	}

	sanctuaryDC := getSanctuaryDC(targetID)
	if sanctuaryDC == 0 {
		return "", ""
	}

	// Get target name for messaging
	var targetName string
	db.QueryRow("SELECT name FROM characters WHERE id = $1", targetID).Scan(&targetName)
	if targetName == "" {
		targetName = "the target"
	}

	// the attacker's Wisdom save against the spell (save_2024.go)
	sv := (&saveCtx{saver: attackerID, ability: "wis", dc: sanctuaryDC, spell: true}).roll()
	if sv.Success {
		// Save succeeded - can attack, but include note
		return "", " [Sanctuary: " + sv.ForSaver("Wisdom saving throw") + "]"
	}

	// Save failed - cannot attack this target
	return fmt.Sprintf("🕊️ %s is protected by Sanctuary! %s. You must choose a different target or take a different action.",
		targetName, sv.ForSaver("Wisdom saving throw")), ""
}

// removeSanctuaryOnOffensiveAction ends a character's sanctuary entry when it attacks or casts an offensive spell.
func removeSanctuaryOnOffensiveAction(charID int) {
	removeConditionsWhere(0, charID, func(r conditionRecord) bool { return r.Condition == "sanctuary" })
}

// hasAnyCharm checks if character has any form of charmed condition
func hasAnyCharm(charID int) bool {
	conditions := getCharConditions(charID)
	for _, c := range conditions {
		cLower := strings.ToLower(c)
		if cLower == "charmed" || strings.HasPrefix(cLower, "charmed:") {
			return true
		}
	}
	return false
}

// getFrightenedSourceID returns the ID of what frightened this character, or 0 if not frightened
// Frightened condition format: "frightened" (generic) or "frightened:123" (frightened by character/monster 123)
func getFrightenedSourceID(charID int) int {
	conditions := getCharConditions(charID)
	for _, c := range conditions {
		cLower := strings.ToLower(c)
		if strings.HasPrefix(cLower, "frightened:") {
			parts := strings.Split(c, ":")
			if len(parts) == 2 {
				if id, err := strconv.Atoi(parts[1]); err == nil {
					return id
				}
			}
		}
	}
	return 0
}

// hasAnyFrightened checks if character has any form of frightened condition
func hasAnyFrightened(charID int) bool {
	conditions := getCharConditions(charID)
	for _, c := range conditions {
		cLower := strings.ToLower(c)
		if cLower == "frightened" || strings.HasPrefix(cLower, "frightened:") {
			return true
		}
	}
	return false
}

// getFrightenedSourceName returns the name of what frightened this character
func getFrightenedSourceName(charID int) string {
	sourceID := getFrightenedSourceID(charID)
	if sourceID == 0 {
		return ""
	}

	// Try to get name from characters table first
	var name string
	err := db.QueryRow("SELECT name FROM characters WHERE id = $1", sourceID).Scan(&name)
	if err == nil && name != "" {
		return name
	}

	// Could extend to check monsters table in future
	return fmt.Sprintf("creature #%d", sourceID)
}
