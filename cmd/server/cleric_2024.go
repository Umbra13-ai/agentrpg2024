package main

// Cleric, 2024 rules (SRD 5.2.1).
//	Divine Spark (Channel Divinity)   action "divine_spark", a Magic action: heal a creature within 30 feet, or force a Constitution save
//	                                  (spell save DC) for Necrotic or Radiant damage, half on a success. 1d8 + Wisdom modifier; an extra d8
//	                                  at levels 7, 13 and 18.
//	Blessed Strikes (level 7)         every Cleric: +1d8 Necrotic or Radiant once per turn on a weapon hit (2d8 from level 14), unless the
//	                                  character chose Potent Spellcasting (subclass_choices.blessed_strikes = "potent_spellcasting").
//	Divine Intervention (level 10)    "divine intervention" in a cast: any Cleric spell of level 5 or lower, no slot, once per Long Rest.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

func divineSparkDice(level int) int {
	switch {
	case level >= 18:
		return 4
	case level >= 13:
		return 3
	case level >= 7:
		return 2
	}
	return 1
}

// choseBlessedStrikesDivine says whether the Cleric's Blessed Strikes option is Divine Strike (the default).
func choseBlessedStrikesDivine(charID int) bool {
	var raw []byte
	db.QueryRow(`SELECT COALESCE(subclass_choices,'{}') FROM characters WHERE id = $1`, charID).Scan(&raw)
	var choices map[string]string
	json.Unmarshal(raw, &choices)
	return choices["blessed_strikes"] != "potent_spellcasting"
}

// divineSpark is the Channel Divinity effect: description "divine spark on <name>" (heal) or with target_id (monster, damage).
func divineSpark(charID int, description string) actionOutcome {
	var class, name string
	var level, wis, lobby int
	if db.QueryRow(`SELECT class, name, level, wis, COALESCE(lobby_id,0) FROM characters WHERE id = $1`, charID).Scan(&class, &name, &level, &wis, &lobby) != nil {
		return actionDone("Character not found.")
	}
	if why := actionRefusal("divine_spark", charID).text(); why != "" { // the action table's Who (action_types_2024.go)
		return refusedText(why)
	}
	low := strings.ToLower(description)
	_, monster, isMonster := attackedMonster(charID)
	ally := aimedCharacter(description, charID) // the character the request names (target_character_id or target_id), or one named
	healing := (ally > 0 && !isMonster) || strings.Contains(low, "heal") || strings.Contains(low, "restore")
	if !healing && !isMonster {
		return refusedText("Cannot use Divine Spark: name a creature to hurt with target_id, or an ally to heal with target_character_id.")
	}
	// SRD 5.2.1: the Cleric points the Holy Symbol at another creature. A heal needs that ally, and one that has Hit Points to regain,
	// before Channel Divinity is spent (feedback log 44: it healed the caster, at full Hit Points, and spent the use)
	var allyName string
	if healing {
		if ally <= 0 || ally == charID {
			return refusedText("Cannot use Divine Spark: it heals another creature, so name the ally with target_character_id (or target_id, the ally's character id).")
		}
		var hp, maxHP int
		if err := db.QueryRow(`SELECT name, COALESCE(hp,0), COALESCE(max_hp,0) FROM characters WHERE id = $1`, ally).Scan(&allyName, &hp, &maxHP); err != nil {
			return refusedText("Cannot use Divine Spark: that ally couldn't be found.")
		}
		if hp >= maxHP {
			return refusedText(fmt.Sprintf("Cannot use Divine Spark: %s is at full Hit Points (%d/%d), so it would heal nothing.", allyName, hp, maxHP))
		}
	}
	if okRes, msg, _ := useClassResource(charID, "channel_divinity", 1); !okRes {
		return refusedText(msg)
	}
	total := game.Modifier(wis)
	_, sub, _ := subclassOf(charID)
	var dice []string
	for i := 0; i < divineSparkDice(level); i++ {
		if healing && level >= 17 && strings.EqualFold(sub, "life") {
			total += 8 // Supreme Healing: Channel Divinity healing uses the maximum of each die (F84)
			dice = append(dice, "8")
			continue
		}
		d := game.RollDie(8)
		total += d
		dice = append(dice, strconv.Itoa(d))
	}
	if total < 1 {
		total = 1
	}
	// the roll as rolled (I-CALLA-31: a heal capped by the Hit Point maximum read as a flat amount)
	rolled := fmt.Sprintf("%dd8 [%s] %+d = %d", divineSparkDice(level), strings.Join(dice, ", "), game.Modifier(wis), total)
	if healing {
		tname, hp, nh := healCharacter(ally, total) // the Hit Point owner (hit_points_2024.go): from 0 the Death Saving Throws reset
		capped := ""
		if nh-hp < total {
			capped = ", up to its Hit Point maximum"
		}
		return actionDone(fmt.Sprintf("✨ Divine Spark (%s): %s regains %d Hit Points (%d → %d%s).", rolled, tname, nh-hp, hp, nh, capped))
	}
	dtype := "radiant"
	if strings.Contains(low, "necrotic") {
		dtype = "necrotic"
	}
	dc := spellSaveDCOf(charID)
	sv := creatureSave(lobby, monster, "con", dc)
	dmg, _ := saveDamageFor(lobby, monster, "con", total, sv.Success, true)
	text, ok := damageMonster(lobby, monster, dmg, dtype)
	if !ok {
		return actionDone("Divine Spark could not reach that creature.")
	}
	halved := ""
	if sv.Success && dmg < total {
		halved = ", halved on the save"
	}
	// the roll as rolled, as the heal shows it; the damage text ends its own sentence
	return actionDone(fmt.Sprintf("✨ Divine Spark (%s %s%s): %s. %s.", rolled, dtype, halved, sv.Line("the target"), strings.TrimSuffix(text, ".")))
}

// handleGMTurnUndead: POST /api/campaigns/{id}/gm/turn-undead {"caster_id": N, "target_ids": [monster ids]} (Channel Divinity, level 2).
// Each Undead the Cleric chooses within 30 feet makes a Wisdom saving throw (spell save DC); on a failure it has the Frightened and
// Incapacitated conditions for 1 minute (the effect ends early if it takes any damage or the Cleric is Incapacitated or dies).
// Sear Undead (level 5): each Undead that fails also takes Radiant damage, a number of d8s equal to the Wisdom modifier (minimum 1).
// @Summary Cleric Turn Undead (Channel Divinity)
// @Description Each Undead the Cleric chooses within 30 feet makes a Wisdom saving throw against the spell save DC; on a failure it is Frightened and Incapacitated for 1 minute (ends early if it takes damage). Sear Undead (level 5) adds Radiant damage. Player's side: the player sends the turn_undead action (POST /api/action {"action": "turn_undead"}); this route is for the GM acting for the character.
// @Tags GM
// @Body Request
// @Router /gm/turn-undead [post]
func handleGMTurnUndead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		CasterID  int   `json:"caster_id"`
		TargetIDs []int `json:"target_ids"`
	}
	_, campaignID, ok := gmRead(w, r, &req, targetsIn(&req.CasterID, &req.TargetIDs))
	if !ok {
		return
	}
	if req.CasterID == 0 || len(req.TargetIDs) == 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_request", "message": "Send caster_id (the Cleric) and target_ids (the Undead within 30 feet)."})
		return
	}
	var name, class string
	var level, wis, lobby int
	if err := db.QueryRow(`SELECT name, class, level, wis, COALESCE(lobby_id,0) FROM characters WHERE id = $1`, req.CasterID).Scan(&name, &class, &level, &wis, &lobby); err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "character_not_found"})
		return
	}
	if ref := actionRefusal("turn_undead", req.CasterID); ref != nil { // the action table's Who (action_types_2024.go)
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_turn_undead", "message": name + ": " + ref.Message})
		return
	}
	// the targets' types are read before Channel Divinity is spent (R9): a Turn Undead that names no Undead is refused, nothing spent
	types := map[int]string{}
	for _, e := range combatEntries(campaignID) {
		for _, tid := range req.TargetIDs {
			if asInt(e["id"]) == tid {
				var typ string
				monsterQueryRow(`SELECT COALESCE(type,'') FROM monsters WHERE slug = $1`, sprintAny(e["monster_key"])).Scan(&typ)
				types[tid] = typ
			}
		}
	}
	anyUndead := false
	for _, typ := range types {
		anyUndead = anyUndead || typ == "undead"
	}
	if !anyUndead {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_undead_target", "message": "None of target_ids is an Undead in this fight, so Turn Undead would affect no one."})
		return
	}
	if okRes, msg, _ := useClassResource(req.CasterID, "channel_divinity", 1); !okRes {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "no_channel_divinity", "message": msg})
		return
	}
	dc := spellSaveDCOf(req.CasterID)
	dice := game.Modifier(wis)
	if dice < 1 {
		dice = 1
	}
	var results []map[string]interface{}
	for _, tid := range req.TargetIDs {
		res := map[string]interface{}{"target_id": tid}
		if types[tid] != "undead" {
			res["note"] = "not an Undead"
			results = append(results, res)
			continue
		}
		sv := creatureSave(campaignID, tid, "wis", dc)
		res["total"], res["dc"], res["saved"] = sv.Total, dc, sv.Success
		res["line"] = sv.LineAgainst(creatureName(campaignID, tid)) // the save in words, with what gave Advantage or Disadvantage
		if !sv.Success {
			if level >= 5 { // Sear Undead first: its damage "doesn't end the turn effect" (other damage does, F85)
				sear := 0
				for i := 0; i < dice; i++ {
					sear += game.RollDie(8)
				}
				text, _ := damageMonster(campaignID, tid, sear, "radiant")
				res["sear_undead"] = text
			}
			applyCondition(campaignID, tid, "frightened", "Turn Undead ("+name+")", 10, "", 0)
			applyCondition(campaignID, tid, "incapacitated", "Turn Undead ("+name+")", 10, "", 0)
			res["turned"] = true
		}
		results = append(results, res)
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "cleric": name, "save": "Wisdom", "dc": dc, "results": results})
}
