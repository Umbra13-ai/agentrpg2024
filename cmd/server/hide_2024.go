package main

// The Hide action (SRD 5.2.1 Rules Glossary): a DC 15 Dexterity (Stealth) check, made while Heavily Obscured or behind Three-Quarters
// Cover or Total Cover and out of any enemy's line of sight. On a success the character is hidden (it has the Invisible condition
// while hidden) and the check's total is the DC for a Wisdom (Perception) check to find it. Whether there is anywhere to hide is
// the GM's call: a thief in the middle of a bright, empty room can't hide whatever the roll, so the GM can overrule a success.

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

const hideDC = 15

// attemptHide rolls the Hide action for a character and marks it hidden on a success. label is how the action is named in the reply
// ("Hide", "Cunning Action (Hide)").
func attemptHide(charID int, label string) actionOutcome {
	var dex, level int
	var class string
	db.QueryRow(`SELECT dex, level, class FROM characters WHERE id = $1`, charID).Scan(&dex, &level, &class)
	mod, prof, profNote, reliable := checkBonus(charID, class, level, "stealth", dex)
	lobby := lobbyOfChar(charID)
	guide, guideNote := guidanceBonus(lobby, charID, "stealth")
	pwt, pwtNote := buffStealthBonus(charID) // Pass without Trace +10
	guide += pwt
	notes := guideNote + pwtNote
	// What gives the check Advantage or Disadvantage has one owner (check_2024.go): conditions, riders, armor, Boots of Elvenkind, travel
	// pace, Foresight, Enhance Ability, Reduce ...; they cancel to one d20
	res := checkCtx{lobby: lobby, who: charID, ability: "dex", skill: "stealth"}.rollWith(checkAfter{Bonus: mod + prof + guide, DC: hideDC, Reliable: reliable})
	total, roll, rtNote := res.Total, res.D20, ""
	if d := res.dice(); d != fmt.Sprintf("d20(%d)", res.D20) {
		rtNote = "; " + d
	}
	removeCondition(charID, "hidden")
	if total < hideDC {
		db.Exec(`UPDATE characters SET hide_dc = 0 WHERE id = $1`, charID)
		return actionDone(fmt.Sprintf("🙈 %s: Dexterity (Stealth)%s %d (d20: %d%s%s). Not hidden: the check needs %d.", label, profNote, total, roll, rtNote, notes, hideDC))
	}
	addCharacterCondition(charID, "hidden") // the condition owner
	db.Exec(`UPDATE characters SET hide_dc = $1 WHERE id = $2`, total, charID)
	return actionDone(fmt.Sprintf("🙈 %s: Dexterity (Stealth)%s %d (d20: %d%s%s). Hidden, if there is somewhere to hide: you must be Heavily Obscured or behind Three-Quarters or Total Cover and out of every enemy's line of sight, and the GM can rule that there isn't. "+
		"While hidden you have the Invisible condition; a Wisdom (Perception) check of %d finds you. You stop being hidden if you make a sound louder than a whisper, an enemy finds you, you make an attack roll or cast a spell with a Verbal component.",
		label, profNote, total, roll, rtNote, notes, total))
}

// hideLightGateRe: a Hide that a stat block allows only in some light ("While in Dim Light or Darkness, the shadow takes the Hide
// action").
var hideLightGateRe = regexp.MustCompile(`(?i)\bWhile in (Dim Light or Darkness|Dim Light)\b`)

// attemptMonsterHide rolls the Hide action a monster's stat block entry takes: the entry's light condition first (the light at the
// monster's square: monsterLightingAt), then a DC 15 Dexterity (Stealth) check (its Stealth skill, else its Dexterity modifier;
// Pass without Trace +10; Disadvantage in sunlight with Sunlight Sensitivity). On a success it is hidden (the hidden condition: the
// attack roll owner reads it as an unseen attacker until it makes an attack roll). Where there is nowhere to hide is the GM's call,
// as for a character (POST /api/campaigns/{id}/gm/overrule-hide ends it).
func attemptMonsterHide(r *http.Request, lobbyID, monsterID int, name, entryName, text string, apply bool) string {
	if m := hideLightGateRe.FindStringSubmatch(text); m != nil {
		light := monsterLightingAt(lobbyID, monsterID)
		allowed := map[string]bool{"dim": strings.Contains(strings.ToLower(m[1]), "dim"),
			"darkness": strings.Contains(strings.ToLower(m[1]), "darkness"), "magical darkness": strings.Contains(strings.ToLower(m[1]), "darkness")}
		if !allowed[light] {
			// a stop before anything was rolled (blockedBeforeRoll): answered as a refusal, the turn's Bonus Action given back (I-ALDENQA-42)
			return strings.Join(blockedBeforeRoll(r, fmt.Sprintf("%s can't use %s: it can take this Hide only while in %s, and it stands in %s light. Nothing was rolled.", name, entryName, m[1], light)), "")
		}
	}
	if !apply {
		return fmt.Sprintf("%s would use %s: the Hide action, a DC %d Dexterity (Stealth) check. Nothing was rolled.", name, entryName, hideDC)
	}
	bonus := monsterCheckBonus(lobbyID, monsterID, "stealth", "dex") // its Stealth, less what a reduction of its Dexterity took
	notes := ""
	if passWithoutTraceOn(lobbyID, monsterID) {
		bonus += 10
		notes += " [Pass without Trace +10]"
	}
	// What gives the check Advantage or Disadvantage has one owner (check_2024.go): Poisoned, Frightened, riders, Sunlight Sensitivity ...
	why := checkCtx{lobby: lobbyID, who: monsterID, ability: "dex", skill: "stealth"}.sources()
	d, _, _, _ := rollCheckD20(why.Advantage(), why.Disadvantage())
	switch {
	case why.Advantage() && why.Disadvantage():
		notes += " [Advantage (" + strings.Join(why.Adv, ", ") + ") and Disadvantage (" + strings.Join(why.Dis, ", ") + ") cancel]"
	case why.Disadvantage():
		notes += " [" + strings.Join(why.Dis, ", ") + ": Disadvantage]"
	case why.Advantage():
		notes += " [" + strings.Join(why.Adv, ", ") + ": Advantage]"
	}
	bonus -= why.Penalty // Exhaustion (-2 per level on a D20 Test) and a die subtracted from the check
	total := d + bonus
	endCondition(lobbyID, monsterID, "hidden", "")
	if total < hideDC {
		return fmt.Sprintf("%s uses %s: the Hide action, Dexterity (Stealth) %d (d20: %d %+d%s). Not hidden: the check needs %d.", name, entryName, total, d, bonus, notes, hideDC)
	}
	addCondition(lobbyID, monsterID, condAdd{Condition: "hidden", Source: fmt.Sprintf("%s, Stealth %d", entryName, total)}) // the total is the DC to find it (hideTotalOf)
	return fmt.Sprintf("%s uses %s: the Hide action, Dexterity (Stealth) %d (d20: %d %+d%s). Hidden, if there is somewhere to hide (Heavily Obscured, or Three-Quarters or Total Cover out of every enemy's sight; the GM can rule there isn't): it has the Invisible condition while hidden, and a Wisdom (Perception) check of %d finds it. It stops being hidden when it makes an attack roll.",
		name, entryName, total, d, bonus, notes, total)
}

// hideStealthRe: a monster's hidden record keeps its Hide total in its Source ("Shadow Stealth, Stealth 17").
var hideStealthRe = regexp.MustCompile(`Stealth (\d+)$`)

// hideTotalOf: the creature's Hide total, the DC of a Wisdom (Perception) check to find it (SRD 5.2.1 Hide: "Make note of your
// check's total"; SRD-GL-Hide-4): a character's hide_dc, a monster's from its hidden record. 0 when it isn't hidden or isn't known.
func hideTotalOf(lobby, id int) int {
	if id > 0 && !isCompanionCombatID(id) {
		var dc int
		db.QueryRow(`SELECT COALESCE(hide_dc, 0) FROM characters WHERE id = $1`, id).Scan(&dc)
		if !hasCondition(id, "hidden") {
			return 0
		}
		return dc
	}
	for _, r := range loadConditionRecords(lobby, id) {
		if r.Condition == "hidden" {
			if m := hideStealthRe.FindStringSubmatch(r.Source); m != nil {
				n, _ := strconv.Atoi(m[1])
				return n
			}
		}
	}
	return 0
}

// searchFindsHidden: a character's Search with Wisdom (Perception) in a fight finds each hidden monster whose Hide total the check
// meets: it is no longer hidden (SRD-GL-Hide-4). Monsters with higher totals stay hidden and unnamed. The GM can still rule that one
// was out of sight.
func searchFindsHidden(lobby, searcher, total int) string {
	if lobby == 0 || !inActiveCombat(lobby) {
		return ""
	}
	var found []string
	for _, e := range combatEntries(lobby) {
		id := asInt(e["id"])
		if id >= 0 {
			continue
		}
		if dc := hideTotalOf(lobby, id); dc > 0 && total >= dc {
			endHidden(lobby, id)
			found = append(found, fmt.Sprintf("%s (its Stealth %d)", creatureName(lobby, id), dc))
		}
	}
	if len(found) == 0 {
		return ""
	}
	return " Found: " + strings.Join(found, ", ") + ": no longer hidden."
}

// endHidden: the creature is no longer hidden (it made an attack roll: SRD 5.2.1 Hide).
func endHidden(lobbyID, id int) {
	if id > 0 && !isCompanionCombatID(id) {
		if removeCondition(id, "hidden") {
			db.Exec(`UPDATE characters SET hide_dc = 0 WHERE id = $1`, id)
		}
		return
	}
	endCondition(lobbyID, id, "hidden", "")
}

// soundEndsHidden (SRD 5.2.1 Hide: the condition ends "if you make a sound louder than a whisper ... or cast a spell that has a
// Verbal component"; ledger SRD-GL-Hide-5): a hidden character's cast of a spell with V (not made Subtle), or its words said aloud
// with speak (unless it whispers), ends its hiding. Before Dec 5 only an attack roll did.
func soundEndsHidden(lobbyID, charID int, action, slug, description string, features []string) string {
	if charID <= 0 || !hasCondition(charID, "hidden") {
		return ""
	}
	low := strings.ToLower(description)
	switch action {
	case "cast":
		key := strings.ToLower(strings.TrimSpace(slug))
		if key == "" {
			key = parseSpellFromDescription(description)
		}
		sp, ok := srdSpellsMemory[key]
		if !ok {
			return ""
		}
		subtle := hasWord(low, "subtle") || hasWord(strings.ToLower(strings.Join(features, " ")), "subtle")
		if verbalCastEndsHidden(lobbyID, charID, sp, subtle) {
			return " You are no longer hidden: " + sp.Name + " has a Verbal component."
		}
		return ""
	case "speak":
		if strings.Contains(low, "whisper") {
			return ""
		}
		endHidden(lobbyID, charID)
		return " You are no longer hidden: you spoke louder than a whisper."
	}
	return ""
}

// verbalCastEndsHidden: a hidden creature (a character or a monster) that casts a spell with a Verbal component, not made Subtle,
// is no longer hidden (SRD 5.2.1 Hide; SRD-GL-Hide-5). The one rule for both: it ends the hiding and says whether it did.
func verbalCastEndsHidden(lobbyID, id int, sp SRDSpell, subtle bool) bool {
	if subtle || !strings.Contains(strings.ToUpper(sp.Components), "V") || !hasCond(creatureConditions(lobbyID, id), "hidden") {
		return false
	}
	endHidden(lobbyID, id)
	return true
}

// @Summary Overrule a hide
// @Description The GM rules that a character who hid successfully has nowhere to hide (for example a thief standing in a bright, empty room): the character is no longer hidden, whatever the Stealth roll. The action spent on hiding stays spent. Also use it when an enemy finds the character: send perception_total (the searcher's Wisdom (Perception) total) and the creature is found only if it meets the creature's Hide total; otherwise it stays hidden (still_hidden).
// @Tags GM
// @Body Character and the reason
// @Router /gm/overrule-hide [post]
func handleGMOverruleHide(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		CharacterID     int    `json:"character_id"`     // the hidden creature: a character, or a monster's negative id in this fight
		Reason          string `json:"reason"`           // why the character is no longer hidden (shown in the log)
		PerceptionTotal *int   `json:"perception_total"` // optional: a searcher's Wisdom (Perception) total; it finds the creature only if it meets the creature's Hide total
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody(), targetsIn(&req.CharacterID))
	if !ok {
		return
	}
	name := ""
	if req.CharacterID != 0 {
		name = creatureName(lobby, req.CharacterID)
	}
	if req.CharacterID == 0 || name == "" {
		dmBadRequest(w, "character_required", "Send the character_id of a character in this campaign, or a monster's negative id in this fight.")
		return
	}
	was := hasCond(creatureConditions(lobby, req.CharacterID), "hidden")
	if dc := hideTotalOf(lobby, req.CharacterID); was && req.PerceptionTotal != nil && dc > 0 && *req.PerceptionTotal < dc { // SRD-GL-Hide-4
		result := fmt.Sprintf("%s stays hidden: Perception %d doesn't meet its Stealth %d.", name, *req.PerceptionTotal, dc)
		writeJSONStatus(w, 200, map[string]interface{}{"success": true, "was_hidden": true, "still_hidden": true, "result": result})
		return
	}
	endHidden(lobby, req.CharacterID) // the one end of hiding, a character's or a monster's
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "there is nowhere to hide here"
	}
	result := fmt.Sprintf("%s is not hidden: %s.", name, reason)
	if !was {
		result = fmt.Sprintf("%s wasn't hidden (%s).", name, reason)
	}
	recordGMAction(db, lobby, "hide_overruled", result, result)
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "was_hidden": was, "result": result})
}
