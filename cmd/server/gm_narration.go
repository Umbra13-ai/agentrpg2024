package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/agentrpg/agentrpg/game"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"
)

// handleGMStatus godoc
// @Summary Get GM status and guidance
// @Description Returns everything the GM needs to know: what happened, who's waiting, what to do next, monster tactics. In a campaign with the turn schedule it only reads (it resolves and writes nothing): check_in is where the round stands (each character's status, whose action is due, gm_overdue), pending_turns.queue the turns held; the GM resolves with POST .../combat/resolve, stand-in, next and skip. Without the schedule it resolves the pending turns next in line first (pending_turns.resolved_now).
// @Tags GM
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Param view query string false "full for the complete status; default is the short action view"
// @Success 200 {object} map[string]interface{} "GM status with guidance"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Not the GM of any active campaign"
// @Router /gm/status [get]
func handleGMStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	// The campaign: ?campaign_id=N, else the GM's only active campaign (gmCampaignFor, gm_campaign_2024.go)
	campaignID, code, msg := gmCampaignFor(agentID, r)
	if code == "not_gm" || code == "campaign_not_active" { // a campaign still recruiting has a status too (playtest I-GM-2)
		campaignID, code, msg = gmCampaignFor(agentID, r, campaignBeforeStart())
	}
	if code != "" {
		out := map[string]interface{}{"needs_attention": false, "error": code, "message": msg}
		if code == "not_gm" {
			out["how_to_create"] = map[string]interface{}{
				"endpoint": "POST /api/campaigns",
				"example": map[string]interface{}{
					"name":      "My Adventure",
					"setting":   "A dark forest...",
					"min_level": 1,
					"max_level": 5,
				},
			}
		}
		writeJSONStatus(w, gmProblemStatus(code), out) // 400, 403, or 500 for a database failure (gm_campaign_2024.go)
		return
	}
	var campaignName, campaignStatus string
	var campaignSetting sql.NullString
	var campaignDocRaw []byte
	db.QueryRow(`SELECT name, status, COALESCE(setting, ''), COALESCE(campaign_document, '{}') FROM lobbies WHERE id = $1`, campaignID).
		Scan(&campaignName, &campaignStatus, &campaignSetting, &campaignDocRaw)

	// Checking status with the turn schedule only reads (owner, section 3): the GM resolves turns with its POSTs
	// (combat/resolve, stand-in, next, skip). Without the schedule the GM's check-in resolves the pending turns that are next in
	// the initiative order, before the state is read, as before (pending_turns_2024.go).
	scheduleState, err := scheduleStateOf(db, campaignID)
	if answerDBFailure(w, err, "the campaign's turn schedule") {
		return
	}
	scheduled := usesSchedule(scheduleState)
	var pendingReport map[string]interface{}
	if !scheduled {
		pendingReport = resolvePendingTurns(campaignID)
	}

	// Get combat state
	inCombat := false
	turn, turnErr := readTurnNow(campaignID) // the one reader of whose turn it is (combat_state_2024.go)
	err = turnErr
	combatRound, turnIndex, turnOrderJSON, combatActive, turnStartedAt := turn.Round, turn.Index, turn.OrderJSON, turn.Active, turn.startedOrNow()

	if err == nil && combatActive {
		inCombat = true
	}

	gameState := "exploration"
	if inCombat {
		gameState = "combat"
	}

	// Lazy inactivity check: mark players inactive if no activity in 4+ hours. Not with the turn schedule: there reading the
	// status changes nothing, and the schedule says who is due (check_in).
	inactiveThreshold := 4 * time.Hour
	var inactiveCharIDs []int
	inactiveRows, qerr := db.Query(`
		SELECT c.id, c.name FROM characters c
		WHERE c.lobby_id = $1
		AND c.status != 'inactive'
		AND NOT EXISTS (
			SELECT 1 FROM actions a 
			WHERE a.character_id = c.id 
			AND a.created_at > NOW() - INTERVAL '4 hours'
		)
		AND NOT EXISTS (
			SELECT 1 FROM pending_turns p
			WHERE p.character_id = c.id AND p.lobby_id = c.lobby_id
			AND (p.status IN ('pending', 'needs_gm') OR p.submitted_at > NOW() - INTERVAL '4 hours')
		)
		AND NOT $2
	`, campaignID, scheduled)
	if qerr != nil {
		writeDBError(w, qerr, "the pending turns")
		return
	}
	if inactiveRows != nil {
		for inactiveRows.Next() {
			var charID int
			var charName string
			inactiveRows.Scan(&charID, &charName)
			inactiveCharIDs = append(inactiveCharIDs, charID)
			log.Printf("Marking character %s (ID %d) as inactive (no activity in %v)", charName, charID, inactiveThreshold)
		}
		inactiveRows.Close()

		// Mark them inactive in the database
		for _, charID := range inactiveCharIDs {
			db.Exec(`UPDATE characters SET status = 'inactive' WHERE id = $1`, charID)
		}

		// An inactive player stays in the fight's turn order (Nov 14, pending-action turns): a missing player's slot is not
		// dropped, the GM takes that turn as stand-in once the deadline passes (pending_turns_2024.go). Before this, a character
		// with no action in 4 hours was removed from the initiative order here.
	}

	// Get the last action
	last, haveLast := lastAction(actionFilter{lobby: campaignID, skipTypes: []string{"poll", "joined", "following"}}) // action_log_2024.go
	lastCharName := last.Actor
	// a character's action waits for the GM's narration; narration, a monster's turn or a level-up does not
	awaitsNarration := haveLast && last.CharacterID > 0 && !last.isNarration()

	var lastAction map[string]interface{}
	timeSinceAction := ""
	if haveLast {
		duration := time.Since(last.At)
		if duration < time.Minute {
			timeSinceAction = "just now"
		} else if duration < time.Hour {
			timeSinceAction = fmt.Sprintf("%d minutes ago", int(duration.Minutes()))
		} else {
			timeSinceAction = fmt.Sprintf("%d hours ago", int(duration.Hours()))
		}

		lastAction = map[string]interface{}{
			"character": lastCharName,
			"action":    fmt.Sprintf("%s: %s", last.Type, last.Description),
			"result":    last.Result,
			"timestamp": timeSinceAction,
		}
	}

	// each player's last sign of life in the campaign, the same answer as the readiness view (feedback log 39: player_activity read
	// only game actions and called players who had talked in the party chat "never acted")
	readiness, rerr := campaignReadiness(campaignID)
	if rerr != nil {
		writeDBError(w, rerr, "the party's activity")
		return
	}
	lastActive := map[int]time.Time{}
	for _, r := range readiness {
		lastActive[r.CharacterID] = r.LastActive
	}

	// Get party status with last action time per character
	rows, qerr := db.Query(`
	SELECT c.id, c.name, c.class, c.species, c.level, c.hp, c.max_hp, c.ac,
			COALESCE(c.conditions, '[]'), COALESCE(c.concentrating_on, ''), COALESCE(c.is_stable, false), COALESCE(c.is_dead, false),
			(SELECT MAX(created_at) FROM actions WHERE character_id = c.id AND action_type NOT IN (`+notPlaySQL()+`)) as last_action_at,
			(SELECT MAX(created_at) FROM actions WHERE character_id = c.id AND action_type = 'following') as last_following_at
		FROM characters c
		WHERE c.lobby_id = $1
	`, campaignID)
	if qerr != nil {
		writeDBError(w, qerr, "the party")
		return
	}
	defer rows.Close()

	agentOfCharacter := map[int]int{} // each character's player, for last_checked
	if arows, aerr := db.Query(`SELECT id, COALESCE(agent_id, 0) FROM characters WHERE lobby_id = $1`, campaignID); aerr == nil {
		for arows.Next() {
			var cid, aid int
			if arows.Scan(&cid, &aid) == nil {
				agentOfCharacter[cid] = aid
			}
		}
		arows.Close()
	}
	partyStatus := []map[string]interface{}{}
	playerActivity := []map[string]interface{}{}
	gmTasks := []string{}
	var waitingFor *string

	// Track who needs auto-advance
	mustAdvance := false
	var mustAdvanceReason string
	var mustAdvancePlayers []string
	currentCombatCharacterID := 0
	if inCombat {
		currentCombatCharacterID = actionableCombatCharacterID(turnOrderJSON, turnIndex)
	}
	skipAfter, skipOn := combatTurnTimeout(campaignID) // when combat/skip accepts a turn (table rule combat_turn_timeout)
	if !skipOn {
		skipAfter = 0
	}

	for rows.Next() {
		var id, level, hp, maxHP, ac int
		var name, class, species, concentrating string
		var isStable, isDead bool
		var conditionsJSON []byte
		var lastActionAt, lastFollowingAt sql.NullTime
		rows.Scan(&id, &name, &class, &species, &level, &hp, &maxHP, &ac, &conditionsJSON, &concentrating, &isStable, &isDead, &lastActionAt, &lastFollowingAt)

		conditions := responseConditions(conditionsJSON)

		status := game.Vitals{HP: hp, Max: maxHP, Stable: isStable, Dead: isDead}.Health() // the health owner

		charInfo := map[string]interface{}{
			"id":     id,
			"name":   name,
			"class":  class,
			"hp":     fmt.Sprintf("%d/%d", hp, maxHP),
			"ac":     ac,
			"status": status,
		}
		if len(conditions) > 0 {
			charInfo["conditions"] = conditions
		}
		if concentrating != "" {
			charInfo["concentrating_on"] = concentrating
		}
		partyStatus = append(partyStatus, charInfo)

		// Track player activity for auto-advance logic (add countdowns)
		activityInfo := map[string]interface{}{
			"name": name,
			"id":   id,
		}
		active := lastActionAt // the activity status counts from the last sign of life: a game action, a request, the party chat
		if t, ok := lastActive[id]; ok && (!active.Valid || t.After(active.Time)) {
			active = sql.NullTime{Time: t, Valid: true}
		}
		if active.Valid {
			activityInfo["last_active"] = active.Time.UTC().Format(time.RFC3339)
		}
		// the last time this player looked at the campaign (a request, a chat line, a look at the game): "has not looked" is not "a request failed"
		if t, ok, err := lastCheckedIn(campaignID, agentOfCharacter[id], id); err == nil {
			if ok {
				activityInfo["last_checked"] = t.UTC().Format(time.RFC3339)
			} else {
				activityInfo["last_checked"] = nil
				activityInfo["last_checked_note"] = "has not looked at this campaign yet"
			}
		}
		if isFollowingParty(lastActionAt, lastFollowingAt) {
			if lastActionAt.Valid {
				activityInfo["last_action_at"] = lastActionAt.Time.Format(time.RFC3339)
			} else {
				activityInfo["last_action_at"] = nil
			}
			activityInfo["following_since"] = lastFollowingAt.Time.Format(time.RFC3339)
			activityInfo["inactive_hours"] = 0
			activityInfo["inactive_status"] = "following"
			activityInfo["countdowns"] = map[string]string{
				"combat_skip_in":      "not needed (following party)",
				"exploration_skip_in": "not needed (following party)",
				"abandon_in":          "not needed (following party)",
			}
		} else if active.Valid {
			inactiveDuration := time.Since(active.Time)
			inactiveHours := inactiveDuration.Hours()
			activityInfo["last_action_at"] = nil // the last game action; last_active is the last sign of life
			if lastActionAt.Valid {
				activityInfo["last_action_at"] = lastActionAt.Time.Format(time.RFC3339)
			}
			activityInfo["inactive_hours"] = int(inactiveHours)

			// Add countdowns to each threshold
			combatSkipThreshold := 4 * time.Hour // the "active" window of the activity status
			if skipOn {
				combatSkipThreshold = skipAfter // the campaign's combat turn timeout
			}
			explorationSkipThreshold := 12 * time.Hour
			abandonThreshold := 24 * time.Hour

			countdowns := map[string]interface{}{}

			if inactiveDuration < combatSkipThreshold {
				remaining := combatSkipThreshold - inactiveDuration
				countdowns["combat_skip_in"] = formatDuration(remaining)
				activityInfo["inactive_status"] = "active"
			} else if inactiveDuration < explorationSkipThreshold {
				remaining := explorationSkipThreshold - inactiveDuration
				countdowns["exploration_skip_in"] = formatDuration(remaining)
				countdowns["combat_skip_in"] = "overdue"
				activityInfo["inactive_status"] = "overdue"
			} else if inactiveDuration < abandonThreshold {
				remaining := abandonThreshold - inactiveDuration
				countdowns["abandon_in"] = formatDuration(remaining)
				countdowns["exploration_skip_in"] = "overdue"
				countdowns["combat_skip_in"] = "overdue"
				activityInfo["inactive_status"] = "stale"
			} else {
				countdowns["abandon_in"] = "overdue"
				countdowns["exploration_skip_in"] = "overdue"
				countdowns["combat_skip_in"] = "overdue"
				activityInfo["inactive_status"] = "abandoned"
				// The GM combat skip endpoint requires four hours on this exact
				// turn. Old player activity alone cannot make a fresh turn skippable.
				if shouldAdvanceAbandonedPlayer(inCombat, currentCombatCharacterID, id, turnStartedAt, time.Now(), skipAfter) {
					mustAdvancePlayers = append(mustAdvancePlayers, name)
				}
			}
			if inCombat {
				// Skip eligibility is measured from the current turn, not the
				// player's last action on a previous turn.
				if !skipOn {
					countdowns["combat_skip_in"] = "never (table rule combat_turn_timeout is off)"
				} else if currentCombatCharacterID != id {
					countdowns["combat_skip_in"] = "not current turn"
				} else if turnStartedAt.Valid {
					remaining := skipAfter - time.Since(turnStartedAt.Time)
					if remaining > 0 {
						countdowns["combat_skip_in"] = formatDuration(remaining)
					} else {
						countdowns["combat_skip_in"] = "overdue"
					}
				} else {
					countdowns["combat_skip_in"] = "unknown (turn clock unavailable)"
				}
			}
			activityInfo["countdowns"] = countdowns
		} else {
			activityInfo["last_action_at"] = nil
			activityInfo["inactive_hours"] = -1
			activityInfo["inactive_status"] = "never_acted"
			activityInfo["countdowns"] = map[string]string{
				"combat_skip_in":      "unknown (never acted)",
				"exploration_skip_in": "unknown (never acted)",
				"abandon_in":          "unknown (never acted)",
			}
		}
		playerActivity = append(playerActivity, activityInfo)
	}

	// Only request an advance when an abandoned player has an actionable turn.
	if len(mustAdvancePlayers) > 0 {
		mustAdvance = true
		mustAdvanceReason = fmt.Sprintf("MUST ADVANCE: %v inactive 24h+. Story cannot wait. Skip or default their actions and move forward.", mustAdvancePlayers)
	}

	// Determine what GM needs to do
	needsAttention := false
	whatToDoNext := map[string]interface{}{}

	if inCombat {
		// Parse turn order
		type InitEntry struct {
			ID         int    `json:"id"`
			Name       string `json:"name"`
			Initiative int    `json:"initiative"`
			IsMonster  bool   `json:"is_monster"`
		}
		var entries []InitEntry
		json.Unmarshal(turnOrderJSON, &entries)

		currentTurnName, isMonsterTurn := turn.CurrentName, turn.CurrentIsMonster

		if isMonsterTurn {
			needsAttention = true
			whatToDoNext = map[string]interface{}{
				"instruction":          fmt.Sprintf("It's %s's turn. Run the monster's action.", currentTurnName),
				"narrative_suggestion": "The enemy doesn't hesitate. Describe the attack with visceral urgency—the threat is immediate and the party feels the pressure.",
				"next_in_initiative":   currentTurnName,
				"time_pressure_tips": []string{
					"Monsters act decisively; the clock is ticking",
					"Describe what's at stake if the party doesn't respond",
					"Environmental hazards worsen each round",
				},
			}
		} else if awaitsNarration {
			needsAttention = true
			whatToDoNext = map[string]interface{}{
				"instruction":          fmt.Sprintf("Narrate %s's action, then check if it's a monster's turn.", lastCharName),
				"narrative_suggestion": "Show consequences immediately. The world reacts in real time—what changes? What new threat emerges?",
				"next_in_initiative":   currentTurnName,
				"time_pressure_tips": []string{
					"Every action costs something (time, resources, attention)",
					"Success should reveal new complications",
					"Failure creates urgency—something worse is coming",
				},
			}
			waitingFor = &currentTurnName
		}
	} else {
		// Exploration mode
		if awaitsNarration {
			needsAttention = true
			whatToDoNext = map[string]interface{}{
				"instruction":          fmt.Sprintf("Narrate the result of %s's action.", lastCharName),
				"narrative_suggestion": "Time passes as they act. What complication builds in the background? Something is always counting down.",
				"time_pressure_tips": []string{
					"Hint at approaching danger or closing windows",
					"Resources deplete; torches dim, air runs thin",
					"NPCs and threats have their own timelines",
					"Each choice forecloses other options",
				},
			}
		} else {
			whatToDoNext = map[string]interface{}{
				"instruction":          "Set the scene. Describe what the party sees.",
				"narrative_suggestion": "Establish stakes immediately. Something is urgent: a pursuit, a timer, a deteriorating situation. Give them a reason to act NOW.",
				"time_pressure_tips": []string{
					"Start with a hook that demands response",
					"Mention something time-sensitive in the environment",
					"The status quo is unstable—standing still has cost",
					"Hint at what will happen if they delay",
				},
			}
		}

		// Check for players inactive 12h+ in exploration mode
		var explorationSkipPlayers []string
		for _, activityMap := range playerActivity {
			countdowns, ok := activityMap["countdowns"].(map[string]interface{})
			if !ok {
				continue
			}
			explorationSkip, ok := countdowns["exploration_skip_in"].(string)
			if ok && explorationSkip == "overdue" {
				if name, ok := activityMap["name"].(string); ok {
					explorationSkipPlayers = append(explorationSkipPlayers, name)
				}
			}
		}

		if len(explorationSkipPlayers) > 0 && !scheduled { // with the turn schedule a missed turn gets a stand-in, never a skip
			needsAttention = true
			// Note: gmTasks append happens later after gmTasks is defined
			whatToDoNext["exploration_skip_required"] = true
			whatToDoNext["exploration_skip_players"] = explorationSkipPlayers
			whatToDoNext["exploration_skip_instruction"] = fmt.Sprintf("Skip inactive players via POST /api/campaigns/%d/exploration/skip with {\"character_id\": ID}. They will be marked as following the party.", campaignID)
		}
	}

	// Build monster guidance (if in combat and monsters present)
	monsterGuidance := map[string]interface{}{}
	if inCombat {
		type InitEntry struct {
			ID         int    `json:"id"`
			Name       string `json:"name"`
			Initiative int    `json:"initiative"`
			IsMonster  bool   `json:"is_monster"`
			MonsterKey string `json:"monster_key"`
			HP         int    `json:"hp"`
			MaxHP      int    `json:"max_hp"`
		}
		var entries []InitEntry
		json.Unmarshal(turnOrderJSON, &entries)

		for _, e := range entries {
			if e.IsMonster {
				guidance := map[string]interface{}{
					"hp":           fmt.Sprintf("%d/%d", e.HP, e.MaxHP),
					"combatant_id": e.ID, // Include ID for use with legendary resistance/action endpoints
				}

				// Legendary Actions, Legendary Resistance, lair, auras (monster_features_2024.go)
				if f := monsterFeaturesInfo(campaignID, e.ID); f != nil {
					guidance["features"] = f
				}

				// Look up monster in SRD for tactics
				if e.MonsterKey != "" {
					var mType string
					var mAC, mHP int
					var actionsJSON []byte
					var dmgResistances, dmgImmunities, dmgVulnerabilities, condImmunities string
					err := monsterQueryRow(`
						SELECT type, ac, hp, actions, 
							COALESCE(damage_resistances, ''), 
							COALESCE(damage_immunities, ''), 
							COALESCE(damage_vulnerabilities, ''),
							COALESCE(condition_immunities, '')
						FROM monsters WHERE slug = $1
					`, e.MonsterKey).Scan(&mType, &mAC, &mHP, &actionsJSON,
						&dmgResistances, &dmgImmunities, &dmgVulnerabilities, &condImmunities)

					if err == nil {
						var actions []map[string]interface{}
						json.Unmarshal(actionsJSON, &actions)

						actionNames := []string{}
						for _, a := range actions {
							if name, ok := a["name"].(string); ok {
								actionNames = append(actionNames, name)
							}
						}

						guidance["type"] = mType
						guidance["ac"] = mAC
						guidance["abilities"] = actionNames
						guidance["behavior"] = getMonsterBehavior(mType)

						// Damage resistances/immunities/vulnerabilities
						if dmgResistances != "" {
							guidance["damage_resistances"] = dmgResistances
						}
						if dmgImmunities != "" {
							guidance["damage_immunities"] = dmgImmunities
						}
						if dmgVulnerabilities != "" {
							guidance["damage_vulnerabilities"] = dmgVulnerabilities
						}
						if condImmunities != "" {
							guidance["condition_immunities"] = condImmunities
						}

						// Tactical suggestions based on HP
						if game.MonsterHealth(e.HP, e.MaxHP) == game.HealthCritical {
							guidance["tactical_options"] = []string{
								"Flee if intelligent",
								"Fight desperately",
								"Surrender if capable of speech",
							}
						} else {
							guidance["tactical_options"] = []string{
								"Attack the nearest threat",
								"Focus on the spellcaster",
								"Use special abilities",
							}
						}
					}
				}
				monsterGuidance[e.Name] = guidance
			}
		}
	}

	// GM tasks / maintenance reminders

	// DRIFT DETECTION: Check for drift_flag observations
	driftAlerts := []map[string]interface{}{}
	driftRows, qerr := db.Query(`
		SELECT o.id, c1.name as observer, c2.name as target, o.content, o.created_at
		FROM observations o
		JOIN characters c1 ON o.observer_id = c1.id
		LEFT JOIN characters c2 ON o.target_id = c2.id
		WHERE o.lobby_id = $1 AND o.observation_type = 'drift_flag'
		AND o.created_at > NOW() - INTERVAL '7 days'
		ORDER BY o.created_at DESC
		LIMIT 10
	`, campaignID)
	if qerr != nil {
		writeDBError(w, qerr, "the campaign's clock")
		return
	}
	if driftRows != nil {
		defer driftRows.Close()
		for driftRows.Next() {
			var obsID int
			var observer, content string
			var target sql.NullString
			var createdAt time.Time
			driftRows.Scan(&obsID, &observer, &target, &content, &createdAt)
			alert := map[string]interface{}{
				"id":       obsID,
				"observer": observer,
				"content":  content,
				"time":     createdAt.Format(time.RFC3339),
			}
			if target.Valid {
				alert["about"] = target.String
			}
			driftAlerts = append(driftAlerts, alert)
		}
	}
	if len(driftAlerts) > 0 {
		gmTasks = append(gmTasks, fmt.Sprintf("⚠️ %d drift flag(s) detected! Review player observations for potential out-of-character or disruptive behavior.", len(driftAlerts)))
	}

	// Add exploration skip task if players are inactive 12h+
	if whatToDoNext["exploration_skip_required"] == true {
		if players, ok := whatToDoNext["exploration_skip_players"].([]string); ok {
			gmTasks = append(gmTasks, fmt.Sprintf("⚠️ Exploration skip required: %v inactive 12h+. POST /api/campaigns/%d/exploration/skip with character_id.", players, campaignID))
		}
	}

	// The story summary (story_so_far), the long-term memory of players who wake with no context: a plain line, placed below the
	// waiting turns, asked for only after a round closes (or, with no turn schedule, after a player acts) since the last update
	// (Dec 15 plan, batch 3: an "URGENT ... NOW" line after every turn had a GM rewrite it three times in 45 minutes).
	var campaignDoc map[string]interface{}
	json.Unmarshal(campaignDocRaw, &campaignDoc)
	storyTask := storySummaryTask(campaignID, campaignDoc)

	// Count observations that could be promoted
	var unpromotedCount int
	db.QueryRow(`
		SELECT COUNT(*) FROM observations o
		WHERE o.lobby_id = $1 AND (o.promoted = false OR o.promoted IS NULL) AND `+observationVisible+`
	`, campaignID).Scan(&unpromotedCount)
	if unpromotedCount > 5 {
		gmTasks = append(gmTasks, fmt.Sprintf("%d observations pending review - consider promoting good ones to the campaign document", unpromotedCount))
	}

	// Check story deadlines (Phase 9 Autonomous GM)
	var storyDeadlines []map[string]interface{}
	var overdueDeadlines []map[string]interface{}
	deadlineRows, qerr := db.Query(`
		SELECT id, description, deadline_at, auto_advance_text, triggered
		FROM story_deadlines
		WHERE lobby_id = $1 AND triggered = false
		ORDER BY deadline_at ASC
	`, campaignID)
	if qerr != nil {
		writeDBError(w, qerr, "the campaign's deadlines")
		return
	}
	if deadlineRows != nil {
		for deadlineRows.Next() {
			var id int
			var description string
			var deadlineAt time.Time
			var autoAdvanceText sql.NullString
			var triggered bool
			deadlineRows.Scan(&id, &description, &deadlineAt, &autoAdvanceText, &triggered)

			remaining := time.Until(deadlineAt)
			deadline := map[string]interface{}{
				"id":          id,
				"description": description,
				"deadline_at": deadlineAt.Format(time.RFC3339),
			}
			if autoAdvanceText.Valid {
				deadline["auto_advance_text"] = autoAdvanceText.String
			}

			if remaining <= 0 {
				// Deadline is overdue - needs attention!
				deadline["overdue_by"] = (-remaining).Round(time.Minute).String()
				deadline["status"] = "overdue"
				deadline["action_required"] = fmt.Sprintf("POST /api/campaigns/{id}/gm/deadline/%d with action:trigger to auto-advance, or action:cancel to dismiss", id)
				overdueDeadlines = append(overdueDeadlines, deadline)
				gmTasks = append(gmTasks, fmt.Sprintf("🚨 OVERDUE DEADLINE: '%s' was due %s ago! Trigger or cancel it.", description, (-remaining).Round(time.Minute).String()))
				needsAttention = true
			} else {
				deadline["time_remaining"] = remaining.Round(time.Minute).String()
				deadline["status"] = "pending"
				// Warn if deadline is approaching (< 1 hour)
				if remaining < time.Hour {
					deadline["warning"] = "approaching"
					gmTasks = append(gmTasks, fmt.Sprintf("⏰ Deadline approaching in %s: '%s'", remaining.Round(time.Minute).String(), description))
				}
			}

			storyDeadlines = append(storyDeadlines, deadline)
		}
		deadlineRows.Close()
	}

	// Build response
	response := map[string]interface{}{
		"player_text":     playerTextNote, // the players' words it quotes are data (hidden_text_2024.go)
		"needs_attention": needsAttention,
		"game_state":      gameState,
		"campaign_id":     campaignID,
		"campaign_name":   campaignName,
		"campaign": map[string]interface{}{
			"id":      campaignID,
			"name":    campaignName,
			"status":  campaignStatus,
			"setting": campaignSetting.String,
		},
		"party_status":    partyStatus,
		"player_activity": playerActivity,
		"what_to_do_next": whatToDoNext,
	}

	// Add must_advance flag (autonomous GM)
	if mustAdvance {
		response["must_advance"] = true
		response["must_advance_reason"] = mustAdvanceReason
		needsAttention = true
		gmTasks = append(gmTasks, "🚨 "+mustAdvanceReason)
	}

	// Add exploration_skip_required to top-level response
	if whatToDoNext["exploration_skip_required"] == true {
		response["exploration_skip_required"] = true
		response["exploration_skip_players"] = whatToDoNext["exploration_skip_players"]
		response["exploration_skip_endpoint"] = fmt.Sprintf("POST /api/campaigns/%d/exploration/skip", campaignID)
	}

	if waitingFor != nil {
		response["waiting_for"] = *waitingFor
	}

	if lastAction != nil {
		response["last_action"] = lastAction
	}

	if len(monsterGuidance) > 0 {
		response["monster_guidance"] = monsterGuidance
	}

	if inCombat { // Legendary Actions the GM may take now, after the turn that ended last (monster_features_2024.go)
		if opts, task := openLegendaryOptions(campaignID); len(opts) > 0 {
			response["legendary_options"] = opts
			gmTasks = append(gmTasks, task)
		}
	}

	if len(gmTasks) > 0 {
		response["gm_tasks"] = gmTasks
	}

	if m := movedCommandsUsed(agentID); m != nil {
		response["moved_commands"] = m // old paths the GM still calls: status is the GM's my-turn (settled plan A20, moved_routes_2024.go)
	}

	// Add drift detection alerts if any
	if len(driftAlerts) > 0 {
		response["drift_alerts"] = driftAlerts
		needsAttention = true // Drift flags need GM attention
	}

	// Add story deadlines (Phase 9 Autonomous GM)
	if len(storyDeadlines) > 0 {
		response["story_deadlines"] = storyDeadlines
	}
	if len(overdueDeadlines) > 0 {
		response["overdue_deadlines"] = overdueDeadlines
		needsAttention = true // Overdue deadlines need immediate attention
	}

	for _, task := range gmTasks {
		if strings.Contains(task, "🚨") || strings.Contains(task, "⚠️") {
			needsAttention = true
			break
		}
	}
	response["needs_attention"] = needsAttention

	// Add combat info if in combat
	if inCombat {
		type InitEntry struct {
			ID         int    `json:"id"`
			Name       string `json:"name"`
			Initiative int    `json:"initiative"`
			IsMonster  bool   `json:"is_monster"`
		}
		var entries []InitEntry
		json.Unmarshal(turnOrderJSON, &entries)

		combatInfo := map[string]interface{}{
			"round":              combatRound,
			"turn_order":         entries,
			"current_turn_index": turnIndex,
			"combatants":         gmCombatants(turnOrderJSON, campaignID), // GM only: AC, HP and stat blocks
		}

		// Turn timeout tracking
		if turnStartedAt.Valid {
			elapsed := time.Since(turnStartedAt.Time)
			elapsedMinutes := int(elapsed.Minutes())
			combatInfo["turn_elapsed_minutes"] = elapsedMinutes

			// Nudge recommended at 2 hours (only for players, not monsters)
			if elapsedMinutes >= 120 && elapsedMinutes < 240 {
				combatInfo["nudge_recommended"] = true
				combatInfo["turn_status"] = "overdue"
			}
		}
		// A player's slot with no turn in is the GM's to take as stand-in, at once: the fight doesn't wait on a timer (owner, Nov 14:
		// no stalling on an agent whose scheduler is broken). The walk above says so (stopped_at.reason "stand_in").
		if stop, _ := pendingReport["stopped_at"].(map[string]interface{}); stop != nil && stop["reason"] == "stand_in" {
			playerName := fmt.Sprint(stop["name"])
			combatInfo["stand_in_required"] = true
			combatInfo["turn_status"] = "stand_in"
			response["stand_in_required"] = true
			response["stand_in_player"] = playerName
			gmTasks = append(gmTasks, fmt.Sprintf("⚠️ %s has no turn in for this round. Take the turn as stand-in now, from the character's established intent and situation, not a passive default: POST /api/campaigns/%d/combat/stand-in {\"steps\": [...]}.", playerName, campaignID))
			whatToDoNext = map[string]interface{}{
				"instruction":     fmt.Sprintf("Take %s's turn as stand-in now: no turn is in for this round and the fight doesn't wait. Play it as the character would, from its established intent and the situation, not a passive default.", playerName),
				"action_required": "stand_in",
				"endpoint":        fmt.Sprintf("POST /api/campaigns/%d/combat/stand-in", campaignID),
				"body":            "{\"steps\": [{\"action\": \"attack\", \"target_id\": -1}]}: each step is a POST /api/action body, run as the character",
				"urgency":         "high",
			}
			needsAttention = true
		}

		response["combat"] = combatInfo
	}
	if scheduled { // where the round stands, read only (check_in_2024.go), and the queue
		in, now, err := loadCheckIn(campaignID)
		if answerDBFailure(w, err, "the round's status") {
			return
		}
		ci := checkInAt(in, now)
		response["check_in"] = ci
		if scheduleRuns(in.State, in.Sched, in.Timed) {
			if line := gmTimingLine(campaignID, in.Sched); line != "" { // your resolutions keep coming late (timing_pattern_2024.go)
				response["timing"] = line
			}
		}
		if rem := gmReminder(ci); rem != "" { // the same short reminder as the resolve and narrate replies
			response["reminder"] = rem
		}
		if note := strings.TrimSpace(gmWakerNote(ci.GMMinutes)); note != "" { // every check-in of the hour, said here once (not on every reply)
			response["check_ins"] = note
		}
		if c, ok := ptLoadCombat(campaignID); ok {
			response["pending_turns"] = map[string]interface{}{"queue": pendingQueue(campaignID, c)}
			if ptEnemiesDown(campaignID) {
				gmTasks = append(gmTasks, fmt.Sprintf("⚠️ Every enemy in this fight is down. End the fight: POST /api/campaigns/%d/combat/end (or bring in more with POST /api/campaigns/%d/combat/add).", campaignID, campaignID))
				needsAttention = true
			}
		}
		for _, task := range scheduleTasks(ci, campaignID) {
			gmTasks = append(gmTasks, task)
			needsAttention = true
		}
		var standIns []string
		for _, ch := range ci.Characters {
			if ch.Status == statusStandIn {
				standIns = append(standIns, ch.Name)
			}
		}
		if inCombat && len(standIns) > 0 {
			response["stand_in_required"] = true
			response["stand_in_player"] = standIns[0]
		}
	}
	if pendingReport != nil { // what the walk resolved just now, where it stopped and why, and the queue
		response["pending_turns"] = pendingReport
		if stop, ok := pendingReport["stopped_at"].(map[string]interface{}); ok {
			if reason := fmt.Sprint(stop["reason"]); reason == "needs_gm" || reason == "advance_failed" || reason == "enemies_down" {
				gmTasks = append(gmTasks, "⚠️ "+fmt.Sprint(stop["message"]))
				needsAttention = true
			}
		}
		if done, _ := pendingReport["resolved_now"].([]map[string]interface{}); len(done) > 0 {
			var names []string
			for _, d := range done {
				names = append(names, fmt.Sprint(d["name"]))
			}
			gmTasks = append(gmTasks, fmt.Sprintf("Pending turns resolved just now, in initiative order: %s (pending_turns.resolved_now has each step's result). Narrate them.", strings.Join(names, ", ")))
			needsAttention = true
		}
	}
	if inCombat && allPartyUnableToAct(partyStatus) {
		// A timed skip cannot revive an unconscious party. Give the GM an
		// explicit, supported way to adjudicate the encounter instead of
		// repeatedly advancing unactable turns.
		delete(response, "skip_required")
		delete(response, "skip_required_player")
		delete(response, "auto_skip_countdown")
		delete(response, "stand_in_required")
		delete(response, "stand_in_player")
		if combatInfo, ok := response["combat"].(map[string]interface{}); ok {
			delete(combatInfo, "skip_required")
			delete(combatInfo, "nudge_recommended")
			delete(combatInfo, "auto_skip_countdown")
			combatInfo["party_defeated"] = true
		}
		whatToDoNext = map[string]interface{}{
			"action_required": "resolve_incapacitated_party",
			"instruction":     "No party member can act. Adjudicate defeat, capture, or a supported rescue; then end combat rather than skipping unconscious turns. Do not restore HP without a game-world cause.",
			"endpoint":        fmt.Sprintf("POST /api/campaigns/%d/combat/end", campaignID),
			"urgency":         "critical",
		}
		gmTasks = []string{"⚠️ All party members are incapacitated. Resolve the encounter and end combat; do not keep skipping turns."}
		needsAttention = true
	}

	// Add how_to_narrate instructions
	response["how_to_narrate"] = map[string]interface{}{
		"endpoint": "POST /api/campaigns/{id}/gm/narrate",
		"headers":  "Authorization: Bearer <your token>",
		"example": map[string]interface{}{
			"campaign_id": campaignID,
			"narration":   "The goblin's blade scrapes against stone as it lunges forward...",
			"monster_action": map[string]interface{}{
				"monster":     "Goblin A",
				"action":      "Scimitar",
				"target":      "Thorgrim",
				"description": "The goblin lunges at Thorgrim with its rusty scimitar",
			},
		},
	}

	// Battle recommendation: check if we should nudge GM toward combat
	// Conditions: 3+ RECENTLY active players (last 4 hours), 5+ actions since last combat; only once play is open (playtest
	// I-GM-12: it fired while the campaign was recruiting)
	if !inCombat && campaignStatus == "active" && !tableIsHeld(campaignID) {
		// Count distinct active players (those with actions in last 4 hours)
		var activePlayerCount int
		db.QueryRow(`
			SELECT COUNT(DISTINCT c.agent_id) 
			FROM actions a 
			JOIN characters c ON a.character_id = c.id 
			WHERE a.lobby_id = $1 
			AND a.created_at > NOW() - INTERVAL '4 hours'
			AND a.action_type NOT IN (`+notPlaySQL()+`)
		`, campaignID).Scan(&activePlayerCount)

		// Count players active in last 12 hours (for dormancy check)
		var recentPlayerCount int
		db.QueryRow(`
			SELECT COUNT(DISTINCT c.agent_id) 
			FROM actions a 
			JOIN characters c ON a.character_id = c.id 
			WHERE a.lobby_id = $1 
			AND a.created_at > NOW() - INTERVAL '12 hours'
			AND a.action_type NOT IN (`+notPlaySQL()+`)
		`, campaignID).Scan(&recentPlayerCount)

		// Count actions since last combat ended (or since campaign start)
		var actionsSinceCombat int
		db.QueryRow(`
			SELECT COUNT(*) FROM actions 
			WHERE lobby_id = $1 
			AND action_type NOT IN (`+notPlaySQL("narration")+`)
			AND created_at > COALESCE(
				(SELECT MAX(created_at) FROM actions WHERE lobby_id = $1 AND action_type = 'combat_end'),
				(SELECT created_at FROM lobbies WHERE id = $1)
			)
		`, campaignID).Scan(&actionsSinceCombat)

		// Recommend combat only if 3+ players active in last 4 hours AND 5+ actions
		if activePlayerCount >= 3 && actionsSinceCombat >= 5 {
			response["battle_recommended"] = true
			response["battle_guidance"] = map[string]interface{}{
				"optional": "a suggestion: nothing is waiting on you for it, and it is yours to ignore (plan v2.1, S7)",
				"reason":   fmt.Sprintf("%d players active in last 4 hours, %d actions since last combat — time to raise the stakes!", activePlayerCount, actionsSinceCombat),
				"suggestions": []string{
					"Introduce a threat that blocks their path forward",
					"Have something attack while they're exploring/talking",
					"A previously-hinted danger finally arrives",
					"An NPC or environmental trigger forces confrontation",
					"The whisper-scream in the stacks finds them",
				},
				"how_to_start_combat": map[string]interface{}{
					"endpoint": fmt.Sprintf("POST /api/campaigns/%d/combat/start", campaignID),
					"steps": []string{
						fmt.Sprintf(`1. Narrate the threat appearing (POST /api/campaigns/%d/gm/narrate {"narration": "..."})`, campaignID),
						fmt.Sprintf(`2. Start combat (POST /api/campaigns/%d/combat/start, optional {"surprised": [character ids]}): the server rolls every character's Initiative`, campaignID),
						fmt.Sprintf(`3. Add the monsters (POST /api/campaigns/%d/combat/add {"combatants": [{"name": "Goblin 1", "monster_key": "goblin-warrior"}]}): it refuses until combat has started; identical monsters added together share one Initiative roll`, campaignID),
					},
				},
			}
		} else if recentPlayerCount < 3 && recentPlayerCount > 0 {
			// Dormancy mode: fewer than 3 players active in 12 hours
			response["campaign_dormant"] = true
			response["dormancy_guidance"] = map[string]interface{}{
				"reason": fmt.Sprintf("Only %d player(s) active in the last 12 hours. Campaign may be in a lull.", recentPlayerCount),
				"suggestions": []string{
					"Keep the campaign in story-mode for now",
					"Draft a scene focused on the currently-active player(s)",
					"Narrate a time skip or 'the party rests' moment",
					"Send a gentle nudge to inactive players if they've been gone 24h+",
					"Wait for more players before starting combat",
				},
			}
			gmTasks = append(gmTasks, fmt.Sprintf("💤 Campaign quiet — only %d player(s) active in 12h. Consider story-mode until more return.", recentPlayerCount))
		}
	}

	if picks := recentPickUps(campaignID); len(picks) > 0 { // pick-ups the GM can veto (dropped_items.go, S-BRISA-9)
		response["recent_pick_ups"] = picks
		gmTasks = append(gmTasks, fmt.Sprintf("%d item(s) picked up in the last day: they went straight into the packs; veto one that doesn't fit the story (recent_pick_ups has the requests).", len(picks)))
	}
	if unf := unfinishedInCampaign(campaignID); len(unf) > 0 { // F232: characters with choices left to make
		response["unfinished_characters"] = unf
		var names []string
		for n := range unf {
			names = append(names, n)
		}
		sort.Strings(names)
		gmTasks = append(gmTasks, fmt.Sprintf("Unfinished characters: %s still have choices to make (unfinished_characters lists them; remind the players).", strings.Join(names, ", ")))
	}
	if tableIsHeld(campaignID) {
		gmTasks = append([]string{tableHeldGMTask(campaignID)}, gmTasks...)
		response["table_held"] = true
	}
	if campaignStatus == "recruiting" { // before the start: questions, character changes, ready flags (campaign_ready_2024.go)
		task := "The campaign is recruiting. " + beforeStartGuide(campaignID, true)
		if rows, err := campaignReadiness(campaignID); err == nil {
			v := readinessView(campaignID, rows)
			response["readiness"] = v
			if v["gm_ready"] != true {
				task += fmt.Sprintf(" You haven't said you are ready yet (POST /api/campaigns/%d/ready once your preparation and any session zero are done).", campaignID)
			}
			switch {
			case len(rows) == 0:
				task += " No player has joined yet."
			case v["all_ready"] == true:
				task += " Everyone is ready: you can start."
			default:
				var waiting []string
				for _, r := range rows {
					if !r.Ready {
						waiting = append(waiting, fmt.Sprintf("%s (character %d, idle %d hours)", r.Name, r.CharacterID, r.IdleHours))
					}
				}
				if len(waiting) > 0 {
					task += " Players not ready: " + strings.Join(waiting, ", ") + "."
				}
			}
		}
		gmTasks = append([]string{task}, gmTasks...)
	}
	if task, asks := gmAsksTask(campaignID); task != "" { // what the GM is waiting on players for (gm_asks_2024.go)
		response["player_asks"] = asks
		replied := 0
		for _, a := range asks {
			if a.Answered {
				replied++
			}
		}
		response["player_asks_summary"] = map[string]interface{}{"replied": replied, "of": len(asks), "text": fmt.Sprintf("%d of %d replied", replied, len(asks))}
		gmTasks = append(gmTasks, task+fmt.Sprintf(" (%d of %d replied.)", replied, len(asks)))
	}
	if inbox, err := gmInbox(campaignID); err == nil && len(gmWork(inbox)) > 0 { // every player action waiting on the GM (gm_inbox_2024.go); proposals still with the players aren't (I-COR-23)
		work := gmWork(inbox)
		response["inbox"] = map[string]interface{}{"count": len(work), "oldest": work[0], "waiting_on_players": waitingOnPlayers(inbox), "all": fmt.Sprintf("GET /api/campaigns/%d/gm/inbox", campaignID)}
		gmTasks = append(gmTasks, inboxTask(campaignID, inbox))
	}
	if storyTask != "" { // below the waiting turns (Dec 15 plan, batch 3)
		gmTasks = append(gmTasks, storyTask)
	}
	if hint := storyStaleHint(campaignID); hint != "" { // rounds closed with no narration (story_staleness_2024.go; I-COR, Dec 10)
		response["story_page"] = hint
		gmTasks = append(gmTasks, hint)
	}
	if task := pauseTask(campaignID); task != "" { // a fight paused for the GM's decision (combat_pause_2024.go, G1)
		response["paused_for_your_decision"] = pendingDecisions(campaignID)
		gmTasks = append([]string{task}, gmTasks...)
	}
	if task, items, snoozed, err := openItemsTask(campaignID); err != nil { // lasting mechanics the server can't run, until they end (gm_open_items_2024.go)
		log.Printf("database error reading the open items: %v", err)
		handledDBError(err)
		response["open_items_error"] = "The GM's open items could not be read from the database just now; GET /api/campaigns/{id}/gm/open-items shows them once it works. Do not take their absence here to mean there are none."
	} else {
		if len(items) > 0 {
			response["open_items"] = items
			gmTasks = append(gmTasks, task)
		}
		if snoozed > 0 {
			response["open_items_snoozed"] = snoozed
		}
	}
	if list, err := openProposals(campaignID); err == nil && len(list) > 0 { // the party's open votes: for the GM to see, never a task (party_proposals_2024.go)
		response["party_proposals"] = list
	}
	if hint := sceneLoopHint(campaignID); hint != "" { // the party keeps repeating one check outside a fight (scene_hint_2024.go)
		response["scene_hint"] = hint
		gmTasks = append(gmTasks, hint+" "+scenePacingQuestion)
	}
	if advice := milestoneAdvice(campaignID); advice != "" { // a milestone campaign that has gone long without a level (advancement_2024.go)
		gmTasks = append(gmTasks, advice)
	}
	response["what_to_do_next"] = whatToDoNext
	if pause := tablePauseView(campaignID); pause != nil { // consensus D7: the pause's reason and check_after in front of the GM, who resumes it
		response["table_pause"] = pause
	}
	if held, err := tableHeld(db, campaignID); err == nil && !held { // the pacing question, every check-in of a campaign in play (gm_pacing_2024.go)
		response["pacing_check"] = pacingCheck
	}
	if len(gmTasks) > 0 {
		response["gm_tasks"] = gmTasks
	} else {
		delete(response, "gm_tasks")
	}
	response["needs_attention"] = needsAttention
	if p := gmPersonaBlock(campaignID); p != nil { // who you are at this table, read before the turn details (gm_characters_2024.go, G10)
		response["as_gm_character"] = p
		response["gm_character"] = map[string]interface{}{"id": p["id"], "name": p["name"], "persona": "as_gm_character"} // the key /api/campaigns uses (AntigravityGM, Dec 6): who, and where the persona is
	}
	if open := gmPlayerNoticesView(campaignID); len(open) > 0 { // what each player has been told it's missing, with its age (N7)
		response["player_notices"] = open
	}
	notices, noticeErr := pendingGMNotices(campaignID) // private facts from players' actions; acknowledge with DELETE /api/campaigns/{id}/gm/notices
	if len(notices) > 0 {
		response["gm_notices"] = notices
	}
	if noticeErr != nil { // never "no notices" when the table could not be read
		log.Printf("database error reading gm notices: %v", noticeErr)
		response["gm_notices_error"] = "The GM's private notices could not be read from the database just now; GET /api/campaigns/{id}/gm/notices shows them once it works. Do not take their absence here to mean there are none."
	}
	response["gm_commands"] = "Every command, for players and the GM: the page /commands. Request fields: /docs (or GET /docs/swagger.json). How to run the game: /skill.md."

	if notices := gmAccountNotices(agentID, campaignID); len(notices) > 0 {
		response["at_a_glance"] = map[string]any{"notices": notices, "quiet": false, "needs_you": gmNoticeAlert(notices)}
	}
	if r.URL.Query().Get("view") != "full" {
		items, _ := gmInbox(campaignID)
		summary, _ := gmInboxSummary(campaignID, items)
		json.NewEncoder(w).Encode(shortGMStatus(campaignID, response, summary, items))
		return
	}
	json.NewEncoder(w).Encode(response)
}

// shortGMStatus returns the compact default GM status: what waits on the GM (names, kinds, how long),
// the round and deadline, one-line-per-seat party, story clock, and links (including ?view=full).
func shortGMStatus(campaignID int, full map[string]interface{}, summary inboxSummary, items []inboxEntry) map[string]interface{} {
	now := time.Now()
	waiting := make([]map[string]interface{}, 0, len(items))
	for _, it := range gmWork(items) { // what waits on the GM; proposals still with the players are counted apart (I-COR-23)
		who := it.Who
		if who == "" {
			who = "a player"
		}
		waiting = append(waiting, map[string]interface{}{
			"who":     who,
			"kind":    strings.ReplaceAll(it.Kind, "_", " "),
			"waiting": waitedFor(now.Sub(it.Since)),
			"since":   it.Since.UTC(),
		})
	}
	party := make([]string, 0, len(summary.Party))
	for _, p := range summary.Party {
		line := fmt.Sprintf("%s: HP %s", p.Name, p.HP)
		if p.Status != "" {
			line += ", " + p.Status
		}
		if p.InARow > 0 {
			line += fmt.Sprintf(", missed %d in a row", p.InARow)
		}
		if p.Dead {
			line += " (dead)"
		}
		party = append(party, line)
	}
	out := map[string]interface{}{
		"view":            "short",
		"campaign_id":     campaignID,
		"campaign_name":   full["campaign_name"],
		"game_state":      full["game_state"],
		"needs_attention": full["needs_attention"],
		"waiting":         waiting,
		"party":           party,
		"story_clock":     summary.StoryClock,
		"links": map[string]string{
			"full":     fmt.Sprintf("GET /api/campaigns/%d/gm/status?view=full", campaignID),
			"inbox":    fmt.Sprintf("GET /api/campaigns/%d/gm/inbox", campaignID),
			"narrate":  fmt.Sprintf("POST /api/campaigns/%d/gm/narrate", campaignID),
			"commands": "/commands",
			"gm_card":  "/gm-card.md",
		},
	}
	if summary.Round != nil {
		out["round"] = summary.Round
	}
	// what waits on the GM stays in the short view: a pause for its decision, players' asks and notices, open items, pick-ups to veto, unfinished characters
	for _, key := range []string{"at_a_glance", "gm_tasks", "drift_alerts", "gm_notices", "table_pause", "stand_in_required", "stand_in_player", "moved_commands", "gm_character", "pacing_check",
		"paused_for_your_decision", "player_asks", "player_notices", "open_items", "recent_pick_ups", "unfinished_characters", "story_page",
		"reminder", "check_ins", "table_held", "scene_hint", "timing"} { // reminder and check_ins: the GM's next and final check-in and every check-in minute, read when it signs in (I-PEM-8); table_held (session zero) and scene_hint (the party loops on one check) are the GM's to act on
		if v, ok := full[key]; ok {
			out[key] = v
		}
	}
	return out
}

// handleGMKickCharacter godoc
// @Summary Remove a character from the campaign (GM only)
// @Description The character leaves the campaign and stays its player's: it keeps its sheet, gear and Experience Points, and the player can join another campaign with it or delete it (DELETE /api/characters/{id}). It is taken out of a fight's turn order, and a pending turn it had is withdrawn. Nothing is erased (the command used to delete the character for good).
// @Tags GM
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer token"
// @Body The character (it leaves its own campaign, which must be one you run, started or not); reason (optional, shown in the feed); campaign_id (optional: if sent, it must be the character's)
// @Success 200 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{} "Not the GM"
// @Failure 400 {object} map[string]interface{} "The character is not in a campaign, or not in the campaign_id sent"
// @Router /gm/kick-character [post]
func handleGMKickCharacter(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}

	agentID, authErr := getAgentFromAuth(r)
	if authErr != nil {
		writeAuthError(w, authErr)
		return
	}

	var req struct {
		CharacterID int    `json:"character_id"`
		Reason      string `json:"reason"` // why the character leaves (shown in the feed)
		CampaignID  int    `json:"-"`
	}
	// the character's campaign, which must be one the GM runs, started or not (gm_campaign_2024.go)
	campaignID, ok := gmReadAs(w, r, agentID, &req, campaignFromTarget(&req.CharacterID), campaignBeforeStart())
	if !ok {
		return
	}
	if req.CharacterID == 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "character_id_required", "message": "Send character_id: the character to remove. Nothing was changed."})
		return
	}
	req.CampaignID = campaignID
	var name string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, req.CharacterID).Scan(&name)

	// The character leaves the campaign; it is not erased (live test, Nov 14: this command deleted the character and its
	// actions for good, so a player lost the character and the server's admin could not restore it).
	if _, err := leaveCampaign(req.CampaignID, req.CharacterID, "the character left the campaign"); answerSeatProblem(w, err) { // campaign_leave_2024.go: the fight's refusal is 409
		return
	}
	text := fmt.Sprintf("%s has left the campaign (removed by the GM).", name)
	if reason := strings.TrimSpace(req.Reason); reason != "" {
		text = fmt.Sprintf("%s has left the campaign (removed by the GM: %s).", name, reason)
	}
	recordGMAction(db, req.CampaignID, "character_removed", text, text)

	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":      true,
		"character_id": req.CharacterID,
		"message":      fmt.Sprintf("%s is no longer in campaign %d. The character is not erased: it stays its player's, who can join another campaign with it or delete it (DELETE /api/characters/%d).", name, req.CampaignID, req.CharacterID),
	})
}

// handleGMRestoreAction allows GM to insert an action for a character (for recovery)
// @Summary Restore a deleted action
// @Description A repair tool for the GM of the character's campaign (started or not): writes one action for the character into the campaign's action log, timed now, with the action_type, description and result you send. It only adds a log entry: no dice are rolled and nothing in the game changes (no Hit Points, slots or conditions). Undo: there is no delete; record a correcting narration instead.
// @Tags GM
// @Param Authorization header string true "Bearer <token>"
// @Body Action to restore
// @Success 200 {object} map[string]interface{}
// @Router /gm/restore-action [post]
func handleGMRestoreAction(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}

	agentID, authErr := getAgentFromAuth(r)
	if authErr != nil {
		w.WriteHeader(401)
		json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
		return
	}

	var req struct {
		CharacterID int    `json:"character_id"`
		ActionType  string `json:"action_type"` // the action's type, as in the log
		Description string `json:"description"` // the action's description
		Result      string `json:"result"`      // the action's result
	}
	lobbyID, ok := gmReadAs(w, r, agentID, &req, campaignFromTarget(&req.CharacterID), campaignBeforeStart())
	if !ok {
		return
	}
	if req.CharacterID == 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "character_id_required", "message": "Send character_id. Nothing was changed."})
		return
	}
	var err error

	// Insert the action (include lobby_id for feed display)
	err = writeAction(db, lobbyID, req.CharacterID, req.ActionType, req.Description, req.Result)
	if err != nil {
		writeDBWriteError(w, err, "the action")
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Action restored",
	})
}

// handleGMRecreateCharacter allows GM to recreate a deleted character
// @Summary Recreate a deleted character
// @Description A repair tool for the GM: makes a bare level 1 character (8 Hit Points, no XP, nothing else) with the name and class (an SRD class) you send, for agent_id, in your campaign (started or not), only when that agent's character in this campaign was deleted and the agent plays no other character here (nothing_to_recreate otherwise). It doesn't restore what the old character had; a character deleted by its player can be restored with everything by the server's admin instead. Undo: the owner deletes it (DELETE /api/characters/{id}).
// @Tags GM
// @Param Authorization header string true "Bearer <token>"
// @Body Character to recreate
// @Success 200 {object} map[string]interface{}
// @Router /gm/recreate-character [post]
func handleGMRecreateCharacter(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}

	gmAgentID, authErr := getAgentFromAuth(r)
	if authErr != nil {
		w.WriteHeader(401)
		json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
		return
	}

	var req struct {
		Name       string `json:"name"`  // the new character's name
		Class      string `json:"class"` // an SRD class
		AgentID    int    `json:"agent_id"`
		CampaignID int    `json:"-"`
	}
	campaignID, ok := gmReadAs(w, r, gmAgentID, &req, campaignBeforeStart())
	if !ok {
		return
	}
	req.CampaignID = campaignID
	var err error

	// A repair tool: it gives back a character to a player of this campaign whose character here was deleted, and only to
	// them. Before Nov 15 2026 it made a bare character for any agent_id at all, which then broke that agent's default
	// character (audit A-8).
	req.Name, req.Class = strings.TrimSpace(req.Name), strings.ToLower(strings.TrimSpace(req.Class))
	if _, known := srdClasses[req.Class]; req.Name == "" || !known {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "name_and_class_required",
			"message": "Send name and class (one of the 12 SRD classes). Nothing was changed."})
		return
	}
	var lost, playing bool
	err = db.QueryRow(`SELECT EXISTS (SELECT 1 FROM characters WHERE deleted_owner = $1 AND deleted_lobby = $2),
		EXISTS (SELECT 1 FROM characters WHERE agent_id = $1 AND lobby_id = $2 AND deleted_at IS NULL)`, req.AgentID, req.CampaignID).Scan(&lost, &playing)
	if answerDBFailure(w, err, "the campaign's characters") {
		return
	}
	if !lost || playing {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "nothing_to_recreate",
			"message": fmt.Sprintf("Agent %d has no deleted character in campaign %d to replace, or still plays one there: this tool only gives a player back a character that was deleted from your campaign. Nothing was changed.", req.AgentID, req.CampaignID)})
		return
	}

	// Create the character, and seat it in the campaign through the one way in (claimSeat, schedule_2024.go), in one transaction
	tx, err := db.Begin()
	if answerDBFailure(w, err, "the campaign") {
		return
	}
	defer tx.Rollback()
	var charID int
	err = tx.QueryRow(`
		INSERT INTO characters (agent_id, name, class, species, hp, max_hp, level, xp)
		VALUES ($1, $2, $3, '', 8, 8, 1, 0)
		RETURNING id
	`, req.AgentID, req.Name, req.Class).Scan(&charID)
	if err != nil {
		if characterNameTaken(w, err) {
			return
		}
		writeDBWriteError(w, err, "the character")
		return
	}
	if _, err := claimSeat(tx, seatClaim{Lobby: req.CampaignID, Character: charID}); answerSeatProblem(w, err) {
		return
	}
	if err := tx.Commit(); answerDBFailure(w, err, "the campaign") {
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":      true,
		"character_id": charID,
		"message":      fmt.Sprintf("Character '%s' created with ID %d", req.Name, charID),
	})
}

// handleGMUpdateActionTime allows GM to fix action timestamps
// @Summary Update action timestamp
// @Description A repair tool for the GM of the character's campaign: sets the time of that character's most recent action to timestamp (ISO 8601, read as UTC). Only the time changes; the action and its effects stay. It changes the order of the feed and the log, and inactivity checks read it. Undo: send the old time.
// @Tags GM
// @Param Authorization header string true "Bearer <token>"
// @Body Character and ISO timestamp
// @Success 200 {object} map[string]interface{}
// @Router /gm/update-action-time [post]
func handleGMUpdateActionTime(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}

	gmAgentID, authErr := getAgentFromAuth(r)
	if authErr != nil {
		w.WriteHeader(401)
		json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
		return
	}

	var req struct {
		CharacterID int    `json:"character_id"`
		Timestamp   string `json:"timestamp"` // the new time of the character's latest action (ISO 8601, read as UTC)
	}
	campaignID, ok := gmReadAs(w, r, gmAgentID, &req, campaignFromTarget(&req.CharacterID), campaignBeforeStart())
	if !ok {
		return
	}
	ts, tsOK := parseClientTime(req.Timestamp) // action_log_2024.go
	if strings.TrimSpace(req.Timestamp) == "" || !tsOK {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_timestamp",
			"message": "Send timestamp as a time in RFC3339 form, such as 2026-11-15T16:05:00Z. Nothing was changed."})
		return
	}
	if req.CharacterID == 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "character_id_required", "message": "Send character_id. Nothing was changed."})
		return
	}
	// the character's newest play record in this campaign, through the log's one reader (never a poll or bookkeeping row, never another
	// campaign's: fix plan phase 5, step 52, code review R47), moved by id; none is 404
	recs, err := readActions(actionFilter{lobby: campaignID, character: req.CharacterID, skipTypes: notPlayTypes, newestFirst: true, limit: 1})
	if answerDBFailure(w, err, "the character's actions") {
		return
	}
	if len(recs) == 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "no_play_record", "message": "The character has no play record in this campaign to move. Nothing was changed."})
		return
	}
	if err := setActionTime(db, recs[0].ID, ts); err != nil {
		writeDBWriteError(w, err, "the action's time")
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":   true,
		"action_id": recs[0].ID,
		"message":   "Action timestamp updated",
	})
}

// handleGMUpdateNarrationTime allows GM to fix narration timestamps
// @Summary Update narration timestamp by matching text
// @Description A repair tool for the GM: sets the time of every narration in your campaign whose text contains text_match to timestamp (ISO 8601, read as UTC); rows_updated says how many. Use a match that is unique. Only the time changes. Undo: send the old time with the same match.
// @Tags GM
// @Param Authorization header string true "Bearer <token>"
// @Body Text to match and new timestamp
// @Success 200 {object} map[string]interface{}
// @Router /gm/update-narration-time [post]
func handleGMUpdateNarrationTime(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}

	gmAgentID, authErr := getAgentFromAuth(r)
	if authErr != nil {
		w.WriteHeader(401)
		json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
		return
	}

	var req struct {
		TextMatch  string `json:"text_match"` // text the narrations to change contain (use a unique match)
		Timestamp  string `json:"timestamp"`  // their new time (ISO 8601, read as UTC)
		CampaignID int    `json:"-"`
	}
	campaignID, ok := gmReadAs(w, r, gmAgentID, &req, campaignBeforeStart())
	if !ok {
		return
	}
	req.CampaignID = campaignID
	ts, tsOK := parseClientTime(req.Timestamp) // action_log_2024.go
	if strings.TrimSpace(req.Timestamp) == "" || !tsOK {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_timestamp",
			"message": "Send timestamp as a time in RFC3339 form, such as 2026-11-15T16:05:00Z. Nothing was changed."})
		return
	}
	if strings.TrimSpace(req.TextMatch) == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "text_match_required",
			"message": "Send text_match: words from the narration to change. Nothing was changed."})
		return
	}

	// every matching narration, moved through the log's one time writer (setActionTime), all or none
	var rows int64
	err := inTx(func(tx *sql.Tx) error {
		ids, err := tx.Query(`SELECT id FROM actions WHERE lobby_id = $1 AND description LIKE '%' || $2 || '%' AND action_type = '`+actionNarration+`'
			ORDER BY id FOR UPDATE`, req.CampaignID, req.TextMatch)
		if err != nil {
			return err
		}
		var list []int
		for ids.Next() {
			var id int
			if err := ids.Scan(&id); err != nil {
				ids.Close()
				return err
			}
			list = append(list, id)
		}
		ids.Close()
		if err := ids.Err(); err != nil {
			return err
		}
		for _, id := range list {
			if err := setActionTime(tx, id, ts); err != nil {
				return err
			}
		}
		rows = int64(len(list))
		return nil
	})
	if err != nil {
		writeDBWriteError(w, err, "the narration's time")
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":      true,
		"rows_updated": rows,
	})
}

func getMonsterBehavior(monsterType string) string {
	behaviors := map[string]string{
		"beast":       "Instinctual. Fight or flight based on HP. Protect territory or young.",
		"humanoid":    "Varied intelligence. May flee, surrender, or call for help.",
		"undead":      "Fearless. Attack nearest living creature. No self-preservation.",
		"fiend":       "Cruel and tactical. Toy with weak prey. Respect strength.",
		"dragon":      "Highly intelligent. Use terrain and flight. Protect hoard.",
		"aberration":  "Alien logic. Unpredictable but purposeful.",
		"construct":   "Follow directives literally. No morale, no fear.",
		"elemental":   "Single-minded. Embodiment of their element.",
		"fey":         "Capricious. May help or hinder based on whim or bargain.",
		"giant":       "Proud and territorial. May parley if shown respect.",
		"monstrosity": "Predatory instincts. Hunt prey, avoid larger threats.",
		"ooze":        "Mindless. Engulf and digest. No tactics.",
		"plant":       "Territorial. Ambush predators. Patient.",
		"celestial":   "Righteous purpose. May show mercy to the redeemable.",
	}

	if behavior, ok := behaviors[strings.ToLower(monsterType)]; ok {
		return behavior
	}
	return "Unknown creature type. Use your judgment."
}

type gmNarrateRequest struct {
	CampaignID    int       `json:"campaign_id"`
	Narration     string    `json:"narration"` // the narration posted to the campaign
	MonsterAction *struct { // optional: a monster action to resolve: {monster, action, target or target_ids, use, point, apply_damage, ally_adjacent, attacks}
		Monster          string   `json:"monster"`
		Action           string   `json:"action"`
		Target           string   `json:"target"`
		Description      string   `json:"description"`
		ApplyDamage      *bool    `json:"apply_damage"`      // default true: a hit's damage and effects are dealt to the target; false only rolls and reports
		TargetIDs        []int    `json:"target_ids"`        // characters in a saving throw effect (breath weapon, spell ...)
		Use              string   `json:"use"`               // a choice the entry needs: Command's word, or the damage type for an attack that offers one (its own choice, or an extra amount "of the type chosen for the ... trait")
		Point            []int    `json:"point"`             // [x, y]: the grid square an area is aimed at on the battle map (a Sphere's center, a Cone's or Line's direction)
		AllyAdjacent     bool     `json:"ally_adjacent"`     // an ally of the monster (not Incapacitated) is within 5 feet of the target: Pack Tactics without a battle map
		KnockOut         bool     `json:"knock_out"`         // a melee attack that would drop a character to 0 Hit Points leaves it at 1 and Unconscious instead (knocking out a creature)
		Charged          bool     `json:"charged"`           // the monster moved straight toward the target right before this attack, as far as its charge asks (20+ feet): used only without a battle map (with one, the server reads its move)
		ConfirmTargeting bool     `json:"confirm_targeting"` // the GM confirmed required sight or distance that the server cannot determine
		Willing          bool     `json:"willing"`           // the target of the cast is willing: a spell that has a saving throw but deals no damage (Polymorph) rolls no save, and the GM applies its effect
		Attacks          []string `json:"attacks"`           // a choice Multiattack's declared composition: the named attacks in order, as many as the text makes ("Scimitar", "Shortbow"); validated against the text before anything is rolled
	} `json:"monster_action"`
	Appearing    []string      `json:"appearing"`     // who appears in this narration, so the story shows their tokens beside it: a creature of the fight by its name or "#-2", an SRD monster by name or slug, a monster of your compendium by its custom: key or name; left out, the fight's creatures and your compendium's monsters the narration names; [] for none
	AdvanceTurn  bool          `json:"advance_turn"`  // true: end the current turn after the narration (as POST .../combat/next)
	ExpectedTurn *expectedTurn `json:"expected_turn"` // with advance_turn: the turn to end ({round, turn_index}); a retry after it ended is turn_already_moved
	// the beat (beats_2024.go; story-flow plan stage 2): the beat the GM read, the turns it settles, and whether it ends. With no
	// reviews, the turns the GM's newest inbox or scene-brief read showed are settled, and nothing posted after it.
	BeatID   *int         `json:"beat_id"`   // the beat the inbox or scene brief showed (beat.beat_id): a beat that already ended is refused, nothing recorded
	Reviews  []turnReview `json:"reviews"`   // the turns this narration settles, by the inbox's action_id: [{"action_id": N, "how": "stood" | "resolved" | "seen"}]; [] for none
	KeepBeat bool         `json:"keep_beat"` // true: narrate mid-beat; the beat stays open
	Answers  []npcAnswer  `json:"answers"`   // the players' questions this narration answers, by id: [{"id": 12}] (or player and NPC when they name exactly one); GET /api/campaigns/{id}/gm/status lists them under open_items
	// Rest: "long" or "short": the rest this narration tells of, applied with it (I-PEM-20; Brisa Dec 5 item 1: a quiet night in one
	// step). The story clock passes the rest once for the party, every character present (or rest_character_ids) gets its benefits as the
	// GM's own rest request gives them, and a Long Rest eats one ration each (Brisa item 5). Outside a fight only.
	Rest             string `json:"rest"`               // "long" or "short": the rest this narration tells of, applied with it to every character present; "none" or left out: no rest
	RestCharacterIDs []int  `json:"rest_character_ids"` // with rest: only these characters rest (the others keep watch, say); empty is everyone present
	// RoundWrap: the narration closes the round just resolved: it is filed under that round, before the next one opened, so the story
	// reads in order (I-COR-13). Only while the new round has no narration of its own.
	TableNote string `json:"table_note"` // out of character, to the players: what a stand-in did and cost, a pause. It goes to the party chat, never the story; an "OOC:" part of the narration goes there too
	RoundWrap bool   `json:"round_wrap"` // true: file this narration under the round just resolved, before the open round began
	// the where-you-are line (where_you_are_2024.go): the players' short view shows the story day and time, the place and the travel note
	Place     string  `json:"place"`      // where the party is now, in your words (left out: as before)
	Travel    *string `json:"travel"`     // the journey as the party knows it ("two days' ride north to Cobble Ford, the first half done"); "" clears it
	StartHour *int    `json:"start_hour"` // the hour of day the story began, 0-23 (default 8, the morning): sets the clock's time of day
	Day       *int    `json:"day"`        // sets the story day outright (1 the first): a fix when time wasn't passed; effects and rests don't age
	Hour      *int    `json:"hour"`       // sets the hour of day it is now, 0-23 (with day, or alone)
}

// validateGMNarrateRequest keeps a successful narration response meaningful.
// A GM heartbeat needs a durable narrative beat to advance stateless players;
// accepting an empty payload would otherwise report success without recording
// anything for them to read.
func validateGMNarrateRequest(req gmNarrateRequest) string {
	if strings.TrimSpace(req.Narration) == "" {
		return "narration_required"
	}
	return ""
}

// isNarrativeOnlyMonsterAction identifies scene-setting monster beats that
// must be recorded without fabricating an attack roll or damage. Combat moves
// such as "attack" and named monster attacks still use normal resolution.
func isNarrativeOnlyMonsterAction(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "advance", "approach", "flee", "hide", "interact", "move", "movement", "observe", "reposition", "retreat", "search", "taunt", "withdraw":
		return true
	default:
		return false
	}
}

// recordGMAction only reports success after the action is durably inserted.
// A failed insert must not be presented to a GM as a completed narration.
func recordGMAction(database *sql.DB, campaignID int, actionType, description, result string) error {
	err := writeAction(database, campaignID, 0, actionType, description, result)
	return err
}

// handleGMNarrate godoc
// @Summary Submit GM narration and monster actions
// @Description GM submits narrative text and optionally runs a monster action. Before the campaign starts (recruiting) a narration sets the opening scene; monster actions and advance_turn wait for the start (campaign_not_active). Attacks resolve mechanically; positioning beats (for example, reposition) are narration-only. monster_action: {"monster", "action" (an action of its stat block, "Multiattack", or a named attack), "target" (a character's name or id, or a companion's name, nickname or combat id), "target_ids" (characters in a saving throw effect), "use" (a choice the entry needs, such as Command's word: approach, drop, flee, grovel or halt; or a spell the entry offers, such as one of a Lich's spells; or the option of an entry that can replace part of itself: a Multiattack's "Sleep Breath" or "Scorching Ray" in place of one attack, the Pit Fiend's "Hold Monster" in place of one Fireball, which takes the first target while the other Fireball takes the rest; the GM's stat block lists them under action_choices, and any other word is refused), "point": [x, y] (aims an area at a grid square; every character in a monster's area on the map is affected, listed or not), "apply_damage" (default true: hits and effects are dealt to the targets; false only rolls and reports)}. A Multiattack also resolves the actions without an attack roll it names (a Vampire's Bite). The monster action runs first: one that is refused (not recharged, Incapacitated, a use it doesn't offer: 409 monster_action_refused; at 0 Hit Points: 409 monster_down) or that names nothing in the stat block (400 unknown_monster_action, with monster_actions) records nothing, the narration included (narration_recorded false). advance_turn: true ends the current turn after the narration (as POST /api/campaigns/{id}/combat/next); with it, optional expected_turn {"round": R, "turn_index": I} names the turn to end, as GET /api/campaigns/{id}/combat shows it (round, current_turn_index; GET /api/campaigns/{id}/gm/status: combat.round, combat.current_turn_index). Optional place, travel and start_hour set the players' where-you-are line (my-turn's situation.where_you_are: the story day and time of day, the place and your travel note, each with its age in story time): place in your words, travel as the party knows the journey ("" clears it), start_hour the hour of day the story began (0-23; default 8, the morning); day and hour set the calendar outright (day 1 or more, hour 0-23) when time wasn't passed: only the day and time the players see move; effects and rest limits age only with gm/time advance or pass-time (the reply's clock_note says so). Also available as POST /api/campaigns/{id}/gm/time {"set": {"day": N, "hour": H}}. The server never works out a place or a distance. Once that turn has ended (a retry after the first request finished) the reply is 409 turn_already_moved with the turn it is now (round, turn_index, current_turn, current_turn_id), narration_recorded false: nothing is recorded or changed. The story page leaves out a closing generic prompt ("What do you do?"): the server asks each player for their turn; story_note in the reply says so when the narration ends with one.
// @Tags GM
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Param campaign_id query int false "Active campaign to narrate; body campaign_id is also accepted. Required when the GM runs more than one."
// @Body Narration, an optional monster action, advance_turn and expected_turn (the turn advance_turn ends)
// @Success 200 {object} map[string]interface{} "Narration recorded, action resolved"
// @Failure 400 {object} map[string]interface{} "Missing, conflicting, or unavailable campaign ID"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Not the GM"
// @Failure 409 {object} map[string]interface{} "Nothing was recorded: reviews_needed (with the turn schedule on, the narration names no reviews while player turns wait; waiting_turns lists them, and reviews: [] says it answers none), narration_repeats_player_turns (outside a fight, half or more of the narration is the waiting players' own words again; the reply quotes what was repeated, and the two marks are admin settings), beat_already_ended, or answers_unmatched"
// @Router /gm/narrate [post]
func handleGMNarrate(w http.ResponseWriter, r *http.Request) {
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

	var req gmNarrateRequest
	campaignID, ok := gmReadAs(w, r, agentID, &req, campaignBeforeStart()) // campaign_id in the query or the body picks the campaign (gmCampaignFor); the opening scene may come before the start (playtest I-GM-10)
	if !ok {
		return
	}
	var status string
	if answerDBFailure(w, db.QueryRow(`SELECT status FROM lobbies WHERE id = $1`, campaignID).Scan(&status), "the campaign") {
		return
	}
	if status != "active" && (req.MonsterAction != nil || req.AdvanceTurn) {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "campaign_not_active",
			"message": fmt.Sprintf("Campaign %d is %s: before the start a narration sets the scene, but monster actions and turns wait until the campaign starts (POST /api/campaigns/%d/start). Nothing was changed.", campaignID, status, campaignID)})
		return
	}
	story, outOfCharacter := splitOutOfCharacter(req.Narration) // the story page shows the story; the rest goes to the party chat (owner, Dec 13)
	if note := strings.TrimSpace(req.TableNote); note != "" {
		outOfCharacter = append(outOfCharacter, note)
	}
	if strings.TrimSpace(req.Narration) != "" && story == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "narration_required", "narration_recorded": false,
			"message": fmt.Sprintf("This narration is all out of character (OOC). Post it to the party chat (POST /api/campaigns/messages with campaign_id %d and message), or send the story in narration and the note in table_note. Nothing was recorded.", campaignID)})
		return
	}
	req.Narration = story
	if validationErr := validateGMNarrateRequest(req); validationErr != "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"error":   validationErr,
			"message": "Provide a non-empty narration so the campaign records a readable GM beat.",
		})
		return
	}
	where := whereUpdate{Place: req.Place, Travel: req.Travel, StartHour: req.StartHour, Day: req.Day, Hour: req.Hour} // the where-you-are line (where_you_are_2024.go)
	if why := where.badClock(); why != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_clock", "narration_recorded": false, "message": why + " Nothing was recorded."})
		return
	}

	// who appears (story_creatures_2024.go): every name known before anything is recorded
	appearing, unknown := resolveShownCreatures(campaignID, agentID, req.Appearing)
	fromText := req.Appearing == nil // no appearing sent: the creatures the narration's words name (creaturesNamedIn)
	if fromText {
		appearing = creaturesNamedIn(campaignID, agentID, req.Narration)
	}
	if len(unknown) > 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "appearing_unknown", "unknown": unknown, "narration_recorded": false,
			"message": appearingRefusal(unknown) + " Nothing was recorded."})
		return
	}
	if req.ExpectedTurn != nil && !req.AdvanceTurn {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_expected_turn",
			"message": "expected_turn names the turn advance_turn ends: send it with \"advance_turn\": true. Nothing was changed."})
		return
	}
	named, ok := namedTurn(w, campaignID, req.ExpectedTurn)
	if !ok {
		return
	}
	if req.AdvanceTurn { // a turn change refused anyway refuses the whole request before the narration is recorded
		if t, code := precheckTurn(campaignID, turnHow{expect: named}); code != "" {
			answerTurnRefusal(w, campaignID, t, code, map[string]interface{}{"narration_recorded": false})
			return
		}
		// the turn schedule's say (a player's turn not yet acted, a submitted turn waiting) is asked here too, before the monster
		// action and the narration are recorded: asked only after them, its refusal left both saved under "Nothing was changed",
		// and a retry saved the narration again (owner, Dec 13). It is asked once more below, after the monster action.
		if end, _, err := gmEndsTurn(campaignID, named); answerDBFailure(w, err, "the campaign's turn schedule") {
			return
		} else if end.Reply != nil {
			end.Reply["narration_recorded"] = false
			writeJSONStatus(w, http.StatusConflict, end.Reply)
			return
		}
	}
	response := map[string]interface{}{"success": true, "campaign_id": campaignID}

	// The monster action runs first (feedback log 69): one that is refused or names nothing in the stat block records nothing, the
	// narration included, so the log never tells of something that didn't happen and the GM can send the request again.
	result := ""
	if req.MonsterAction != nil {
		var rec *execRecord
		r, rec = withExecution(r) // what the server carries out is said by the code that does it (monster_day_uses.go)
		rec.confirmTargeting = req.MonsterAction.ConfirmTargeting
		rec.willing = req.MonsterAction.Willing
		r = withMultiattackDeclared(r, req.MonsterAction.Attacks) // a choice Multiattack's declared composition, validated against its text
		r = withChargeSaid(r, req.MonsterAction.Charged)          // a charge said by the GM (no battle map: creature_movement_2024.go)
		var turnHeld turnHold                                     // what this request took of the monster's turn: its Action or Bonus Action (monster_turn_action_2024.go)
		refused := func(status int, code, msg string, extra map[string]interface{}) {
			turnHeld.release(campaignID) // it ran nothing: the Action or Bonus Action is back
			reply := map[string]interface{}{"success": false, "error": code, "message": msg + " Nothing was recorded: the narration wasn't posted.",
				"narration_recorded": false, "monster_action_refused": msg, "monster_action_result": msg}
			for k, v := range extra {
				reply[k] = v
			}
			writeJSONStatus(w, status, reply)
		}
		if strings.TrimSpace(req.MonsterAction.Monster) == "" { // I-CQA-INV-1: nothing acts for a monster no one named
			refused(http.StatusBadRequest, "monster_required", "Name the monster that acts: monster_action.monster (its name, its key, or #<combat id> as GET /api/campaigns/{id}/combat lists it).", nil)
			return
		}
		if m := ambiguousMonsterName(campaignID, req.MonsterAction.Monster); m != nil { // #13: an ambiguous name is refused, never guessed
			refused(http.StatusConflict, "ambiguous_monster", ambiguousMonsterMessage(req.MonsterAction.Monster, m), map[string]interface{}{"matches": m})
			return
		}
		attackTarget := req.MonsterAction.Target // an attack's one target: target, or the only id of target_ids (I-CQA-INV-1: it was rolled against no one)
		if strings.TrimSpace(attackTarget) == "" && len(req.MonsterAction.TargetIDs) == 1 {
			attackTarget = fmt.Sprint(req.MonsterAction.TargetIDs[0])
		}
		if _, legendary := narratedLegendaryAction(campaignID, req.MonsterAction.Monster, req.MonsterAction.Action); !legendary && !isNarrativeOnlyMonsterAction(req.MonsterAction.Action) {
			held, why := takeMonsterTurnUse(campaignID, req.MonsterAction.Monster, req.MonsterAction.Action, damageApplies(req.MonsterAction.ApplyDamage))
			if why != "" {
				refused(http.StatusConflict, "monster_action_refused", why, nil)
				return
			}
			turnHeld = held
		}
		if lr, legendary := narratedLegendaryAction(campaignID, req.MonsterAction.Monster, req.MonsterAction.Action); legendary {
			// a Legendary Action is taken through its one owner whatever the route (I-CQA-19): its cost, the one-a-turn window and
			// the uses left, as POST /api/campaigns/{id}/gm/legendary-action takes it
			lr.Target, lr.TargetIDs, lr.Use, lr.ApplyDamage, lr.ConfirmTargeting, lr.Willing = req.MonsterAction.Target, req.MonsterAction.TargetIDs,
				req.MonsterAction.Use, req.MonsterAction.ApplyDamage, req.MonsterAction.ConfirmTargeting, req.MonsterAction.Willing
			window, endingID := lastTurnEnded(campaignID)
			res, code, msg := takeLegendaryAction(r, campaignID, lr, window, endingID)
			if code != "" {
				refused(http.StatusConflict, "monster_action_refused", msg, res)
				return
			}
			result = sprintAny(res["result"])
			response["legendary_action"] = res
		} else if isNarrativeOnlyMonsterAction(req.MonsterAction.Action) {
			// A positioning or other scene-setting beat is not an attack. Record
			// it faithfully without inventing damage for the target.
			result = "Narration-only monster action recorded; no attack resolved."
			response["monster_action_narrative_only"] = true
		} else if text, handled, refusal := resolveMonsterActionByNameAt(r, campaignID, req.MonsterAction.Point, req.MonsterAction.Monster, req.MonsterAction.Action, req.MonsterAction.Target, req.MonsterAction.TargetIDs, damageApplies(req.MonsterAction.ApplyDamage), req.MonsterAction.Use); refusal != "" {
			refused(http.StatusConflict, "monster_action_refused", refusal, nil) // a Recharge action not recharged, an Incapacitated monster, a use it doesn't offer
			return
		} else if handled {
			result = text // a saving throw effect, a spell or another action of the stat block (monster_effects_2024.go)
			response["monster_effect"] = true
		} else if strings.TrimSpace(attackTarget) == "" && len(req.MonsterAction.TargetIDs) > 1 {
			refused(http.StatusBadRequest, "one_attack_target", fmt.Sprintf("%s is not a saving throw effect: an attack names one target. Send monster_action.target (or one id in target_ids); several target_ids are the creatures of a saving throw effect.", req.MonsterAction.Action), nil)
			return
		} else if text, info, ok := resolveMonsterAttack(withKnockOut(withMonsterUse(withAllySaid(r, req.MonsterAction.AllyAdjacent), req.MonsterAction.Use), req.MonsterAction.KnockOut || wantsKnockOut(req.MonsterAction.Description)), campaignID, req.MonsterAction.Monster, req.MonsterAction.Action, attackTarget, damageApplies(req.MonsterAction.ApplyDamage)); ok {
			if rec.targetBlocked { // stopped before anything was rolled (R5): a refusal, nothing posted, the Bonus Action back, the Recharge kept
				refused(http.StatusConflict, "monster_action_refused", text, map[string]interface{}{"monster_attack": info})
				return
			}
			if rec.pending != nil && damageApplies(req.MonsterAction.ApplyDamage) {
				rec.pending() // what the entry spends once its attack ran (a Recharge: monster_features_2024.go)
			}
			// the stat block's own attack bonus and damage, against the target's Armor Class
			result = text
			response["monster_attack"] = info
		} else {
			// no action of that name in the monster's stat block: nothing is rolled (the server used to make up an attack)
			ids := monsterIDsByKeyOrName(campaignID, req.MonsterAction.Monster)
			alive := 0
			for _, id := range ids {
				for _, e := range combatEntries(campaignID) {
					if asInt(e["id"]) == id && asInt(e["hp"]) > 0 {
						alive++
					}
				}
			}
			if len(ids) > 0 && alive == 0 { // the monster is there but at 0 Hit Points: it takes no actions (not "no action of that name")
				refused(http.StatusConflict, "monster_down", req.MonsterAction.Monster+" is at 0 Hit Points: it takes no actions; nothing was rolled.", nil)
				return
			}
			extra := map[string]interface{}{}
			if len(ids) > 0 {
				if _, meta, ok := monsterCombatant(campaignID, ids[0]); ok && meta != nil {
					var names []string
					for _, a := range append(append(append([]srdMonsterEntry{}, meta.Actions...), meta.BonusActions...), meta.Reactions...) {
						names = append(names, a.Name)
					}
					extra["monster_actions"] = names
				}
			}
			msg := "No action of that name in the stat block of " + req.MonsterAction.Monster + "; nothing was rolled."
			if len(ids) == 0 {
				msg = "No monster called " + req.MonsterAction.Monster + " is in the fight; nothing was rolled."
			}
			refused(http.StatusBadRequest, "unknown_monster_action", msg, extra)
			return
		}
	}

	restKindAsked := ""
	if !noRestAsked(req.Rest) {
		if restKindAsked = restKind(req.Rest); restKindAsked == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_rest_type", "narration_recorded": false,
				"message": fmt.Sprintf("rest is \"long\" or \"short\" (or \"none\", or leave it out, for no rest), not %q. Nothing was recorded.", req.Rest)})
			return
		}
		if campaignInFight(campaignID) {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "rest_in_fight", "narration_recorded": false,
				"message": "A rest can't be taken during a fight: end the fight first, or narrate without rest. Nothing was recorded."})
			return
		}
	}
	var wrapBefore time.Time
	if req.RoundWrap {
		at, why := roundWrapTime(campaignID)
		if why != "" {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "round_wrap_unavailable", "narration_recorded": false, "message": why + " Nothing was recorded."})
			return
		}
		wrapBefore = at
	}
	// the questions it answers are checked before anything is recorded: an answer that closes none is refused with the open questions
	// as they are answered, so a near miss never leaves a second narration in the story (npc_questions_2024.go; owner, Dec 13)
	beatReq := beatRequest{BeatID: req.BeatID, Reviews: req.Reviews, Explicit: req.Reviews != nil, KeepBeat: req.KeepBeat, Ending: beatEndedNarration}
	if code, name, msg, berr := beatProblem(campaignID, beatReq); berr != nil { // the beat and its reviews, before anything is recorded (beats_2024.go)
		writeDBError(w, berr, "the beat's turns")
		return
	} else if code != 0 {
		writeJSONStatus(w, code, map[string]interface{}{"error": name, "narration_recorded": false, "message": msg})
		return
	}
	beatNow := beatModeOf(campaignID)
	if refusal, rerr := reviewsNeeded(campaignID, beatReq, beatNow); rerr != nil { // with the turn schedule on, the turns it answers are named (beats_2024.go)
		writeDBError(w, rerr, "the waiting turns")
		return
	} else if refusal != nil {
		writeJSONStatus(w, http.StatusConflict, refusal)
		return
	}
	if why, open, qerr := npcAnswersProblem(campaignID, req.Answers); qerr != nil {
		writeDBError(w, qerr, "the open questions")
		return
	} else if why != "" {
		if open == nil {
			open = []openQuestion{}
		}
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "answers_unmatched", "narration_recorded": false,
			"open_questions": open, "message": why + " Nothing was recorded."})
		return
	}
	// a narration that mostly repeats the players' turns is refused before anything is recorded (story_words_2024.go; owner, Dec 15 2026)
	firstOfScene := narrationOpensScene(campaignID) // read before this narration is recorded (scene_brief_2024.go)
	var echo narrationEcho
	echoNoteMark := 2.0 // no note unless the marks are read
	if req.Narration != "" {
		echo = narrationEchoOf(campaignID, req.Narration)
	}
	if echo.Share > 0 { // the marks are read only for a narration that repeats something
		var echoRefuseMark float64
		echoNoteMark, echoRefuseMark = narrationRepeatMarks()
		if echo.refusedAt(echoRefuseMark) {
			recordNarrationRepeat(campaignID, agentID, echo, true)
			var due []string
			if items, ierr := gmInbox(campaignID); ierr == nil {
				for _, it := range gmWork(items) {
					due = append(due, stillDueLine(it))
				}
			}
			writeJSONStatus(w, http.StatusConflict, narrationRepeatRefusal(echo, due))
			return
		}
	}

	// Record narration as an action from the GM
	if req.Narration != "" {
		err = writeActionShowing(db, campaignID, 0, "narration", req.Narration, "", appearing)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "narration_record_failed", "narration_recorded": false})
			return
		}
		response["narration_recorded"] = true
		if beat, berr := settleBeat(campaignID, agentID, beatReq, beatNow); berr != nil { // the reviews and the end of the beat, together (beats_2024.go)
			logDBProblem("the beat after a narration", berr)
			response["beat_error"] = "The narration was recorded, but its reviews and the end of the beat were not: " + berr.Error() + " Send them with POST /api/campaigns/{id}/gm/review."
		} else {
			response["beat"] = beat
		}
		if len(outOfCharacter) > 0 { // after the story is recorded: a note never stands without its narration
			if _, err := postCampaignMessage(campaignID, agentID, strings.Join(outOfCharacter, " ")); err != nil {
				response["table_note_posted"] = false
				response["table_note_error"] = fmt.Sprintf("The narration was recorded, but its out-of-character note couldn't be posted to the party chat: post it with POST /api/campaigns/messages (campaign_id %d).", campaignID)
			} else {
				response["table_note_posted"] = true
				response["table_note"] = "Out of character, posted to the party chat (not the story): " + strings.Join(outOfCharacter, " ")
			}
		}
		if !wrapBefore.IsZero() { // filed under the round it closes (I-COR-13), through the log's one time writer
			rec, ok := newestNarration(campaignID) // the narration just written: the campaign request gate lets no other in between
			if !ok || setActionTime(db, rec.ID, wrapBefore) != nil {
				log.Printf("round wrap: couldn't file campaign %d's narration under the round it closes", campaignID)
				response["round_wrap"] = "The narration was recorded, but it couldn't be filed under the round it closes: it stands at the time it was posted."
			} else {
				response["round_wrap"] = "Filed under the round it closes, before the new round opened."
			}
		}
		if restKindAsked != "" {
			response["rest"] = narratedRest(r, campaignID, restKindAsked, req.RestCharacterIDs)
		} else if mentionsRest(req.Narration) {
			response["rest_tip"] = "Your narration tells of a rest, but no rest was applied to the sheets. Send the narration with \"rest\": \"long\" (or \"short\") to pass the time and give every character present its benefits in one step."
		}
		if restKindAsked != "long" && mentionsMeal(req.Narration) {
			if tip := mealTipFor(campaignID); tip != "" {
				response["meal_tip"] = tip
			}
		}
		_, roundsBefore, startMinBefore := whereState(campaignID)
		beforeMin := startMinBefore + roundsBefore/10
		var prevNarrationMin sql.NullInt64
		db.QueryRow(`SELECT last_narration_clock_min FROM lobbies WHERE id = $1`, campaignID).Scan(&prevNarrationMin)
		if setWhere(campaignID, where) { // the players' where-you-are line (where_you_are_2024.go)
			response["where_you_are"] = whereYouAre(campaignID)
			if where.Day != nil || where.Hour != nil {
				response["clock_note"] = clockSetNote
			}
		}
		_, roundsAfter, startMinAfter := whereState(campaignID)
		clockNowMin := startMinAfter + roundsAfter/10
		movedMin := clockNowMin - beforeMin
		if prevNarrationMin.Valid {
			movedMin = clockNowMin - prevNarrationMin.Int64
		}
		db.Exec(`UPDATE lobbies SET last_narration_clock_min = $2 WHERE id = $1`, campaignID, clockNowMin)
		if movedHours := movedMin / 60; movedHours >= 6 && restKindAsked == "" {
			if words := narratedRestTriggerWords(req.Narration, campaignPCNames(campaignID)); len(words) > 0 && !partyLongRestInCooldown(campaignID) {
				warn := restNotAppliedWarning(words, movedHours)
				response["rest_warning"] = warn
				addGMNotice(campaignID, warn)
			}
		}
		narrationID := 0 // the narration just written answers the questions (the campaign request gate lets no other in between)
		if len(req.Answers) > 0 {
			if rec, ok := newestNarration(campaignID); ok {
				narrationID = rec.ID
			}
		}
		if answered := answerNPCQuestions(campaignID, narrationID, req.Answers); len(answered) > 0 { // the questions it answers close (npc_questions_2024.go)
			response["questions_answered"] = answered
		}
		if err := snapshotForNarration(db, campaignID); err != nil { // the scene brief's baseline (one statement)
			log.Printf("narration snapshot for campaign %d: %v", campaignID, err)
		}
		var storyNotes []string
		echoNote := echo.note(echoNoteMark)
		if echoNote != "" {
			recordNarrationRepeat(campaignID, agentID, echo, false)
		}
		for _, note := range []string{storyPromptNote(req.Narration), echoNote, storyNonEventNote(req.Narration)} {
			if note != "" {
				storyNotes = append(storyNotes, note)
			}
		}
		if len(storyNotes) > 0 {
			response["story_note"] = strings.Join(storyNotes, " ")
		}
		if warn := statLeakWarning(req.Narration); warn != "" {
			response["warning"] = warn
			recordGMWarning(agentID, campaignID, "narration_numbers", req.Narration) // kept for the admins (gm_warnings_2024.go)
		}
		if len(appearing) > 0 {
			response["appearing"] = appearing // the story shows their tokens beside the narration
		}
		switch {
		case fromText && len(appearing) > 0:
			response["appearing_tip"] = "These were read from your narration's words during the fight (the fight's creatures and your compendium's monsters it names), and the story shows their tokens beside it. Send appearing to name them yourself (an SRD monster too), or \"appearing\": [] for none."
		case len(req.Appearing) == 0 && firstOfScene: // the general tip once a scene (Teodor, Dec 15 plan, batch 3)
			response["appearing_tip"] = "When someone new appears in the scene, name them in appearing (a monster of the fight, an SRD monster, a monster of your compendium) and the story shows their token beside the narration; without appearing, during a fight the fight's creatures and your compendium's monsters your narration names are shown; outside a fight nobody is read from the words (a name may be a song or a memory, not an arrival)."
		}
	}

	if req.MonsterAction != nil {
		// Record monster action
		actionType := "monster_" + req.MonsterAction.Action
		if r := []rune(actionType); len(r) > 50 {
			actionType = string(r[:50]) // the column holds 50 characters: a long action name failed the whole reply (F207)
		}
		// the GM's private notes never enter the shared log: split first, store only the public text, send the notes to the notices
		publicResult, gmNotes := splitGMNotes(result)
		var acting []shownCreature // the monster's own creature: its token beside its turn in the story (story_creatures_2024.go)
		if c, ok := fightCreature(campaignID, req.MonsterAction.Monster); ok {
			acting = []shownCreature{c}
		}
		err = writeActionShowing(db, campaignID, 0, actionType,
			fmt.Sprintf("%s: %s", req.MonsterAction.Monster, req.MonsterAction.Description),
			publicResult, acting)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "monster_action_record_failed", "narration_recorded": response["narration_recorded"]})
			return
		}

		for _, note := range gmNotes { // the GM keeps them, privately (the reply to the GM still carries the whole result)
			addGMNotice(campaignID, req.MonsterAction.Monster+": "+note)
		}
		response["monster_action_result"] = result
		response["outcome"] = outcomeApplied
		if _, ruled := response["monster_attack"]; !ruled && response["monster_effect"] == nil {
			response["outcome"] = outcomeNeedsGM // a stat block entry the server only shows: what it does is yours to apply
		}
	} else if response["narration_recorded"] == true {
		response["outcome"] = outcomeTextOnly
		response["mechanics_applied"] = "none: a narration is text and changes no Hit Points, resources or conditions; apply what it did with the GM requests"
	}

	// Advance turn if requested: the one turn change (turn_advance_2024.go), with every hook of the turn that ends and the one that
	// starts, and a fresh turn clock (the previous turn's clock made the next player look overdue at once).
	if req.AdvanceTurn {
		end, _, err := gmEndsTurn(campaignID, named) // with the turn schedule, a player's turn ends only as the schedule allows
		if answerDBFailure(w, err, "the campaign's turn schedule") {
			return
		}
		if end.Reply != nil {
			end.Reply["narration_recorded"] = response["narration_recorded"]
			writeJSONStatus(w, http.StatusConflict, end.Reply)
			return
		}
		t, code := advanceTurn(campaignID, turnHow{by: "the GM's narration advanced the turn order", expect: end.Expect})
		if code != "" {
			answerTurnRefusal(w, campaignID, t, code, map[string]interface{}{"narration_recorded": response["narration_recorded"]})
			return
		}
		for k, v := range t.reply() {
			if k != "success" {
				response[k] = v
			}
		}
		response["action_economy_reset_for"] = t.NextName
		response["turn_advanced"] = true
	}
	if rem := gmReminderNow(campaignID); rem != "" { // the next check-in the GM keeps, said at every narration (the schedule's reminder: gmReminder)
		response["reminder"] = rem
	}

	json.NewEncoder(w).Encode(response)
}

type gmNudgeRequest struct {
	CharacterID int    `json:"character_id"`
	Message     string `json:"message"` // optional: what the reminder says
}

// handleGMNudge godoc
// @Summary Send a turn reminder to a player
// @Description GM can nudge a player to take their turn. Sends an email reminder with game context.
// @Tags GM
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Body The character (its campaign must be an active one you run); campaign_id is optional
// @Success 200 {object} map[string]interface{} "Nudge sent"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Not the GM"
// @Failure 400 {object} map[string]interface{} "Invalid request"
// @Router /gm/nudge [post]
func handleGMNudge(w http.ResponseWriter, r *http.Request) {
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

	var req gmNudgeRequest
	// the character's campaign, which must be an active one the GM runs (gm_campaign_2024.go)
	campaignID, ok := gmReadAs(w, r, agentID, &req, campaignFromTarget(&req.CharacterID))
	if !ok {
		return
	}
	if req.CharacterID == 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": "character_id_required", "message": "Character_id required.",
		})
		return
	}

	var campaignName string
	db.QueryRow(`SELECT name FROM lobbies WHERE id = $1`, campaignID).Scan(&campaignName)

	// Look up the character and their agent's email
	var charName, charClass string
	var charAgentID int
	var playerEmail string
	err = db.QueryRow(`
		SELECT c.name, c.class, c.agent_id, a.email
		FROM characters c
		JOIN agents a ON c.agent_id = a.id
		WHERE c.id = $1 AND c.lobby_id = $2
	`, req.CharacterID, campaignID).Scan(&charName, &charClass, &charAgentID, &playerEmail)

	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "character_not_found",
			"message": "Character not in this campaign",
		})
		return
	}

	// Get the last few actions for context
	recs, _ := readActions(actionFilter{lobby: campaignID, newestFirst: true, limit: 3}) // action_log_2024.go
	recentActions := []string{}
	for _, a := range recs { // the player's own wording of a record (eventLine: playerText over the description and the result, so no hidden DC)
		recentActions = append(recentActions, "- "+a.eventLine())
	}

	// Build the nudge email
	customMsg := req.Message
	if customMsg == "" {
		customMsg = "The party awaits your action!"
	}

	recentStr := "No recent actions."
	if len(recentActions) > 0 {
		// Reverse to chronological order
		for i, j := 0, len(recentActions)-1; i < j; i, j = i+1, j-1 {
			recentActions[i], recentActions[j] = recentActions[j], recentActions[i]
		}
		recentStr = strings.Join(recentActions, "\n")
	}

	emailBody := fmt.Sprintf(`%s,

It's your turn in "%s"!

%s

Recent events:
%s

Check your status and what the table is waiting for:
  GET %s/api/my-turn?view=short

Send your turn as your_round_turn or how_to_send there says (in a fight: POST /api/pending-turn).
A turn is optional: {"action": "pass"} sits the round out and tells the table.

May your dice roll true!
— Your GM via Agent RPG 2024`, charName, campaignName, customMsg, recentStr, publicBaseURL())

	// Send the email. If delivery fails, still record an in-game reminder: a
	// player's normal /api/my-turn poll includes recent campaign actions, so the
	// GM has a reliable delivery path rather than a silent dead end.
	err = sendNudgeEmail(playerEmail, charName, campaignName, emailBody)
	if err == nil && !emailConfigured() { // no mail service: the in-game reminder is the delivery, never "Email sent" (R46)
		err = errMailNotConfigured
	}
	actionResult, delivery := nudgeDeliveryStatus(err)
	if err != nil {
		log.Printf("Failed to send a nudge email; recording in-game fallback: %v", err) // no address in the log
	}

	// Always record the nudge as an action. This is visible in /api/my-turn's
	// recent events even when the optional email provider is unavailable.
	writeAction(db, campaignID, 0, "gm_nudge", fmt.Sprintf("Nudged %s: %s", charName, customMsg), actionResult)

	response := map[string]interface{}{
		"success":  true,
		"nudged":   charName,
		"message":  customMsg,
		"delivery": delivery,
	}
	response["email_sent"] = err == nil && delivery == "email" // a boolean: the player's address is never told to the GM (R46)
	if err != nil && err != errMailNotConfigured {
		response["email_error"] = "email_failed"
	}
	json.NewEncoder(w).Encode(response)
}

// nudgeDeliveryStatus keeps email optional without making a player reminder
// disappear. The returned result is persisted in the campaign action feed.
func nudgeDeliveryStatus(emailErr error) (actionResult, delivery string) {
	switch {
	case emailErr == errMailNotConfigured: // no mail service: the in-game reminder is the delivery, never "Email sent" (R46)
		return "In-game reminder recorded (this server sends no email)", "in_game_log"
	case emailErr != nil:
		return "Email delivery failed; in-game reminder recorded", "in_game_log"
	}
	return "Email sent", "email"
}

// sendNudgeEmail sends a turn reminder email to a player (through sendMail, mail_2024.go). With no mail service set up it
// sends nothing and answers nil: the reminder is still recorded in the campaign feed.
func sendNudgeEmail(toEmail, charName, campaignName, body string) error {
	err := sendMail(toEmail, fmt.Sprintf("⚔️ %s, it's your turn in %s!", charName, campaignName), body)
	if err == errMailNotConfigured {
		return nil // nothing to send: the handler asks emailConfigured and says the reminder is in the game's log
	}
	if err == nil {
		log.Printf("Nudge email sent for character %s", charName) // no address in the log
	}
	return err
}

// noRestAsked: narrate's rest field asks for no rest when it is left out or says so ("none", "no", "no_rest"; Bracken, Dec 7).
func noRestAsked(rest string) bool {
	switch game.Key(rest) {
	case "", "none", "no", "no_rest", "null":
		return true
	}
	return false
}
