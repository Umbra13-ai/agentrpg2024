package main

// GM tools found missing by the rules review (Dungeon Master's Guide chapter 2 and the SRD 5.2.1 Rules Glossary hazards):
// group checks, and the Dehydration and Malnutrition hazards (handled in POST /api/campaigns/{id}/gm/environmental-hazard).

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// glossaryText is the SRD 5.2.1 Rules Glossary text of an entry, word for word.
func glossaryText(name string) string {
	for _, e := range srdGlossary() {
		if strings.EqualFold(e.Name, name) {
			return strings.Join(e.Text, "\n")
		}
	}
	return ""
}

// @Summary Group check
// @Description When the party tries something together and the most skilled can cover for the less adept, everyone makes the same ability check; if at least half the group succeeds, the whole group succeeds. Send a skill (or an ability) and a DC; character_ids defaults to every living character in the campaign. Proficiency, Expertise, Jack of All Trades, Reliable Talent and Guidance apply; advantage/disadvantage apply to everyone.
// @Tags GM
// @Body Group check
// @Router /gm/group-check [post]
func handleGMGroupCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		Skill        string `json:"skill"`   // the skill everyone checks (or ability)
		Ability      string `json:"ability"` // the ability, when it isn't a skill check
		DC           int    `json:"dc"`
		CharacterIDs []int  `json:"character_ids"`
		Advantage    bool   `json:"advantage"`
		Disadvantage bool   `json:"disadvantage"`
		Description  string `json:"description"` // what the group attempts (shown in the log)
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody(), targetsIn(&req.CharacterIDs))
	if !ok {
		return
	}
	skill := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(req.Skill, " ", "_")))
	ability := strings.ToLower(strings.TrimSpace(req.Ability))
	if skill != "" {
		sk, known := game.LookupSkill(skill)
		a := sk.Ability
		if known {
			skill = game.SkillSlug(sk.Name)
		}
		if !known {
			dmBadRequest(w, "unknown_skill", "skill must be one of the 18 skills (for example perception, athletics, persuasion)")
			return
		}
		ability = a
	}
	if len(ability) > 3 {
		ability = ability[:3]
	}
	col := map[string]string{"str": "str", "dex": "dex", "con": "con", "int": "intl", "wis": "wis", "cha": "cha"}[ability]
	if col == "" || req.DC <= 0 {
		dmBadRequest(w, "skill_and_dc_required", "Send a skill (or an ability: str, dex, con, int, wis, cha) and a dc.")
		return
	}
	ids := req.CharacterIDs
	if len(ids) == 0 {
		rows, err := db.Query(`SELECT id FROM characters WHERE lobby_id = $1 AND NOT COALESCE(is_dead,false) ORDER BY id`, lobby)
		if err == nil {
			for rows.Next() {
				var id int
				if rows.Scan(&id) == nil {
					ids = append(ids, id)
				}
			}
			rows.Close()
		}
	}
	if len(ids) == 0 {
		dmBadRequest(w, "no_characters", "No characters to roll for.")
		return
	}
	label := titleCase(strings.ReplaceAll(skill, "_", " "))
	if skill == "" {
		label = map[string]string{"str": "Strength", "dex": "Dexterity", "con": "Constitution", "int": "Intelligence", "wis": "Wisdom", "cha": "Charisma"}[ability]
	}
	var results []map[string]interface{}
	var lines []string
	successes := 0
	for _, id := range ids {
		if lobbyOfChar(id) != lobby {
			continue
		}
		word := skill
		if word == "" {
			word = ability
		}
		ch, found := characterCheckBonus(id, word) // checkBonus (actions_checks_2024.go)
		if !found {
			continue
		}
		name, sk, profNote := ch.Name, ch.Skill, ch.ProfNote
		guide, _ := guidanceBonus(lobby, id, sk)
		// each character's roll is the check owner's (check_2024.go): the GM's Advantage or Disadvantage for the group, Large Form,
		// Foresight, Enhance Ability, Poisoned, Frightened, armor, Help ..., then the after-roll stage (Halfling Luck, Reliable Talent,
		// the Luck Blade, Indomitable Might: code review R18)
		res := checkCtx{lobby: lobby, who: id, ability: ch.Ability, skill: sk, gmAdvantage: req.Advantage, gmDisadvantage: req.Disadvantage}.
			rollWith(checkAfter{Bonus: ch.Bonus + guide, DC: req.DC, Reliable: ch.Reliable})
		total := res.Total
		ok := total >= req.DC
		rt := " " + res.dice()
		if ok {
			successes++
		}
		results = append(results, map[string]interface{}{"character_id": id, "name": name, "total": total, "success": ok})
		lines = append(lines, fmt.Sprintf("%s %d%s%s (%s)", name, total, profNote, rt, map[bool]string{true: "success", false: "failure"}[ok]))
	}
	if len(results) == 0 {
		dmBadRequest(w, "no_characters", "None of those characters is in this campaign.")
		return
	}
	groupOK := successes*2 >= len(results)
	summary := fmt.Sprintf("Group %s check (DC %d): %d of %d succeed, so the group %s. %s", label, req.DC, successes, len(results),
		map[bool]string{true: "succeeds", false: "fails"}[groupOK], strings.Join(lines, "; "))
	recordGMAction(db, lobby, "group_check", summary, summary)
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "group_success": groupOK, "successes": successes, "characters": len(results), "results": results, "result": summary})
}

// hungerThirstHazard handles the Dehydration and Malnutrition hazards for POST /api/campaigns/{id}/gm/environmental-hazard. water/food is how much the
// creature had that day: "full", "half" (at least half), "less_than_half" or "none". days_without_food counts whole days with no food.
func hungerThirstHazard(lobby, id int, key, amount string, daysWithoutFood int) map[string]interface{} {
	name := creatureName(lobby, id)
	out := map[string]interface{}{"success": true}
	if tableRule(lobby, "food_and_water") == "assumed" {
		out["table_rule"] = "This campaign's table rules assume the adventurers carry enough food and water; apply this only when their supplies have really run out."
	}
	amount = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(amount), " ", "_"))
	switch key {
	case "dehydration":
		out["hazard"], out["rule"] = "Dehydration", glossaryText("Dehydration")
		if amount == "less_than_half" || amount == "none" {
			out["result"] = fmt.Sprintf("%s drank less than half the water it needs today: %s Exhaustion from dehydration can't be removed until it drinks the full amount for a day.", name, addExhaustion(id, 1))
			lockStarvationExhaustion(id, "exhaustion_thirst")
		} else {
			out["result"] = fmt.Sprintf("%s drank enough water today; no Exhaustion.", name)
			if amount == "full" && releaseStarvationExhaustion(id, "exhaustion_thirst") {
				out["result"] = fmt.Sprintf("%s drank the full amount of water for a day: its Exhaustion from dehydration can be removed again (a Long Rest removes a level).", name)
			}
		}
	case "malnutrition":
		out["hazard"], out["rule"] = "Malnutrition", glossaryText("Malnutrition")
		switch {
		case daysWithoutFood >= 5:
			out["result"] = fmt.Sprintf("%s has eaten nothing for %d days: %s Exhaustion from malnutrition can't be removed until it eats the full amount for a day.", name, daysWithoutFood, addExhaustion(id, 1))
			lockStarvationExhaustion(id, "exhaustion_hunger")
		case amount == "none":
			out["result"] = fmt.Sprintf("%s ate nothing today (%d day(s) without food); after 5 days without food it gains 1 Exhaustion level at the end of each day.", name, maxInt(daysWithoutFood, 1))
		case amount == "less_than_half":
			sv := creatureSave(lobby, id, "con", 10)
			if sv.Success {
				out["result"] = fmt.Sprintf("%s ate less than half the food it needs: %s.", name, sv.Line(name))
			} else {
				out["result"] = fmt.Sprintf("%s ate less than half the food it needs: %s: %s Exhaustion from malnutrition can't be removed until it eats the full amount for a day.", name, sv.Line(name), addExhaustion(id, 1))
				lockStarvationExhaustion(id, "exhaustion_hunger")
			}
		default:
			out["result"] = fmt.Sprintf("%s ate enough today; no Exhaustion.", name)
			if amount == "full" && releaseStarvationExhaustion(id, "exhaustion_hunger") {
				out["result"] = fmt.Sprintf("%s ate the full amount of food for a day: its Exhaustion from malnutrition can be removed again (a Long Rest removes a level).", name)
			}
		}
	}
	return out
}

// lockStarvationExhaustion: a character's Exhaustion level from dehydration (exhaustion_thirst) or malnutrition (exhaustion_hunger) is
// counted, so a Long Rest can't remove it until the creature drinks or eats the full amount for a day (SRD 5.2.1 Dehydration,
// Malnutrition; SRD-GL-Dehydration-3, SRD-GL-Malnutrition-4). A monster's Exhaustion is the GM's to track.
func lockStarvationExhaustion(id int, column string) {
	if id <= 0 || isCompanionCombatID(id) {
		return
	}
	db.Exec(`UPDATE characters SET `+column+` = LEAST(COALESCE(`+column+`, 0) + 1, 6) WHERE id = $1`, id)
}

// releaseStarvationExhaustion: the full amount drunk or eaten for a day: those levels can be removed again (true when there were any).
func releaseStarvationExhaustion(id int, column string) bool {
	if id <= 0 || isCompanionCombatID(id) {
		return false
	}
	res, err := db.Exec(`UPDATE characters SET `+column+` = 0 WHERE id = $1 AND COALESCE(`+column+`, 0) > 0`, id)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}
