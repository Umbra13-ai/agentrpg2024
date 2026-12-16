package main

// More Monk (SRD 5.2.1) and class choices.
//	Deflect Attacks (level 3)      POST /api/campaigns/{id}/gm/deflect-attacks (also /api/gm/deflect-missiles): Reaction, reduces the damage of an attack that
//	                               hit by 1d10 + Dexterity modifier + Monk level; at 0 damage, 1 Focus Point redirects the force.
//	Patient Defense / Step of the Wind  Disengage / Dash as a Bonus Action; 1 Focus Point for the stronger version; Heightened Focus (level 10).
//	Self-Restoration (level 10)    action "self_restoration" removes Charmed, Frightened or Poisoned.
//	Disciplined Survivor (level 14) proficiency in all saving throws (see the saving throw code); action "disciplined_survivor": 1 Focus Point, reroll.
//	Quivering Palm (Open Hand 17)  "quivering_palm start" (4 Focus Points, after an Unarmed Strike hit) and "quivering_palm end" with target_id.
//	Superior Defense (level 18)    action "superior_defense": 3 Focus Points, Resistance to all damage except Force.

import (
	"encoding/json"
	"fmt"
	"github.com/agentrpg/agentrpg/game"
	"net/http"
	"strings"
)

// martialArtsDice is "2d8" for two rolls of the Martial Arts die.
func martialArtsRolls(level, n int) string {
	return fmt.Sprintf("%dd%d", n, game.MartialArtsDie(level))
}

// handleGMDeflectAttacks: POST {"character_id": N, "damage": D, "damage_type": "piercing", "ranged": false, "attacker_name": "x", "redirect_target_id": monster id (optional)}
// @Summary Monk Deflect Attacks (Reaction)
// @Description When an attack hits a Monk (level 3) and deals Bludgeoning, Piercing or Slashing damage, the Monk reduces the damage by 1d10 + Dexterity modifier + Monk level. If the damage drops to 0, the Monk can spend 1 Focus Point to redirect it at a creature within 5 feet (melee) or 60 feet (ranged): redirect_target_id. Player's side: the standing reaction order deflect_attacks (POST /api/characters/{id}/reaction-orders {"order": "deflect_attacks", "on": true}); with it set the server takes the Reaction by itself.
// @Tags GM
// @Body Request
// @Router /gm/deflect-attacks [post]
func handleGMDeflectAttacks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		CharacterID      int    `json:"character_id"`
		Damage           int    `json:"damage"`             // the damage of the hit
		DamageType       string `json:"damage_type"`        // its damage type (Bludgeoning, Piercing or Slashing)
		Ranged           bool   `json:"ranged"`             // accepted but not used by the server (the redirect's range is the GM's to judge)
		AttackerName     string `json:"attacker_name"`      // accepted but not used by the server
		RedirectTargetID int    `json:"redirect_target_id"` // when the damage drops to 0: the creature to redirect it at, spending 1 Focus Point
	}
	_, campaignID, ok := gmRead(w, r, &req, targetsIn(&req.CharacterID, &req.RedirectTargetID))
	if !ok {
		return
	}
	if req.CharacterID == 0 || req.Damage <= 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_request", "message": "Send character_id and damage (a positive number)."})
		return
	}
	var name, class string
	var level, dex, lobby int
	var reactionUsed bool
	if err := db.QueryRow(`SELECT name, class, level, dex, COALESCE(lobby_id,0), COALESCE(reaction_used,false) FROM characters WHERE id = $1`, req.CharacterID).
		Scan(&name, &class, &level, &dex, &lobby, &reactionUsed); err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "character_not_found"})
		return
	}
	reactionUsed = reactionUsed || reactionBlocked(req.CharacterID) != "" // the Reaction owner: conditions too
	if strings.ToLower(class) != "monk" || level < 3 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_deflect_attacks", "message": name + " is not a Monk of level 3 or higher."})
		return
	}
	dt := strings.ToLower(req.DamageType)
	if dt != "" && dt != "bludgeoning" && dt != "piercing" && dt != "slashing" && level < 13 { // Deflect Energy (13): any type
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_physical", "message": "Deflect Attacks works on attacks whose damage includes Bludgeoning, Piercing or Slashing damage."})
		return
	}
	if reactionUsed {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "no_reaction", "message": name + " has already used their Reaction."})
		return
	}
	spendReaction(req.CharacterID)
	roll := game.RollDie(10)
	reduction := roll + game.Modifier(dex) + level
	if reduction < 0 {
		reduction = 0
	}
	final := req.Damage - reduction
	if final < 0 {
		final = 0
	}
	resp := map[string]interface{}{"success": true, "character": name, "original_damage": req.Damage, "reduction": reduction,
		"calculation": fmt.Sprintf("1d10(%d) + Dexterity modifier(%d) + Monk level(%d)", roll, game.Modifier(dex), level), "final_damage": final}
	text := fmt.Sprintf("🥷 Deflect Attacks: %s reduces the damage from %d to %d.", name, req.Damage, final)
	if final == 0 && req.RedirectTargetID != 0 {
		if okFP, msg, _ := useClassResource(req.CharacterID, "focus", 1); !okFP {
			text += " No Focus Point to redirect the force (" + msg + ")."
		} else {
			dc := focusSaveDC(req.CharacterID)
			sv := creatureSave(campaignID, req.RedirectTargetID, "dex", dc)
			dmg := game.RollDamage(martialArtsRolls(level, 2), false) + game.Modifier(dex)
			if sv.Success {
				text += " The redirected force: " + sv.LineAgainst("the creature") + " and takes nothing."
			} else {
				if dt == "" {
					dt = "bludgeoning"
				}
				dm, _ := damageMonster(campaignID, req.RedirectTargetID, dmg, dt)
				text += " The redirected force: " + sv.LineAgainst("the creature") + ". " + dm
			}
		}
	} else if final == 0 {
		resp["can_redirect"] = "Send redirect_target_id to spend 1 Focus Point and redirect the force (Dexterity save, two Martial Arts dice + Dexterity modifier)."
	}
	resp["result"] = text
	writeJSONStatus(w, http.StatusOK, resp)
}

// patientDefense: Disengage as a Bonus Action; with 1 Focus Point (write "focus" or "dodge") Disengage and Dodge.
func patientDefense(charID int, description string) actionOutcome {
	_, _, level := subclassOf(charID)
	if why := actionRefusal("patient_defense", charID).text(); why != "" { // the action table's Who (action_types_2024.go)
		return refusedText(why)
	}
	low := strings.ToLower(description)
	if !strings.Contains(low, "focus") && !strings.Contains(low, "dodge") {
		return actionDone("🛡️ Patient Defense: you take the Disengage action as a Bonus Action. (Say \"focus\" to spend 1 Focus Point and take Disengage and Dodge.)")
	}
	okFP, msg, left := useClassResource(charID, "focus", 1)
	if !okFP {
		return refusedText("Cannot use Patient Defense: " + msg)
	}
	if !hasCondition(charID, "dodging") {
		addCharacterCondition(charID, "dodging")
	}
	text := fmt.Sprintf("🛡️ Patient Defense: 1 Focus Point spent (%d left); you take Disengage and Dodge: attacks against you have Disadvantage until your next turn.", left)
	if level >= 10 { // Heightened Focus
		t := game.RollDamage(martialArtsRolls(level, 2), false)
		grantTempHP(charID, t)
		text += fmt.Sprintf(" Heightened Focus: you gain %d Temporary Hit Points.", t)
	}
	return actionDone(text)
}

// selfRestoration (level 10): remove Charmed, Frightened or Poisoned.
func selfRestoration(charID int, description string) actionOutcome {
	if why := actionRefusal("self_restoration", charID).text(); why != "" {
		return refusedText(why)
	}
	low := strings.ToLower(description)
	for _, c := range []string{"charmed", "frightened", "poisoned"} {
		if strings.Contains(low, c) && hasCondition(charID, c) {
			removeCondition(charID, c)
			return actionDone("🧘 Self-Restoration: you remove the " + c + " condition from yourself.")
		}
	}
	for _, c := range []string{"charmed", "frightened", "poisoned"} {
		if hasCondition(charID, c) {
			removeCondition(charID, c)
			return actionDone("🧘 Self-Restoration: you remove the " + c + " condition from yourself.")
		}
	}
	return actionDone("You have none of Charmed, Frightened or Poisoned.")
}

// disciplinedSurvivor (level 14): after a failed saving throw, 1 Focus Point to roll it again ("bonus 5 dc 15").
func disciplinedSurvivor(charID int, description string) actionOutcome {
	if why := actionRefusal("disciplined_survivor", charID).text(); why != "" {
		return refusedText(why)
	}
	okFP, msg, left := useClassResource(charID, "focus", 1)
	if !okFP {
		return refusedText("Cannot reroll: " + msg)
	}
	return actionDone(fmt.Sprintf("🧘 Disciplined Survivor: 1 Focus Point spent (%d left); the save is rolled again and you must use the new roll: %s", left, rerollReportedSave(description, nil)))
}

// superiorDefense (level 18): 3 Focus Points, Resistance to all damage except Force for 1 minute.
func superiorDefense(charID int) actionOutcome {
	if why := actionRefusal("superior_defense", charID).text(); why != "" {
		return refusedText(why)
	}
	if hasCondition(charID, "superior_defense") {
		return refusedUse("Superior Defense", "it is already active.")
	}
	okFP, msg, left := useClassResource(charID, "focus", 3)
	if !okFP {
		return refusedText("Cannot use Superior Defense: " + msg)
	}
	addCharacterCondition(charID, "superior_defense")
	setUse(charID, "superior_defense_rounds", 10) // 1 minute
	return actionDone(fmt.Sprintf("🛡️ Superior Defense: 3 Focus Points spent (%d left); for 1 minute or until you are Incapacitated you have Resistance to all damage except Force damage.", left))
}

// superiorDefenseTick counts a round at the end of the Monk's turn; the effect ends after 1 minute or when the Monk is Incapacitated.
func superiorDefenseTick(charID int) {
	if !hasCondition(charID, "superior_defense") {
		return
	}
	incapacitated, ended := isIncapacitated(charID), false
	changeSpent(charID, func(s *spent) error { // resources_2024.go
		s.Uses["superior_defense_rounds"]--
		if ended = s.Uses["superior_defense_rounds"] <= 0 || incapacitated; ended {
			delete(s.Uses, "superior_defense_rounds")
		}
		return nil
	})
	if ended {
		removeCondition(charID, "superior_defense")
	}
}

// quiveringPalm: "quivering_palm start" (4 Focus Points, after an Unarmed Strike hit) with target_id; "quivering_palm end" with target_id
// (or "end harmlessly").
func quiveringPalm(charID int, description string) actionOutcome {
	class, _, level := subclassOf(charID)
	if why := actionRefusal("quivering_palm", charID).text(); why != "" { // Warrior of the Open Hand 17
		return refusedText(why)
	}
	lobby, mid, isMonster := attackedMonster(charID)
	low := strings.ToLower(description)
	switch {
	case strings.Contains(low, "end"):
		target := 0
		if _, _, err := changeSpent(charID, func(s *spent) error { // resources_2024.go
			if s.Uses["quivering_palm"] == 0 {
				return &notEnough{"No creature is under your Quivering Palm.", 0}
			}
			target = -s.Uses["quivering_palm"]
			delete(s.Uses, "quivering_palm")
			return nil
		}); err != nil {
			return spendRefusal(err, "Quivering Palm")
		}
		if strings.Contains(low, "harmless") {
			return actionDone("🌀 You end the vibrations harmlessly.")
		}
		var wis int
		db.QueryRow(`SELECT wis FROM characters WHERE id = $1`, charID).Scan(&wis)
		if isMonster {
			target = mid
		} else if lobby == 0 {
			db.QueryRow(`SELECT COALESCE(lobby_id,0) FROM characters WHERE id = $1`, charID).Scan(&lobby)
		}
		dc := focusSaveDC(charID)
		sv := creatureSave(lobby, target, "con", dc)
		dmg, _ := saveDamageFor(lobby, target, "con", game.RollDamage("10d12", false), sv.Success, true)
		text, _ := damageMonster(lobby, target, dmg, "force")
		return actionDone("🌀 Quivering Palm ends: " + sv.LineAgainst("the target") + ". " + text)
	case strings.Contains(low, "start"):
		if !isMonster {
			return refusedText("Cannot use Quivering Palm: name the creature you hit with an Unarmed Strike with target_id. Nothing was spent.")
		}
		focusMax := classResourceMax(charID, class, level, "focus", 0)
		_, after, err := changeSpent(charID, func(s *spent) error { // the 4 Focus Points and the target in one step (resources_2024.go)
			if s.Uses["quivering_palm"] != 0 {
				return &notEnough{"Only one creature can be under your Quivering Palm.", 0}
			}
			if err := s.spend("focus", 4, focusMax); err != nil {
				return &notEnough{err.Error(), 0}
			}
			s.Uses["quivering_palm"] = -mid
			return nil
		})
		if err != nil {
			return spendRefusal(err, "Quivering Palm")
		}
		return actionDone(fmt.Sprintf("🌀 Quivering Palm: 4 Focus Points spent (%d left); imperceptible vibrations last %d days or until you end them.", focusMax-after.Uses["focus"], level))
	}
	return actionDone("Say \"quivering_palm start\" with a target_id after an Unarmed Strike hit, or \"quivering_palm end\".")
}

// ---- class choices (Land type, Elemental Affinity, Blessed Strikes, Elemental Fury)

// elementalAffinityResists: Elemental Affinity gives Resistance to the chosen damage type.
func elementalAffinityResists(charID int, dtype string) bool {
	class, sub, level := subclassOf(charID)
	if class != "sorcerer" || sub != "draconic" || level < 6 {
		return false
	}
	var raw []byte
	db.QueryRow(`SELECT COALESCE(subclass_choices,'{}') FROM characters WHERE id = $1`, charID).Scan(&raw)
	choices := map[string]string{}
	json.Unmarshal(raw, &choices)
	return choices["elemental_affinity"] != "" && choices["elemental_affinity"] == strings.ToLower(dtype)
}
