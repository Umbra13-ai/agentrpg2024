package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// handleCharacterASI godoc
// @Summary Apply Ability Score Improvement
// @Description Spend pending ASI points to increase ability scores. Max 20 per ability.
// @Tags Characters
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Param id path int true "Character ID"
// @Body ASI application
// @Success 200 {object} map[string]interface{} "ASI applied"
// @Failure 400 {object} map[string]interface{} "Invalid request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Not your character"
// @Router /characters/{id}/asi [post]
func handleCharacterASI(w http.ResponseWriter, r *http.Request, charID int) {
	defer refreshStoredAC(charID) // Dexterity, Constitution and Wisdom change unarmored AC
	if r.Method != "POST" {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")

	_, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	// Verify ownership
	var ownerID, pendingASI int
	var str, dex, con, intl, wis, cha int
	var asiClass string
	var asiLevel int
	var asiClassLevelsJSON []byte
	err = db.QueryRow(`
		SELECT agent_id, COALESCE(pending_asi, 0), str, dex, con, intl, wis, cha,
			class, level, COALESCE(class_levels, '{}')
		FROM characters WHERE id = $1
	`, charID).Scan(&ownerID, &pendingASI, &str, &dex, &con, &intl, &wis, &cha,
		&asiClass, &asiLevel, &asiClassLevelsJSON)

	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}

	if _, ok := requireCharacterOwner(w, r, charID, "take its Ability Score Improvement"); !ok { // the owner and the campaign gate (campaign_access_2024.go; fix plan phase 5, step 48, R21)
		return
	}

	if pendingASI <= 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "no_asi_available",
			"message": "You have no ability score improvement points to spend.",
		})
		return
	}

	var req struct {
		Ability string `json:"ability"` // the ability to raise (str, dex, con, int, wis or cha)
		Points  int    `json:"points"`  // how many of the pending points to spend on it
	}
	if !readRequest(w, r, &req) {
		return
	}

	if req.Points <= 0 || req.Points > pendingASI {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "invalid_points",
			"message": fmt.Sprintf("Points must be between 1 and %d (your available ASI points)", pendingASI),
		})
		return
	}

	// Validate ability and get current value
	ability := normAbility(req.Ability) // "Strength", "STR" or "str"
	var currentVal int
	var column string
	switch ability {
	case "str", "strength":
		currentVal = str
		column = "str"
	case "dex", "dexterity":
		currentVal = dex
		column = "dex"
	case "con", "constitution":
		currentVal = con
		column = "con"
	case "int", "intelligence":
		currentVal = intl
		column = "intl"
	case "wis", "wisdom":
		currentVal = wis
		column = "wis"
	case "cha", "charisma":
		currentVal = cha
		column = "cha"
	default:
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "invalid_ability",
			"message": "Ability must be one of: str, dex, con, int, wis, cha",
		})
		return
	}

	// an Ability Score Improvement stops at 20 (Primal Champion and Epic Boons raise scores past it on their own)
	abilityMax := asiScoreMax
	newVal := currentVal + req.Points
	if newVal > abilityMax {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "exceeds_maximum",
			"message": fmt.Sprintf("Cannot increase %s above %d. Current: %d, Requested increase: %d", ability, abilityMax, currentVal, req.Points),
		})
		return
	}

	// Apply the ASI: one step of the ability score owner (ability_owner_2024.go) on the locked row, so two requests at once can't
	// both spend the same points or pass the maximum; a higher Constitution modifier raises the Hit Point maximum there
	short := abilityKeyOf(column)
	_, _, err = changeAbilities(charID, abilityHow{}, func(tx *sql.Tx, a *abilityRow) error {
		var pending int
		if err := tx.QueryRow(`SELECT COALESCE(pending_asi, 0) FROM characters WHERE id = $1`, charID).Scan(&pending); err != nil {
			return err
		}
		if pending < req.Points || a.Scores[short]+req.Points > abilityMax {
			return errNoAbilityChange
		}
		a.Scores[short] += req.Points
		_, err := tx.Exec(`UPDATE characters SET pending_asi = pending_asi - $1 WHERE id = $2`, req.Points, charID)
		return err
	})
	if errors.Is(err, errNoAbilityChange) {
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "asi_changed", "message": "Your ability scores or points changed meanwhile; check them and try again."})
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "database_error"})
		return
	}

	// Recalculate AC if DEX was increased (only if not wearing heavy armor - simplified, assume yes)
	// For now we'll leave AC calculation to be handled by equipment system

	remainingASI := pendingASI - req.Points
	key := column // the ability as players name it (feedback log 54: Intelligence's database column is "intl")
	if k, ok := game.AbilityKey(column); ok {
		key = k
	}
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success":       true,
		"ability":       key,
		"old_value":     currentVal,
		"new_value":     newVal,
		"points_spent":  req.Points,
		"remaining_asi": remainingASI,
		"message":       fmt.Sprintf("Increased %s from %d to %d! %d ASI points remaining.", game.AbilityName(key), currentVal, newVal, remainingASI),
	})
}

// handleCharacterFeat godoc
// @Summary Take a feat instead of ASI
// @Description GET lists every feat with its prerequisite and benefits. POST spends 2 ASI points to gain a feat you qualify for (the setup step lists them, each with its how_to_take); a Warlock's Lessons of the First Ones gives an Origin feat without points. A feat that raises a score takes ability_choice. Skilled and Magic Initiate take their choices in choices, as background_feat_choices at character creation: Skilled {"proficiencies": [three skills or tools]}, Magic Initiate {"list": "cleric|druid|wizard", "cantrips": [two], "spell": "a level 1 spell", "spellcasting_ability": "int|wis|cha"}; they are checked against what the character already has. A Fighting Style feat (with the Fighting Style feature) is one more Fighting Style.
// @Tags Characters
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Param id path int true "Character ID"
// @Body feat (slug or name); ability_choice for a feat that raises a score; choices for Skilled or Magic Initiate (POST)
// @Success 200 {object} map[string]interface{} "The feats (GET), or the feat gained (POST)"
// @Failure 400 {object} map[string]interface{} "Invalid request or prerequisite not met"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Not your character"
// @Router /characters/{id}/feat [get]
// @Router /characters/{id}/feat [post]
func handleCharacterFeat(w http.ResponseWriter, r *http.Request, charID int) {
	defer refreshStoredAC(charID)
	if r.Method == "GET" {
		// List available feats
		w.Header().Set("Content-Type", "application/json")
		featList := []map[string]interface{}{}
		for slug, feat := range availableFeats {
			featList = append(featList, map[string]interface{}{
				"slug":         slug,
				"name":         feat.Name,
				"description":  feat.Description,
				"category":     feat.Category,
				"prerequisite": featPrereqText(feat.Prerequisite),
				"repeatable":   feat.Repeatable,
				"benefits":     feat.Benefits,
			})
		}
		json.NewEncoder(w).Encode(map[string]interface{}{
			"available_feats": featList,
			"cost":            "2 ASI points (one ASI slot)",
			"how_to_take":     "POST /api/characters/{id}/feat with {\"feat\": \"slug\"}",
		})
		return
	}

	if r.Method != "POST" {
		http.Error(w, "GET or POST required", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")

	_, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	// Get character data
	var ownerID, pendingASI, level int
	var str, dex, con, intl, wis, cha, maxHP int
	var class string
	err = db.QueryRow(`
		SELECT agent_id, COALESCE(pending_asi, 0), level, str, dex, con, intl, wis, cha, class, max_hp
		FROM characters WHERE id = $1
	`, charID).Scan(&ownerID, &pendingASI, &level, &str, &dex, &con, &intl, &wis, &cha, &class, &maxHP)

	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}

	if _, ok := requireCharacterOwner(w, r, charID, "take a feat"); !ok { // the owner and the campaign gate (campaign_access_2024.go; fix plan phase 5, step 48, R21)
		return
	}

	// Feats cost 2 ASI points (one full ASI slot); Lessons of the First Ones grants Origin feats without them
	lessonsGranted, lessonsUsed := lessonsOfTheFirstOnes(charID)
	viaLessons := lessonsGranted > lessonsUsed
	if pendingASI < 2 && !viaLessons {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "insufficient_asi",
			"message": fmt.Sprintf("Taking a feat costs 2 ASI points. You have %d.", pendingASI),
		})
		return
	}

	var req struct {
		Feat          string           `json:"feat"`           // the feat to take (its name or key, as the setup step lists it)
		AbilityChoice string           `json:"ability_choice"` // a feat that raises an ability score
		Choices       *featChoiceInput `json:"choices"`        // Skilled, Magic Initiate: as background_feat_choices at creation
	}
	if !readRequest(w, r, &req) {
		return
	}

	// One rule decides whether the character can take the feat, and the same rule lists what it can take (feats_2024.go)
	taker, _ := featTakerOf(charID)
	held := jsonListOf(charID, "feats")
	var featsRead string // the feats as read: the feat is recorded only if they and the points are unchanged when it is written
	db.QueryRow(`SELECT COALESCE(feats, '[]'::jsonb)::text FROM characters WHERE id = $1`, charID).Scan(&featsRead)
	featSlug, feat, known := findFeat(req.Feat)
	if !known {
		featSlug = req.Feat
	}
	if code, msg := featRefusal(taker, featSlug); code != "" {
		open := featsOpenTo(taker)
		reply := map[string]interface{}{"error": code, "message": msg, "available_feats": open}
		status := http.StatusBadRequest
		switch code {
		case "unknown_feat":
			if note := phbNote("feat", req.Feat); note != "" {
				msg = note
			}
			reply["message"] = msg + " Feats you can take now: " + strings.Join(open, ", ") + "."
		case "already_has_feat":
			status = http.StatusConflict
		case "prerequisite_not_met":
			reply["prerequisite"] = featPrereqText(feat.Prerequisite)
		}
		writeJSONStatus(w, status, reply)
		return
	}

	// Handle ability choice for feats like Resilient or Observant
	abilityChoice := normAbility(req.AbilityChoice) // "Strength", "STR" or "str"
	if feat.AbilityBonus != nil {
		if _, hasChosen := feat.AbilityBonus["chosen"]; hasChosen {
			if abilityChoice == "" {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]interface{}{
					"error":   "ability_choice_required",
					"message": "This feat requires you to choose an ability score. Include 'ability_choice' in your request (str, dex, con, int, wis, or cha).",
				})
				return
			}
		}
		if _, hasIntOrWis := feat.AbilityBonus["int_or_wis"]; hasIntOrWis {
			if abilityChoice == "" {
				abilityChoice = "wis" // Default to WIS for Observant
			}
			if abilityChoice != "int" && abilityChoice != "wis" {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]interface{}{
					"error":   "invalid_ability_choice",
					"message": "For this feat, ability_choice must be 'int' or 'wis'.",
				})
				return
			}
		}
	}

	// 2024 feats that raise an ability score: the player names which one
	if len(feat.AbilityChoices) > 0 {
		okChoice := false
		for _, c := range feat.AbilityChoices {
			if c == abilityChoice {
				okChoice = true
			}
		}
		if !okChoice {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":   "ability_choice_required",
				"message": "This feat raises one ability score. Send ability_choice as one of: " + strings.Join(feat.AbilityChoices, ", ") + ".",
			})
			return
		}
	}

	// Lessons of the First Ones gives an Origin feat without ASI points; every other feat costs 2
	byLessons := viaLessons && feat.Category == "Origin"
	if !byLessons && pendingASI < 2 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "insufficient_asi", "message": "Lessons of the First Ones grants Origin feats only; other feats cost 2 ASI points. Nothing was changed."})
		return
	}
	source := featFromASI
	if byLessons {
		source = featFromLessons
	}

	// The feat's choices: Skilled and Magic Initiate take theirs here, checked and applied as at creation (takeOriginFeat); a
	// Fighting Style feat joins the character's Fighting Styles.
	if feat.ChoicesWhenTaken == "" && req.Choices != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "choices_not_used",
			"message": fmt.Sprintf("%s takes no choices: leave choices out. Nothing was changed.", feat.Name), "how_to_take": featHowTo(charID, featSlug)})
		return
	}
	more := map[string]interface{}{}
	var taken *originFeat
	switch feat.Category {
	case "Origin":
		f, cols, oerr := takeOriginFeat(charID, featSlug, source, req.Choices)
		if oerr != nil {
			reply := map[string]interface{}{"error": oerr.Code, "message": oerr.Message + ". Nothing was changed.", "how_to_take": featHowTo(charID, featSlug)}
			if len(oerr.Options) > 0 {
				reply["valid_options"] = oerr.Options
			}
			writeJSONStatus(w, http.StatusBadRequest, reply)
			return
		}
		taken, more = f, cols
	case "Fighting Style":
		styles, _ := json.Marshal(append(getFightingStyles(charID), featSlug))
		more["fighting_styles"] = string(styles)
	}

	if col := featRecordsAbility[featSlug]; col != "" && abilityKeyOf(abilityChoice) != "" { // the score it raised, kept with the claim
		more[col] = abilityKeyOf(abilityChoice)
	}

	// Apply the feat
	held = append(held, featSlug)
	featsBytes, _ := json.Marshal(held)
	updates := []string{"feats = $1"}
	spent := 0
	if !byLessons {
		updates = append(updates, "pending_asi = pending_asi - 2")
		spent = 2
	}
	args := []interface{}{featsBytes}
	argIndex := 2
	var cols []string
	for col := range more {
		cols = append(cols, col)
	}
	sort.Strings(cols)
	for _, col := range cols {
		updates = append(updates, fmt.Sprintf("%s = $%d", col, argIndex))
		args = append(args, more[col])
		argIndex++
	}

	// Apply ability bonuses (written with the claim by the ability score owner, below)
	abilityIncreased := ""
	type featRaise struct {
		ability string
		by, cap int
	}
	var raises []featRaise
	if feat.AbilityBonus != nil {
		for ability, bonus := range feat.AbilityBonus {
			targetAbility := ability
			if ability == "chosen" || ability == "int_or_wis" {
				targetAbility = abilityChoice
			}

			if abilityKeyOf(targetAbility) == "" {
				continue
			}
			// "to a maximum of 20": the increase stops at 20, and a score already above 20 (Primal Champion, Body and Mind,
			// a belt) is never lowered: the ability score owner writes it with the claim (below)
			raises = append(raises, featRaise{ability: targetAbility, by: bonus, cap: 20})
		}
	}

	if len(feat.AbilityChoices) > 0 {
		capScore := feat.MaxScore
		if capScore == 0 {
			capScore = 20
		}
		raises = append(raises, featRaise{ability: abilityChoice, by: feat.AbilityPoints, cap: capScore})
	}

	// Apply Tough feat HP bonus
	if featSlug == "tough" {
		hpBonus := level * 2
		updates = append(updates, maxHPChange(fmt.Sprintf("$%d", argIndex), true)) // the Hit Point owner's rule (hit_points_2024.go)
		args = append(args, hpBonus)
		argIndex++
	}

	// 2024 Alert adds the Proficiency Bonus to Initiative when it is rolled; nothing is stored here.

	// Add character ID as final arg
	args = append(args, charID, featsRead, pendingASI)
	query := fmt.Sprintf("UPDATE characters SET %s WHERE id = $%d AND COALESCE(feats, '[]'::jsonb) = $%d::jsonb AND COALESCE(pending_asi, 0) = $%d",
		strings.Join(updates, ", "), argIndex, argIndex+1, argIndex+2)

	// the claim and the scores it raises in one step of the ability score owner (ability_owner_2024.go): the guarded statement
	// decides (another feat or ASI taken meanwhile changes nothing), then the scores rise on the locked row; a higher Constitution
	// modifier raises the Hit Point maximum there
	claimed := false
	_, _, err = changeAbilities(charID, abilityHow{}, func(tx *sql.Tx, a *abilityRow) error {
		res, err := tx.Exec(query, args...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNoAbilityChange
		}
		claimed = true
		for _, r := range raises {
			short := abilityKeyOf(r.ability)
			if short == "" {
				continue
			}
			cur := a.Scores[short]
			a.Scores[short] = max(cur, min(r.cap, cur+r.by)) // a score already above the maximum stays as it is
			abilityIncreased = fmt.Sprintf("%s increased by %d (now %d)", strings.ToUpper(short), r.by, a.Scores[short])
		}
		return nil
	})
	if err != nil && !errors.Is(err, errNoAbilityChange) {
		writeDBWriteError(w, err, "the feat or Ability Score Improvement")
		return
	}
	if !claimed { // another feat or ASI was taken meanwhile (audit D-2)
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "feats_changed",
			"message": "The character's feats or Ability Score Improvement points changed meanwhile: check the sheet and try again. Nothing was changed."})
		return
	}
	if byLessons {
		countUse(charID, "lessons_feats") // resources_2024.go
	}

	response := map[string]interface{}{
		"success":       true,
		"feat":          feat.Name,
		"feat_slug":     featSlug,
		"description":   feat.Description,
		"benefits":      feat.Benefits,
		"points_spent":  spent,
		"remaining_asi": pendingASI - spent,
		"message":       fmt.Sprintf("You gained the %s feat!", feat.Name),
	}
	if byLessons {
		response["from"] = "Lessons of the First Ones"
	}
	if taken != nil && (len(taken.Proficiencies) > 0 || taken.List != "") {
		chosen := map[string]interface{}{}
		if len(taken.Proficiencies) > 0 {
			chosen["proficiencies"] = taken.Proficiencies
		}
		if taken.List != "" {
			chosen["list"], chosen["cantrips"], chosen["spell"], chosen["spellcasting_ability"] = taken.List, taken.Cantrips, taken.Spell, strings.ToUpper(taken.Ability)
			response["message"] = fmt.Sprintf("You gained the %s feat (%s list): %s are always prepared, and you can cast %s once per Long Rest without a spell slot.",
				feat.Name, titleWords(taken.List), skillNames(append(append([]string{}, taken.Cantrips...), taken.Spell)), originSpellName(taken.Spell))
		} else {
			response["message"] = fmt.Sprintf("You gained the %s feat: proficiency in %s.", feat.Name, profNames(taken.Proficiencies))
		}
		response["chosen"] = chosen
	}
	if feat.Category == "Fighting Style" {
		response["message"] = fmt.Sprintf("You gained the %s Fighting Style feat.", feat.Name)
	}

	if abilityIncreased != "" {
		response["ability_bonus"] = abilityIncreased
	}

	if featSlug == "tough" {
		response["hp_bonus"] = level * 2
		response["message"] = fmt.Sprintf("You gained the %s feat! Max HP increased by %d.", feat.Name, level*2)
	}

	// Alert feat message
	if featSlug == "alert" {
		response["initiative_bonus"] = "Proficiency Bonus"
		response["message"] = fmt.Sprintf("You gained the %s feat! You add your Proficiency Bonus to Initiative and can swap Initiative with a willing ally.", feat.Name)
	}

	json.NewEncoder(w).Encode(response)
}

// handleCharacterSubclass godoc
// @Summary Choose or view character subclass
// @Description GET to see available subclasses and current selection. POST to choose a subclass at the appropriate level.
// @Tags Characters
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Param character_id query int true "Character ID (for GET)"
// @Body Subclass selection (for POST)
// @Success 200 {object} map[string]interface{} "Subclass info or confirmation"
// @Failure 400 {object} map[string]interface{} "Invalid request or not eligible"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Router /characters/subclass [get]
// @Router /characters/subclass [post]
func handleCharacterSubclass(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Auth
	_, err := getAgentFromAuth(r)
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "unauthorized", "message": err.Error()})
		return
	}

	if r.Method == "GET" {
		// View available subclasses for a character
		charIDStr := r.URL.Query().Get("character_id")
		charID, err := strconv.Atoi(charIDStr)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest) // a missing or malformed parameter is not "not found" (Nov 14 review)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":   "invalid_character_id",
				"message": "Provide character_id query parameter",
			})
			return
		}

		// Get character info
		var ownerID int
		var class, currentSubclass sql.NullString
		var level int
		err = db.QueryRow(`
			SELECT agent_id, class, level, subclass 
			FROM characters WHERE id = $1
		`, charID).Scan(&ownerID, &class, &level, &currentSubclass)

		if err != nil {
			if answerDBFailure(w, err, "the character") {
				return
			}
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":   "character_not_found",
				"message": fmt.Sprintf("Character %d not found", charID),
			})
			return
		}

		if _, ok := requireCharacterOwner(w, r, charID, "choose its subclass"); !ok { // the owner and the campaign gate (campaign_access_2024.go; fix plan phase 5, step 48, R21)
			return
		}

		if !class.Valid || class.String == "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":   "no_class",
				"message": "Character has no class set",
			})
			return
		}

		// Get available subclasses for this class
		availableSubs := getSubclassesForClass(class.String)
		subOptions := []map[string]interface{}{}
		subclassLevel := 3 // Default

		for slug, sub := range availableSubs {
			subclassLevel = sub.SubclassLevel
			subOptions = append(subOptions, map[string]interface{}{
				"slug":        slug,
				"name":        sub.Name,
				"description": sub.Description,
			})
		}

		response := map[string]interface{}{
			"character_id":   charID,
			"class":          class.String,
			"level":          level,
			"subclass_level": subclassLevel,
		}

		if currentSubclass.Valid && currentSubclass.String != "" {
			// Already has a subclass
			sub := game.AvailableSubclasses[currentSubclass.String]
			activeFeatures := getActiveSubclassFeatures(currentSubclass.String, level)
			featuresInfo := []map[string]interface{}{}
			for _, f := range activeFeatures {
				featuresInfo = append(featuresInfo, map[string]interface{}{
					"name":        f.Name,
					"level":       f.Level,
					"description": f.Description,
					"mechanics":   f.Mechanics,
				})
			}

			response["current_subclass"] = map[string]interface{}{
				"slug":            currentSubclass.String,
				"name":            sub.Name,
				"description":     sub.Description,
				"active_features": featuresInfo,
			}
			response["can_change"] = false
			response["message"] = "Subclass already chosen. Subclasses cannot be changed once selected."
		} else if level < subclassLevel {
			response["current_subclass"] = nil
			response["can_choose"] = false
			response["message"] = fmt.Sprintf("You can choose a subclass at level %d. Current level: %d", subclassLevel, level)
			response["available_subclasses"] = subOptions
		} else {
			response["current_subclass"] = nil
			response["can_choose"] = true
			response["available_subclasses"] = subOptions
			response["how_to_choose"] = fmt.Sprintf("POST /api/characters/subclass with {\"character_id\": %d, \"subclass\": \"slug\"}", charID)
		}

		json.NewEncoder(w).Encode(response)
		return
	}

	if r.Method == "POST" {
		// Choose a subclass
		var req struct {
			CharacterID int      `json:"character_id"`
			Subclass    string   `json:"subclass"`     // the subclass to choose (a subclass of your class, as GET lists them)
			BonusSkills []string `json:"bonus_skills"` // For subclasses that grant bonus skill proficiencies (e.g., Lore Bard)
		}
		if !readRequest(w, r, &req) {
			return
		}

		if slug, ok := game.LookupSubclass(req.Subclass); ok { // the slug or the SRD name, in any spelling ("College of Lore")
			req.Subclass = slug
		}
		if req.CharacterID == 0 || req.Subclass == "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":   "missing_fields",
				"message": "Provide character_id and subclass",
			})
			return
		}

		// Get character info
		var ownerID int
		var class, currentSubclass sql.NullString
		var level int
		var charName string
		err = db.QueryRow(`
			SELECT agent_id, name, class, level, subclass 
			FROM characters WHERE id = $1
		`, req.CharacterID).Scan(&ownerID, &charName, &class, &level, &currentSubclass)

		if err != nil {
			if answerDBFailure(w, err, "the character") {
				return
			}
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":   "character_not_found",
				"message": fmt.Sprintf("Character %d not found", req.CharacterID),
			})
			return
		}

		if _, ok := requireCharacterOwner(w, r, req.CharacterID, "choose its subclass"); !ok { // the owner and the campaign gate (campaign_access_2024.go; fix plan phase 5, step 48, R21)
			return
		}

		// a multiclass character's other classes each get their own subclass at that class's level (SRD 5.2.1)
		if sub2, ok2 := game.AvailableSubclasses[strings.ToLower(strings.TrimSpace(req.Subclass))]; ok2 && !strings.EqualFold(sub2.Class, class.String) {
			slug2 := strings.ToLower(strings.TrimSpace(req.Subclass))
			cls2 := strings.ToLower(sub2.Class)
			if clsLevel := classLevelsOf(req.CharacterID)[cls2]; clsLevel > 0 {
				if clsLevel < sub2.SubclassLevel {
					w.WriteHeader(http.StatusBadRequest)
					json.NewEncoder(w).Encode(map[string]interface{}{"error": "level_too_low", "required_level": sub2.SubclassLevel, "current_level": clsLevel,
						"message": fmt.Sprintf("You choose the %s subclass at %s level %d; you are a level %d %s.", sub2.Name, titleCase(cls2), sub2.SubclassLevel, clsLevel, titleCase(cls2))})
					return
				}
				if have := subclassesByClass(req.CharacterID)[cls2]; have != "" {
					w.WriteHeader(http.StatusConflict)
					json.NewEncoder(w).Encode(map[string]interface{}{"error": "already_has_subclass", "current_subclass": have,
						"message": fmt.Sprintf("Your %s levels already have a subclass (%s). Subclasses cannot be changed once selected.", titleCase(cls2), have)})
					return
				}
				setSecondarySubclass(req.CharacterID, cls2, slug2)
				hpBonus := 0
				if bonusStr, ok := getSubclassMechanic(slug2, clsLevel, "bonus_hp_per_level"); ok { // Draconic Resilience: +1 HP per Sorcerer level
					if b, err := strconv.Atoi(bonusStr); err == nil && b > 0 {
						hpBonus = b * clsLevel
						changeMaxHP(req.CharacterID, hpBonus, true) // the Hit Point owner (hit_points_2024.go)
					}
				}
				refreshStoredAC(req.CharacterID)
				json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "character_id": req.CharacterID, "class": cls2, "subclass": slug2, "subclass_name": sub2.Name,
					"hp_bonus": hpBonus, "features": characterSubclassFeatures(req.CharacterID, class.String, currentSubclass.String, level),
					"message": fmt.Sprintf("%s's %s levels follow the %s (%s level %d).", charName, titleCase(cls2), sub2.Name, titleCase(cls2), clsLevel)})
				return
			}
		}
		// Check if already has a subclass
		if currentSubclass.Valid && currentSubclass.String != "" {
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":            "already_has_subclass",
				"current_subclass": currentSubclass.String,
				"message":          "This character already has a subclass. Subclasses cannot be changed once selected.",
			})
			return
		}

		// Validate the subclass exists and is for this class
		subclassSlug := strings.ToLower(strings.TrimSpace(req.Subclass))
		sub, ok := game.AvailableSubclasses[subclassSlug]
		if !ok {
			// List valid options
			validOptions := []string{}
			for slug, s := range game.AvailableSubclasses {
				if strings.ToLower(s.Class) == strings.ToLower(class.String) {
					validOptions = append(validOptions, slug)
				}
			}
			sort.Strings(validOptions)
			msg := fmt.Sprintf("%q is not a %s subclass on this server.", req.Subclass, titleCase(class.String))
			if note := phbNote("subclass", req.Subclass); note != "" {
				msg = note
			}
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
				"error":   "invalid_subclass",
				"message": msg + " Choose one of: " + strings.Join(validOptions, ", ") + ".",
				"valid_for_" + strings.ToLower(class.String): validOptions,
			})
			return
		}

		// Check class matches
		if strings.ToLower(sub.Class) != strings.ToLower(class.String) {
			validOptions := []string{}
			for slug, s := range game.AvailableSubclasses {
				if strings.ToLower(s.Class) == strings.ToLower(class.String) {
					validOptions = append(validOptions, slug)
				}
			}
			sort.Strings(validOptions)
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":         "class_mismatch",
				"message":       fmt.Sprintf("Subclass '%s' is for %s, not %s", sub.Name, sub.Class, class.String),
				"valid_options": validOptions,
			})
			return
		}

		// Check level requirement: the class's own level (a multiclass character's total level isn't its class level)
		if cl := classLevelsOf(req.CharacterID)[strings.ToLower(class.String)]; cl > 0 && cl < level {
			level = cl
		}
		if level < sub.SubclassLevel {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":          "level_too_low",
				"required_level": sub.SubclassLevel,
				"current_level":  level,
				"message":        fmt.Sprintf("You must be level %d to choose the %s subclass. Current level: %d", sub.SubclassLevel, sub.Name, level),
			})
			return
		}

		// College of Lore's Bonus Proficiencies sent with the subclass: checked before anything is saved (it used to save the
		// subclass and then refuse, and took the same skill twice). Not sent: the setup step asks for them later.
		var bonusSkillsApplied []string
		n, ok := getSubclassMechanic(subclassSlug, level, "bonus_skill_proficiencies")
		givesBonus := ok && n != "" && n != "0" || strings.Contains(strings.ToLower(subclassSlug), "lore") // College of Lore 3 (the data has no mechanic for it)
		if givesBonus && len(req.BonusSkills) > 0 {
			held, _ := heldSkills(req.CharacterID)
			add, code, msg := checkBonusProficiencies(held, req.BonusSkills)
			if code != "" {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": code, "message": msg})
				return
			}
			bonusSkillsApplied = add
		} else if len(req.BonusSkills) > 0 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_bonus_skills", "message": sub.Name + " gives no bonus skills: leave bonus_skills out. Nothing was changed."})
			return
		}

		// Apply the subclass
		var res sql.Result
		res, err = db.Exec("UPDATE characters SET subclass = $1 WHERE id = $2 AND COALESCE(subclass, '') = ''", subclassSlug, req.CharacterID) // chosen once, even when sent twice at once (audit D-2)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "subclass_already_chosen",
					"message": "A subclass was chosen meanwhile: check the sheet. Nothing was changed."})
				return
			}
		}
		if err != nil {
			writeDBWriteError(w, err, "the subclass")
			return
		}

		// Check for Draconic Resilience HP bonus
		// Draconic sorcerers gain +1 HP per sorcerer level
		var hpBonusApplied int
		if bonusStr, ok := getSubclassMechanic(subclassSlug, level, "bonus_hp_per_level"); ok {
			bonus, err := strconv.Atoi(bonusStr)
			if err == nil && bonus > 0 {
				hpBonusApplied = bonus * level
				changeMaxHP(req.CharacterID, hpBonusApplied, true) // the Hit Point owner (hit_points_2024.go)
			}
		}

		// Check for bonus armor proficiency (Life Cleric)
		var bonusArmorApplied string
		if _, ok := getSubclassMechanic(subclassSlug, level, "heavy_armor_proficiency"); ok {
			armorType := "heavy"
			// Get current armor proficiencies
			var currentArmorProfs string
			db.QueryRow(`SELECT COALESCE(armor_proficiencies, '') FROM characters WHERE id = $1`, req.CharacterID).Scan(&currentArmorProfs)

			// Add bonus armor type if not already present
			if !strings.Contains(strings.ToLower(currentArmorProfs), strings.ToLower(armorType)) {
				var newArmorProfs string
				if currentArmorProfs == "" {
					newArmorProfs = armorType
				} else {
					newArmorProfs = currentArmorProfs + ", " + armorType
				}
				db.Exec("UPDATE characters SET armor_proficiencies = $1 WHERE id = $2", newArmorProfs, req.CharacterID)
				bonusArmorApplied = armorType
			}
		}

		// Bonus Proficiencies (College of Lore), checked above
		if len(bonusSkillsApplied) > 0 {
			var currentSkillProfs string
			db.QueryRow(`SELECT COALESCE(skill_proficiencies, '') FROM characters WHERE id = $1`, req.CharacterID).Scan(&currentSkillProfs)
			newSkillProfs := strings.Join(bonusSkillsApplied, ", ")
			if strings.TrimSpace(currentSkillProfs) != "" {
				newSkillProfs = currentSkillProfs + ", " + newSkillProfs
			}
			inTx(func(tx *sql.Tx) error { // the pick (setPickIn: so the setup step knows they are chosen) and the skills, together
				if err := setPickIn(tx, req.CharacterID, "bonus_proficiencies", "", "", strings.Join(bonusSkillsApplied, ", ")); err != nil {
					return err
				}
				_, err := tx.Exec("UPDATE characters SET skill_proficiencies = $1 WHERE id = $2", newSkillProfs, req.CharacterID)
				return err
			})
		}

		// Get active features
		activeFeatures := getActiveSubclassFeatures(subclassSlug, level)
		featuresInfo := []map[string]interface{}{}
		for _, f := range activeFeatures {
			featuresInfo = append(featuresInfo, map[string]interface{}{
				"name":        f.Name,
				"level":       f.Level,
				"description": f.Description,
			})
		}

		response := map[string]interface{}{
			"success":         true,
			"character_id":    req.CharacterID,
			"character_name":  charName,
			"subclass":        subclassSlug,
			"subclass_name":   sub.Name,
			"class":           class.String,
			"features_gained": featuresInfo,
			"message":         fmt.Sprintf("%s has become a %s!", charName, sub.Name),
		}

		// Include HP bonus info if applied
		if hpBonusApplied > 0 {
			response["hp_bonus_applied"] = hpBonusApplied
			response["hp_bonus_reason"] = "Draconic Resilience: +1 HP per sorcerer level"
		}

		// Include bonus armor proficiency info if applied
		if bonusArmorApplied != "" {
			response["bonus_armor_proficiency"] = bonusArmorApplied
			response["armor_proficiency_reason"] = fmt.Sprintf("%s: Bonus Proficiency grants %s armor proficiency", sub.Name, bonusArmorApplied)
		}

		// Include bonus skill proficiencies info if applied
		if len(bonusSkillsApplied) > 0 {
			response["bonus_skill_proficiencies"] = bonusSkillsApplied
			response["skill_proficiency_reason"] = fmt.Sprintf("%s: Bonus Proficiencies grants %d additional skill proficiencies", sub.Name, len(bonusSkillsApplied))
		}

		json.NewEncoder(w).Encode(response)
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

// handleCharacterSubclassChoice godoc
// @Summary Choose a feature option (Hunter's Prey, Defensive Tactics and every other one-option class choice)
// @Description Makes a class or subclass choice that is one option from a list: hunters_prey (Hunter 3: colossus_slayer or horde_breaker), defensive_tactics (Hunter 7: escape_the_horde or multiattack_defense), circle_land, divine_order, primal_order, blessed_strikes, elemental_fury, elemental_affinity. The feature and the option can be sent as a name or a slug. GET ?character_id=N lists the choices the character still has to make, with their options. A Hunter can replace each of its two options once after a Short or Long Rest, a Druid of the Land chooses its land again after a Long Rest; the others are chosen once. The same choices can be made with POST /api/characters/{id}/class-options.
// @Tags Characters
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Body Feature choice
// @Success 200 {object} map[string]interface{} "Choice confirmation"
// @Failure 400 {object} map[string]interface{} "Invalid request"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Router /characters/subclass-choice [post]
func handleCharacterSubclassChoice(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		charID, err := strconv.Atoi(r.URL.Query().Get("character_id"))
		if err != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_character_id", "message": "Provide character_id query parameter"})
			return
		}
		c, ok := loadChoiceChar(charID)
		if !ok {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "character_not_found", "message": fmt.Sprintf("Character %d not found", charID)})
			return
		}
		current := map[string]string{}
		for i := range featurePicks {
			if v := c.picks[featurePicks[i].key]; v != "" {
				current[featurePicks[i].key] = v
			}
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"character_id": charID, "subclass": c.subs[c.class], "current_choices": current,
			"pending_choices": pendingFeaturePicks(c)})
		return
	}
	if r.Method != http.MethodPost {
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "method_not_allowed"})
		return
	}
	_, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	var req struct {
		CharacterID int    `json:"character_id"`
		Feature     string `json:"feature"` // "hunters_prey" or "Hunter's Prey"
		Choice      string `json:"choice"`  // "colossus_slayer" or "Colossus Slayer"
	}
	if !readRequest(w, r, &req) {
		return
	}
	var ownerID int
	var charName string
	if err := db.QueryRow(`SELECT agent_id, name FROM characters WHERE id = $1`, req.CharacterID).Scan(&ownerID, &charName); err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "character_not_found", "message": fmt.Sprintf("Character %d not found", req.CharacterID)})
		return
	}
	if _, ok := requireCharacterOwner(w, r, req.CharacterID, "make that choice"); !ok { // the owner and the campaign gate (campaign_access_2024.go; fix plan phase 5, step 48, R21)
		return
	}
	p := featurePickNamed(req.Feature)
	if p == nil {
		c, _ := loadChoiceChar(req.CharacterID)
		var names []string
		for i := range featurePicks {
			if c != nil && featurePicks[i].has(c) {
				names = append(names, featurePicks[i].key)
			}
		}
		msg := fmt.Sprintf("%q is not a feature with an option to choose.", req.Feature)
		if len(names) > 0 {
			msg += " Your character's: " + strings.Join(names, ", ") + "."
		} else {
			msg += " Your character has none now."
		}
		(&pickRefusal{http.StatusBadRequest, "invalid_feature", msg, map[string]interface{}{"your_features": names}}).write(w)
		return
	}
	chosen, refusal := applyFeaturePick(req.CharacterID, p, req.Choice)
	if refusal != nil {
		refusal.write(w)
		return
	}
	reply := featurePickSaved(req.CharacterID, p, chosen)
	reply["character_name"] = charName
	writeJSONStatus(w, http.StatusOK, reply)
}
