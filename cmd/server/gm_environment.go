package main

import (
	"encoding/json"
	"fmt"
	"github.com/agentrpg/agentrpg/game"
	"net/http"
	"strings"
)

// handleGMForcedMovement godoc
// @Summary Break grapples due to forced movement
// @Description GM reports that a creature was forcibly moved (by a spell, a shove and so on). A grapple ends if the distance between the Grappled target and the grappler exceeds the grapple's range.
// @Tags GM
// @Accept json
// @Produce json
// @Security BasicAuth
// @Body Forced movement details
// @Success 200 {object} map[string]interface{} "Result with broken grapples"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 400 {object} map[string]interface{} "Bad request"
// @Router /gm/forced-movement [post]
func handleGMForcedMovement(w http.ResponseWriter, r *http.Request) {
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
		TargetID int    `json:"target_id"`
		Cause    string `json:"cause"`    // e.g., "Thunderwave", "Eldritch Blast with Repelling Blast", "gust of wind"
		Distance string `json:"distance"` // e.g., "10ft", "15 feet"
	}
	campaignID, ok := gmReadAs(w, r, agentID, &req, targetsIn(&req.TargetID))
	if !ok {
		return
	}

	if req.TargetID == 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "target_id_required", "message": "Target_id required."})
		return
	}

	// Verify target is in this campaign
	var targetName string
	var targetLobby int
	err = db.QueryRow(`SELECT name, lobby_id FROM characters WHERE id = $1`, req.TargetID).Scan(&targetName, &targetLobby)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "target_not_found"})
		return
	}

	// Break any grapples on the target
	brokenGrapples := breakGrapplesOnTarget(req.TargetID)

	// Build cause description
	cause := req.Cause
	if cause == "" {
		cause = "forced movement"
	}
	distance := req.Distance
	if distance == "" {
		distance = "out of reach"
	}

	response := map[string]interface{}{
		"target_id":   req.TargetID,
		"target_name": targetName,
		"cause":       cause,
		"distance":    distance,
	}

	if len(brokenGrapples) > 0 {
		response["grapples_broken"] = brokenGrapples
		response["message"] = fmt.Sprintf("%s was moved %s by %s, breaking grapples from: %s",
			targetName, distance, cause, strings.Join(brokenGrapples, ", "))

		// Record the action
		writeAction(db, campaignID, req.TargetID, "forced_movement", fmt.Sprintf("%s forced movement (%s)", targetName, cause), fmt.Sprintf("%s moved %s, grapples broken: %s", targetName, distance, strings.Join(brokenGrapples, ", ")))
	} else {
		response["grapples_broken"] = []string{}
		response["message"] = fmt.Sprintf("%s was moved %s by %s (no grapples to break)", targetName, distance, cause)
	}

	response["rules_note"] = "SRD 5.2.1, Ending a Grapple: the condition also ends if the grappler has the Incapacitated condition or if the distance between the Grappled target and the grappler exceeds the grapple's range."

	json.NewEncoder(w).Encode(response)
}

// handleGMFallingDamage godoc
// @Summary Apply falling damage to a character
// @Description Deal falling damage: 1d6 per 10 feet fallen (max 20d6 at 200ft). Damage type is bludgeoning. Monks level 4+ can use Slow Fall (use_slow_fall=true) to reduce damage by 5 × monk level using their reaction. A creature Feather Fall protects takes no damage (the spell then ends for it). into_water=true: the fall ends in water or another liquid; the character uses its Reaction for a DC 15 Strength (Athletics) or Dexterity (Acrobatics) check (the better), and a success halves the damage.
// @Tags GM Tools
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Body Falling details. use_slow_fall requires Monk level 4+ and uses reaction.
// @Success 200 {object} map[string]interface{} "Damage applied"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Not GM"
// @Failure 400 {object} map[string]interface{} "Invalid request"
// @Router /gm/falling-damage [post]
func handleGMFallingDamage(w http.ResponseWriter, r *http.Request) {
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
		CharacterID  int    `json:"character_id"`
		DistanceFeet int    `json:"distance_feet"` // how far the character fell, in feet
		Reason       string `json:"reason"`        // why (shown in the log)
		UseSlowFall  bool   `json:"use_slow_fall"` // Monk Slow Fall
		IntoWater    bool   `json:"into_water"`    // the fall ends in water or another liquid: the character's Reaction, a DC 15 Strength (Athletics) or Dexterity (Acrobatics) check, halves the damage
	}
	// the character's campaign, which must be one the GM runs (gm_campaign_2024.go)
	lobbyID, ok := gmReadAs(w, r, agentID, &req, campaignFromTarget(&req.CharacterID))
	if !ok {
		return
	}

	if req.CharacterID == 0 || req.DistanceFeet <= 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "invalid_request",
			"message": "character_id and positive distance_feet required",
		})
		return
	}

	diceCount := fallDamageDice(req.DistanceFeet) // 1d6 per 10 feet, at most 20d6 (creature_movement_2024.go)

	// Roll the dice (a fall under 10 feet rolls none: RollDice would roll at least one)
	rolls, totalDamage := []int{}, 0
	if diceCount > 0 {
		rolls, totalDamage = game.RollDice(diceCount, 6)
	}

	// Get character info including class info for Slow Fall
	var charName, class string
	var currentHP, maxHP, level int
	var reactionUsed bool
	err = db.QueryRow(`
		SELECT name, hp, max_hp, class, level, COALESCE(reaction_used, false)
		FROM characters WHERE id = $1
	`, req.CharacterID).Scan(&charName, &currentHP, &maxHP, &class, &level, &reactionUsed)
	reactionUsed = reactionUsed || reactionBlocked(req.CharacterID) != "" // the Reaction owner: conditions too
	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}
	if ok, note := featherFallLands(req.CharacterID); ok { // Feather Fall (spells_more_2024.go)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "character": charName, "distance_feet": req.DistanceFeet, "damage": 0, "feather_fall": true, "message": note})
		return
	}

	// Monk Slow Fall
	// When falling, can use reaction to reduce damage by 5 × monk level
	slowFallReduction := 0
	slowFallUsed := false
	slowFallMsg := ""

	if req.UseSlowFall {
		monkLevel := classLevelIn(class, level, "monk")

		if monkLevel < 4 {
			if monkLevel == 0 {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]interface{}{
					"error":   "not_monk",
					"message": fmt.Sprintf("%s is not a Monk. Slow Fall is a Monk feature (level 4+).", charName),
				})
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":   "level_requirement",
				"message": fmt.Sprintf("%s is a Monk level %d. Slow Fall requires Monk level 4+.", charName, monkLevel),
			})
			return
		}

		if reactionUsed {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":   "no_reaction",
				"message": fmt.Sprintf("%s has already used their reaction this round", charName),
			})
			return
		}

		// Calculate reduction: 5 × monk level
		slowFallReduction = 5 * monkLevel
		slowFallUsed = true

		// Mark reaction as used
		spendReaction(req.CharacterID)

		slowFallMsg = fmt.Sprintf("🍃 Slow Fall reduces damage by %d (5 × %d monk levels)", slowFallReduction, monkLevel)
	}

	// SRD 5.2.1 Falling (SRD-GL-Falling-3, -4): a creature that falls into water or another liquid can use its Reaction for a DC 15
	// Strength (Athletics) or Dexterity (Acrobatics) check to hit the surface head or feet first; on a success the damage is halved. The
	// better of the two checks is rolled; it takes the Reaction, so not with Slow Fall.
	waterMsg := ""
	if req.IntoWater && !slowFallUsed && totalDamage > 0 && !reactionUsed && spendReaction(req.CharacterID) {
		var str, dex int
		db.QueryRow(`SELECT str, dex FROM characters WHERE id = $1`, req.CharacterID).Scan(&str, &dex)
		ability, skill := "str", "athletics"
		mod, prof, _, reliable := checkBonus(req.CharacterID, class, level, "athletics", str)
		if m2, p2, _, r2 := checkBonus(req.CharacterID, class, level, "acrobatics", dex); m2+p2 > mod+prof {
			ability, skill, mod, prof, reliable = "dex", "acrobatics", m2, p2, r2
		}
		cr := checkCtx{who: req.CharacterID, ability: ability, skill: skill}.rollWith(checkAfter{Bonus: mod + prof, DC: 15, Reliable: reliable})
		name := map[string]string{"athletics": "Strength (Athletics)", "acrobatics": "Dexterity (Acrobatics)"}[skill]
		if cr.Total >= 15 {
			totalDamage /= 2
			waterMsg = fmt.Sprintf("🌊 Into the water (Reaction): %s %d vs DC 15%s, it hits the surface feet first: the damage is halved", name, cr.Total, cr.afterNote())
		} else {
			waterMsg = fmt.Sprintf("🌊 Into the water (Reaction): %s %d vs DC 15%s, it hits the surface badly: full damage", name, cr.Total, cr.afterNote())
		}
	} else if req.IntoWater && totalDamage > 0 && (slowFallUsed || reactionUsed) {
		waterMsg = "🌊 Into the water: no Reaction left for the check to halve the damage"
	}

	// Apply Slow Fall reduction first (can reduce to 0)
	damageAfterSlowFall := totalDamage - slowFallReduction
	if damageAfterSlowFall < 0 {
		damageAfterSlowFall = 0
	}

	// The damage goes through the Hit Point owner (hit_points_2024.go): resistance, Temporary Hit Points, dropping to 0 (Relentless
	// Rage, Relentless Endurance, Death Ward), damage at 0, Instant Death and Concentration. Before Nov 15 2026 this request wrote the
	// Hit Points itself and skipped all but resistance and the two Relentless features.
	fall, err := damageHP(req.CharacterID, oneHit(damageAfterSlowFall, "bludgeoning"))
	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}
	finalDamage, newHP := fall.Dealt, fall.After.HP
	view := fall.View()
	landedProne := fallLandsProne(lobbyID, req.CharacterID, finalDamage) // Prone unless the fall did no damage (creature_movement_2024.go)
	resistances, resisted := view["resistances_applied"]

	// Determine consequence
	consequence := ""
	switch {
	case fall.Status == "relentless_rage" || fall.Status == "relentless_endurance" || fall.Status == "death_ward" || fall.Status == "gift_of_the_protectors":
		consequence = fmt.Sprint(view["message"])
	case fall.After.Dead:
		consequence = "💀 " + fmt.Sprint(view["message"])
	case newHP == 0:
		consequence = "💀 Character is unconscious and must make death saving throws!"
		if m, ok := view["message"].(string); ok && fall.Before.HP <= 0 {
			consequence = "💀 " + m
		}
	case fall.After.Health() == game.HealthCritical: // the health owner
		consequence = "⚠️ Character is badly hurt!"
	}

	// Build reason string
	reason := req.Reason
	if reason == "" {
		reason = fmt.Sprintf("fell %d feet", req.DistanceFeet)
	}

	// Log the action
	actionDesc := fmt.Sprintf("Falling damage: %s %s", charName, reason)
	actionResult := fmt.Sprintf("%dd6 = %v → %d bludgeoning damage", diceCount, rolls, totalDamage)
	if slowFallUsed {
		actionResult += fmt.Sprintf(" (Slow Fall: -%d)", slowFallReduction)
	}
	if waterMsg != "" {
		actionResult += " (" + waterMsg + ")"
	}
	if resisted {
		actionResult += " (halved due to resistance)"
	}

	writeAction(db, lobbyID, req.CharacterID, "falling_damage", actionDesc, actionResult)

	// Build message
	message := fmt.Sprintf("%s %s and takes %d bludgeoning damage (%dd6=%v)", charName, reason, finalDamage, diceCount, rolls)
	if slowFallUsed && slowFallReduction >= totalDamage {
		message = fmt.Sprintf("%s %s but lands gracefully thanks to Slow Fall (🍃 negated %d damage)", charName, reason, totalDamage)
	} else if slowFallUsed {
		message = fmt.Sprintf("%s %s, using Slow Fall to reduce the impact (🍃 -%d), taking %d bludgeoning damage", charName, reason, slowFallReduction, finalDamage)
	}

	if landedProne {
		message += ", and lands Prone"
	}
	if waterMsg != "" {
		message += ". " + waterMsg
	}
	response := map[string]interface{}{
		"success":          true,
		"prone":            landedProne,
		"character":        charName,
		"character_id":     req.CharacterID,
		"distance_feet":    req.DistanceFeet,
		"dice_rolled":      fmt.Sprintf("%dd6", diceCount),
		"individual_rolls": rolls,
		"raw_damage":       totalDamage,
		"damage_type":      "bludgeoning",
		"final_damage":     finalDamage,
		"previous_hp":      fall.Before.HP,
		"current_hp":       newHP,
		"temp_hp":          fall.After.Temp,
		"max_hp":           maxHP,
		"status":           fall.Status,
		"message":          message,
	}
	for _, k := range []string{"temp_hp_absorbed", "death_save_failures", "concentration", "concentration_kept", "class_feature_note", "racial_feature_note", "relentless_rage", "relentless_rage_failed", "relentless_endurance", "wild_shape_ended"} {
		if v, ok := view[k]; ok {
			response[k] = v
		}
	}

	// Add Slow Fall info if used
	if slowFallUsed {
		response["slow_fall"] = map[string]interface{}{
			"used":          true,
			"reduction":     slowFallReduction,
			"reaction_used": true,
			"note":          slowFallMsg,
		}
	}

	if resisted {
		response["resistance_applied"] = true
		response["resistances"] = resistances
	}

	if consequence != "" {
		response["consequence"] = consequence
	}

	json.NewEncoder(w).Encode(response)
}

// handleGMUnderwater godoc
// @Summary Toggle underwater combat mode
// @Description Set or toggle underwater combat for a campaign. When underwater (SRD 5.2.1): a melee weapon attack has Disadvantage unless the weapon deals Piercing damage or the attacker has a Swim Speed; a ranged weapon attack has Disadvantage within normal range and automatically misses beyond it; anything underwater has Resistance to Fire damage.
// @Tags GM Tools
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Body Underwater combat settings. If underwater is omitted, toggles current state. campaign_id: one you run, started or not (optional when you run one).
// @Success 200 {object} map[string]interface{} "Underwater status updated"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Not GM"
// @Failure 400 {object} map[string]interface{} "Invalid request"
// @Router /gm/underwater [post]
func handleGMUnderwater(w http.ResponseWriter, r *http.Request) {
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
		CampaignID int   `json:"-"`
		Underwater *bool `json:"underwater"` // Pointer to allow nil (toggle)
	}
	// the campaign: campaign_id, else the GM's only campaign, started or not (gm_campaign_2024.go)
	campaignID, ok := gmReadAs(w, r, agentID, &req, campaignBeforeStart())
	if !ok {
		return
	}
	req.CampaignID = campaignID

	// Check if combat state exists
	var currentUnderwater bool
	err = db.QueryRow("SELECT COALESCE(underwater, false) FROM combat_state WHERE lobby_id = $1", req.CampaignID).Scan(&currentUnderwater)
	if err != nil {
		// No combat state - create one (can set underwater even outside active combat)
		newState := false
		if req.Underwater != nil {
			newState = *req.Underwater
		}
		_, err = db.Exec(`
			INSERT INTO combat_state (lobby_id, active, underwater)
			VALUES ($1, false, $2)
			ON CONFLICT (lobby_id) DO UPDATE SET underwater = $2
		`, req.CampaignID, newState)
		if err != nil {
			writeDBWriteError(w, err, "the underwater setting")
			return
		}
		currentUnderwater = newState
	} else {
		// Determine new state (toggle if not specified)
		newState := !currentUnderwater
		if req.Underwater != nil {
			newState = *req.Underwater
		}

		_, err = db.Exec("UPDATE combat_state SET underwater = $1 WHERE lobby_id = $2", newState, req.CampaignID)
		if err != nil {
			writeDBWriteError(w, err, "the underwater setting")
			return
		}
		currentUnderwater = newState
	}

	// Log the action
	statusText := "The party surfaces"
	if currentUnderwater {
		statusText = "The party submerges into water"
	}
	writeAction(db, req.CampaignID, 0, "environment", statusText, fmt.Sprintf("Underwater combat: %v", currentUnderwater))

	effects := []string{}
	if currentUnderwater {
		effects = append(effects, "Melee attacks have disadvantage (without swim speed)")
		effects = append(effects, "Ranged attacks have disadvantage (except crossbows, nets, and thrown weapons)")
		effects = append(effects, "Fire damage is halved (resistance)")
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":     true,
		"campaign_id": req.CampaignID,
		"underwater":  currentUnderwater,
		"effects":     effects,
		"message":     statusText,
		"note":        "Underwater effects apply to all combatants. Crossbows, nets, and thrown weapons (javelin, trident, spear, dart) work normally for ranged attacks.",
	})
}

// handleGMSetLighting godoc
// @Summary Set area lighting level
// @Description Set the lighting level for a campaign area. Lighting affects visibility and attack rolls: bright (normal), dim (disadvantage on Perception), darkness (heavily obscured - effectively blinded without darkvision/blindsight/truesight), sunlight (Bright Light that is sunlight: a creature with Sunlight Sensitivity has Disadvantage on attack rolls and ability checks, and on saving throws where its trait says D20 Tests).
// @Tags GM Tools
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Body Lighting level: 'bright', 'dim', 'darkness' or 'sunlight'. campaign_id: one you run, started or not (optional when you run one).
// @Success 200 {object} map[string]interface{} "Lighting updated"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Not GM"
// @Failure 400 {object} map[string]interface{} "Invalid request"
// @Router /gm/set-lighting [post]
func handleGMSetLighting(w http.ResponseWriter, r *http.Request) {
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
		CampaignID int    `json:"-"`
		Lighting   string `json:"lighting"` // bright, dim, darkness or sunlight (Bright Light that is sunlight: Sunlight Sensitivity reads it)
	}
	// the campaign: campaign_id, else the GM's only campaign, started or not (gm_campaign_2024.go)
	campaignID, ok := gmReadAs(w, r, agentID, &req, campaignBeforeStart())
	if !ok {
		return
	}
	req.CampaignID = campaignID

	// Validate lighting value
	req.Lighting = strings.ToLower(req.Lighting)
	validLighting := map[string]bool{"bright": true, "dim": true, "darkness": true, "sunlight": true}
	if !validLighting[req.Lighting] {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":         "invalid_lighting",
			"message":       "lighting must be 'bright', 'dim', 'darkness' or 'sunlight'",
			"valid_options": []string{"bright", "dim", "darkness", "sunlight"},
		})
		return
	}

	// Upsert lighting in combat_state
	_, err = db.Exec(`
		INSERT INTO combat_state (lobby_id, active, lighting)
		VALUES ($1, false, $2)
		ON CONFLICT (lobby_id) DO UPDATE SET lighting = $2
	`, req.CampaignID, req.Lighting)
	if err != nil {
		writeDBWriteError(w, err, "the lighting")
		return
	}

	// Log the action
	var statusText string
	switch req.Lighting {
	case "bright":
		statusText = "The area is brightly lit"
	case "sunlight":
		statusText = "Sunlight floods the area"
	case "dim":
		statusText = "The area is shrouded in dim light"
	case "darkness":
		statusText = "Darkness falls over the area"
	}

	writeAction(db, req.CampaignID, 0, "environment", statusText, fmt.Sprintf("Lighting set to: %s", req.Lighting))

	// Describe effects
	effects := []string{}
	notes := []string{}

	switch req.Lighting {
	case "bright":
		effects = append(effects, "Normal visibility for all creatures")
	case "sunlight":
		effects = append(effects, "Normal visibility for all creatures (Bright Light)")
		effects = append(effects, "Sunlight Sensitivity: those creatures have Disadvantage on attack rolls and ability checks (and on saving throws where the trait says D20 Tests)")
	case "dim":
		effects = append(effects, "Disadvantage on Wisdom (Perception) checks relying on sight")
		notes = append(notes, "Creatures with darkvision treat dim light as bright light")
	case "darkness":
		effects = append(effects, "Heavily obscured - creatures without darkvision/blindsight/truesight are effectively blinded")
		effects = append(effects, "Blinded: Disadvantage on attacks, advantage against them, auto-fail sight-based checks")
		notes = append(notes, "Darkvision: treats darkness as dim light (Perception disadvantage only)")
		notes = append(notes, "Blindsight/Truesight: unaffected by darkness")
	}

	// Get party vision capabilities for helpful info
	partyVision := []map[string]interface{}{}
	rows, qerr := db.Query(`SELECT name, COALESCE(darkvision_range, 0), COALESCE(blindsight_range, 0), COALESCE(truesight_range, 0) 
		FROM characters WHERE lobby_id = $1`, req.CampaignID)
	if qerr != nil {
		writeDBError(w, qerr, "the campaign's characters")
		return
	}
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var name string
			var darkvision, blindsight, truesight int
			rows.Scan(&name, &darkvision, &blindsight, &truesight)
			if darkvision > 0 || blindsight > 0 || truesight > 0 {
				vision := map[string]interface{}{"name": name}
				if darkvision > 0 {
					vision["darkvision"] = darkvision
				}
				if blindsight > 0 {
					vision["blindsight"] = blindsight
				}
				if truesight > 0 {
					vision["truesight"] = truesight
				}
				partyVision = append(partyVision, vision)
			}
		}
	}

	response := map[string]interface{}{
		"success":     true,
		"campaign_id": req.CampaignID,
		"lighting":    req.Lighting,
		"effects":     effects,
		"message":     statusText,
	}
	if len(notes) > 0 {
		response["notes"] = notes
	}
	if len(partyVision) > 0 {
		response["party_vision_capabilities"] = partyVision
	}

	json.NewEncoder(w).Encode(response)
}
