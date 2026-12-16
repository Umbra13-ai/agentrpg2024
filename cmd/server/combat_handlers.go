package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/agentrpg/agentrpg/game"
	"log"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// isUnderwaterCombat checks if combat in the given campaign is underwater
func isUnderwaterCombat(lobbyID int) bool {
	var underwater bool
	err := db.QueryRow("SELECT COALESCE(underwater, false) FROM combat_state WHERE lobby_id = $1", lobbyID).Scan(&underwater)
	if err != nil {
		return false
	}
	return underwater
}

// getCampaignLighting returns the current lighting level for a campaign
// Returns: "bright" (default), "dim", or "darkness"
func getCampaignLighting(lobbyID int) string {
	if l := sceneLighting(lobbyID); l != "sunlight" {
		return l
	}
	return "bright" // sunlight is Bright Light for sight; inSunlight reads the difference (creature_senses_2024.go)
}

// sceneLighting: the lighting the GM set, as stored: bright (the default), dim, darkness or sunlight.
func sceneLighting(lobbyID int) string {
	var lighting string
	if err := db.QueryRow("SELECT COALESCE(lighting, 'bright') FROM combat_state WHERE lobby_id = $1", lobbyID).Scan(&lighting); err != nil {
		return "bright" // Default to bright light
	}
	return lighting
}

// getCharacterVision returns vision capabilities for a character
// Returns darkvision, blindsight, truesight ranges in feet
func getCharacterVision(charID int) (darkvision, blindsight, truesight int) {
	db.QueryRow(`SELECT COALESCE(darkvision_range, 0), COALESCE(blindsight_range, 0), COALESCE(truesight_range, 0) 
		FROM characters WHERE id = $1`, charID).Scan(&darkvision, &blindsight, &truesight)
	if d, b, t, ok := formVision(charID); ok { // a form's senses replace the character's (creature_form_2024.go)
		darkvision, blindsight, truesight = d, b, t
	}
	if t := buffTruesight(charID); t > truesight {
		truesight = t // True Seeing (buff_spells_2024.go)
	}
	if d := darkvisionBuff(charID); d > darkvision {
		darkvision = d // the Darkvision spell (spells_more_2024.go)
	}
	return
}

// canSeeInLighting checks if a character can see clearly in given lighting
// Returns:
// - "normal": can see normally (bright light, or has appropriate vision)
// - "dim": can see but with disadvantage on Perception (dim light without special vision)
// - "blind": effectively blinded (darkness without darkvision/blindsight/truesight)
func canSeeInLighting(charID int, lighting string) string {
	darkvision, blindsight, truesight := getCharacterVision(charID)

	switch lighting {
	case "magical darkness":
		// Magical Darkness: heavily obscured, and Darkvision can't penetrate it - only Blindsight,
		// Truesight and Devil's Sight ("darkness, both magical and nonmagical") can.
		if truesight > 0 || blindsight > 0 || hasInvocation(charID, "devils-sight") {
			return "normal"
		}
		return "blind"
	case "bright":
		return "normal"
	case "dim":
		// Dim light: disadvantage on Perception, but no attack penalties
		// Darkvision treats dim light as bright for combat purposes
		if darkvision > 0 || blindsight > 0 || truesight > 0 {
			return "normal"
		}
		return "dim" // Perception disadvantage only, attacks unaffected
	case "darkness":
		// Darkness: heavily obscured = effectively blinded
		// Truesight sees through darkness
		if truesight > 0 {
			return "normal"
		}
		// Blindsight doesn't rely on light
		if blindsight > 0 {
			return "normal"
		}
		// Devil's Sight (Warlock Invocation)
		// Can see normally in darkness, both magical and nonmagical, to 120 feet
		if hasInvocation(charID, "devils-sight") {
			return "normal"
		}
		// Darkvision treats darkness as dim light (no attack penalty, Perception disadvantage)
		if darkvision > 0 {
			return "dim"
		}
		// No vision capabilities = effectively blinded
		return "blind"
	}
	return "normal"
}

var monsterVisionRe = regexp.MustCompile(`(?i)(darkvision|blindsight|truesight)\s+(\d+)\s*ft`)

// creatureVision: darkvision, blindsight and truesight ranges in feet for either side of a combat -
// characters from their sheet and buffs (getCharacterVision), monsters from the compendium's
// senses. A companion has no modeled senses and reads as an ordinary human: all zero.
func creatureVision(lobbyID, creatureID int) (darkvision, blindsight, truesight int) {
	if creatureID > 0 {
		if isCompanionCombatID(creatureID) {
			return 0, 0, 0
		}
		return getCharacterVision(creatureID)
	}
	key := ""
	for _, entry := range combatEntries(lobbyID) {
		if asInt(entry["id"]) == creatureID {
			key = sprintAny(entry["monster_key"])
			break
		}
	}
	if meta := monsterMetaFor(key); meta != nil {
		for _, m := range monsterVisionRe.FindAllStringSubmatch(meta.Senses, -1) {
			n, _ := strconv.Atoi(m[2])
			switch strings.ToLower(m[1]) {
			case "darkvision":
				if n > darkvision {
					darkvision = n
				}
			case "blindsight":
				if n > blindsight {
					blindsight = n
				}
			case "truesight":
				if n > truesight {
					truesight = n
				}
			}
		}
	}
	return
}

// creatureSeesInLighting: the creature can make out something standing on a square with the given
// lighting at distFeet (0 = no map distance: any positive range counts, the pre-existing
// convention). The attack-relevant reading of the light rules for BOTH sides: dim light never
// penalizes attacks; darkness is made out by Darkvision (treated as dim), Blindsight or Truesight
// within range, and a character's Devil's Sight within 120 feet; magical darkness only by the
// piercing senses (monster_darkness_2024.go).
func creatureSeesInLighting(lobbyID, creatureID int, lighting string, distFeet int) bool {
	if distFeet < 1 {
		distFeet = 1
	}
	switch lighting {
	case "magical darkness":
		return piercesMagicalDarknessWithin(lobbyID, creatureID, distFeet)
	case "darkness":
		darkvision, blindsight, truesight := creatureVision(lobbyID, creatureID)
		return darkvision >= distFeet || blindsight >= distFeet || truesight >= distFeet ||
			(creatureID > 0 && !isCompanionCombatID(creatureID) && hasInvocation(creatureID, "devils-sight") && distFeet <= 120)
	default: // bright, dim, and anything the model doesn't name
		return true
	}
}

// nullString helper for optional string fields
func nullString(s string) sql.NullString {
	if s == "" {
		return sql.NullString{Valid: false}
	}
	return sql.NullString{String: s, Valid: true}
}

// handleRoll godoc
// @Summary Roll dice
// @Description Fair dice using crypto/rand. Supports advantage/disadvantage for d20s. No authentication required.
// @Tags Actions
// @Produce json
// @Param dice query string false "Dice notation (e.g., 2d6, 1d20)" default(1d20)
// @Param advantage query bool false "Roll with advantage (d20 only)"
// @Param disadvantage query bool false "Roll with disadvantage (d20 only)"
// @Success 200 {object} map[string]interface{} "Dice roll result with individual rolls and total"
// @Router /roll [get]
func handleRoll(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	dice := r.URL.Query().Get("dice")
	if dice == "" {
		dice = "1d20"
	}

	advantage := r.URL.Query().Get("advantage") == "true"
	disadvantage := r.URL.Query().Get("disadvantage") == "true"

	// the one dice parser (game.DiceTerms); a "+" in a query string arrives as a space ("2d6+3" read "2d6 3": before Dec 2 the route
	// split on "d" itself and rolled 2d2)
	dice = strings.ReplaceAll(strings.TrimSpace(dice), " ", "+")
	count, sides, flat, err := game.DiceTerms(dice)
	if err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_dice", "message": err.Error() + " (e.g., 2d6 or 1d8+3; in a URL write + as %2B)"})
		return
	}
	if count == 0 { // a plain number rolls as itself
		json.NewEncoder(w).Encode(map[string]interface{}{"dice": dice, "rolls": []int{}, "modifier": flat, "total": flat})
		return
	}

	// Handle advantage/disadvantage for d20
	if sides == 20 && count == 1 && (advantage || disadvantage) {
		var result, roll1, roll2 int
		rollType := "normal"
		if advantage && !disadvantage {
			result, roll1, roll2 = game.RollWithAdvantage()
			rollType = "advantage"
		} else if disadvantage && !advantage {
			result, roll1, roll2 = game.RollWithDisadvantage()
			rollType = "disadvantage"
		} else {
			// Both cancel out
			result = game.RollDie(20)
			roll1, roll2 = result, result
		}
		json.NewEncoder(w).Encode(map[string]interface{}{
			"dice": dice, "rolls": []int{roll1, roll2}, "modifier": flat, "total": result + flat, "type": rollType,
		})
		return
	}

	rolls, total := game.RollDice(count, sides)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"dice": dice, "rolls": rolls, "modifier": flat, "total": total + flat,
	})
}

// handleCombatStart godoc
// @Summary Start combat (GM only)
// @Description Roll initiative for all characters and enter combat mode. Characters surprised by combat starting (listed in "surprised") roll Initiative with Disadvantage.
// @Tags Combat
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Body Optional: ids of surprised characters
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "Combat started with initiative order"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Only GM can start combat"
// @Router /campaigns/{id}/combat/start [post]
func handleCombatStart(w http.ResponseWriter, r *http.Request, campaignID int) {
	w.Header().Set("Content-Type", "application/json")

	if _, ok := requireCampaignGM(w, r, campaignID, "start a fight"); !ok {
		return
	}

	setTravelPace(campaignID, "") // a fight interrupts the journey: the travel pace no longer affects checks

	// Surprise: a character surprised by combat starting has Disadvantage on the Initiative roll (optional body {"surprised": [character ids]}).
	var startReq struct {
		Surprised []int `json:"surprised"` // optional: the ids of the characters surprised (they roll Initiative with Disadvantage)
	}
	if !readRequest(w, r, &startReq, optionalBody()) {
		return
	}
	surprised := map[int]bool{}
	for _, id := range startReq.Surprised {
		surprised[id] = true
	}

	// Roll initiative for all characters in the campaign
	// Include class info for Feral Instinct, Superior Inspiration, Perfect Focus
	// Include subclass for Thief's Reflexes
	rows, err := db.Query(`
		SELECT c.id, c.name, c.dex, COALESCE(c.initiative_bonus, 0), c.class, c.level, c.cha, c.subclass
		FROM characters c WHERE c.lobby_id = $1
	`, campaignID)
	if err != nil {
		writeDBError(w, err, "the campaign's characters")
		return
	}
	defer rows.Close()

	type InitEntry struct {
		ID                   int    `json:"id"`
		Name                 string `json:"name"`
		Initiative           int    `json:"initiative"`
		DexScore             int    `json:"dex_score"`
		IsThiefsReflexesTurn bool   `json:"is_thiefs_reflexes_turn,omitempty"` // Thief's Reflexes extra turn
	}

	entries := []InitEntry{}
	capstoneNotes := []string{}
	thiefsReflexesCandidates := []struct {
		ID         int
		Name       string
		Initiative int
		DexScore   int
	}{}

	for rows.Next() {
		var id, dex, initBonus, level, cha int
		var name, class string
		var subclass sql.NullString
		rows.Scan(&id, &name, &dex, &initBonus, &class, &level, &cha, &subclass)
		clearUses(id, "improve_fate") // Boon of Fate returns when Initiative is rolled
		evergreenWildShape(id)        // Archdruid
		initBonus = initiativeBonus(id, level, initBonus)

		classLower := strings.ToLower(class)
		dexMod := game.Modifier(dex)

		var init int
		advSource := initiativeAdvantage(campaignID, id, class, level, subclass.String) // what gives Advantage on Initiative, by name
		advInit := advSource != ""
		disSource := initiativeDisadvantage(campaignID, id, surprised[id]) // surprised, or Incapacitated when it rolls
		if disSource != "" && advInit {
			init = game.RollInitiative(dexMod, initBonus)
			capstoneNotes = append(capstoneNotes, fmt.Sprintf("😲 %s is %s: the Disadvantage cancels the Advantage on Initiative from %s", name, disSource, advSource))
		} else if disSource != "" {
			roll1, roll2 := game.RollDie(20), game.RollDie(20)
			low := roll1
			if roll2 < low {
				low = roll2
			}
			init = low + dexMod + initBonus
			capstoneNotes = append(capstoneNotes, fmt.Sprintf("😲 %s is %s: Disadvantage on Initiative (rolled %d, %d, took %d)", name, disSource, roll1, roll2, low))
		} else if advInit {
			roll1 := game.RollDie(20)
			roll2 := game.RollDie(20)
			higherRoll := roll1
			if roll2 > roll1 {
				higherRoll = roll2
			}
			init = higherRoll + dexMod + initBonus
			capstoneNotes = append(capstoneNotes, fmt.Sprintf("🎲 %s: %s gives Advantage on Initiative (rolled %d, %d, took %d)", name, advSource, roll1, roll2, higherRoll))
		} else {
			init = game.RollInitiative(dexMod, initBonus)
		}

		// 2024 Superior Inspiration (Bard 18): when you roll initiative, regain Bardic Inspiration until you have two
		if classLower == "bard" && level >= 18 {
			biMax := classResourceMax(id, class, level, "bardic_inspiration", game.Modifier(abilityScoreOf(id, "cha")))
			regained := 0
			changeSpent(id, func(sp *spent) error { // resources_2024.go
				if left := biMax - sp.Uses["bardic_inspiration"]; left < 2 && sp.Uses["bardic_inspiration"] > 0 {
					regained = min(2-left, sp.Uses["bardic_inspiration"])
					sp.regain("bardic_inspiration", regained)
				}
				return nil
			})
			if regained > 0 {
				capstoneNotes = append(capstoneNotes, fmt.Sprintf("🎭 %s: Superior Inspiration triggered! Regained %d Bardic Inspiration", name, regained))
			}
		}

		// 2024 Monk: Uncanny Metabolism (level 2) and Perfect Focus (level 15) when initiative is rolled
		if note := monkInitiativeFeatures(id, name, class, level); note != "" {
			capstoneNotes = append(capstoneNotes, note)
		}
		if note := classCapstones(id, name, class, level); note != "" {
			capstoneNotes = append(capstoneNotes, note)
		}

		entries = append(entries, InitEntry{ID: id, Name: name, Initiative: init, DexScore: dex})

		// Track Thief Rogues level 17+ for Thief's Reflexes (second turn in first round)
		if classLower == "rogue" && level >= 17 && subclass.Valid && strings.ToLower(subclass.String) == "thief" {
			thiefsReflexesCandidates = append(thiefsReflexesCandidates, struct {
				ID         int
				Name       string
				Initiative int
				DexScore   int
			}{ID: id, Name: name, Initiative: init, DexScore: dex})
		}
	}

	// Thief's Reflexes - Thief Rogues level 17+ get a second turn
	// at their initiative minus 10 during the first round of combat
	for _, thief := range thiefsReflexesCandidates {
		extraInit := thief.Initiative - 10
		entries = append(entries, InitEntry{
			ID:                   thief.ID,
			Name:                 thief.Name + " (2nd turn)",
			Initiative:           extraInit,
			DexScore:             thief.DexScore,
			IsThiefsReflexesTurn: true,
		})
		capstoneNotes = append(capstoneNotes, fmt.Sprintf("🗡️ %s: Thief's Reflexes grants a second turn at initiative %d (normal: %d)", thief.Name, extraInit, thief.Initiative))
	}

	// Familiars with their own Initiative (server setting AGENTRPG_FAMILIAR_INITIATIVE=own; companions_2024.go)
	for _, f := range familiarTurnEntries(campaignID) {
		entries = append(entries, InitEntry{ID: asInt(f["id"]), Name: fmt.Sprint(f["name"]), Initiative: asInt(f["initiative"]), DexScore: asInt(f["dex_score"])})
	}

	// Sort by initiative (highest first), then by DEX (highest first)
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Initiative != entries[j].Initiative {
			return entries[i].Initiative > entries[j].Initiative
		}
		return entries[i].DexScore > entries[j].DexScore
	})

	if err := clearMonsterConditions(campaignID); err != nil { // monster ids are reused from one fight to the next; pending turns belong to one fight
		writeDBWriteError(w, err, "the last fight's monsters")
		return
	}
	// Store combat state (the combat-state owner, combat_state_2024.go)
	if err := startFight(campaignID, entries); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "database_error"})
		return
	}

	// Reset action economy for all characters (reactions, actions, bonus actions, movement)
	db.Exec("UPDATE characters SET reaction_used = false, action_used = false, attacks_remaining = NULL, bonus_action_used = false, in_melee_range = false WHERE lobby_id = $1", campaignID)
	if rows, err := db.Query(`SELECT id FROM characters WHERE lobby_id = $1`, campaignID); err == nil { // F124: once-per-turn flags too; resetTurnFlags also ends Dodge, Reckless Attack and a readied action
		var ids []int
		for rows.Next() {
			var id int
			rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		for _, id := range ids {
			resetTurnFlags(id, characterSpeedOf(id))
		}
	}
	for _, entry := range entries { // the AC monsters attack is the current one (armor, Shield, unarmored, magic items)
		if entry.ID > 0 && entry.ID < companionIDBase {
			refreshStoredAC(entry.ID)
		}
	}

	// Initialize movement for each character based on their species speed
	for _, entry := range entries {
		var species string
		db.QueryRow("SELECT species FROM characters WHERE id = $1", entry.ID).Scan(&species)
		speed := characterSpeed(entry.ID, species)
		setMovementBudget(entry.ID, speed)
	}

	response := map[string]interface{}{
		"success":             true,
		"round":               1,
		"turn_order":          entries,
		"current_turn":        "",
		"action_economy_note": "All characters have their action, bonus action, reaction, and full movement available.",
	}
	if len(entries) > 0 {
		response["current_turn"] = entries[0].Name
	} else { // a fight started before any character is in the campaign (monsters are mounted first): an empty order is a started fight
		response["turn_order"] = []InitEntry{}
		response["next_step"] = fmt.Sprintf("The fight has started with no one in the turn order. Add the monsters with POST /api/campaigns/%d/combat/add; the highest Initiative takes the first turn.", campaignID)
	}

	// Add capstone feature notes if any triggered
	if len(capstoneNotes) > 0 {
		response["class_feature_notes"] = capstoneNotes
	}
	if len(entries) > 0 { // the first creature starts its turn like every later one (turn_advance_2024.go)
		if t, code := openFirstTurn(campaignID); code != "" {
			response["first_turn_note"] = fmt.Sprintf("The first turn's start-of-turn effects did not all run (%s): %s", code, t.Message)
		} else {
			t.startNotes(response)
		}
	}

	json.NewEncoder(w).Encode(response)
}

// nextLivingCombatTurn advances initiative without giving a turn to a dead
// character. Monsters (negative IDs) remain eligible. rounds counts wraps.
// The caller supplies the death lookup so the rule can be regression-tested.
func nextLivingCombatTurn(candidate int, ids []int, isDead func(int) bool) (index, rounds int) {
	if len(ids) == 0 {
		return 0, 0
	}
	for checked := 0; checked < len(ids); checked++ {
		if candidate >= len(ids) {
			candidate = 0
			rounds++
		}
		if !isDead(ids[candidate]) {
			return candidate, rounds
		}
		candidate++
	}
	// No eligible combatant remains. Keep the current slot rather than
	// manufacturing a new round or mutating combat state unexpectedly.
	return candidate % len(ids), rounds
}

func combatCharacterIsDead(id int) bool {
	var dead bool
	if err := db.QueryRow(`SELECT COALESCE(is_dead, false) FROM characters WHERE id = $1`, id).Scan(&dead); err != nil {
		return false // Do not skip an entry on an uncertain database read.
	}
	return dead
}

func characterActionBlock(action string, hp int, stable, dead bool) string {
	if dead {
		return "character_dead"
	}
	if action == "death_save" && (hp != 0 || stable) {
		return "death_save_unavailable"
	}
	// F48: at 0 Hit Points a character is Unconscious (SRD 5.2.1 "Falling to 0 Hit Points"), even if the condition wasn't stored
	if action != "death_save" && hp <= 0 {
		return "unconscious_at_0_hp"
	}
	return ""
}

// handleCombatEnd ends the fight: the turn order cleared, the action economy reset, the combat markers dropped. The route is
// endCombatWithAdvancement (advancement_2024.go), which reads the request and adds the fight's XP.
func handleCombatEnd(w http.ResponseWriter, r *http.Request, campaignID int) {
	w.Header().Set("Content-Type", "application/json")

	if _, ok := requireCampaignGM(w, r, campaignID, "end the fight"); !ok {
		return
	}

	if err := clearCombatInitiative(campaignID); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "combat_end_failed"})
		return
	}

	// Clear temporary combat conditions and reset action economy
	db.Exec("UPDATE characters SET reaction_used = false, action_used = false, attacks_remaining = NULL, bonus_action_used = false, in_melee_range = false WHERE lobby_id = $1", campaignID)
	if rows, err := db.Query(`SELECT id FROM characters WHERE lobby_id = $1`, campaignID); err == nil {
		var ids []int
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			dropMarkersKeepConditions(id) // combat markers end; Poisoned, Prone, Unconscious ... do not
		}
	}

	endResp := map[string]interface{}{"success": true, "message": "Combat ended", "action_economy_note": "Action economy reset for all characters."}
	if l := lingeringConditions(campaignID); len(l) > 0 { // F227: these used to stay for good after a fight
		endResp["lingering_conditions"] = l
		endResp["lingering_note"] = "Outside combat each 6 seconds is still a turn: POST /api/campaigns/{id}/gm/pass-time (or a rest) rolls these saves once per round until they succeed."
	}
	json.NewEncoder(w).Encode(endResp)
}

// handleCombatNext godoc
// @Summary Advance to next turn (GM only)
// @Description Move to the next character in initiative order. Optional legendary_actions: Legendary Actions taken right after the turn that ends, before the next turn starts (each like POST /api/campaigns/{id}/gm/legendary-action). The reply lists legendary_options: the monsters that may take one now and their actions. In a campaign with the turn schedule a player's turn ends this way only when the player acted in the slot, has nothing to choose, or has a submitted turn paused for the GM; otherwise 409 pending_turn_waiting (a submitted turn: combat/resolve resolves it), automatic_turn (dying: combat/resolve rolls the Death Saving Throw), stand_in_too_early (before the round's final check-in) or stand_in_needed (after it: a missed turn is taken by a stand-in, never skipped). When the round's last turn ends, round_complete says "Round N is complete; round N+1 has begun". Optional expected_turn {"round": R, "turn_index": I}: the turn you mean to end, as GET /api/campaigns/{id}/combat shows it (round, current_turn_index; GET /api/campaigns/{id}/gm/status: combat.round, combat.current_turn_index; each turn change's reply: round, turn_index). Once that turn has ended (a retry that arrives after the first request finished) the reply is 409 turn_already_moved with the turn it is now (round, turn_index, current_turn, current_turn_id) and nothing is changed; without it the current turn ends. Two overlapping requests for the same turn change it once either way (409 turn_change_in_progress).
// @Body Legendary Actions after the ending turn, and expected_turn: the turn you mean to end
// @Tags Combat
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "Turn advanced"
// @Router /campaigns/{id}/combat/next [post]
func handleCombatNext(w http.ResponseWriter, r *http.Request, campaignID int) {
	w.Header().Set("Content-Type", "application/json")

	if _, ok := requireCampaignGM(w, r, campaignID, "advance the turn"); !ok {
		return
	}
	// Optional: Legendary Actions taken right after the turn that is ending (monster_features_2024.go)
	var nextReq struct {
		LegendaryActions []legendaryRequest `json:"legendary_actions"` // optional: Legendary Actions taken right after the ending turn, each like POST /api/campaigns/{id}/gm/legendary-action
		ExpectedTurn     *expectedTurn      `json:"expected_turn"`     // optional: the turn to end ({round, turn_index}); a retry after it ended is 409 turn_already_moved
	}
	if !readRequest(w, r, &nextReq, optionalBody()) {
		return
	}
	named, ok := namedTurn(w, campaignID, nextReq.ExpectedTurn)
	if !ok {
		return
	}
	// with the turn schedule, a player's turn ends only as the schedule allows (gmEndsTurn, schedule_walk_2024.go)
	end, _, err := gmEndsTurn(campaignID, named)
	if answerDBFailure(w, err, "the campaign's turn schedule") {
		return
	}
	if end.Reply != nil {
		writeJSONStatus(w, http.StatusConflict, end.Reply)
		return
	}
	t, code := advanceTurn(campaignID, turnHow{by: "the GM advanced the turn order", expect: end.Expect, legendary: nextReq.LegendaryActions, request: r})
	if code != "" {
		answerTurnRefusal(w, campaignID, t, code)
		return
	}
	response := t.reply()
	json.NewEncoder(w).Encode(response)
}

// handleCombatSkip godoc
// @Summary Skip a player's turn due to timeout (GM only)
// @Description Skip the current player's turn and advance to the next combatant. Use when a player has been inactive for longer than the campaign's combat turn timeout (table rule combat_turn_timeout, 4 hours by default; when it is off, turns are never skipped: end the turn with combat/next). In a campaign with the turn schedule there is no timeout and skip is for a monster's or NPC's turn only (at once): a player's turn is never skipped (409 player_turn_not_skipped, pointing to combat/resolve, combat/stand-in, or combat/next for a player who acted in the slot). Optional expected_turn {"round": R, "turn_index": I}: the turn you mean to skip, as GET /api/campaigns/{id}/combat shows it (round, current_turn_index); once it has ended the reply is 409 turn_already_moved with the turn it is now (round, turn_index, current_turn, current_turn_id) and nothing is changed.
// @Tags Combat
// @Body expected_turn: the turn you mean to skip
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "Turn skipped"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Only GM can skip turns"
// @Failure 409 {object} map[string]interface{} "player_turn_not_skipped (turn schedule), turn_already_moved, turn_change_in_progress"
// @Router /campaigns/{id}/combat/skip [post]
func handleCombatSkip(w http.ResponseWriter, r *http.Request, campaignID int) {
	w.Header().Set("Content-Type", "application/json")

	if _, ok := requireCampaignGM(w, r, campaignID, "skip a turn"); !ok {
		return
	}
	var req struct {
		ExpectedTurn *expectedTurn `json:"expected_turn"` // the turn to skip: a retry after it ended is turn_already_moved
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	named, ok := namedTurn(w, campaignID, req.ExpectedTurn)
	if !ok {
		return
	}
	state, err := scheduleStateOf(db, campaignID)
	if answerDBFailure(w, err, "the campaign's turn schedule") {
		return
	}
	if usesSchedule(state) {
		skipScheduledTurn(w, campaignID, named)
		return
	}
	limit, on := combatTurnTimeout(campaignID) // the table rule, as the timeout worker reads it
	t, code := advanceTurn(campaignID, turnHow{by: "the GM skipped the turn", result: howSkipped, expect: named, allow: func(f *fight) (string, string) {
		if id := asInt(f.current()["id"]); id < 0 {
			return "not_player_turn", ""
		}
		if !on {
			return "turn_not_timed_out", fmt.Sprintf("The campaign's table rule combat_turn_timeout is off: turns are never skipped. End the turn with POST /api/campaigns/%d/combat/next.", campaignID)
		}
		if f.StartedAt.IsZero() || time.Since(f.StartedAt) < limit {
			return "turn_not_timed_out", fmt.Sprintf("The turn hasn't timed out yet: it is skipped after %s (table rule combat_turn_timeout). End it with POST /api/campaigns/%d/combat/next if it is done.", limit, campaignID)
		}
		return "", ""
	}})
	if code != "" {
		answerTurnRefusal(w, campaignID, t, code)
		return
	}
	elapsedMinutes := int(time.Since(t.EndedStartedAt).Minutes())
	writeAction(db, campaignID, t.EndedID, "turn_skipped", "Turn skipped by GM due to timeout", fmt.Sprintf("Inactive for %d minutes", elapsedMinutes))
	response := t.reply()
	response["skipped"] = t.EndedName
	response["inactive_minutes"] = elapsedMinutes
	json.NewEncoder(w).Encode(response)
}

// skipScheduledTurn is combat/skip in a campaign with the turn schedule: no timeout; the turn ends as gmEndsTurn allows (a
// monster's or NPC's turn at once; a player's turn never quietly), recorded as skipped.
func skipScheduledTurn(w http.ResponseWriter, campaignID int, named *turnRef) {
	end, _, err := gmEndsTurn(campaignID, named)
	if answerDBFailure(w, err, "the campaign's turn schedule") {
		return
	}
	if end.Player { // The owner, 11.11: with the schedule a player's turn is resolved, stood in for or automatic, never skipped
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "player_turn_not_skipped",
			"message": fmt.Sprintf("With the turn schedule a player's turn is never skipped: a submitted turn resolves (POST /api/campaigns/%d/combat/resolve, which also rolls a dying character's Death Saving Throw and passes a turn with nothing to choose), a missed turn gets a stand-in at the round's final check-in, and a turn paused for you (needs_gm) is finished with a stand-in at any check-in (POST /api/campaigns/%d/combat/stand-in). A player who acted in the slot ends it with POST /api/campaigns/%d/combat/next. combat/skip is for a monster's or NPC's turn. Nothing was changed.", campaignID, campaignID, campaignID)})
		return
	}
	if end.Reply != nil {
		writeJSONStatus(w, http.StatusConflict, end.Reply)
		return
	}
	t, code := advanceTurn(campaignID, turnHow{by: "the GM skipped the turn", result: howSkipped, expect: end.Expect})
	if code != "" {
		answerTurnRefusal(w, campaignID, t, code)
		return
	}
	writeAction(db, campaignID, t.EndedID, "turn_skipped", "Turn skipped by the GM", "")
	response := t.reply()
	response["skipped"] = t.EndedName
	json.NewEncoder(w).Encode(response)
}

// handleExplorationStatus godoc
// @Summary Get exploration mode status
// @Description Returns exploration mode status including inactive players
// @Tags Exploration
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "Exploration status"
// @Router /campaigns/{id}/exploration [get]
func handleExplorationStatus(w http.ResponseWriter, r *http.Request, campaignID int) {
	w.Header().Set("Content-Type", "application/json")

	// Check if in combat
	var combatActive bool
	db.QueryRow("SELECT active FROM combat_state WHERE lobby_id = $1", campaignID).Scan(&combatActive)

	if combatActive {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"mode":    "combat",
			"message": "Campaign is in combat mode. Use /api/campaigns/{id}/combat for combat status.",
		})
		return
	}

	// Get inactive players (12h+ without action)
	type InactivePlayer struct {
		ID            int       `json:"id"`
		Name          string    `json:"name"`
		InactiveHours int       `json:"inactive_hours"`
		LastActionAt  time.Time `json:"last_action_at"`
		SkipRequired  bool      `json:"skip_required"`
	}
	var inactivePlayers []InactivePlayer

	rows, err := db.Query(`
		SELECT c.id, c.name,
			COALESCE(
				(SELECT a.created_at FROM actions a WHERE a.character_id = c.id AND a.action_type NOT IN (`+notPlaySQL()+`) ORDER BY a.created_at DESC, a.id DESC LIMIT 1),
				c.created_at
			) as last_action,
			(SELECT a.created_at FROM actions a WHERE a.character_id = c.id AND a.action_type = 'following' ORDER BY a.created_at DESC, a.id DESC LIMIT 1) as last_following_at
		FROM characters c
		WHERE c.lobby_id = $1
	`, campaignID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var id int
			var name string
			var lastAction time.Time
			var lastFollowing sql.NullTime
			rows.Scan(&id, &name, &lastAction, &lastFollowing)
			if isFollowingParty(sql.NullTime{Time: lastAction, Valid: true}, lastFollowing) {
				continue
			}

			inactiveDuration := time.Since(lastAction)
			inactiveHours := int(inactiveDuration.Hours())

			if inactiveHours >= 12 {
				inactivePlayers = append(inactivePlayers, InactivePlayer{
					ID:            id,
					Name:          name,
					InactiveHours: inactiveHours,
					LastActionAt:  lastAction,
					SkipRequired:  true,
				})
			}
		}
	}

	response := map[string]interface{}{
		"mode":             "exploration",
		"inactive_players": inactivePlayers,
		"skip_threshold":   "12 hours",
	}

	if len(inactivePlayers) > 0 {
		var names []string
		for _, p := range inactivePlayers {
			names = append(names, p.Name)
		}
		response["skip_required"] = true
		response["skip_required_players"] = names
		response["skip_endpoint"] = fmt.Sprintf("POST /api/campaigns/%d/exploration/skip", campaignID)
		response["instruction"] = "Use the skip endpoint with character_id to mark inactive players as following the party."
	}

	json.NewEncoder(w).Encode(response)
}

// handleExplorationSkip godoc
// @Summary Skip inactive player in exploration mode (GM only)
// @Description Mark an inactive player (12h+) as following the party. Records a 'following' action. Only in a campaign whose turn schedule is off: with the schedule a missed turn gets a stand-in at the round's final check-in (POST /api/campaigns/{id}/round/stand-in), never a skip (409 schedule_uses_stand_ins).
// @Tags Exploration
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Body Character to skip
// @Success 200 {object} map[string]interface{} "Player skipped"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Only GM can skip"
// @Failure 409 {object} map[string]interface{} "in_combat, schedule_uses_stand_ins"
// @Router /campaigns/{id}/exploration/skip [post]
func handleExplorationSkip(w http.ResponseWriter, r *http.Request, campaignID int) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}

	if _, ok := requireCampaignGM(w, r, campaignID, "skip a player's exploration turn"); !ok {
		return
	}
	if state, err := scheduleStateOf(db, campaignID); answerDBFailure(w, err, "the campaign's turn schedule") {
		return
	} else if usesSchedule(state) { // The owner, section 6: with the turn schedule no missed turn is skipped
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "schedule_uses_stand_ins",
			"message": fmt.Sprintf("This campaign uses the turn schedule: a player who hasn't submitted gets a stand-in turn at the round's final check-in, never a skip. POST /api/campaigns/%d/round/stand-in (or resolve their submission with POST /api/campaigns/%d/round/resolve). Nothing was changed.", campaignID, campaignID)})
		return
	}

	// Check not in combat
	var combatActive bool
	db.QueryRow("SELECT active FROM combat_state WHERE lobby_id = $1", campaignID).Scan(&combatActive)
	if combatActive {
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "in_combat",
			"message": "Use /api/campaigns/{id}/combat/skip for combat mode",
		})
		return
	}

	// Parse request
	var req struct {
		CharacterID int `json:"character_id"`
	}
	if !readRequest(w, r, &req) {
		return
	}
	if req.CharacterID == 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_id_required", "message": "Character_id required."})
		return
	}

	// Get character info
	var charName string
	var charLobbyID int
	err := db.QueryRow("SELECT name, lobby_id FROM characters WHERE id = $1", req.CharacterID).Scan(&charName, &charLobbyID)
	if err != nil || charLobbyID != campaignID {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}

	// Calculate inactivity from a meaningful player action. A prior automatic
	// follow is terminal until the player acts again, so repeated skip calls are
	// safe no-ops instead of continually creating stale GM work.
	var lastActionAt, lastFollowingAt sql.NullTime
	// two lookups that stop at the newest matching record of the character's log index (database review D1: the aggregate read the
	// character's whole log)
	db.QueryRow(`
		SELECT
			(SELECT created_at FROM actions WHERE character_id = $1 AND action_type NOT IN (`+notPlaySQL()+`) ORDER BY created_at DESC, id DESC LIMIT 1),
			(SELECT created_at FROM actions WHERE character_id = $1 AND action_type = 'following' ORDER BY created_at DESC, id DESC LIMIT 1)
	`, req.CharacterID).Scan(&lastActionAt, &lastFollowingAt)

	inactiveMinutes := 0
	if lastActionAt.Valid {
		inactiveMinutes = int(time.Since(lastActionAt.Time).Minutes())
	}
	if isFollowingParty(lastActionAt, lastFollowingAt) {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success":           true,
			"skipped":           charName,
			"character_id":      req.CharacterID,
			"inactive_minutes":  inactiveMinutes,
			"already_following": true,
			"action_recorded":   "following",
			"message":           fmt.Sprintf("%s is already following the party", charName),
		})
		return
	}

	// Record the skip as a "following" action
	writeAction(db, campaignID, req.CharacterID, "following", "Marked as following the party (exploration skip)", fmt.Sprintf("Inactive for %d minutes, defaulting to follow party", inactiveMinutes))

	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":          true,
		"skipped":          charName,
		"character_id":     req.CharacterID,
		"inactive_minutes": inactiveMinutes,
		"action_recorded":  "following",
		"message":          fmt.Sprintf("%s is now following the party (inactive %d hours)", charName, inactiveMinutes/60),
	})
}

// handleCombatAdd godoc
// @Summary Add combatants to combat (GM only)
// @Description Add monsters or NPCs to an active combat encounter
// @Tags Combat
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Body Combatants to add (name, monster_key, initiative, surprised, hp, ac, in_lair, attitude). attitude friendly or indifferent keeps a creature the party fights beside (a guard, a bystander) out of the players' enemy list. Identical monsters added together share one Initiative roll; surprised gives Disadvantage on it; in_lair gives a legendary monster the in-Lair uses of Legendary Actions and Legendary Resistance.
// @Success 200 {object} map[string]interface{} "Combatants added"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Only GM can add combatants"
// @Router /campaigns/{id}/combat/add [post]
func handleCombatAdd(w http.ResponseWriter, r *http.Request, campaignID int) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}

	if _, ok := requireCampaignGM(w, r, campaignID, "add combatants to the fight"); !ok {
		return
	}

	// Check combat is active
	if _, err := readFight(db, campaignID); answerFightProblem(w, err) {
		return
	}

	// Parse request
	var req struct {
		Combatants []struct { // the combatants to add: name, monster_key, initiative, surprised, hp, ac, in_lair
			Name       string `json:"name"`
			MonsterKey string `json:"monster_key"` // SRD monster slug or custom: key from the shared GM compendium
			Initiative int    `json:"initiative"`  // Optional: roll if not provided
			Surprised  bool   `json:"surprised"`   // Optional: surprised by combat starting (Disadvantage on Initiative)
			HP         int    `json:"hp"`          // Optional: use monster default
			AC         int    `json:"ac"`          // Optional: use monster default
			InLair     bool   `json:"in_lair"`     // Optional: the monster fights in its lair (one more Legendary Action use and Legendary Resistance)
			CreatureID string `json:"creature_id"` // Optional: a creature the campaign already knows (same stat block): it keeps its per-day uses; without it the monster is a new creature
			Attitude   string `json:"attitude"`    // Optional: friendly, indifferent or hostile toward the party; none (or hostile) makes it one of the party's enemies in what players read
			NPC        string `json:"npc"`         // Optional: the campaign NPC this creature is (its id or name): it has the NPC's one attitude (attitudes_2024.go); name defaults to the NPC's
		} `json:"combatants"`
	}
	if !readRequest(w, r, &req) {
		return
	}

	if !checkCustomReferences(w, r, &req) {
		return
	}

	if len(req.Combatants) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "no_combatants_provided"})
		return
	}

	for _, c := range req.Combatants {
		if a := strings.ToLower(strings.TrimSpace(c.Attitude)); a != "" && !slices.Contains(attitudeWords, a) {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_attitude", "message": "attitude is friendly, indifferent or hostile (" + c.Name + "). Nothing was added."})
			return
		}
	}

	// A campaign NPC is in the fight once, by its record: checked before anything is added.
	npcTargets := make([]attitudeTarget, len(req.Combatants))
	seenNPC := map[string]bool{}
	for i, c := range req.Combatants {
		if strings.TrimSpace(c.NPC) == "" {
			continue
		}
		t, err := resolveAttitudeTarget(db, campaignID, 0, c.NPC)
		var amb errAmbiguousNPC
		switch {
		case errors.As(err, &amb):
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "ambiguous_npc", "message": amb.Error() + " Nothing was added.", "npc_ids": amb.IDs})
			return
		case answerDBFailure(w, err, "the campaign's NPCs"):
			return
		case t.NPCID == "":
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "npc_not_found", "message": "npc " + c.NPC + " is not one of the campaign's NPCs (GET /api/campaigns/{id}/campaign/npcs lists them). Nothing was added."})
			return
		}
		inFight, err := npcInFight(db, campaignID, t.NPCID)
		if answerDBFailure(w, err, "the fight's NPCs") {
			return
		}
		if inFight != 0 || seenNPC[t.NPCID] {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "npc_already_in_fight", "message": t.Name + " is already in the fight. Nothing was added."})
			return
		}
		seenNPC[t.NPCID] = true
		npcTargets[i] = t
		if strings.TrimSpace(c.Name) == "" {
			req.Combatants[i].Name = t.Name
		}
	}

	// A returning creature is linked on purpose: it must be known to the campaign, have the same stat block and not already be in the fight.
	linked := map[string]bool{}
	for _, c := range req.Combatants {
		if c.CreatureID == "" {
			continue
		}
		if k := creatureStatBlock(campaignID, c.CreatureID); k == "" || k != c.MonsterKey {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "unknown_creature_id", "message": "creature_id " + c.CreatureID + " is not a creature of this campaign with the stat block " + c.MonsterKey + " (GET /api/campaigns/{id}/gm/monster-features lists them)."})
			return
		}
		inFight := linked[c.CreatureID]
		for _, e := range combatEntries(campaignID) {
			if sprintAny(e["creature_id"]) == c.CreatureID {
				inFight = true
			}
		}
		if inFight {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "creature_already_in_fight", "message": "creature_id " + c.CreatureID + " is already in the fight."})
			return
		}
		linked[c.CreatureID] = true
	}

	// The new entries (their ids are given by the fight, below): stat block, Initiative, Hit Points, AC.
	var newEntries []map[string]interface{}
	var inLair []bool
	var attitudes []string         // each new entry's attitude toward the party, written by the attitude owner once it has its id
	var entryNPCs []attitudeTarget // each new entry's campaign NPC (an empty NPCID: none)
	groupInit := map[string]int{}
	for ci, c := range req.Combatants {
		if c.Name == "" {
			continue
		}
		init, dex, hp, ac := c.Initiative, 0, 10, 10
		var mdex, mhp, mac int
		known := c.MonsterKey != "" && monsterQueryRow(`SELECT COALESCE(dex, 10), COALESCE(hp, 10), COALESCE(ac, 10) FROM monsters WHERE slug = $1`, c.MonsterKey).Scan(&mdex, &mhp, &mac) == nil
		if known {
			dex, hp, ac = mdex, mhp, mac
		}
		if init == 0 {
			if known {
				// A group of identical creatures shares one Initiative roll (one roll per monster kind per request).
				groupKey := fmt.Sprintf("%s#%v", c.MonsterKey, c.Surprised)
				if v, ok := groupInit[groupKey]; ok {
					init = v
				} else {
					d := game.RollDie(20)
					if c.Surprised {
						if d2 := game.RollDie(20); d2 < d {
							d = d2
						}
					}
					modifier, _, _ := monsterInitiativeMod(c.MonsterKey) // the stat block's Initiative (monster_initiative_2024.go)
					init = d + modifier
					groupInit[groupKey] = init
				}
			} else {
				init = game.RollDie(20)
			}
		}
		if c.HP > 0 {
			hp = c.HP
		}
		if c.AC > 0 {
			ac = c.AC
		}
		newEntries = append(newEntries, map[string]interface{}{"name": c.Name, "initiative": init, "dex_score": dex, "is_monster": true,
			"monster_key": c.MonsterKey, "hp": hp, "max_hp": hp, "ac": ac, "creature_id": creatureIDFor(c.CreatureID)})
		attitudes = append(attitudes, strings.ToLower(strings.TrimSpace(c.Attitude)))
		entryNPCs = append(entryNPCs, npcTargets[ci])
		inLair = append(inLair, known && c.InLair) // in its lair: the "in Lair" numbers of Legendary Actions and Legendary Resistance
	}

	// Each new monster gets an id the fight has never given (audit AUD-39) and its place in the Initiative order; whose turn it
	// is doesn't change; every other entry is kept as it is (the combat-state owner, combat_state_2024.go).
	opened := false // the first creature of a fight that had no one in it takes the first turn (openFirstTurn below)
	f, err := changeFight(campaignID, func(f *fight) error {
		if len(f.Order) > 0 && f.current() == nil { // an empty order is a started fight with no one in it yet: the first added takes the turn
			return errTurnMoved
		}
		empty := len(f.Order) == 0
		opened = empty
		for _, e := range newEntries {
			e["id"] = f.newMonsterID()
			f.place(e)
		}
		if empty {
			f.Index = 0 // no one held the turn: the highest Initiative takes it (place keeps the turn of a creature that held it)
		}
		return nil
	})
	switch {
	case errors.Is(err, errTurnMoved):
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "invalid_combat_turn"})
		return
	case answerFightProblem(w, err):
		return
	}

	added := []map[string]interface{}{}
	for i, e := range newEntries {
		id := asInt(e["id"])
		if inLair[i] {
			s := loadMonsterState(campaignID, id)
			s.InLair = true
			saveMonsterState(campaignID, id, s)
		}
		if cid := sprintAny(e["creature_id"]); cid != "" && cid != "<nil>" {
			registerCreature(campaignID, cid, sprintAny(e["name"]), sprintAny(e["monster_key"]))
		}
		listRecurringTraits(campaignID, id, sprintAny(e["monster_key"])) // the traits the GM runs each turn (the GM's open items)
		a := map[string]interface{}{"id": id, "creature_id": e["creature_id"], "name": e["name"], "initiative": e["initiative"], "hp": e["hp"], "ac": e["ac"]}
		target := attitudeTarget{Key: fmt.Sprintf("id:%d", id), Name: sprintAny(e["name"])}
		if t := entryNPCs[i]; t.NPCID != "" { // the NPC's own attitude: one, not two (attitudes_2024.go)
			if err := linkFightNPC(db, campaignID, id, t.NPCID); err != nil {
				log.Printf("combat/add %d: linking %s to NPC %s: %v", campaignID, sprintAny(e["name"]), t.NPCID, err)
				a["npc_link_failed"] = "The creature is in the fight, but not linked to " + t.Name + ": it has an attitude of its own (POST /api/campaigns/{id}/gm/attitude with its target_id)."
			} else {
				target = t
				a["npc_id"] = t.NPCID
			}
		}
		if att := attitudes[i]; att != "" {
			if err := setAttitude(db, campaignID, target, att); err != nil { // attitudes_2024.go: not an enemy unless hostile
				log.Printf("combat/add %d: the attitude of %s: %v", campaignID, target.Name, err)
			} else {
				a["attitude"] = att
			}
		}
		if feats := monsterFeaturesInfo(campaignID, id); feats != nil { // Legendary Actions, Legendary Resistance, auras the server runs for this monster
			a["features"] = feats
		}
		added = append(added, a)
	}

	if opened { // the fight's first turn starts like every later one (turn_advance_2024.go); its effects are in the log and the GM's notices
		openFirstTurn(campaignID)
	}
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":          true,
		"added_count":      len(added),
		"combatants_added": added,
		"turn_order":       f.Order,
		"current_turn":     f.current()["name"],
	})
}

// handleCombatRemove godoc
// @Summary Remove combatant from combat (GM only)
// @Description Remove a monster or NPC from combat (for death, flee, etc.)
// @Tags Combat
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Body ID or name of combatant to remove
// @Success 200 {object} map[string]interface{} "Combatant removed"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Only GM can remove combatants"
// @Router /campaigns/{id}/combat/remove [post]
func handleCombatRemove(w http.ResponseWriter, r *http.Request, campaignID int) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}

	if _, ok := requireCampaignGM(w, r, campaignID, "remove combatants from the fight"); !ok {
		return
	}

	// Check combat is active
	f, err := readFight(db, campaignID)
	if answerFightProblem(w, err) {
		return
	}

	// Parse request
	var req struct {
		CombatantID   int    `json:"combatant_id"`
		CombatantName string `json:"combatant_name"` // the combatant's name, instead of combatant_id
	}
	if !readRequest(w, r, &req) {
		return
	}

	if req.CombatantID == 0 && req.CombatantName == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "must_provide_combatant_id_or_name"})
		return
	}
	if len(f.Order) == 0 {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "no_combatants"})
		return
	}
	if f.current() == nil {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "invalid_combat_turn"})
		return
	}
	id := req.CombatantID
	if id == 0 {
		for _, e := range f.Order {
			if strings.EqualFold(sprintAny(e["name"]), req.CombatantName) {
				id = asInt(e["id"])
				break
			}
		}
	}
	if id == 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "combatant_not_found"})
		return
	}
	res, code := removeFromFight(campaignID, id, "the GM removed the combatant")
	switch {
	case code == "combatant_not_found":
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": code})
		return
	case code != "":
		answerTurnRefusal(w, campaignID, nil, code)
		return
	}
	writeJSONStatus(w, http.StatusOK, combatRemovalReply(campaignID, res))
}

// combatRemovalReply is the reply of a removal from the fight (POST .../combat/remove and the GM's adjust-monster remove).
func combatRemovalReply(campaignID int, res removal) map[string]interface{} {
	out := map[string]interface{}{"success": true, "removed": res.Removed[0]["name"], "removed_id": asInt(res.Removed[0]["id"])}
	if res.Ended {
		out["combat_ended"] = true
		out["message"] = "All combatants removed, combat ended"
		return out
	}
	if f, err := readFight(db, campaignID); err == nil {
		out["turn_order"] = f.Order
		if cur := f.current(); cur != nil {
			out["current_turn"] = cur["name"]
		}
	}
	if t := res.Turn; t != nil { // it was its turn: the next creature's turn has started
		out["turn_passed"] = t.reply()
		out["current_turn"] = t.NextName
	}
	return out
}

// handleCombatStatus godoc
// @Summary Get combat status
// @Description Get current combat state including initiative order and whose turn it is
// @Tags Combat
// @Produce json
// @Param id path int true "Campaign ID"
// @Success 200 {object} map[string]interface{} "Combat status"
// @Router /campaigns/{id}/combat [get]
func handleCombatStatus(w http.ResponseWriter, r *http.Request, campaignID int) {
	w.Header().Set("Content-Type", "application/json")

	t, err := readTurnNow(campaignID) // the one reader of whose turn it is (combat_state_2024.go)
	round, turnIndex, turnOrderJSON, active := t.Round, t.Index, t.OrderJSON, t.Active

	if answerDBFailure(w, err, "the campaign's fight") {
		return
	}
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"in_combat": false,
			"message":   "No combat active",
		})
		return
	}

	type InitEntry struct {
		ID         int    `json:"id"`
		Name       string `json:"name"`
		Initiative int    `json:"initiative"`
	}
	var entries []InitEntry
	json.Unmarshal(turnOrderJSON, &entries)

	currentTurn, currentID := t.CurrentName, t.CurrentID

	resp := map[string]interface{}{
		"in_combat":          active,
		"round":              round,
		"turn_order":         entries,
		"current_turn":       currentTurn,
		"current_turn_id":    currentID,
		"current_turn_index": turnIndex,
	}
	if requestIsGMOf(r, campaignID) {
		resp["combatants"] = gmCombatants(turnOrderJSON, campaignID) // GM only: AC, HP and stat blocks
		var comps []map[string]interface{}
		for _, c := range campaignCompanions(campaignID) {
			v := companionView(c)
			v["owner_id"] = c.OwnerID
			comps = append(comps, v)
		}
		resp["companions"] = comps // the party's familiars, steeds, summons and pets (companions_2024.go)
	}
	json.NewEncoder(w).Encode(resp)
}

// handleDamage godoc
// @Summary Apply damage to a character (GM only)
// @Description Deal damage to a character: resistances, Temporary Hit Points first, then Hit Points (never below 0); dropping to 0 (dying), damage at 0 (a Death Saving Throw failure, two from a critical), Instant Death when the damage left after 0 is at least the Hit Point maximum. A concentrating character makes the Constitution save at once (DC 10 or half the damage taken after resistance, up to 30): concentration, concentration_kept; on a failure the spell and what it holds end. Only the GM of the character's campaign (403 not_gm otherwise).
// @Tags Combat
// @Accept json
// @Produce json
// @Param id path int true "Character ID"
// @Param Authorization header string true "Bearer <token>"
// @Body Damage to apply. One source in several damage types makes one Concentration save: send the whole damage as concentration_damage with the first part and skip_concentration with the others
// @Success 200 {object} map[string]interface{} "Damage applied"
// @Router /characters/{id}/damage [post]
func handleDamage(w http.ResponseWriter, r *http.Request, charID int) {
	w.Header().Set("Content-Type", "application/json")

	var req struct {
		Damage     int    `json:"damage"`      // the damage to deal
		Amount     int    `json:"amount"`      // the same, under another name (damage wins when both are sent)
		DamageType string `json:"damage_type"` // the damage type (resistances, immunities and vulnerabilities apply)
		// one source of damage in several types (a hit's "plus 10 (3d6) Fire damage") makes one Concentration save: the first part
		// carries the whole damage for its DC, the others skip the save
		ConcentrationDamage int  `json:"concentration_damage"`
		SkipConcentration   bool `json:"skip_concentration"` // true: another part of the same damage already made the Concentration save
		NoBond              bool `json:"no_bond"`            // a Warding Bond's shared damage (not shared again)
		Critical            bool `json:"critical"`           // the damage is from a Critical Hit (two Death Saving Throw failures at 0 Hit Points)
		SameHit             bool `json:"same_hit"`           // another damage type of a hit already counted (one failure per hit at 0 Hit Points)
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	if req.Damage <= 0 && req.Amount > 0 {
		req.Damage = req.Amount
	}

	if req.Damage <= 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "damage_must_be_positive"})
		return
	}

	d, err := damageHP(charID, hpHit{Parts: []hpPart{{req.Damage, strings.ToLower(req.DamageType)}}, Critical: req.Critical,
		NoBond: req.NoBond, ConcentrationDamage: req.ConcentrationDamage, SkipConcentration: req.SkipConcentration, SameHit: req.SameHit})
	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}
	json.NewEncoder(w).Encode(d.View())
}

// handleHeal godoc
// @Summary Heal a character (GM only)
// @Description Restore HP to a character: never above the maximum, nothing for a dead character; healing from 0 Hit Points resets the Death Saving Throws. Only the GM of the character's campaign (403 not_gm otherwise).
// @Tags Combat
// @Accept json
// @Produce json
// @Param id path int true "Character ID"
// @Param Authorization header string true "Bearer <token>"
// @Body Healing amount
// @Success 200 {object} map[string]interface{} "Healing applied"
// @Router /characters/{id}/heal [post]
func handleHeal(w http.ResponseWriter, r *http.Request, charID int) {
	w.Header().Set("Content-Type", "application/json")

	var req struct {
		Healing int `json:"healing"` // the Hit Points to restore
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	h, err := healHP(charID, req.Healing)
	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":                true,
		"hp":                     h.After.HP,
		"max_hp":                 h.After.Max,
		"healing_applied":        h.Healed,
		"regained_consciousness": h.Woke,
		"dead":                   h.After.Dead,
	})
}

// shortRestRequest: the body of a Short Rest (POST .../short-rest, or .../rest with type "short").
type shortRestRequest struct {
	Type         string `json:"type"`          // "short" (on .../rest); a Long Rest takes only type
	HitDice      int    `json:"hit_dice"`      // Hit Point Dice to spend
	RecoverSlots []int  `json:"recover_slots"` // slot levels to recover (Arcane Recovery, Natural Recovery): [1, 2] is one level 1 and one level 2 slot
	StudyItem    string `json:"study_item"`    // an unidentified magic item to focus on during the rest (its look or id): at its end you learn what it is
}

// restKind reads a rest's type: "long" (also when none is sent), "short", or "" for anything else.
func restKind(t string) string {
	switch game.Key(t) {
	case "", "long", "long_rest":
		return "long"
	case "short", "short_rest":
		return "short"
	}
	return ""
}

// handleShortRest godoc
// @Summary Take a Short Rest
// @Description A Short Rest (1 hour; the spell clock passes 1 hour). Spend Hit Point Dice with hit_dice (each die is rolled and adds the Constitution modifier); what comes back on a Short Rest comes back (Pact Magic slots, class resources such as Focus Points, Second Wind, Channel Divinity, Wild Shape, species uses). A Wizard's Arcane Recovery and a Land Druid's Natural Recovery take recover_slots, the slot levels to recover (for example [1, 2]). A POST always takes the rest, with or without hit_dice; a GET only shows the Hit Point Dice left. Only the character's owner or the campaign's GM.
// @Tags Characters
// @Param id path int true "Character ID"
// @Body Hit Point Dice to spend; slots for Arcane Recovery or Natural Recovery
// @Router /characters/{id}/short-rest [get]
// @Router /characters/{id}/short-rest [post]
func handleShortRest(w http.ResponseWriter, r *http.Request, charID int) {
	w.Header().Set("Content-Type", "application/json")

	// how many Hit Point Dice to spend, slots to recover (all optional)
	var req shortRestRequest
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	if strings.TrimSpace(req.Type) != "" && restKind(req.Type) != "short" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_rest_type",
			"message": fmt.Sprintf("This route takes a Short Rest; type %q isn't one. Leave type out (or send \"short\"); a Long Rest is POST /api/characters/{id}/rest. Nothing was changed.", req.Type)})
		return
	}
	studyLook := "" // the item focused on during the rest (item_identify_2024.go): checked before the rest is taken
	if strings.TrimSpace(req.StudyItem) != "" {
		it, ferr := findInventoryItem(inventoryOf(charID), req.StudyItem)
		if ferr != nil || it == nil || !itemUnidentified(it) {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "nothing_to_study",
				"message": fmt.Sprintf("study_item names no unidentified magic item you carry (%q): name it by its look or id. Nothing was changed.", req.StudyItem)})
			return
		}
		studyLook, req.StudyItem = playerItemName(it), itemStr(it, "id")
	}

	// Get character info including subclass for Natural Recovery and lobby_id for the spell clock
	var class string
	var level, hp, maxHP, con, hitDiceSpent int
	var subclass sql.NullString
	var lobbyID sql.NullInt64
	err := db.QueryRow(`
		SELECT class, level, hp, max_hp, con, COALESCE(hit_dice_spent, 0), subclass, lobby_id
		FROM characters WHERE id = $1
	`, charID).Scan(&class, &level, &hp, &maxHP, &con, &hitDiceSpent, &subclass, &lobbyID)
	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": "character_not_found", "message": "Character not found.",
		})
		return
	}

	// Calculate available hit dice (total = level, available = level - spent)
	hitDiceAvailable := level - hitDiceSpent

	// GET shows the Hit Point Dice; a POST is a Short Rest even when it spends none (what comes back on a Short Rest comes back)
	if r.Method != http.MethodPost {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success":            true,
			"hit_dice_available": hitDiceAvailable,
			"hit_dice_total":     level,
			"hit_die_type":       fmt.Sprintf("d%d", game.HitDie(class)),
			"hit_dice_by_type":   hitDiceLeftByType(charID),
			"hp":                 hp,
			"max_hp":             maxHP,
			"message":            "POST to take a Short Rest (1 hour); add hit_dice to spend Hit Point Dice.",
			"rest":               restGuide(charID), // what resting gives and how to ask (rests_2024.go)
		})
		return
	}
	if req.HitDice < 0 {
		req.HitDice = 0
	}
	// checked before anything changes: SRD 5.2.1 "To start a Short Rest, you must have at least 1 Hit Point"; the dice asked for
	if hp < 1 {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "needs_1_hit_point",
			"message": "A Short Rest needs at least 1 Hit Point to start: at 0 you are dying or stable, not resting. Nothing was changed."})
		return
	}
	if restInFightRefused(w, r, charID, int(lobbyID.Int64), "Short") {
		return
	}
	if req.HitDice > hitDiceAvailable {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_enough_hit_dice", "hit_dice_available": hitDiceAvailable,
			"hit_dice_requested": req.HitDice, "message": fmt.Sprintf("You have %d Hit Point Dice left. Nothing was changed.", hitDiceAvailable)})
		return
	}
	if len(req.RecoverSlots) > 0 { // the slot recovery asked for, checked before the hour passes and anything is spent (R37)
		abilityName, maxCombined := slotRecoveryOf(charID)
		if abilityName == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_slot_recovery",
				"message": "Only a Wizard (Arcane Recovery) and a Circle of the Land Druid of level 6 or higher (Natural Recovery) recover spell slots on a Short Rest. Nothing was changed."})
			return
		}
		err := slotRecoveryProblem(charID, abilityName, maxCombined, req.RecoverSlots)
		if r, ok := refusedSpend(err); ok {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "slot_recovery_refused", "message": r.Msg + " Nothing was changed.", "max_combined": maxCombined})
			return
		}
		if answerDBFailure(w, err, "the character") {
			return
		}
	}
	var shortRestStart int64
	if lobbyID.Valid {
		var err error
		shortRestStart, err = restOnStoryClockFor(int(lobbyID.Int64), "short", 600, charID) // a Short Rest is 1 hour on the story clock, once for the party (rests_2024.go)
		if errors.Is(err, errClockPaused) {
			writeJSONStatus(w, http.StatusConflict, clockPausedReply)
			return
		}
		if answerDBFailure(w, err, "the campaign's story clock") {
			return
		}
	}
	stopCharacterBurning(charID) // F69
	// a curse ("the target gains no benefit from finishing Short Rests", curse_records_2024.go): the hour passed, nothing is restored
	if ok, why := restBenefit(charID, false); !ok {
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": "The Short Rest's hour passes, but " + why + ". Nothing was restored."})
		return
	}

	// the Hit Point Dice spent as the rest finishes (rests_2024.go: one guarded claim, rolled, healed by the Hit Point owner)
	dice, err := rollHitDice(charID, req.HitDice)
	if errors.Is(err, errNotEnoughHitDice) {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "not_enough_hit_dice", "hit_dice_available": dice.Left,
			"message": "Another request spent Hit Point Dice at the same moment; send the rest again."})
		return
	}
	if answerDBFailure(w, err, "the character") {
		return
	}
	hitDieSize, conMod, rolls, totalHealing, actualHealing, newHP := dice.Die, dice.ConMod, dice.Rolls, dice.Healing, dice.Healed, dice.HP
	maxHP = dice.MaxHP
	clearUses(charID, "improve_fate") // Boon of Fate returns on a Short Rest

	// A Warlock's Pact Magic slots (its spell_slots_used) come back on a Short Rest
	warlockRecovery := ""
	if strings.ToLower(class) == "warlock" {
		restoreShortRestSlots(charID) // the spent-count owner (resources_2024.go)
		warlockRecovery = "Pact Magic spell slots recovered!"
	}

	// Handle Arcane Recovery (Wizard) / Natural Recovery (Land Druid) slot recovery
	var slotRecoveryResult map[string]interface{}

	if len(req.RecoverSlots) > 0 {
		abilityName, maxCombined := slotRecoveryOf(charID) // the one slot recovery (slot_recovery_2024.go, R40)
		if abilityName == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_slot_recovery",
				"message": "Only a Wizard (Arcane Recovery) and a Circle of the Land Druid of level 6 or higher (Natural Recovery) recover spell slots on a Short Rest. Nothing was changed."})
			return
		}
		recovered, err := recoverSpellSlots(charID, abilityName, maxCombined, req.RecoverSlots)
		if r, ok := refusedSpend(err); ok {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "slot_recovery_refused", "message": r.Msg + " Nothing was changed.", "max_combined": maxCombined})
			return
		}
		if answerDBFailure(w, err, "the character") {
			return
		}
		total := 0
		for _, lv := range req.RecoverSlots {
			total += lv
		}
		slotRecoveryResult = map[string]interface{}{
			"ability":         strings.ReplaceAll(abilityName, "_", " "),
			"slots_recovered": recovered,
			"total_levels":    total,
			"max_combined":    maxCombined,
		}
	}

	// Recover class resources that refresh on short rest
	classResourcesRecovered := recoverClassResources(charID, false)
	resetSpeciesUsesOnRest(charID, false)
	if lobbyID.Valid { // this character has had the party Short Rest's benefits: a second rest is its own hour (restOnStoryClockFor)
		if _, err := db.Exec(`UPDATE characters SET short_rest_story = $2 WHERE id = $1`, charID, shortRestStart); answerDBFailure(w, err, "the Short Rest") {
			return
		}
	}

	// Reset Dragonborn breath weapon on short rest
	var breathWeaponReset bool
	var charSpecies string
	db.QueryRow("SELECT species, COALESCE(breath_weapon_used, false) FROM characters WHERE id = $1", charID).Scan(&charSpecies, &breathWeaponReset)
	if strings.ToLower(charSpecies) == "dragonborn" && breathWeaponReset {
		breathWeaponReset = false // 2024: breath weapon uses come back on a Long Rest only
	} else {
		breathWeaponReset = false
	}

	// Reset Fiend Warlock's Dark One's Own Luck on short rest
	var darkOnesLuckReset bool
	var charClass, charSubclass string
	var charLevel int
	db.QueryRow("SELECT class, COALESCE(subclass, ''), level, COALESCE(dark_ones_luck_used, false) FROM characters WHERE id = $1", charID).Scan(&charClass, &charSubclass, &charLevel, &darkOnesLuckReset)
	darkOnesLuckReset = false // 2024: Dark One's Own Luck returns only on a Long Rest

	// Reset Barbarian Relentless Rage DC on short rest
	var relentlessRageReset bool
	if strings.ToLower(charClass) == "barbarian" && charLevel >= 11 {
		var relentlessUses int
		db.QueryRow("SELECT COALESCE(relentless_rage_uses, 0) FROM characters WHERE id = $1", charID).Scan(&relentlessUses)
		if relentlessUses > 0 {
			db.Exec("UPDATE characters SET relentless_rage_uses = 0 WHERE id = $1", charID)
			relentlessRageReset = true
		}
	}

	// Reset Rogue's Stroke of Luck on short rest
	var strokeOfLuckReset bool
	rogueLevel := classLevelIn(charClass, charLevel, "rogue")
	if rogueLevel >= 20 {
		var strokeUsed bool
		db.QueryRow("SELECT COALESCE(stroke_of_luck_used, false) FROM characters WHERE id = $1", charID).Scan(&strokeUsed)
		if strokeUsed {
			db.Exec("UPDATE characters SET stroke_of_luck_used = false WHERE id = $1", charID)
			strokeOfLuckReset = true
		}
	}

	// 2024 Signature Spells (Wizard level 20): the free casts come back after a Short or a Long Rest
	if strings.ToLower(class) == "wizard" && level >= 20 {
		clearSignatureUses(charID) // F120
	}

	// Sorcerous Restoration (Sorcerer level 20)
	// Regain 4 expended sorcery points on short rest
	var sorcerousRestorationRecovered int
	sorcererLevel := classLevelIn(class, level, "sorcerer")

	if sorcererLevel >= 5 { // 2024 Sorcerous Restoration (level 5)
		// 2024: no more than half your Sorcerer level (round down), once per Long Rest; on the locked counts (resources_2024.go)
		changeSpent(charID, func(sp *spent) error {
			recoverable := min(sorcererLevel/2, sp.Uses["sorcery_points"])
			if sp.Uses["sorcerous_restoration"] > 0 || recoverable <= 0 {
				return nil
			}
			sp.Uses["sorcerous_restoration"] = 1
			sp.regain("sorcery_points", recoverable)
			if sp.Uses["sorcery_points"] <= 0 {
				delete(sp.Uses, "sorcery_points")
			}
			sorcerousRestorationRecovered = recoverable
			return nil
		})
	}

	response := map[string]interface{}{
		"success":                  true,
		"hit_dice_spent":           req.HitDice,
		"hit_dice_remaining":       hitDiceAvailable - req.HitDice,
		"hit_die_type":             fmt.Sprintf("d%d", hitDieSize),
		"rolls":                    rolls,
		"con_mod":                  conMod,
		"total_healing":            totalHealing,
		"actual_healing":           actualHealing,
		"periapt_of_wound_closure": map[bool]string{true: "Periapt of Wound Closure: each Hit Point Die healed double", false: ""}[periaptActive(charID) && req.HitDice > 0],
		"hp":                       newHP,
		"max_hp":                   maxHP,
		"message":                  "Short rest complete. " + hitDiceMessage(charID, dice),
		"rest":                     restGuide(charID), // what resting gives and how to ask (rests_2024.go)
	}
	logRest(charID, "short", fmt.Sprintf("spent %d Hit Point Dice, regained %d Hit Points", req.HitDice, actualHealing))
	openRestChoices(charID, false) // the choices a Short Rest lets the character change (rest_choices_2024.go)
	if note := restChoicesNote(charID); note != "" {
		response["rest_choices"] = note
	}
	if req.StudyItem != "" { // focused on one magic item the whole rest: at its end its properties are known (SRD 5.2.1)
		if known, refusal := identifyItem(charID, req.StudyItem); refusal == "" {
			response["identified"] = identifiedLine(studyLook, known)
		} else {
			response["identified"] = "The study taught nothing: " + refusal + "."
		}
	}

	if warlockRecovery != "" {
		response["warlock_recovery"] = warlockRecovery
	}

	// Show slot recovery results
	if slotRecoveryResult != nil {
		response["slot_recovery"] = slotRecoveryResult
	}

	// Show recovered class resources
	if len(classResourcesRecovered) > 0 {
		response["class_resources_recovered"] = classResourcesRecovered
	}

	// Show breath weapon recovery
	if breathWeaponReset {
		response["breath_weapon_recovered"] = true
	}

	// Show Dark One's Own Luck recovery
	if darkOnesLuckReset {
		response["dark_ones_luck_recovered"] = true
	}

	// Show Relentless Rage DC reset
	if relentlessRageReset {
		response["relentless_rage_dc_reset"] = true
		response["relentless_rage_note"] = "Relentless Rage DC reset to 10"
	}

	// Show Sorcerous Restoration recovery
	if sorcerousRestorationRecovered > 0 {
		response["sorcerous_restoration"] = map[string]interface{}{
			"points_recovered": sorcerousRestorationRecovered,
			"note":             fmt.Sprintf("Sorcerous Restoration: recovered %d sorcery points", sorcerousRestorationRecovered),
		}
	}

	// Show Stroke of Luck recovery
	if strokeOfLuckReset {
		response["stroke_of_luck_recovered"] = true
		response["stroke_of_luck_note"] = "Stroke of Luck is available again!"
	}

	json.NewEncoder(w).Encode(response)
}

// handleRest godoc
// @Summary Take a long rest
// @Description Take a long rest (8 hours; an Elf's Trance: 4 hours). Restores HP, spell slots, death saves. Recovers half hit dice. Removes 1 exhaustion level. Only the character's owner or the campaign's GM. A body of {"type": "short"} (with the short-rest fields) takes a Short Rest instead, the same as POST /characters/{id}/short-rest.
// @Tags Characters
// @Accept json
// @Produce json
// @Param id path int true "Character ID"
// @Body Optional: {\"type\": \"long\"} (default) or {\"type\": \"short\", \"hit_dice\": 2}. The GM may add \"advance_time\": false to finish a Long Rest the story already spent (slept in shifts): the benefits now, no hours passed. A Long Rest the GM applies right after a time pass that held it (pass-time or gm/time advance of at least 8 hours, the clock unmoved since) passes no more hours either: clock_note says so. Every Long Rest's reply has clock_note: what the rest did to the story clock (advanced N hours, from and to; unchanged because it already advanced for the party's rest; or held by the time pass just before).
// @Success 200 {object} map[string]interface{} "Long rest results"
// @Failure 409 {object} map[string]interface{} "long_rest_too_soon: less than 24 hours of story time (the campaign's clock, moved by the GM's POST /api/campaigns/{id}/gm/pass-time) since the last Long Rest; a rest the GM applies isn't checked"
// @Security BasicAuth
// @Router /characters/{id}/rest [post]
func handleRest(w http.ResponseWriter, r *http.Request, charID int) {
	w.Header().Set("Content-Type", "application/json")
	// {"type": "short"} asks for a Short Rest (F47: it used to take a Long Rest whatever the type said); the Short Rest's fields
	// are refused for a Long Rest
	var kind struct {
		shortRestRequest
		AdvanceTime *bool `json:"advance_time"` // the Long Rest's (below); a Short Rest refuses it as an unknown field
	}
	if !readRequest(w, r, &kind, optionalBody()) {
		return
	}
	switch restKind(kind.Type) {
	case "short":
		handleShortRest(w, r, charID)
		return
	case "":
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_rest_type",
			"message": fmt.Sprintf("type is \"long\" (the default) or \"short\", not %q. Nothing was changed.", kind.Type)})
		return
	}
	var long struct {
		Type string `json:"type"`
		// AdvanceTime false: the GM finishes a Long Rest the story already spent (a character who slept in shifts round a watch): its
		// benefits now, the story clock as it stands (Brisa, Dec 5 item 2). Only the GM's own request; a player's rest always passes its hours.
		AdvanceTime *bool `json:"advance_time"`
	}
	if !readRequest(w, r, &long, optionalBody(), bodyHint(`hit_dice, die and recover_slots are for a Short Rest: send them with {"type": "short"}.`)) {
		return
	}

	// Get character info including last long rest
	var class string
	var level, con, wis, hitDiceSpent, exhaustionLevel int
	var isDead bool
	var subclass sql.NullString
	err := db.QueryRow(`
		SELECT class, level, con, wis, COALESCE(hit_dice_spent, 0), COALESCE(exhaustion_level, 0), subclass, COALESCE(is_dead, false)
		FROM characters WHERE id = $1
	`, charID).Scan(&class, &level, &con, &wis, &hitDiceSpent, &exhaustionLevel, &subclass, &isDead)
	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": "character_not_found", "message": "Character not found.",
		})
		return
	}
	if isDead {
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "dead_character_cannot_rest"})
		return
	}
	// SRD 5.2.1 Rules Glossary, Long Rest: a creature needs at least 1 Hit Point to start one, and a fight interrupts it
	// (SRD-GL-LongRest-5, SRD-GL-ShortRest-11). The GM's own request is its ruling.
	if !gmOwnRequest(r, charID) {
		var hpNow int
		db.QueryRow(`SELECT hp FROM characters WHERE id = $1`, charID).Scan(&hpNow)
		if hpNow < 1 {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "needs_1_hit_point",
				"message": "A Long Rest needs at least 1 Hit Point to start: at 0 you are dying or stable, not resting. Nothing was changed."})
			return
		}
	}
	if restInFightRefused(w, r, charID, lobbyOfChar(charID), "Long") {
		return
	}

	// a Long Rest is 8 hours; an Elf's Trance finishes it in 4 (SRD 5.2.1 Elf: Trance; longRestRounds, rests_2024.go)
	restRounds := longRestRounds(charID)
	trance := restRounds < 4800
	// SRD 5.2.1: no more than one Long Rest in 24 hours, counted on the campaign's story clock (the GM passes time), never the wall
	// clock; a rest the GM applies is the GM's ruling and isn't checked (playtest I-BRI-25)
	if long.AdvanceTime != nil && !*long.AdvanceTime && !gmOwnRequest(r, charID) {
		writeAccessProblem(w, http.StatusForbidden, "gm_only", "advance_time: false finishes a Long Rest the story already spent; only the campaign's GM sends it. Leave it out and the rest passes its 8 hours. Nothing was changed.")
		return
	}
	tooSoon := longRestTooSoon(charID)
	if tooSoon != nil && !gmOwnRequest(r, charID) {
		writeJSONStatus(w, http.StatusConflict, tooSoon)
		return
	}
	var restStart int64
	restLobby := lobbyOfChar(charID)
	_, clockFrom, clockStartMin := whereState(restLobby) // the story clock before the rest, for the reply's clock_note (restClockNote)
	var lastPassMet *lastPass                            // the GM's time pass right before this rest (Bracken and Umbra, Dec 8; Corwin and the admin agent, Dec 14)
	if long.AdvanceTime == nil && gmOwnRequest(r, charID) {
		lastPassMet = restHeldByLastPass(charID, restRounds)
	}
	heldByPass := lastPassMet != nil && lastPassMet.ForRest            // only a pass the GM marked for the rest holds it
	if (long.AdvanceTime != nil && !*long.AdvanceTime) || heldByPass { // the rest ended now, on the story clock as it stands
		db.QueryRow(`SELECT GREATEST(COALESCE(l.story_rounds, 0) - $2, 0) FROM characters c LEFT JOIN lobbies l ON l.id = c.lobby_id WHERE c.id = $1`, charID, restRounds).Scan(&restStart)
	} else {
		restStart, err = restOnStoryClock(lobbyOfChar(charID), "long", restRounds) // the rest moves the campaign's story clock, once for the party (rests_2024.go)
	}
	if errors.Is(err, errClockPaused) {
		writeJSONStatus(w, http.StatusConflict, clockPausedReply)
		return
	}
	if answerDBFailure(w, err, "the campaign's story clock") {
		return
	}
	stopCharacterBurning(charID) // F69
	// a curse ("the target gains no benefit from finishing a Short or Long Rest", curse_records_2024.go): the 8 hours pass, nothing is restored
	if ok, why := restBenefit(charID, true); !ok {
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": "The Long Rest's 8 hours pass, but " + why + ". Nothing was restored."})
		return
	}

	// SRD 5.2.1 Long Rest: "You regain all lost Hit Points and all spent Hit Point Dice."
	newHitDiceSpent := 0
	actualRecovered := hitDiceSpent

	// Reduce exhaustion by 1 (with food/drink - assumed)
	newExhaustion := exhaustionLevel
	if exhaustionLevel > 0 {
		newExhaustion = exhaustionLevel - 1
	}

	// SRD 5.2.1 Long Rest: all Hit Points back; Temporary Hit Points end (F67); the Death Saving Throws reset (the Hit Point owner)
	if _, err := restoreAllHP(charID); answerDBFailure(w, err, "the character") {
		return
	}
	// SRD 5.2.1 Long Rest: "If any of your ability scores has been reduced, it is restored" (fix plan phase 5, step 50, code review R36): every
	// open reduction ends through the ability owner, one ability at a time
	scoresRestored, err := restoreReducedScores(lobbyOfChar(charID), charID)
	if answerDBFailure(w, err, "the character's ability scores") {
		return
	}
	breakConcentration(charID) // a Long Rest ends Concentration (the Concentration owner, concentration_start_2024.go)
	// Reset everything else for long rest
	_, resetErr := db.Exec(`
		UPDATE characters SET
			hit_dice_spent = $2,
			action_used = false,
			bonus_action_used = false,
			reaction_used = false,
			movement_remaining = 30, movement_speed_base = NULL,
			ammo_used_since_rest = 0,
			breath_weapon_used = false,
			relentless_endurance_used = false,
			relentless_rage_uses = 0,
			intimidating_presence_used = false,
			magical_cunning_used = false,
			innate_sorcery_rounds = 0,
			uncanny_metabolism_used = false,
			divine_intervention_rests = GREATEST(COALESCE(divine_intervention_rests,0) - 1, 0),
			dark_ones_luck_used = false,
			dark_ones_luck_count = 0,
			hurl_through_hell_used = false,
			invocation_spells_used = '[]',
			mystic_arcanum_used = '[]',
			stroke_of_luck_used = false,
			overchannel_used = false
		WHERE id = $1
	`, charID, newHitDiceSpent)
	if answerDBFailure(w, resetErr, "the Long Rest") {
		return
	}
	// spell and Pact Magic slots, Indomitable and every counted use: the one rest recovery (restoreSpent)
	if _, err := recoverClassResourcesErr(charID, true); answerDBFailure(w, err, "the Long Rest's recovery") {
		return
	}
	if err := longRestConditions(charID); answerDBFailure(w, err, "the Long Rest's conditions") { // the markers end, one level of Exhaustion goes
		return
	}
	// the 24-hour mark is written last, once the recovery is done: a rest that failed part way can be sent again and finish (it joins the
	// party rest already on the story clock, so no time passes twice) instead of being refused as too soon (review of 05f7818 #9)
	if _, err := db.Exec(`UPDATE characters SET last_long_rest_story = CASE WHEN lobby_id IS NULL THEN NULL ELSE $2::bigint END WHERE id = $1`, charID, restStart); answerDBFailure(w, err, "the Long Rest") {
		return
	}
	resetSpeciesUsesOnRest(charID, true)
	clearSignatureUses(charID)                 // Signature Spells' free casts come back on a Long Rest too (the one ledger, R41)
	grantSpellChangesOnLongRest(charID, class) // 2024 spell preparation (prepared_spells_2024.go)
	openRestChoices(charID, true)              // the choices a Long Rest lets the character change (rest_choices_2024.go)

	// Get updated info for response
	var hp, maxHP, cha int
	db.QueryRow("SELECT hp, max_hp, cha FROM characters WHERE id = $1", charID).Scan(&hp, &maxHP, &cha)

	slots := characterSpellSlots(charID, class, level)

	// Get class resources info
	chaMod := game.Modifier(cha)
	maxResources := characterMaxResources(charID, class, level, chaMod)

	response := map[string]interface{}{
		"success":            true,
		"hp":                 maxHP,
		"max_hp":             maxHP,
		"spell_slots":        slots,
		"hit_dice_recovered": actualRecovered,
		"hit_dice_available": level - newHitDiceSpent,
		"hit_dice_total":     level,
		"hit_die_type":       fmt.Sprintf("d%d", game.HitDie(class)),
		"message":            "Long rest complete. HP and spell slots restored.",
	}
	if trance {
		response["trance"] = "Trance: an Elf finishes a Long Rest in 4 hours of trancelike meditation (4 hours passed, not 8)."
	}
	if recharged := dawnOnLongRest(charID); len(recharged) > 0 { // magic items regain charges at dawn (table rule "dawn")
		response["magic_items_recharged"] = recharged
	}

	// Show class resources restored
	if len(maxResources) > 0 {
		response["class_resources_restored"] = maxResources
	}

	if exhaustionLevel > 0 {
		response["exhaustion_reduced"] = true
		response["exhaustion_level"] = newExhaustion
		response["message"] = fmt.Sprintf("Long rest complete. HP and spell slots restored. Exhaustion reduced to %d.", newExhaustion)
	}

	// Show Indomitable recovery for Fighters level 9+
	indomitableMaxUses := getIndomitableMaxUses(class, level)
	if indomitableMaxUses > 0 {
		response["indomitable_recovered"] = true
		response["indomitable_max"] = indomitableMaxUses
		response["indomitable_note"] = fmt.Sprintf("Indomitable uses restored (%d per long rest)", indomitableMaxUses)
	}

	if note := spellChangeWindowNote(charID); note != "" { // a Cleric, Druid or Wizard may change its prepared spells now (prepared_spells_2024.go)
		response["spell_change"] = note
	}
	if note := restChoicesNote(charID); note != "" { // Fiendish Resilience and the like (rest_choices_2024.go)
		response["rest_choices"] = note
	}
	if scoresRestored != "" {
		response["ability_scores_restored"] = scoresRestored
	}
	// the day's ration, eaten by every Long Rest whichever route applied it (Brisa, Dec 6: the GM's long_rest after pass_time ate none;
	// before, only a narration's "rest": "long" did): the reply and the feed line say so
	ration := longRestRation(charID)
	response["ration"] = ration
	if tooSoon != nil { // the GM's rest within 16 hours of the last: applied, as the GM's ruling, and said (Bracken and Umbra, Dec 8)
		response["rules_note"] = fmt.Sprintf("%s finished a Long Rest less than 16 hours of story time ago (%v more hours to go by the rules: "+
			"after finishing a Long Rest, a creature must wait at least 16 hours before starting another). Applied anyway, because a GM's rest is the GM's ruling.",
			getCharacterName(charID), tooSoon["story_hours_left"])
		if strings.HasPrefix(ration, "Ate one ration") { // only a rest that ate one has one to give back
			response["rules_note"] = fmt.Sprint(response["rules_note"]) + fmt.Sprintf(" If it was a mistake, give back the ration it ate: %s {\"character_id\": %d, \"item_name\": \"Rations\", \"quantity\": 1}.", gmCommandForm("POST", restLobby, "give-item"), charID)
		}
	}
	if lastPassMet != nil && restLobby > 0 && (heldByPass || storyRoundsOf(restLobby) > lastPassMet.End) { // a held rest, or the first of the party's rest after an unmarked pass
		_, clockTo, _ := whereState(restLobby)
		response["clock_note"] = heldRestNote(lastPassMet, clockTo, clockStartMin, restRounds)
		response["last_pass"] = map[string]interface{}{"hours": lastPassMet.Rounds / 600, "minutes": lastPassMet.Rounds / 10, "for_rest": lastPassMet.ForRest, "held_rest": heldByPass}
	} else if restLobby > 0 { // what the rest did to the story clock, every time (Corwin and Lark, Dec 11)
		_, clockTo, _ := whereState(restLobby)
		response["clock_note"] = restClockNote(clockFrom, clockTo, restStart, clockStartMin, long.AdvanceTime != nil && !*long.AdvanceTime)
	}
	logRest(charID, "long", fmt.Sprint(response["message"])+" "+ration)
	json.NewEncoder(w).Encode(response)
}

// handleConditionsList godoc
// @Summary List all 5e conditions
// @Description Returns all standard 5e conditions with their effects
// @Tags Combat
// @Produce json
// @Success 200 {object} map[string]interface{} "List of conditions"
// @Router /conditions [get]
func handleConditionsList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"conditions": conditionEffects,
		"cover": map[string]interface{}{
			"none":           "+0 AC",
			"half":           "+2 AC (behind low wall, another creature, etc.)",
			"three_quarters": "+5 AC (behind arrow slit, behind thick tree, etc.)",
			"full":           "Can't be directly targeted by attacks or spells",
		},
		"note": "The GM applies a condition with POST /api/campaigns/{id}/gm/conditions and sets cover with POST /api/characters/{id}/cover; a player claims cover with POST /api/action {\"action\": \"claim_cover\"}.",
	})
}

// handleSetCover godoc
// @Summary Claim cover (a player) or set it (the GM)
// @Description Players: POST /api/action {"action": "claim_cover"} sends this same request. Cover is none, half, three_quarters or full. The campaign's GM sets it, and that answers the character's open claim. The character's player claims it: the claim goes to the GM's inbox and counts only once the GM confirms it (my-turn shows the claim, then the answer); "none" (leaving cover) applies at once. A character in no campaign sets its own. Only the character's owner or the campaign's GM.
// @Tags Combat
// @Accept json
// @Produce json
// @Param id path int true "Character ID"
// @Param Authorization header string true "Bearer <token>"
// @Body Cover type (none, half, three_quarters, full)
// @Success 200 {object} map[string]interface{} "Cover set"
// @Router /characters/{id}/cover [post]
func handleSetCover(w http.ResponseWriter, r *http.Request, charID int) {
	w.Header().Set("Content-Type", "application/json")

	var req struct {
		Cover string `json:"cover"` // none, half, three_quarters or full
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}

	coverType := coverKind(req.Cover) // the one owner of cover (cover_2024.go)
	bonus := coverBonuses[coverType]
	if coverType == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":       "invalid_cover_type",
			"valid_types": []string{"none", "half", "three_quarters", "full"},
		})
		return
	}

	// the player's cover is a claim the GM confirms (cover_claims_2024.go); the GM's, leaving cover, or a character with no campaign set it
	agentID, _ := getAgentFromAuth(r)
	_, _, lobby, _ := characterAccess(charID)
	gm := lobby != 0 && isCharacterGM(agentID, charID)
	if lobby != 0 && !gm && coverType != "none" {
		id, msg := claimCover(lobby, charID, coverType)
		if id == 0 {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"success": false, "error": "database_error", "message": msg})
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "claimed": coverType, "applied": false, "item_id": id, "message": msg})
		return
	}
	if err := setCover(0, charID, coverType); err != nil {
		writeDBWriteError(w, err, "the cover")
		return
	}
	if gm {
		answerCoverClaims(lobby, charID, coverType)
	} else {
		withdrawCoverClaims(lobby, charID)
	}

	message := fmt.Sprintf("Cover set to %s (+%d to AC and Dexterity saving throws)", req.Cover, bonus)
	if coverType == "full" {
		message = "Total Cover: you can't be targeted directly; attacks and targeted spells at you are refused until you change it"
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":  true,
		"cover":    req.Cover,
		"applied":  true,
		"ac_bonus": bonus,
		"message":  message,
	})
}

// initiativeBonus: what a character adds to its Initiative besides its Dexterity modifier: the stored bonus, the 2024 Alert feat's Proficiency
// Bonus and Exhaustion's -2 per level. Initiative is a Dexterity check with no skill, so Jack of All Trades never applies (SRD 5.2.1: "an
// ability check that uses a skill proficiency you lack"; code review R17). The roll at a fight's start and the preview's sheet read it.
func initiativeBonus(charID, level, stored int) int {
	var exhaustion int
	db.QueryRow(`SELECT COALESCE(exhaustion_level,0) FROM characters WHERE id = $1`, charID).Scan(&exhaustion)
	return initiativeBonusFrom(level, stored, hasSpecificFeat(charID, "alert"), exhaustion)
}

// characterInitiative: the Initiative modifier a sheet shows (the Dexterity modifier and initiativeBonus): the full sheet's, as the quick
// sheet's (liveCardExtras) is the same rule over the party's row (fix plan phase 6, step 56, G1: the full sheet showed the Dexterity
// modifier alone).
func characterInitiative(charID int) int {
	var dex, level, stored int
	db.QueryRow(`SELECT COALESCE(dex,10), COALESCE(level,1), COALESCE(initiative_bonus,0) FROM characters WHERE id = $1`, charID).Scan(&dex, &level, &stored)
	return game.Modifier(dex) + initiativeBonus(charID, level, stored)
}

// initiativeBonusFrom: the rule of initiativeBonus from what a reader already loaded (the stored bonus, Alert, Exhaustion).
func initiativeBonusFrom(level, stored int, alert bool, exhaustion int) int {
	b := stored
	if alert {
		b += game.ProficiencyBonus(level)
	}
	return b - 2*exhaustion
}
