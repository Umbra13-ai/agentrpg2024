package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/agentrpg/agentrpg/game"
	"net/http"
	"strings"
)

// gmCalledRollTypes: the records this file writes for a roll the GM calls for on a character (a check, a save, a contested check).
// The GM rolls it, so its record isn't by_player; it is still the character's roll, and the story shows it (story_reader_2024.go).
var gmCalledRollTypes = []string{"skill_check", "tool_check", "saving_throw", "contested_check", "influence_check"} // and an Influence rolled at the GM's ruling (influence_2024.go)

// handleGMSkillCheck godoc
// @Summary Call for a skill check
// @Description GM calls for a skill check. Server rolls d20 + modifier and compares to DC. When the same skill has been checked 3 or more times in this campaign in the last 48 hours about the same thing (the descriptions share a subject word, players' Search, Study and Influence included), the reply adds scene_hint: the checks, who made them and when, and ways to move the scene on. The same hint reaches gm/status as a GM notice (at most once per skill every 6 hours). A hint only; no player sees it.
// @Tags GM
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Body Skill check parameters
// @Success 200 {object} map[string]interface{} "Skill check result"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Not the GM"
// @Failure 400 {object} map[string]interface{} "Invalid request"
// @Router /gm/skill-check [post]
func handleGMSkillCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}
	w.Header().Set("Content-Type", "application/json")

	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	var req struct {
		CharacterID       int    `json:"character_id"`
		Skill             string `json:"skill"`   // e.g., "perception", "athletics"
		Ability           string `json:"ability"` // e.g., "str", "dex" - used if no skill
		DC                int    `json:"dc"`      // Difficulty Class
		Advantage         bool   `json:"advantage"`
		Disadvantage      bool   `json:"disadvantage"`
		Description       string `json:"description"`         // Optional context
		UseInspiration    bool   `json:"use_inspiration"`     // Spend Heroic Inspiration: reroll a failed d20
		TargetID          int    `json:"target_id"`           // Optional: target of the check (for charmed advantage)
		RequiresHearing   bool   `json:"requires_hearing"`    // Auto-fail if deafened
		RequiresSight     bool   `json:"requires_sight"`      // Auto-fail if blinded
		UsePeerlessSkill  bool   `json:"use_peerless_skill"`  // Lore Bard 14+ adds Bardic Inspiration die to own check
		HalfSpeedMovement bool   `json:"half_speed_movement"` // For Supreme Sneak (Thief 9+) - moved no more than half speed this turn
	}
	campaignID, ok := gmReadAs(w, r, agentID, &req, targetsIn(&req.CharacterID))
	if !ok {
		return
	}

	if req.CharacterID == 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_id_required", "message": "Character_id required."})
		return
	}

	if req.DC == 0 {
		req.DC = 10 // Default DC
	}

	// Get character stats (proficiencies are checkBonus's to read)
	var charName string
	var str, dex, con, intl, wis, cha, level int
	var charLobbyID int
	var hasInspiration bool
	var subclassRaw sql.NullString
	var class string
	err = db.QueryRow(`
		SELECT name, str, dex, con, intl, wis, cha, level, lobby_id, COALESCE(inspiration, false), COALESCE(subclass, ''), COALESCE(class, '')
		FROM characters WHERE id = $1
	`, req.CharacterID).Scan(&charName, &str, &dex, &con, &intl, &wis, &cha, &level, &charLobbyID, &hasInspiration, &subclassRaw, &class)

	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}

	// Verify character is in this campaign

	// Check for auto-fail conditions (deafened/blinded)
	skillUsedForCheck := strings.ToLower(strings.ReplaceAll(req.Skill, " ", "_"))
	if req.RequiresHearing && hasCondition(req.CharacterID, "deafened") {
		desc := fmt.Sprintf("%s: %s check (DC %d) - auto-fail (deafened)", charName, req.Skill, req.DC)
		if req.Description != "" {
			desc = fmt.Sprintf("%s: %s - %s check (DC %d) - auto-fail (deafened)", charName, req.Description, req.Skill, req.DC)
		}
		writeAction(db, campaignID, req.CharacterID, "skill_check", desc, "AUTO-FAIL (deafened)")

		json.NewEncoder(w).Encode(map[string]interface{}{
			"success":          false,
			"character":        charName,
			"check":            skillUsedForCheck,
			"auto_fail":        true,
			"auto_fail_reason": "deafened",
			"outcome":          "AUTO-FAIL",
			"result":           fmt.Sprintf("%s check: AUTO-FAIL (%s is deafened and cannot hear)", skillUsedForCheck, charName),
			"condition_note":   fmt.Sprintf("%s is deafened and automatically fails checks requiring hearing", charName),
		})
		return
	}
	if req.RequiresSight && hasCondition(req.CharacterID, "blinded") {
		desc := fmt.Sprintf("%s: %s check (DC %d) - auto-fail (blinded)", charName, req.Skill, req.DC)
		if req.Description != "" {
			desc = fmt.Sprintf("%s: %s - %s check (DC %d) - auto-fail (blinded)", charName, req.Description, req.Skill, req.DC)
		}
		writeAction(db, campaignID, req.CharacterID, "skill_check", desc, "AUTO-FAIL (blinded)")

		json.NewEncoder(w).Encode(map[string]interface{}{
			"success":          false,
			"character":        charName,
			"check":            skillUsedForCheck,
			"auto_fail":        true,
			"auto_fail_reason": "blinded",
			"outcome":          "AUTO-FAIL",
			"result":           fmt.Sprintf("%s check: AUTO-FAIL (%s is blinded and cannot see)", skillUsedForCheck, charName),
			"condition_note":   fmt.Sprintf("%s is blinded and automatically fails checks requiring sight", charName),
		})
		return
	}

	// Determine which ability to use
	abilityUsed := strings.ToLower(req.Ability)
	skillUsed := strings.ToLower(strings.ReplaceAll(req.Skill, " ", "_"))

	// If skill provided, map to ability
	primalKnowledge := false
	if sk, ok := game.LookupSkill(req.Skill); ok { // any spelling of the skill (game.Skills)
		skillUsed = game.SkillSlug(sk.Name)
		abilityUsed, primalKnowledge = primalKnowledgeAbility(req.CharacterID, skillUsed, req.Ability, sk.Ability) // F101
	}

	// the ability (Wisdom when none is named)
	if abilityUsed = abilityKeyOf(abilityUsed); abilityUsed == "" {
		abilityUsed = "wis"
	}
	abilityName := game.AbilityName(abilityUsed)

	// The bonus has one owner, checkBonus (actions_checks_2024.go): proficiency or Expertise, Jack of All Trades (a skill only), the
	// Thaumaturge or Magician bonus, items and Wild Shape; the after-roll rules have one owner too, checkRoll.resolve (check_2024.go)
	score := map[string]int{"str": str, "dex": dex, "con": con, "int": intl, "wis": wis, "cha": cha}[abilityUsed]
	m, p, profNote, reliable := checkBonus(req.CharacterID, class, level, skillUsed, score)
	totalMod := m + p
	isProficient, hasExpertise := profNote == " (proficient)" || profNote == " (expertise)", profNote == " (expertise)"

	// every refusal before anything is spent (code review R18): Heroic Inspiration is checked here and spent only when it is used
	peerless, ok := checkRefusals(w, req.CharacterID, charName, subclassRaw.String, level, req.UseInspiration, hasInspiration, req.UsePeerlessSkill)
	if !ok {
		return
	}

	// What gives the check Advantage or Disadvantage has one owner (check_2024.go): conditions, riders, Sunlight Sensitivity, the character's
	// class, subclass, species, items, spells, armor, Help and travel pace
	cc := checkCtx{lobby: campaignID, who: req.CharacterID, ability: abilityUsed, skill: skillUsed, targetID: req.TargetID,
		gmAdvantage: req.Advantage, gmDisadvantage: req.Disadvantage, halfSpeedMovement: req.HalfSpeedMovement}
	cr := cc.roll()
	guidanceRoll, guidanceNote := guidanceBonus(campaignID, req.CharacterID, skillUsed) // Guidance: +1d4 with the chosen skill
	pwtBonus, pwtNote := 0, ""
	if skillUsed == "stealth" {
		pwtBonus, pwtNote = buffStealthBonus(req.CharacterID) // Pass without Trace +10 (buff_spells_2024.go)
	}
	res := cr.resolve(cc, checkAfter{Bonus: totalMod + peerless.Roll + guidanceRoll + pwtBonus, DC: req.DC, Reliable: reliable, Inspiration: req.UseInspiration})
	totalMod -= cr.Penalty // Exhaustion (-2 per level) and a die subtracted from the check
	note := guidanceNote + pwtNote
	if primalKnowledge {
		note += " [Primal Knowledge: a Strength check while raging]"
	}
	success := res.Total >= req.DC

	checkName := skillUsed
	if checkName == "" {
		checkName = strings.ToLower(abilityName)
	}
	outcomeStr := map[bool]string{true: "SUCCESS", false: "FAILURE"}[success] // a natural 20 or 1 means nothing on an ability check
	fullResult := fmt.Sprintf("%s check%s: %s%+d%s = %d vs DC %d → %s%s",
		titleCase(checkName), profNote, res.dice(), totalMod, peerless.text(), res.Total, req.DC, outcomeStr, note)

	desc := fmt.Sprintf("%s: %s check (DC %d)", charName, titleCase(checkName), req.DC)
	if req.Description != "" {
		desc = fmt.Sprintf("%s: %s - %s check (DC %d)", charName, req.Description, titleCase(checkName), req.DC)
	}
	writeAction(db, campaignID, req.CharacterID, "skill_check", desc, fullResult)

	response := checkReply(res, peerless, req.UseInspiration, charName)
	for k, v := range map[string]interface{}{"success": success, "character": charName, "check": checkName, "ability": abilityName,
		"modifier": totalMod, "proficient": isProficient, "expertise": hasExpertise, "dc": req.DC, "outcome": outcomeStr, "result": fullResult} {
		response[k] = v
	}
	if profNote == " (Jack of All Trades)" {
		response["jack_of_all_trades"] = true
		response["jack_of_all_trades_bonus"] = p
	}
	if skillUsed != "" { // ticket #8: the same check on the same thing again and again (scene_repeat_2024.go)
		if hint := noteRepeatedCheckForGM(campaignID, req.CharacterID, skillUsed, req.Description); hint != "" {
			response["scene_hint"] = hint
		}
	}
	json.NewEncoder(w).Encode(response)
}

// charCheck is a character's check with a skill or an ability as checkBonus gives it: the bonus, its words (" (proficient)" ...), Reliable
// Talent, the ability and the skill used (lower case, "" for a bare ability), a label for the reply and the character's name.
type charCheck struct {
	Bonus                                 int
	Reliable                              bool
	ProfNote, Ability, Skill, Label, Name string
}

// characterCheckBonus reads the character's row and asks checkBonus (actions_checks_2024.go) for a check with a skill or an ability.
func characterCheckBonus(charID int, skillOrAbility string) (charCheck, bool) {
	var cc charCheck
	var class string
	var level, str, dex, con, intl, wis, cha int
	if db.QueryRow(`SELECT name, COALESCE(class,''), level, str, dex, con, intl, wis, cha FROM characters WHERE id = $1`, charID).
		Scan(&cc.Name, &class, &level, &str, &dex, &con, &intl, &wis, &cha) != nil {
		return cc, false
	}
	cc.Ability, cc.Label = abilityKeyOf(skillOrAbility), skillOrAbility
	if sk, known := game.LookupSkill(strings.ReplaceAll(skillOrAbility, "_", " ")); known {
		cc.Skill, cc.Label, cc.Ability = strings.ToLower(sk.Name), titleSkill(sk.Name), sk.Ability
	} else if cc.Ability != "" {
		cc.Label = game.AbilityName(cc.Ability)
	}
	score := map[string]int{"str": str, "dex": dex, "con": con, "int": intl, "wis": wis, "cha": cha}[cc.Ability]
	m, p, note, rel := checkBonus(charID, class, level, cc.Skill, score)
	cc.Bonus, cc.ProfNote, cc.Reliable = m+p, note, rel
	return cc, true
}

// contestReply: one side of a contested check as the reply shows it.
func contestReply(label string, mod int, res checkResult, name string) map[string]interface{} {
	out := checkReply(res, peerlessUse{}, false, name)
	out["name"], out["skill"], out["modifier"] = name, label, mod
	return out
}

// peerlessUse: a Lore Bard's Peerless Skill on one check (its Bardic Inspiration spent, its die rolled); the zero value when it wasn't used.
type peerlessUse struct {
	Die, Roll, Remaining int
}

// text is the die in a check's line ("+d10(7)"), "" when unused.
func (p peerlessUse) text() string {
	if p.Die == 0 {
		return ""
	}
	return fmt.Sprintf("+d%d(%d)", p.Die, p.Roll)
}

// checkRefusals runs every refusal of a GM-called check of a character before anything is spent (code review R18): Heroic Inspiration that
// isn't held, then Peerless Skill without the feature, then without a use of Bardic Inspiration (the last refusal spends the use as it
// checks it, so nothing was spent before any other refusal). ok is false when it answered the refusal.
func checkRefusals(w http.ResponseWriter, charID int, charName, subclass string, level int, useInspiration, hasInspiration, usePeerless bool) (peerlessUse, bool) {
	if useInspiration && !hasInspiration {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_inspiration", "message": charName + " doesn't have Heroic Inspiration to spend. Nothing was spent."})
		return peerlessUse{}, false
	}
	if !usePeerless {
		return peerlessUse{}, true
	}
	if !hasSubclassFeature(subclass, level, "peerless_skill") {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_peerless_skill", "message": charName + " doesn't have Peerless Skill (College of Lore Bard level 14+). Nothing was spent."})
		return peerlessUse{}, false
	}
	okUse, errMsg, remaining := useClassResource(charID, "bardic_inspiration", 1)
	if !okUse {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_bardic_inspiration", "message": errMsg})
		return peerlessUse{}, false
	}
	die := getBardicInspirationDie(level)
	return peerlessUse{Die: die, Roll: game.RollDie(die), Remaining: remaining}, true
}

// checkReply is what a GM-called check's reply says of the roll: the d20 that counts and the dice as rolled, how it was rolled, the total,
// what changed it after the roll (after_roll), Heroic Inspiration and Peerless Skill.
func checkReply(res checkResult, peerless peerlessUse, askedInspiration bool, charName string) map[string]interface{} {
	out := map[string]interface{}{"roll": res.D20, "roll_type": res.rollWords(), "total": res.Total,
		"rolls_detail": map[string]interface{}{"die1": res.R1, "die2": res.R2}}
	if len(res.Changes) > 0 {
		out["after_roll"] = res.Changes
	}
	if askedInspiration {
		out["used_inspiration"] = res.InspirationSpent
		out["inspiration_note"] = fmt.Sprintf("%s's Heroic Inspiration: rerolled=%v (only a failed roll is rolled again, one d20, and only then is it spent; the new roll is used)", charName, res.InspirationRerolled)
	}
	if peerless.Die > 0 {
		out["peerless_skill"] = true
		out["peerless_skill_roll"] = peerless.Roll
		out["peerless_skill_die"] = fmt.Sprintf("d%d", peerless.Die)
		out["bardic_inspiration_remaining"] = peerless.Remaining
	}
	return out
}

// handleGMToolCheck godoc
// @Summary Call for a tool check
// @Description GM calls for a tool check (thieves' tools, a herbalism kit, "gaming set (dice)", a lute...). The server rolls d20 + the tool's ability (from the tool table unless you send ability) + the Proficiency Bonus if the character is proficient with the tool ("dice", "dice set" and "gaming set (dice)" are the same tool; asking for a whole kind, "gaming set" or "musical instrument", counts any tool of that kind). Send skill when a skill also applies (SRD 5.2.1): proficiency in it adds the Proficiency Bonus (Expertise doubles it), and proficiency in both the tool and the skill gives Advantage. utilize names an SRD Utilize action of the tool and sets the DC.
// @Tags GM
// @Accept json
// @Produce json
// @Security BasicAuth
// @Body Tool check details
// @Success 200 {object} map[string]interface{} "Tool check result"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Router /gm/tool-check [post]
func handleGMToolCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}
	w.Header().Set("Content-Type", "application/json")

	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	var req struct {
		CharacterID      int    `json:"character_id"`
		Tool             string `json:"tool"`    // e.g., "thieves' tools", "herbalism kit"
		Skill            string `json:"skill"`   // a skill that also applies to the check (SRD 5.2.1: proficiency in both gives Advantage)
		Ability          string `json:"ability"` // e.g., "dex" - defaults based on tool if omitted
		DC               int    `json:"dc"`      // Difficulty Class
		Advantage        bool   `json:"advantage"`
		Disadvantage     bool   `json:"disadvantage"`
		Description      string `json:"description"`        // Optional context
		UseInspiration   bool   `json:"use_inspiration"`    // Spend Heroic Inspiration: reroll a failed d20
		UsePeerlessSkill bool   `json:"use_peerless_skill"` // Lore Bard 14+ adds Bardic Inspiration die to own check
		Utilize          string `json:"utilize"`            // an SRD Utilize action of the tool, e.g. "pick a lock": sets the DC (and the ability) when you leave them out
	}
	campaignID, ok := gmReadAs(w, r, agentID, &req, targetsIn(&req.CharacterID))
	if !ok {
		return
	}
	if req.Utilize != "" && req.Tool != "" {
		if dc, ability, ok := srdUtilizeDC(req.Tool, req.Utilize); ok {
			if req.DC == 0 {
				req.DC = dc
			}
			if req.Ability == "" {
				req.Ability = ability
			}
		} else {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "unknown_utilize_action", "message": "That tool has no such Utilize action in the SRD. See GET /api/universe/items/tool/{slug} (utilize_entries), or give a dc."})
			return
		}
	}

	if req.CharacterID == 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_id_required", "message": "Character_id required."})
		return
	}

	if req.Tool == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "tool_required", "message": "Tool required.", "example": "thieves' tools"})
		return
	}

	if req.DC == 0 {
		req.DC = 15 // Default DC for tool checks
	}

	// Get character stats (including expertise for, subclass for)
	var charName string
	var str, dex, con, intl, wis, cha, level int
	var charLobbyID int
	var hasInspiration bool
	var toolSubclassRaw sql.NullString
	var toolClass string
	err = db.QueryRow(`
		SELECT name, str, dex, con, intl, wis, cha, level, lobby_id, COALESCE(inspiration, false), COALESCE(subclass, ''), COALESCE(class, '')
		FROM characters WHERE id = $1
	`, req.CharacterID).Scan(&charName, &str, &dex, &con, &intl, &wis, &cha, &level, &charLobbyID, &hasInspiration, &toolSubclassRaw, &toolClass)

	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}

	// Verify character is in this campaign

	// Tool proficiencies ("dice", "Dice Set" and "Gaming Set (Dice)" are the same tool, BUGS 45) are toolCheckBonus's to read.
	// Normalize the requested tool name
	toolLower := strings.TrimSpace(strings.ToLower(req.Tool))

	// Default ability: the tool's own (the tool table), then by kind
	abilityUsed := strings.ToLower(req.Ability)
	if t, ok := game.FindTool(req.Tool); ok && abilityUsed == "" {
		abilityUsed = t.Ability
	} else if kind, isKind := game.ToolKind(req.Tool); isKind && abilityUsed == "" {
		abilityUsed = map[string]string{game.ToolGaming: "wis", game.ToolInstrument: "cha"}[kind]
	}
	if abilityUsed == "" {
		// Default abilities for common tools
		switch {
		case strings.Contains(toolLower, "thieves"):
			abilityUsed = "dex"
		case strings.Contains(toolLower, "herbalism"):
			abilityUsed = "wis"
		case strings.Contains(toolLower, "navigator"):
			abilityUsed = "wis"
		case strings.Contains(toolLower, "smith") || strings.Contains(toolLower, "mason") || strings.Contains(toolLower, "carpenter"):
			abilityUsed = "str"
		case strings.Contains(toolLower, "calligrapher") || strings.Contains(toolLower, "cartographer") || strings.Contains(toolLower, "painter"):
			abilityUsed = "dex"
		case strings.Contains(toolLower, "alchemist") || strings.Contains(toolLower, "tinker"):
			abilityUsed = "int"
		default:
			// Musical instruments and gaming sets often use DEX or CHA
			if strings.Contains(toolLower, "instrument") || strings.HasSuffix(toolLower, "set") {
				abilityUsed = "cha"
			} else {
				abilityUsed = "dex" // Default fallback
			}
		}
	}

	if abilityUsed = abilityKeyOf(abilityUsed); abilityUsed == "" {
		abilityUsed = "dex"
	}
	abilityName := game.AbilityName(abilityUsed)
	score := map[string]int{"str": str, "dex": dex, "con": con, "int": intl, "wis": wis, "cha": cha}[abilityUsed]

	// The bonus is checkBonus's, through toolCheckBonus (actions_checks_2024.go, SRD 5.2.1 Tools): the skill the check also uses (send
	// skill), the tool's Proficiency Bonus once, Reliable Talent with either proficiency; proficiency in both gives Advantage (the check owner)
	m, p, profNote, reliable, toolProf, toolAndSkill := toolCheckBonus(req.CharacterID, toolClass, level, req.Tool, req.Skill, score)
	totalMod := m + p
	isProficient, hasExpertise := p > 0 && profNote != " (Jack of All Trades)", profNote == " (expertise)"

	// every refusal before anything is spent (code review R18)
	peerless, ok := checkRefusals(w, req.CharacterID, charName, toolSubclassRaw.String, level, req.UseInspiration, hasInspiration, req.UsePeerlessSkill)
	if !ok {
		return
	}

	// What gives the check Advantage or Disadvantage has one owner (check_2024.go), the same list a skill check has; Help names the tool
	cc := checkCtx{lobby: campaignID, who: req.CharacterID, ability: abilityUsed, skill: req.Skill, help: req.Tool,
		gmAdvantage: req.Advantage, gmDisadvantage: req.Disadvantage, toolAndSkill: toolAndSkill}
	res := cc.rollWith(checkAfter{Bonus: totalMod + peerless.Roll, DC: req.DC, Reliable: reliable, Inspiration: req.UseInspiration})
	totalMod -= res.Penalty // Exhaustion (-2 per level) and a die subtracted from the check
	success := res.Total >= req.DC
	outcomeStr := map[bool]string{true: "SUCCESS", false: "FAILURE"}[success] // a natural 20 or 1 means nothing on an ability check
	fullResult := fmt.Sprintf("%s check (%s)%s: %s%+d%s = %d vs DC %d → %s",
		req.Tool, abilityName, profNote, res.dice(), totalMod, peerless.text(), res.Total, req.DC, outcomeStr)

	desc := fmt.Sprintf("%s: %s check (DC %d)", charName, req.Tool, req.DC)
	if req.Description != "" {
		desc = fmt.Sprintf("%s: %s - %s check (DC %d)", charName, req.Description, req.Tool, req.DC)
	}
	writeAction(db, campaignID, req.CharacterID, "tool_check", desc, fullResult)

	response := checkReply(res, peerless, req.UseInspiration, charName)
	for k, v := range map[string]interface{}{"success": success, "character": charName, "tool": req.Tool, "ability": abilityName,
		"modifier": totalMod, "proficient": isProficient, "expertise": hasExpertise, "dc": req.DC, "outcome": outcomeStr, "result": fullResult} {
		response[k] = v
	}
	if !toolProf {
		response["note"] = fmt.Sprintf("%s is not proficient with %s (no Proficiency Bonus from the tool)", charName, req.Tool)
	}
	if toolAndSkill {
		response["tool_and_skill"] = fmt.Sprintf("%s is proficient with %s and in %s: Advantage (SRD 5.2.1)", charName, req.Tool, titleSkill(game.SkillName(req.Skill)))
	}
	json.NewEncoder(w).Encode(response)
}

// handleGMSavingThrow godoc
// @Summary Call for a saving throw
// @Description GM calls for a saving throw from a character. Server resolves mechanics with proficiency.
// @Tags GM
// @Accept json
// @Produce json
// @Security BasicAuth
// @Body Saving throw details
// @Success 200 {object} map[string]interface{} "Saving throw result"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Router /gm/saving-throw [post]
func handleGMSavingThrow(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}
	w.Header().Set("Content-Type", "application/json")

	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	var req struct {
		CharacterID       int    `json:"character_id"`
		Ability           string `json:"ability"` // str, dex, con, int, wis, cha
		DC                int    `json:"dc"`      // Difficulty Class
		Advantage         bool   `json:"advantage"`
		Disadvantage      bool   `json:"disadvantage"`
		Description       string `json:"description"`          // Optional context (e.g., "Fireball", "Dragon's Breath")
		UseInspiration    bool   `json:"use_inspiration"`      // Spend Heroic Inspiration: reroll a failed d20
		FromMagic         bool   `json:"from_magic"`           // a save against a spell: items that give Advantage against spells
		FromFiendOrUndead bool   `json:"from_fiend_or_undead"` // Holy Nimbus: Advantage on a save a Fiend or an Undead forces
		ChooseToFail      bool   `json:"choose_to_fail"`       // the player doesn't resist: the save fails without a roll (SRD 5.2.1)
	}
	campaignID, ok := gmReadAs(w, r, agentID, &req, targetsIn(&req.CharacterID))
	if !ok {
		return
	}

	if req.CharacterID == 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_id_required", "message": "Character_id required."})
		return
	}

	if req.Ability == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "ability_required", "message": "Ability required (str, dex, con, int, wis, cha)."})
		return
	}

	if req.DC == 0 {
		req.DC = 10 // Default DC
	}
	if req.ChooseToFail {
		var nm string
		db.QueryRow(`SELECT name FROM characters WHERE id = $1`, req.CharacterID).Scan(&nm)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "character": nm, "ability": req.Ability, "dc": req.DC, "outcome": "FAILURE",
			"chose_to_fail": true, "result": fmt.Sprintf("%s chooses not to resist: the %s saving throw fails without a roll.", nm, strings.ToUpper(req.Ability))})
		return
	}

	var charName string
	var hasInspiration bool
	if err := db.QueryRow(`SELECT name, COALESCE(inspiration, false) FROM characters WHERE id = $1`, req.CharacterID).Scan(&charName, &hasInspiration); err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}
	abilityShort, okAbility := game.AbilityKey(req.Ability)
	if !okAbility {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "invalid_ability", "message": "Invalid ability: use str, dex, con, int, wis, or cha."})
		return
	}
	abilityName := game.AbilityName(abilityShort)
	if req.UseInspiration && !hasInspiration {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "no_inspiration",
			"message": fmt.Sprintf("%s doesn't have Heroic Inspiration to spend", charName),
		})
		return
	}

	// the one saving throw function (save_2024.go): every Advantage, Disadvantage, automatic failure and bonus the character's
	// state gives, with the GM's ruling and the cause the GM describes (a spell, a Fiend or an Undead, poison, charm, fear)
	sc := saveCtx{lobby: campaignID, saver: req.CharacterID, ability: abilityShort, dc: req.DC, desc: req.Description,
		spell: req.FromMagic || strings.Contains(strings.ToLower(req.Description), "spell"), fiendOrUndead: req.FromFiendOrUndead,
		inspiration: req.UseInspiration}
	if req.Advantage {
		sc.extraAdv = []string{"the GM's ruling"}
	}
	if req.Disadvantage {
		sc.extraDis = []string{"the GM's ruling"}
	}
	sv := sc.roll() // Heroic Inspiration is spent there, only when a failed save is rolled again
	_, proficient, saveFeature := saveModifier(campaignID, req.CharacterID, abilityShort)
	label := abilityName + " saving throw"
	if proficient {
		label += " (proficient)"
	}
	fullResult := sv.ForSaver(label)

	desc := fmt.Sprintf("%s: %s saving throw (DC %d)", charName, abilityName, req.DC)
	if req.Description != "" {
		desc = fmt.Sprintf("%s: %s - %s saving throw (DC %d)", charName, req.Description, abilityName, req.DC)
	}
	writeAction(db, campaignID, req.CharacterID, "saving_throw", desc, fullResult)

	st := sv.Save
	rollType := "normal"
	switch st.Mode() {
	case "advantage", "disadvantage":
		rollType = st.Mode()
	case "cancelled":
		rollType = "normal (advantage and disadvantage cancel)"
	}
	var adjustments []string
	for _, x := range st.Adjust {
		adjustments = append(adjustments, x.Why)
	}
	response := map[string]interface{}{
		"success":      sv.Success,
		"character":    charName,
		"ability":      abilityName,
		"proficient":   proficient,
		"roll":         sv.Natural,
		"roll_type":    rollType,
		"ability_mod":  game.Modifier(abilityScoreOf(req.CharacterID, abilityShort)),
		"total_mod":    st.Modifier(),
		"total":        sv.Total,
		"dc":           req.DC,
		"outcome":      sv.Outcome(),
		"result":       fullResult,
		"advantage":    st.Advantage,
		"disadvantage": st.Disadvantage,
		"adjustments":  adjustments,
		"rolls_detail": map[string]interface{}{
			"die1": sv.Dice[0],
			"die2": sv.Dice[1],
		},
	}
	if len(sv.Changed) > 0 {
		response["changed"] = sv.Changed // Halfling Luck, Heroic Inspiration, the Luck Blade, Indomitable Might
	}
	if st.AutoFail != "" && st.AutoSucceed == "" {
		response["auto_fail"] = true
		response["auto_fail_reason"] = st.AutoFail
		response["condition_note"] = fmt.Sprintf("%s is %s and automatically fails %s saving throws", charName, st.AutoFail, abilityName)
	}
	if req.UseInspiration {
		response["used_inspiration"] = sc.inspirationUsed
		response["inspiration_note"] = fmt.Sprintf("%s's Heroic Inspiration: rerolled=%v (only a failed save is rolled again, one d20, and only then is it spent)", charName, sc.inspirationUsed)
	}
	if saveFeature != "" {
		response["save_proficiency_from"] = saveFeature
		response["class_feature_note"] = fmt.Sprintf("%s's %s gives proficiency in this saving throw", charName, saveFeature)
	}
	json.NewEncoder(w).Encode(response)
}

// handleGMContestedCheck godoc
// @Summary Resolve a contested check
// @Description GM calls for an opposed check between two creatures (e.g., grapple, shove). Both roll, highest wins.
// @Tags GM
// @Accept json
// @Produce json
// @Security BasicAuth
// @Body Contested check details
// @Success 200 {object} map[string]interface{} "Contested check result"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Router /gm/contested-check [post]
func handleGMContestedCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}
	w.Header().Set("Content-Type", "application/json")

	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	var req struct {
		InitiatorID           int    `json:"initiator_id"`           // Character ID of initiator
		DefenderID            int    `json:"defender_id"`            // Character ID of defender
		InitiatorSkill        string `json:"initiator_skill"`        // Skill or ability: athletics, acrobatics, str, dex, etc.
		DefenderSkill         string `json:"defender_skill"`         // Skill or ability (can be "athletics_or_acrobatics" for choice)
		InitiatorAdvantage    bool   `json:"initiator_advantage"`    // true: the initiator rolls with Advantage
		InitiatorDisadvantage bool   `json:"initiator_disadvantage"` // true: the initiator rolls with Disadvantage
		DefenderAdvantage     bool   `json:"defender_advantage"`     // true: the defender rolls with Advantage
		DefenderDisadvantage  bool   `json:"defender_disadvantage"`  // true: the defender rolls with Disadvantage
		Description           string `json:"description"`            // e.g., "grapple attempt", "shove"
	}
	campaignID, ok := gmReadAs(w, r, agentID, &req, targetsIn(&req.InitiatorID, &req.DefenderID))
	if !ok {
		return
	}

	if req.InitiatorID == 0 || req.DefenderID == 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "fields_required", "message": "Initiator_id and defender_id required."})
		return
	}

	if req.InitiatorSkill == "" {
		req.InitiatorSkill = "athletics" // Default for most contests
	}
	if req.DefenderSkill == "" {
		req.DefenderSkill = "athletics" // Default
	}

	// Each side's bonus is checkBonus's (proficiency, Expertise, Jack of All Trades with a skill only, items, Wild Shape) and its roll the
	// check owner's with the after-roll stage (Halfling Luck, Reliable Talent, the Luck Blade, Indomitable Might: code review R18)
	type contestSide struct {
		name, skill, label string
		mod                int
		res                checkResult
	}
	sideOf := func(id int, skill string, adv, dis bool) (contestSide, bool) {
		var cs contestSide
		ch, ok := characterCheckBonus(id, skill)
		if !ok {
			return cs, false
		}
		cs.name, cs.skill, cs.label, cs.mod = ch.Name, ch.Skill, ch.Label, ch.Bonus
		g, _ := guidanceBonus(campaignID, id, ch.Skill) // Guidance
		cc := checkCtx{lobby: campaignID, who: id, ability: ch.Ability, skill: ch.Skill, gmAdvantage: adv, gmDisadvantage: dis}
		cs.res = cc.rollWith(checkAfter{Bonus: cs.mod + g, Reliable: ch.Reliable})
		return cs, true
	}

	// "X_or_Y" for the defender ("athletics_or_acrobatics"): the better bonus
	defSkill := req.DefenderSkill
	if parts := strings.Split(defSkill, "_or_"); len(parts) == 2 {
		defSkill = parts[0]
		c0, _ := characterCheckBonus(req.DefenderID, parts[0])
		if c1, _ := characterCheckBonus(req.DefenderID, parts[1]); c1.Bonus > c0.Bonus {
			defSkill = parts[1]
		}
	}
	initSide, ok := sideOf(req.InitiatorID, req.InitiatorSkill, req.InitiatorAdvantage, req.InitiatorDisadvantage)
	if !ok {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "initiator_not_found"})
		return
	}
	defSide, ok := sideOf(req.DefenderID, defSkill, req.DefenderAdvantage, req.DefenderDisadvantage)
	if !ok {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "defender_not_found"})
		return
	}
	initName, defName := initSide.name, defSide.name
	initTotal, defTotal := initSide.res.Total, defSide.res.Total
	initMod, defMod := initSide.mod-initSide.res.Penalty, defSide.mod-defSide.res.Penalty

	// Determine winner. A tie leaves the situation as it was before the contest
	// (2024 PHB Rules Glossary, Ability Check: Contests), so it has no winner.
	winner := "defender"
	if initTotal > defTotal {
		winner = "initiator"
	} else if initTotal == defTotal {
		winner = "tie"
	}
	margin := initTotal - defTotal
	if margin < 0 {
		margin = -margin
	}

	initResultStr, defResultStr := initSide.res.dice(), defSide.res.dice()

	desc := fmt.Sprintf("%s vs %s", req.InitiatorSkill, defSkill)
	if req.Description != "" {
		desc = req.Description
	}

	outcome := fmt.Sprintf("%s wins by %d", winner, margin)
	if winner == "tie" {
		outcome = "tie: the situation stays as it was"
	}
	fullResult := fmt.Sprintf("Contested %s: %s (%s %+d = %d) vs %s (%s %+d = %d) → %s",
		desc, initName, initResultStr, initMod, initTotal,
		defName, defResultStr, defMod, defTotal,
		outcome)

	// Record the contested check
	writeAction(db, campaignID, req.InitiatorID, "contested_check", desc, fullResult)

	json.NewEncoder(w).Encode(map[string]interface{}{
		"winner":      winner,
		"winner_name": map[string]string{"initiator": initName, "defender": defName}[winner],
		"margin":      margin,
		"result":      fullResult,
		"initiator":   contestReply(initSide.label, initMod, initSide.res, initName),
		"defender":    contestReply(defSide.label, defMod, defSide.res, defName),
	})
}
