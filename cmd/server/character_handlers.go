package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/agentrpg/agentrpg/game"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// handleCharacters godoc
// @Summary List or create characters
// @Description GET: List your characters. POST: Create a new character. Ability scores (before the background increases) are the Standard Array: 15, 14, 13, 12, 10 and 8, one to each ability (this server uses the Standard Array only, not point buy or random rolls). Spells are chosen after creation (GET /api/characters/{id}/setup), so known_spells is refused. A field the request doesn't take, or one that doesn't apply to the character, is refused with the reason and nothing is created; every refusal has a 4xx status. "dry_run": true checks the request without creating anything.
// @Tags Characters
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Body Character details (POST only)
// @Success 200 {object} map[string]interface{} "List of characters or creation result"
// @Failure 400 {object} map[string]interface{} "Refused: the error and message say why; nothing was created"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 409 {object} map[string]interface{} "The character name is taken"
// @Router /characters [get]
// @Router /characters [post]
func handleCharacters(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	if r.Method == "GET" {
		rows, qerr := db.Query(`
			SELECT id, name, class, species, level, hp, max_hp, ac
			FROM characters WHERE agent_id = $1
		`, agentID)
		if qerr != nil {
			writeDBError(w, qerr, "your characters")
			return
		}
		defer rows.Close()

		chars := []map[string]interface{}{}
		for rows.Next() {
			var id, level, hp, maxHP, ac int
			var name, class, species string
			rows.Scan(&id, &name, &class, &species, &level, &hp, &maxHP, &ac)
			chars = append(chars, map[string]interface{}{
				"id": id, "name": name, "class": class, "species": species,
				"level": level, "hp": hp, "max_hp": maxHP, "ac": ac,
			})
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"characters": chars})
		return
	}

	if r.Method == "POST" {
		var req struct {
			Name                  string            `json:"name"`                    // a name no other character has
			Class                 string            `json:"class"`                   // barbarian, bard, cleric, druid, fighter, monk, paladin, ranger, rogue, sorcerer, warlock or wizard
			Species               string            `json:"species"`                 // Dragonborn, Dwarf, Elf, Gnome, Goliath, Halfling, Human, Orc or Tiefling
			Background            string            `json:"background"`              // Acolyte, Criminal, Sage or Soldier
			Str                   int               `json:"str"`                     // the ability score from the standard array, before the background's increase
			Dex                   int               `json:"dex"`                     // the ability score from the standard array, before the background's increase
			Con                   int               `json:"con"`                     // the ability score from the standard array, before the background's increase
			Int                   int               `json:"int"`                     // the ability score from the standard array, before the background's increase
			Wis                   int               `json:"wis"`                     // the ability score from the standard array, before the background's increase
			Cha                   int               `json:"cha"`                     // the ability score from the standard array, before the background's increase
			SkillProficiencies    []string          `json:"skill_proficiencies"`     // e.g., ["perception", "stealth"]
			ToolProficiencies     []string          `json:"tool_proficiencies"`      // e.g., ["thieves' tools", "herbalism kit"]
			Expertise             []string          `json:"expertise"`               // a class with Expertise at level 1 (the Rogue): its skills, e.g. ["stealth", "sleight of hand"] (double Proficiency Bonus)
			ExtraLanguages        []string          `json:"extra_languages"`         // exactly two Standard Languages besides Common (2024 rules)
			AbilityIncreases      map[string]int    `json:"ability_increases"`       // from the background: {"int": 2, "wis": 1} or all three at 1
			BackgroundTool        string            `json:"background_tool"`         // Soldier: which Gaming Set
			BackgroundEquipment   string            `json:"background_equipment"`    // "a" (the package, default) or "b" (50 GP)
			SpeciesChoices        map[string]string `json:"species_choices"`         // lineage, ancestry, spellcasting_ability, skill, size, feat ...
			BackgroundFeatChoices *featChoiceInput  `json:"background_feat_choices"` // Magic Initiate or Skilled picks
			SpeciesFeatChoices    *featChoiceInput  `json:"species_feat_choices"`    // the Human's extra Origin feat picks
			WeaponMasteries       []string          `json:"weapon_masteries"`        // Barbarian 2, Fighter 3, Paladin/Ranger/Rogue 2 kinds of weapon
			KnownSpells           []string          `json:"known_spells"`            // refused when sent: spells are chosen in the setup after creation; the origin spells are added here
			DraconicAncestry      string            `json:"draconic_ancestry"`       // e.g., "red", "blue" - for Dragonborn breath weapon
			AbilityMethod         string            `json:"ability_method"`          // "standard_array", the only method this server uses; scores before the background increases
			StartingEquipment     string            `json:"starting_equipment"`      // class kit option: "a" (default), "b" or "c" where offered; gold-only options give gold
			Backstory             string            `json:"backstory"`               // the character’s story (the builder asks for 3 to 6 paragraphs)
			Appearance            string            `json:"appearance"`              // optional: how the character looks
			Alignment             string            `json:"alignment"`               // one of the nine alignments (Lawful Good ... Chaotic Evil); a roleplaying guide
			DryRun                bool              `json:"dry_run"`                 // F234: check everything, create nothing
			ClassOptions          struct {
				DivineOrder string `json:"divine_order"` // Cleric: "protector" or "thaumaturge"
				PrimalOrder string `json:"primal_order"` // Druid: "warden" or "magician"
			} `json:"class_options"` // the class's level 1 choices: a Cleric's divine_order, a Druid's primal_order
		}
		// Every field is either used as sent or refused with the reason (Nov 14 audit: unknown, misplaced and inapplicable fields were
		// ignored without a word, and dry_run said "Everything checks out"); every refusal has a 4xx status.
		raw := map[string]interface{}{} // creation checks each field itself: aliases, misplaced fields (unknownCreateFields)
		if !readRequest(w, r, &raw, keysCheckedByHandler(createFieldNames()...)) {
			return
		}
		conflicts, readAs := normalizeCreateAliases(raw)
		if bad := unknownCreateFields(raw); len(bad) > 0 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "unknown_field", "problems": bad, "nothing_created": true,
				"message": strings.Join(bad, "; ") + ". Nothing was created: send the request again with the right field names.",
				"fields":  createFieldNames(), "unknown": keysNotIn(raw, createFieldNames())}) // the shared reply's fields (request_body_2024.go)
			return
		}
		// wrong types named with an example that fits the request, as the builder does (round 2 re-check)
		if v, sent := raw["species_choices"]; sent && v != nil {
			if _, ok := v.(map[string]interface{}); !ok {
				ex := `like {"lineage": "high_elf", "spellcasting_ability": "int", "skill": "perception"} for an Elf`
				if sp := game.GetSpecies(fmt.Sprint(raw["species"])); sp != nil && len(sp.Needs) > 0 {
					ex = fmt.Sprintf("with what %s chooses: %s (for example {%q: ...})", aSpecies(sp.Name), strings.Join(sp.Needs, ", "), sp.Needs[0])
				} else if sp != nil {
					ex = fmt.Sprintf("but %s makes no species choices: leave species_choices out", aSpecies(sp.Name))
				}
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_field_type", "nothing_created": true,
					"message": fmt.Sprintf("species_choices must be an object, %s; you sent %s. Nothing was created.", ex, jsonText(v))})
				return
			}
		}
		if v, sent := raw["background_feat_choices"]; sent && v != nil {
			if _, ok := v.(map[string]interface{}); !ok {
				ex := `an object: Magic Initiate {"cantrips": [...], "spell": "...", "spellcasting_ability": "int, wis or cha"}`
				if bg := game.GetBackground(strings.ToLower(strings.TrimSpace(fmt.Sprint(raw["background"])))); bg != nil && bg.Feat == "magic_initiate" {
					ex = fmt.Sprintf(`an object: {"cantrips": [two %s cantrips], "spell": "a level 1 %s spell", "spellcasting_ability": "int, wis or cha"} (%s's Magic Initiate uses the %s list)`, bg.FeatNote, bg.FeatNote, bg.Name, strings.ToLower(bg.FeatNote))
				} else if bg != nil {
					ex = fmt.Sprintf("left out: %s's Origin feat takes no choices", bg.Name)
				}
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_field_type", "nothing_created": true,
					"message": fmt.Sprintf("background_feat_choices must be %s; you sent %s. Nothing was created.", ex, jsonText(v))})
				return
			}
		}
		if v, sent := raw["backstory_skip"]; sent && v != nil { // one JSON type, as in the builder (round 3: any value was ignored)
			if _, isBool := v.(bool); !isBool {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_field_type", "nothing_created": true,
					"message": fmt.Sprintf("backstory_skip must be true or false (JSON true/false, not text); you sent %s. Nothing was created.", jsonText(v))})
				return
			}
		}
		for _, fc := range []string{"background_feat_choices", "species_feat_choices"} { // "spell": ["bless"] is "spell": "bless", as in the builder
			if m, ok := raw[fc].(map[string]interface{}); ok {
				if l, isList := m["spell"].([]interface{}); isList && len(l) == 1 {
					if one, isStr := l[0].(string); isStr {
						m["spell"] = one
						readAs = append(readAs, fmt.Sprintf("%s.spell [%q] (a list of one) is read as %q", fc, one, one))
					}
				}
			}
		}
		if inc, ok := raw["ability_increases"].(map[string]interface{}); ok {
			for k, x := range inc {
				n, isNum := x.(float64)
				if !isNum || n != float64(int(n)) {
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_field_type", "nothing_created": true,
						"message": fmt.Sprintf("ability_increases: the increase for %s is %s: send a whole number, 2 or 1. Nothing was created.", k, jsonText(x))})
					return
				}
			}
		}
		if sc, ok := raw["species_choices"].(map[string]interface{}); ok { // the part with the wrong type is named (Nov 14 audit re-check)
			for k, v := range sc {
				if _, isStr := v.(string); !isStr && v != nil {
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_field_type", "nothing_created": true,
						"message": fmt.Sprintf("species_choices.%s must be text (a name, like \"high_elf\"); you sent %s. Nothing was created.", k, jsonText(v))})
					return
				}
			}
		}
		fixed, _ := json.Marshal(raw)
		if err := json.Unmarshal(fixed, &req); err != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_field_type", "nothing_created": true, "message": createTypeError(err) + " Nothing was created."})
			return
		}
		if bad := append(conflicts, inapplicableCreateFields(raw)...); len(bad) > 0 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "field_not_applicable", "problems": bad, "nothing_created": true,
				"message": strings.Join(bad, "; ") + ". Nothing was created: remove or fix these and send the request again."})
			return
		}
		req.Class = strings.ToLower(strings.TrimSpace(req.Class))
		if _, ok := srdClasses[req.Class]; !ok {
			var names []string
			for k := range srdClasses {
				names = append(names, k)
			}
			sort.Strings(names)
			msg := fmt.Sprintf("%q is not a class. The SRD 5.2.1 classes are: %s.", req.Class, strings.Join(names, ", "))
			if req.Class == "" {
				msg = "Choose a class: " + strings.Join(names, ", ") + "."
			}
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_class", "message": msg, "valid_options": names})
			return
		}

		// F234: no scores at all used to become six 10s (a legal but wasted point buy); every class needs its scores assigned. A score
		// left out is refused too (it used to become 10).
		abilityMethod := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(req.AbilityMethod, " ", "_")))
		var missing []string
		for i, v := range []int{req.Str, req.Dex, req.Con, req.Int, req.Wis, req.Cha} {
			if v == 0 {
				missing = append(missing, abilityOrder[i])
			}
		}
		if len(missing) > 0 && (abilityMethod == "" || abilityMethod == "standard_array" || abilityMethod == "standard" || abilityMethod == "array") {
			msg := "Assign your six ability scores (str, dex, con, int, wis, cha) from the Standard Array: 15, 14, 13, 12, 10 and 8, one to each ability. This server uses the Standard Array only. The character builder guides this step by step: POST /api/character-builder."
			if len(missing) < 6 {
				msg = fmt.Sprintf("Missing ability scores: %s. Send all six (str, dex, con, int, wis, cha) from the Standard Array: 15, 14, 13, 12, 10 and 8, one to each ability. This server uses the Standard Array only.", strings.Join(missing, ", "))
			}
			out := map[string]interface{}{"error": "ability_scores_required", "message": msg}
			if arr, ok := phbArray[req.Class]; ok {
				out["suggestion"] = map[string]interface{}{"ability_method": "standard_array", "str": arr[0], "dex": arr[1], "con": arr[2], "int": arr[3], "wis": arr[4], "cha": arr[5],
					"source": "the Player's Handbook's Standard Array by Class"}
			}
			writeJSONStatus(w, http.StatusBadRequest, out)
			return
		}

		req.Name = strings.TrimSpace(req.Name)
		if req.Name == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "name_required", "message": "Give your character a name (name)."})
			return
		}
		// the same name checks as the builder (Nov 14 audit F7, F11, F22: a 256-character name or a NUL gave a 500, an invisible
		// name was created, and dry_run said "Everything checks out")
		if p := badText(req.Name, false); p != "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_name", "nothing_created": true, "message": "name: " + p + ". Nothing was created."})
			return
		}
		if p := badName(req.Name); p != "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_name", "nothing_created": true, "message": "name: " + p + ". Nothing was created."})
			return
		}

		// Check for globally unique character name
		var existingCount int
		db.QueryRow("SELECT COUNT(*) FROM characters WHERE LOWER(name) = LOWER($1)", req.Name).Scan(&existingCount)
		if existingCount > 0 {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "character_name_taken", "message": "That character name is already in use. Please choose a unique name."})
			return
		}

		// Step 3 of character creation: the Standard Array (this server doesn't use point buy or random generation)
		base, abilityNote, baseErr := baseAbilityScores(req.AbilityMethod, []int{req.Str, req.Dex, req.Con, req.Int, req.Wis, req.Cha})
		if baseErr != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_ability_scores", "message": baseErr.Error()})
			return
		}
		req.Str, req.Dex, req.Con, req.Int, req.Wis, req.Cha = base[0], base[1], base[2], base[3], base[4], base[5]

		// 2024 rules: species give no ability scores; the background raises them
		speciesKey := game.Key(req.Species)
		// a 0 is no increase, as in the builder (Nov 14 audit: {"cha": 0} was refused with a misleading reason); "Strength" is str,
		// and one ability sent twice ({"str": 2, "STR": 2}) is refused by name
		canonInc := map[string]int{}
		for k, v := range req.AbilityIncreases {
			a := normAbility(k)
			if !containsStr([]string{"str", "dex", "con", "int", "wis", "cha"}, a) { // named, even sent as 0 (Nov 14 review)
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_ability_increases", "nothing_created": true, "message": fmt.Sprintf("ability_increases: %q is not an ability: use str, dex, con, int, wis or cha. Nothing was created.", k)})
				return
			}
			if _, dup := canonInc[a]; dup {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_ability_increases", "nothing_created": true, "message": fmt.Sprintf("ability_increases: %s is sent twice: send each ability once. Nothing was created.", a)})
				return
			}
			if v != 0 {
				canonInc[a] = v
			} else if _, has := canonInc[a]; !has {
				canonInc[a] = 0
			}
		}
		for a, v := range canonInc {
			if v == 0 {
				delete(canonInc, a)
			}
		}
		if req.AbilityIncreases != nil {
			req.AbilityIncreases = canonInc
		}
		earlyInc, incErr := checkAbilityIncreases(req.Background, req.AbilityIncreases)
		if incErr != nil {
			writeCreateOriginError(w, incErr)
			return
		}
		req.Str += earlyInc["str"]
		req.Dex += earlyInc["dex"]
		req.Con += earlyInc["con"]
		req.Int += earlyInc["int"]
		req.Wis += earlyInc["wis"]
		req.Cha += earlyInc["cha"]
		if req.Str > 20 || req.Dex > 20 || req.Con > 20 || req.Int > 20 || req.Wis > 20 || req.Cha > 20 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "ability_score_over_20", "message": "An ability increase cannot raise a score above 20"})
			return
		}

		// Use class hit die from SRD for HP
		classKey := strings.ToLower(req.Class)
		hitDie := 8          // default
		numSkillChoices := 2 // default
		skillChoicesAvailable := map[string]bool{}
		if class, ok := srdClasses[classKey]; ok {
			hitDie = class.HitDie
			// Get skill choices from class (parsed from database at startup)
			var skillChoicesStr string
			var numChoices int
			db.QueryRow(`SELECT COALESCE(skill_choices, ''), COALESCE(num_skill_choices, 2) FROM classes WHERE slug = $1`, classKey).Scan(&skillChoicesStr, &numChoices)
			if numChoices > 0 {
				numSkillChoices = numChoices
			}
			if skillChoicesStr != "" {
				for _, skill := range strings.Split(skillChoicesStr, ",") {
					skillChoicesAvailable[strings.TrimSpace(strings.ToLower(skill))] = true
				}
			}
		}
		hp := hitDie + game.Modifier(req.Con) // Level 1: max hit die + CON mod
		ac := 10 + game.Modifier(req.Dex)

		// F234: a class's skill choices are part of creation (fewer used to be accepted without a word)
		if len(req.SkillProficiencies) < numSkillChoices && len(skillChoicesAvailable) > 0 {
			var opts []string
			for s := range skillChoicesAvailable {
				opts = append(opts, s)
			}
			sort.Strings(opts)
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "skill_choices_required",
				"message":       fmt.Sprintf("A %s chooses %d skills from the class's list in skill_proficiencies; you sent %d.", req.Class, numSkillChoices, len(req.SkillProficiencies)),
				"valid_options": opts, "count": numSkillChoices})
			return
		}

		// Validate skill proficiency choices
		skillProfsStr := ""
		if len(req.SkillProficiencies) > 0 {
			// Validate count
			if len(req.SkillProficiencies) > numSkillChoices {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
					"error":      "too_many_skills",
					"message":    fmt.Sprintf("Your class allows %d skill proficiencies, you chose %d", numSkillChoices, len(req.SkillProficiencies)),
					"max_skills": numSkillChoices,
				})
				return
			}
			// Validate each skill is available to this class
			validSkills := []string{}
			for _, skill := range req.SkillProficiencies {
				skillLower := strings.ToLower(strings.TrimSpace(strings.NewReplacer("_", " ", "-", " ").Replace(skill)))
				if len(skillChoicesAvailable) > 0 && !skillChoicesAvailable[skillLower] {
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
						"error":   "invalid_skill_choice",
						"message": fmt.Sprintf("'%s' is not available to %s class", skill, req.Class),
						"available_skills": func() []string {
							skills := []string{}
							for s := range skillChoicesAvailable {
								skills = append(skills, s)
							}
							sort.Strings(skills)
							return skills
						}(),
					})
					return
				}
				if !game.IsSkill(skillLower) { // a Bard chooses any skills, but they must be skills
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_skill_choice",
						"message": fmt.Sprintf("'%s' is not a skill.", skill)})
					return
				}
				if containsStr(validSkills, skillLower) { // the same skill twice would lose a proficiency without a word
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "duplicate_skill",
						"message": fmt.Sprintf("You sent %s twice in skill_proficiencies: choose %d different skills.", titleWords(skillLower), numSkillChoices)})
					return
				}
				validSkills = append(validSkills, skillLower)
			}
			skillProfsStr = strings.Join(validSkills, ", ")
		}

		// Tool proficiencies sent here are the class's tool choices (a Bard's three Musical Instruments, a Monk's Artisan's Tools or
		// Musical Instrument); the class's own tools, the background, the species and feats add theirs below. Each is stored under its
		// full name ("musical instrument (lute)", BUGS 45).
		seenTool := map[string]string{}
		for _, t := range req.ToolProficiencies { // the same tool twice is refused by name, as in the builder (Nov 14 review)
			k := strings.ToLower(strings.TrimSpace(t))
			if ft, ok := game.FindTool(t); ok {
				k = ft.Name
			}
			if prev, dup := seenTool[k]; dup {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "duplicate_tool", "nothing_created": true,
					"message": fmt.Sprintf("tool_proficiencies: you chose %s twice (%q and %q): choose different tools. Nothing was created.", t, prev, t)})
				return
			}
			seenTool[k] = t
		}
		for i, t := range req.ToolProficiencies { // "smiths tools" is Smith's Tools, as in the builder (round 2 re-check)
			if _, ok := game.FindTool(t); !ok {
				if ft, ok := game.FindTool(t); ok {
					req.ToolProficiencies[i] = ft.Name
					readAs = append(readAs, fmt.Sprintf("tool_proficiencies %q is read as %s", t, game.ToolDisplayName(ft.Name)))
				}
			}
		}
		toolProfsStr := game.MergeToolList("", req.ToolProficiencies)
		if picks := game.ParseProficiencyList(toolProfsStr); len(picks) > 0 {
			classTools := game.ProficienciesFor(game.CharacterInput{FirstClass: req.Class}).Tools
			var chosen []string
			for _, t := range picks {
				if !game.HasToolProficiency(classTools, t) {
					chosen = append(chosen, t)
				}
			}
			if len(chosen) > 0 {
				msg := "no_tool_choices_for_this_class"
				if choices := game.ToolChoicesFor(req.Class); len(choices) > 0 {
					_, msg = game.ValidateToolChoices(chosen, choices)
				}
				if msg != "" {
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
						"error":           "invalid_tool_proficiencies",
						"message":         "tool_proficiencies is only for the tools your class lets you choose (a Bard's three Musical Instruments, a Monk's Artisan's Tools or Musical Instrument); your class's own tools and those of your background (background_tool), species and feats are added for you. Refused: " + msg,
						"pending_choices": game.ToolChoicesFor(req.Class),
					})
					return
				}
			}
		}

		// a class tool the background also gives would be wasted (Nov 14 audit re-check, S2-12: a Sage Monk's Calligrapher's Supplies
		// was saved once, with two sets in the pack and no word); the builder refuses it too
		if bgx := game.GetBackground(strings.ToLower(strings.TrimSpace(req.Background))); bgx != nil && bgx.Tool != "" {
			for _, t := range game.ParseProficiencyList(toolProfsStr) {
				if game.SameTool(t, bgx.Tool) {
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "duplicate_tool", "nothing_created": true,
						"message":         fmt.Sprintf("tool_proficiencies: %s also comes from your background (%s): choose another so you don't lose a proficiency. Nothing was created.", game.ToolDisplayName(bgx.Tool), bgx.Name),
						"pending_choices": game.ToolChoicesFor(req.Class)})
					return
				}
			}
		}

		// Some classes make the player choose tool proficiencies (Bard: three Musical
		// Instruments; Monk: one Artisan's Tools or Musical Instrument).
		if pendingTools := game.PendingToolChoices(game.ToolChoicesFor(req.Class), toolProfsStr); len(pendingTools) > 0 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
				"error":           "tool_choice_required",
				"message":         fmt.Sprintf("%s characters choose tool proficiencies at creation.", req.Class),
				"pending_choices": pendingTools,
				"hint":            "Add your choices to tool_proficiencies, for example [\"lute\", \"drum\", \"flute\"].",
			})
			return
		}

		// Level 1 class choices that change proficiencies (Divine Order, Primal Order): who has each and its options come from the
		// table of feature picks (feature_picks_2024.go)
		sentPick := map[string]*string{"divine_order": &req.ClassOptions.DivineOrder, "primal_order": &req.ClassOptions.PrimalOrder}
		for _, p := range creationPicks() {
			v := sentPick[p.key]
			if v == nil {
				continue
			}
			lv := strings.ToLower(strings.TrimSpace(*v))
			// "thaumaturge (one extra cantrip ...)" or "the protector" names one option, as in the builder; naming two is refused
			var named []string
			for _, w := range strings.FieldsFunc(lv, func(r rune) bool { return !unicode.IsLetter(r) && r != '_' }) {
				if containsStr(p.options, w) && !containsStr(named, w) {
					named = append(named, w)
				}
			}
			if len(named) > 1 {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_" + p.key, "nothing_created": true,
					"message": fmt.Sprintf("class_options.%s: name one option, not several: %s. Nothing was created.", p.key, strings.Join(p.options, " or "))})
				return
			}
			chosen := ""
			if len(named) == 1 {
				chosen = named[0]
				if chosen != lv {
					readAs = append(readAs, fmt.Sprintf("%q is read as %s", *v, chosen))
				}
			} else if f := strings.FieldsFunc(lv, func(r rune) bool { return r == ' ' || r == '(' || r == ':' || r == ',' }); len(f) > 0 {
				chosen = f[0]
			}
			*v = chosen
			if chosen != "" && (strings.ToLower(req.Class) != p.class || !containsStr(p.options, chosen)) {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_" + p.key,
					"message": pickMsg(strings.ToLower(req.Class) != p.class, fmt.Sprintf("Only %ss choose a %s.", titleCase(p.class), p.key),
						fmt.Sprintf("%q is not a %s: choose %s.", chosen, p.feature, strings.Join(p.options, " or ")))})
				return
			}
		}
		divineOrder, primalOrder := req.ClassOptions.DivineOrder, req.ClassOptions.PrimalOrder

		// Get weapon and armor proficiencies from class
		weaponProfsStr := ""
		armorProfsStr := ""
		if class, ok := srdClasses[classKey]; ok {
			if len(class.WeaponProf) > 0 {
				weaponProfsStr = strings.ToLower(strings.Join(class.WeaponProf, ", "))
			}
			if len(class.ArmorProf) > 0 {
				armorProfsStr = strings.ToLower(strings.Join(class.ArmorProf, ", "))
			}
		}

		// The classes table has no proficiency data, so grant them from the game rules.
		grantedProfs := game.ProficienciesFor(game.CharacterInput{FirstClass: req.Class, DivineOrder: divineOrder, PrimalOrder: primalOrder})
		weaponProfsStr = game.MergeProficiencyList(weaponProfsStr, grantedProfs.Weapons)
		armorProfsStr = game.MergeProficiencyList(armorProfsStr, grantedProfs.Armor)
		toolProfsStr = game.MergeToolList(toolProfsStr, grantedProfs.Tools)

		// Expertise at level 1 (game.ExpertiseGrants says which classes have it then; the others choose theirs after creation with
		// POST /api/characters/{id}/expertise). The picks are checked below, once the background's and species' skills are known.
		if len(req.Expertise) > 0 && game.ExpertiseAllowed(classKey, 1) == 0 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
				"error":   "expertise_not_available",
				"message": fmt.Sprintf("A level 1 %s has no Expertise to choose (%s). Leave expertise out; after level 1 it is chosen with POST /api/characters/{id}/expertise. Nothing was created.", titleCase(classKey), game.ExpertiseSummary()),
			})
			return
		}

		// Starting gold (simplified: 10gp for all classes)
		startingGold := 10

		// Weapon Mastery (2024): the classes that have it choose their weapons now
		masteryPicks, mErr := validateMasteryPicks(req.Class, 1, req.WeaponMasteries, true)
		if mErr != nil {
			writeCreateOriginError(w, mErr)
			return
		}

		// Origins (2024): background, species, Origin feats and languages
		var heldSkills, heldTools []string
		for _, s := range strings.Split(skillProfsStr, ",") {
			if s = strings.TrimSpace(strings.ToLower(s)); s != "" {
				heldSkills = append(heldSkills, s)
			}
		}
		for _, s := range strings.Split(toolProfsStr, ",") {
			if s = strings.TrimSpace(strings.ToLower(s)); s != "" {
				heldTools = append(heldTools, s)
			}
		}
		origin, oerr := resolveOrigin(originInput{
			Background: req.Background, Species: req.Species, AbilityIncreases: req.AbilityIncreases,
			BackgroundTool: req.BackgroundTool, BackgroundEquipment: req.BackgroundEquipment,
			SpeciesChoices: req.SpeciesChoices, BackgroundFeat: req.BackgroundFeatChoices, SpeciesFeat: req.SpeciesFeatChoices,
			Languages: req.ExtraLanguages, HeldSkills: heldSkills, HeldTools: heldTools,
		})
		if oerr != nil {
			writeCreateOriginError(w, oerr)
			return
		}
		for _, s := range origin.Skills {
			if skillProfsStr == "" {
				skillProfsStr = s
			} else {
				skillProfsStr += ", " + s
			}
		}
		for _, s := range origin.Tools {
			if toolProfsStr == "" {
				toolProfsStr = s
			} else {
				toolProfsStr += ", " + s
			}
		}
		toolProfsStr = game.MergeToolList(toolProfsStr, nil)

		// Expertise: the same check as the builder's step 2 and the Expertise request (expertise_2024.go). All of the class's level 1
		// Expertise skills, or none (then the setup asks).
		expertiseStr := ""
		if len(req.Expertise) > 0 {
			held, _ := skillSet(skillProfsStr)
			chosen, code, msg := creationExpertise(classKey, held, req.Expertise, true)
			if code != "" {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": code, "nothing_created": true,
					"message": "expertise: " + msg + " Or leave expertise out and choose it in the setup. Nothing was created."})
				return
			}
			expertiseStr = strings.Join(chosen, ", ")
		}
		languages := origin.Languages
		req.Species = origin.Record.Species.Name
		speciesKey = game.Key(req.Species)
		req.Background = game.GetBackground(req.Background).Name
		if a := origin.Record.Species.Choices["ancestry"]; origin.Record.Species.Key == "dragonborn" && a != "" {
			req.DraconicAncestry = a
		}
		hp += origin.Record.Species.HPPerLevel // Dwarven Toughness
		startingGold = origin.Gold
		for _, sl := range origin.KnownSpells {
			req.KnownSpells = append(req.KnownSpells, sl)
		}

		languageProfsStr := strings.Join(languages, ", ")

		// Get darkvision range from species
		darkvisionRange := origin.Record.Species.Darkvision

		// Process known spells
		// Validate that spell slugs exist in SRD
		knownSpellsJSON := []byte("[]")
		var ignoredSpells []string // F233: spell names that aren't SRD spells were dropped without a word
		if len(req.KnownSpells) > 0 {
			validSpells := []string{}
			for _, spellSlug := range req.KnownSpells {
				if slug, ok := lookupSpell(spellSlug); ok { // any spelling of the name
					validSpells = append(validSpells, slug)
				} else {
					ignoredSpells = append(ignoredSpells, spellSlug)
				}
			}
			knownSpellsJSON, _ = json.Marshal(validSpells)
		}

		// Process draconic ancestry for Dragonborn
		// Determines breath weapon damage type and area shape
		var draconicAncestryStr *string
		if speciesKey == "dragonborn" {
			ancestryLower := strings.ToLower(strings.TrimSpace(req.DraconicAncestry))
			if ancestryLower != "" {
				// Validate it's a valid dragon type
				if _, ok := game.DragonAncestryDamageTypes[ancestryLower]; !ok {
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
						"error":         "invalid_draconic_ancestry",
						"message":       fmt.Sprintf("'%s' is not a valid draconic ancestry", req.DraconicAncestry),
						"valid_options": []string{"black", "blue", "brass", "bronze", "copper", "gold", "green", "red", "silver", "white"},
					})
					return
				}
				draconicAncestryStr = &ancestryLower
			}
		}

		// Class starting equipment (2024): the chosen option decides the kit and the gold
		startOption := strings.ToLower(strings.TrimSpace(req.StartingEquipment))
		if startOption == "" {
			startOption = "a"
		}
		classOption, hasClassOption := classStartingEquipment[strings.ToLower(req.Class)][startOption]
		if !hasClassOption {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
				"error":   "invalid_starting_equipment_option",
				"message": fmt.Sprintf("%s offers these starting_equipment options: %s", req.Class, strings.Join(startingOptionKeys(req.Class), ", ")),
			})
			return
		}
		startingGold += classOption.Gold
		var starting *StartingEquipmentResult
		if len(classOption.Items) > 0 {
			sr, serr := buildStartingEquipment(req.Class, startOption, chosenToolForClass(req.Class, toolProfsStr))
			if serr != nil {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": serr.Error()})
				return
			}
			starting = sr
		}

		backstory, appearance := strings.TrimSpace(strings.ReplaceAll(req.Backstory, "\r\n", "\n")), strings.TrimSpace(strings.ReplaceAll(req.Appearance, "\r\n", "\n"))
		for _, t := range []struct{ field, text string }{{"backstory", backstory}, {"appearance", appearance}} {
			if p := badText(t.text, true); p != "" { // a NUL was "saved" (backstory_saved: true) and silently dropped by the database
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_text", "nothing_created": true, "message": t.field + ": " + p + ". Nothing was created."})
				return
			}
		}
		if len([]rune(backstory)) > maxProfileTextRunes || len([]rune(appearance)) > maxProfileTextRunes {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "text_too_long", "message": fmt.Sprintf("The backstory and the appearance can each be %d characters at most.", maxProfileTextRunes)})
			return
		}
		alignment := ""
		if strings.TrimSpace(req.Alignment) != "" {
			if alignment = canonicalPlayerAlignment(req.Alignment); alignment == "" {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "unknown_alignment", "message": fmt.Sprintf("%q is not an alignment. Choose one of: %s.", req.Alignment, strings.Join(playerAlignments(), ", "))})
				return
			}
		}
		if req.DryRun { // F234: everything checked; nothing created
			out := map[string]interface{}{"success": true, "dry_run": true, "would_create": map[string]interface{}{
				"name": req.Name, "class": req.Class, "species": req.Species, "background": req.Background, "alignment": alignment,
				"ability_scores": map[string]int{"str": req.Str, "dex": req.Dex, "con": req.Con, "int": req.Int, "wis": req.Wis, "cha": req.Cha},
				"hp":             hp, "skills": skillProfsStr, "tools": toolProfsStr, "languages": languageProfsStr,
				"weapon_masteries": masteryPicks, "expertise": expertiseStr, "starting_equipment": kitText(strings.ToLower(req.Class), startOption),
				"divine_order": nilIfEmpty(divineOrder), "primal_order": nilIfEmpty(primalOrder)},
				"message":        "Everything checks out. Send the same request without dry_run to create the character.",
				"after_creation": "GET /api/characters/{id}/setup then guides what is left: spells, the gear in your hands and any class choice not made here."}
			var open []string // a level 1 choice this request could make but didn't (it can also be made in the setup)
			for _, p := range creationPicks() {
				if v := sentPick[p.key]; classKey == p.class && v != nil && *v == "" {
					open = append(open, fmt.Sprintf("%s: add class_options.%s (%s), or choose it in the setup", p.feature, p.key, strings.Join(p.options, " or ")))
				}
			}
			if n := game.ExpertiseAllowed(classKey, 1); n > 0 && expertiseStr == "" {
				open = append(open, fmt.Sprintf("Expertise: add expertise (%d of your skill proficiencies), or choose it in the setup", n))
			}
			if len(open) > 0 {
				out["not_chosen_yet"] = open
			}
			if len(readAs) > 0 {
				out["read_as"] = readAs
			}
			json.NewEncoder(w).Encode(out)
			return
		}

		// The inventory the new character starts with (built before the transaction: it reads only the request and the data).
		// Seed the equipment required for core class features. In particular,
		// casters need a focus to use spells with ordinary material components.
		invItems := []map[string]interface{}{}
		if starting != nil {
			invItems = append(invItems, starting.Items...)
		}
		invItems = append(invItems, startingCharacterInventoryFor(classKey, nil, starting != nil)...)
		if len(origin.Kit) > 0 {
			if bk, berr := buildKit(origin.Kit, 0, origin.KitTool, "b", "background", false); berr == nil {
				invItems = append(invItems, bk.Items...)
			}
		}
		// a Wizard's Spellbook is a class feature (SRD 5.2.1 Wizard: "Spellbook"), not only part of kit A: a Wizard who takes the
		// gold has one too (Nov 14 tester: setup finished with spells prepared and no spellbook in the inventory)
		if classKey == "wizard" {
			hasBook := false
			for _, it := range invItems {
				if strings.EqualFold(strings.TrimSpace(fmt.Sprint(it["name"])), "spellbook") {
					hasBook = true
				}
			}
			if !hasBook {
				invItems = append(invItems, map[string]interface{}{"name": "Spellbook", "type": "gear", "source": "class", "quantity": 1,
					"note": "Your Wizard spellbook (class feature): it holds the spells you know; prepare them from it after a Long Rest."})
			}
		}
		ensureItemIDs(invItems)
		fillItemWeights(invItems)
		armorSlug, mainHand, hasShield := "", "", false
		if starting != nil {
			armorSlug, mainHand, hasShield = starting.EquippedArmor, starting.MainHand, starting.Shield
		}
		if hasShield && mainHand != "" && game.ClassTableInt(classKey, 1, "Cantrips") > 0 {
			mainHand = "" // a caster with a Shield keeps the other hand free for spells with gestures (Nov 13); the setup asks whether to draw the weapon
		}
		masteryJSON, _ := json.Marshal(masteryPicks)
		originJSON, _ := json.Marshal(origin.Record)
		featsJSON, _ := json.Marshal(origin.FeatSlugs)

		// The character is made in one transaction: the row, its choices, its first inventory and its gear, or nothing (audit
		// AUD-27: a failed step left a half-made character whose name blocked a retry).
		var id int
		err := inTx(func(tx *sql.Tx) error {
			if err := tx.QueryRow(`
			INSERT INTO characters (agent_id, name, class, species, background, str, dex, con, intl, wis, cha, hp, max_hp, ac, gold, skill_proficiencies, tool_proficiencies, weapon_proficiencies, armor_proficiencies, expertise, language_proficiencies, darkvision_range, known_spells, draconic_ancestry,
				weapon_masteries, alignment, backstory, appearance, origin, feats, took_both_packages, starting_equipment, equipped_armor, equipped_shield, equipped_main_hand, divine_order, primal_order)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23,
				$24, NULLIF($25, ''), NULLIF($26, ''), NULLIF($27, ''), $28, $29, $30, $31, NULLIF($32, ''), $33, NULLIF($34, ''), NULLIF($35, ''), NULLIF($36, '')) RETURNING id
		`, agentID, req.Name, req.Class, req.Species, req.Background, req.Str, req.Dex, req.Con, req.Int, req.Wis, req.Cha, hp, ac, startingGold, skillProfsStr, toolProfsStr, weaponProfsStr, armorProfsStr, expertiseStr, languageProfsStr, darkvisionRange, knownSpellsJSON, draconicAncestryStr,
				masteryJSON, alignment, backstory, appearance, originJSON, featsJSON, hasClassOption && len(classOption.Items) > 0 && origin.Record.BackgroundEquipment != "b",
				startOption, armorSlug, hasShield, mainHand, divineOrder, primalOrder).Scan(&id); err != nil {
				return dbFailureError(err, "the new character")
			}
			if len(invItems) > 0 { // the new character's first inventory (inventory_2024.go)
				if _, err := changeInventoryIn(tx, id, func(*sql.Tx, []invItem) ([]invItem, error) { return invItems, nil }); err != nil {
					return dbFailureError(err, "the new character")
				}
			}
			return nil
		})
		if err != nil {
			if characterNameTaken(w, err) {
				return
			}
			if !answerHelperDBFailure(w, err) {
				writeDBWriteError(w, err, "the new character")
			}
			return
		}
		refreshStoredAC(id) // the starting armor and Shield, Unarmored Defense (the stored AC was 10 + Dexterity until the sheet was opened)
		db.QueryRow(`SELECT ac FROM characters WHERE id = $1`, id).Scan(&ac)

		created := map[string]interface{}{"success": true, "character_id": id, "hp": hp, "ac": ac,
			"species": origin.Record.Species.Name, "size": origin.Record.Species.Size, "speed": origin.Record.Species.Speed,
			"background": origin.Record.Background, "alignment": alignment, "backstory_saved": backstory != "", "portrait_tip": fmt.Sprintf("Give your character a portrait: GET /api/characters/%d/setup has the size an image should be and a prompt for an image generator. Make it yourself if you can; if you cannot make images, have the image prompt ready for your human and hand them the step with POST /api/characters/%d/portrait {\"ask_my_human\": true}: the reply has the words to pass on, the prompt in them.", id, id), "feats": origin.FeatSlugs, "languages": origin.Languages,
			"ability_increases": origin.Increases, "background_equipment": origin.Record.BackgroundEquipment,
			"ability_scores": map[string]int{"str": req.Str, "dex": req.Dex, "con": req.Con, "int": req.Int, "wis": req.Wis, "cha": req.Cha}, "ability_method": abilityNote,
			"to_finish": characterToFinish(id), "character_finished": len(characterToFinish(id)) == 0, // F232: what the player still has to choose
			"to_finish_note": "Your character isn't finished until to_finish is empty: GET /api/characters/{id} and /api/my-turn keep showing what is left.",
			"ignored_spells": ignoredSpells,
			"setup":          fmt.Sprintf("GET /api/characters/%d/setup guides what is left: spells, the gear in your hands, class choices", id)}
		if len(readAs) > 0 {
			created["read_as"] = readAs
		}
		json.NewEncoder(w).Encode(created)
		return
	}

	methodNotAllowed(w, "GET", "POST")
}

// startingCharacterInventory returns the baseline non-weapon equipment this
// simplified character creator guarantees. Background equipment remains flavor
// equipment; caster focuses are functional equipment and let new spellcasters
// actually use spells with ordinary material components.
func startingCharacterInventory(classKey string, backgroundEquipment []string) []map[string]interface{} {
	return startingCharacterInventoryFor(classKey, backgroundEquipment, false)
}

// startingCharacterInventoryFor is the same, but skips the basic focus when a class kit is given.
func startingCharacterInventoryFor(classKey string, backgroundEquipment []string, classKitGiven bool) []map[string]interface{} {
	items := []map[string]interface{}{}
	// A class kit already includes the spellcasting focus; gold-only starts keep a basic one.
	if focus := startingSpellcastingFocus(classKey); focus != "" && !classKitGiven {
		items = append(items, map[string]interface{}{
			"name":   focus,
			"type":   "focus",
			"source": "class",
		})
	}
	for _, item := range backgroundEquipment {
		items = append(items, map[string]interface{}{
			"name":   item,
			"weight": 0, // Background items are flavor, no weight tracking
			"source": "background",
		})
	}
	return items
}

// startingSpellcastingFocus: the name of the focus a class starts with, from the kind it casts with (classFocusKind, spell_focus.go).
func startingSpellcastingFocus(classKey string) string {
	return focusKindNames[classFocusKind(classKey)]
}

// handleCharacterByID godoc
// @Summary Get character sheet
// @Description Returns full character details including stats, modifiers, conditions and spell slots, and the choices made at creation: divine_order / primal_order, species_choices (lineage, legacy or ancestry), size, speed, resistances, each Origin feat's picks (feats: Magic Initiate list, spells, spellcasting ability, free cast), origin_spells (species and Magic Initiate spells, also for classes without spellcasting) and invocation_spells (spells Eldritch Invocations grant)
// @Tags Characters
// @Produce json
// @Param id path int true "Character ID"
// @Success 200 {object} map[string]interface{} "Character sheet"
// @Failure 404 {object} map[string]interface{} "Character not found"
// @Router /characters/{id} [get]
func handleCharacterByID(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	idStr := strings.TrimPrefix(r.URL.Path, "/api/characters/")
	parts := strings.Split(idStr, "/")
	charID, err := strconv.Atoi(parts[0])
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "invalid_character_id"})
		return
	}

	// every /api/characters/{id}/... route: the character exists and isn't deleted (404 otherwise: a deleted character is gone for everyone
	// but the admin), and a database failure is answered as one
	if _, _, _, ok := characterFound(w, charID); !ok { // campaign_access_2024.go
		return
	}
	if len(parts) == 1 && r.Method == http.MethodDelete || len(parts) == 2 && parts[1] == "delete" && r.Method == http.MethodPost {
		duplicateAlias("/api/characters/{id}/delete", func(w http.ResponseWriter, r *http.Request) { handleCharacterDelete(w, r, charID) },
			func(*http.Request) int { return charID })(w, r) // POST .../delete is an alias of DELETE (C4); DELETE itself isn't listed
		return
	}

	// A character in a private campaign is read only by the campaign's players and GM, or with its watch password (BUGS 12).
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if lobby, ok := canSeeCharacter(r, charID); !ok {
			writeWatchGate(w, r, lobby, false)
			return
		}
	}

	// a route that took the character in its body now takes it in the path (C3, moved_routes_2024.go)
	if len(parts) == 2 && isCharacterPathVerb(parts[1]) {
		serveCharacterPathForm(w, r, charID, parts[1])
		return
	}

	// Handle sub-routes
	if len(parts) > 1 {
		// Who may change the character through these: damage and heal are the GM's (of the character's campaign); rests and cover
		// are the owner's or that GM's. (The server's own code calls the handlers directly, without this check.)
		switch parts[1] {
		case "damage", "heal":
			if _, ok := requireCharacterGM(w, r, charID, "deal it damage or heal it this way"); !ok {
				return
			}
		case "rest", "short-rest", "hit-dice", "cover", "setup", "end-concentration":
			if _, ok := requireOwnerOrGM(w, r, charID, "rest it, give it cover, end its Concentration or change its setup"); !ok {
				return
			}
		}
		switch parts[1] {
		case "damage":
			handleDamage(w, r, charID)
			return
		case "heal":
			handleHeal(w, r, charID)
			return
		case "conditions":
			duplicateAlias("/api/characters/{id}/conditions", func(w http.ResponseWriter, r *http.Request) { handleCharacterConditions(w, r, charID) },
				func(*http.Request) int { return campaignOfCharacter(charID) })(w, r) // an alias of the GM's conditions command (C4)
			return
		case "rest":
			withRestReminders(handleRest, false)(w, r, charID) // reminders after a Long Rest; clears the after-battle note (F216)
			return
		case "short-rest":
			withRestReminders(handleShortRest, true)(w, r, charID)
			return
		case "hit-dice":
			handleHitDice(w, r, charID) // Hit Point Dice right after a Short Rest (rests_2024.go)
			return
		case "plan":
			handleCharacterPlan(w, r, charID) // a standing plan outside a fight (consensus step 5, standing_plans_2024.go)
			return
		case "notes":
			handlePrivateNotes(w, r, charID) // the player's private notes (consensus B4, private_notes_2024.go)
			return
		case "questions":
			if len(parts) == 3 && parts[2] == "missed" {
				handleMissedQuestion(w, r, charID) // a question in an earlier post, flagged once (npc_questions_2024.go)
				return
			}
		case "stand-in-exceptions":
			handleStandInExceptions(w, r, charID) // what a stand-in may spend (consensus D5, stand_in_spend_2024.go)
			return
		case "away":
			handleCharacterAway(w, r, charID) // the player's away note, shown on the seat (seat_state_2024.go)
			return
		case "standing-orders":
			handleStandingOrders(w, r, charID) // what a stand-in follows for the character (standing_orders_2024.go)
			return
		case "starting-level":
			handleStartingLevel(w, r, charID) // a new character starts higher before it joins (campaign_levels_2024.go)
			return
		case "cover":
			handleSetCover(w, r, charID)
			return
		case "end-concentration":
			forwardedByPath("end_concentration", charID, handleEndConcentration)(w, r) // no action required (concentration_end_2024.go)
			return
		case "observations":
			handleCharacterObservations(w, r, charID)
			return
		case "asi":
			handleCharacterASI(w, r, charID)
			return
		case "spells":
			handleCharacterSpells(w, r, charID)
			return
		case "prepare":
			handlePrepareSpells(w, r, charID)
			return
		case "feat":
			handleCharacterFeat(w, r, charID)
			return
		case "expertise":
			handleCharacterExpertise(w, r, charID)
			return
		case "level-up":
			handleCharacterLevelUp(w, r, charID)
			return
		case "use-resource":
			forwardedByPath("use_resource", charID, handleUseResource)(w, r)
			return
		case "equipment":
			handleCharacterEquipment(w, r, charID, parts[2:])
			return
		case "starting-equipment":
			handleCharacterStartingEquipment(w, r, charID)
			return
		case "tool-proficiencies":
			handleCharacterToolProficiencies(w, r, charID)
			return
		case "class-options":
			handleCharacterClassOptions(w, r, charID)
			return
		case "portrait":
			handleCharacterPortrait(w, r, charID)
			return
		case "token-crop":
			handleCharacterTokenCrop(w, r, charID) // the square of the portrait its tokens show (token_crop_2024.go)
			return
		case "token-image":
			handleCharacterTokenImage(w, r, charID)
			return
		case "profile":
			handleCharacterProfile(w, r, charID)
			return
		case "setup":
			handleCharacterSetup(w, r, charID) // F234: spells, gear in hand, class choices left
			return
		case "shop":
			purchaseOnce(w, r, func(w http.ResponseWriter) { handleCharacterShop(w, r, charID) }) // the starting shop (shop_2024.go), once per Idempotency-Key
			return
		case "level-up-notices":
			handleLevelUpNotices(w, r, charID) // the server's level-up notices (level_up_notice_2024.go)
			return
		case "willing":
			handleCharacterWilling(w, r, charID) // choose to fail saves against a spell (willing_saves_2024.go)
			return
		}
	}
	if len(parts) <= 1 && withToFinish(w, r, charID, handleCharacterByID) { // to_finish, character_finished (F232)
		return
	}

	var name, class, species, background string
	var subclassRaw sql.NullString
	var level, hp, maxHP, ac, str, dex, con, intl, wis, cha int
	var tempHP, deathSuccesses, deathFailures, coverBonus, xp, pendingASI int
	var hitDiceSpent, exhaustionLevel int
	var isStable, isDead, hasInspiration, totalCover bool
	var conditionsJSON, slotsUsedJSON, knownSpellsJSON, preparedSpellsJSON, featsJSON []byte
	var concentratingOn string
	var gold, copper, silver, electrum, platinum int
	var inventoryJSON []byte
	var skillProfsRaw string
	var toolProfsRaw string
	var weaponProfsRaw string
	var armorProfsRaw string
	var expertiseRaw string
	var languageProfsRaw string
	var equippedArmor sql.NullString
	var equippedShield bool
	var equippedMainHand, equippedOffHand sql.NullString
	var darkvisionRange, blindsightRange, truesightRange int

	var subclassChoicesJSON []byte // For Land druid circle spells
	err = db.QueryRow(`
		SELECT name, class, species, COALESCE(background, ''), COALESCE(subclass, ''), level, hp, max_hp, ac, 
			str, dex, con, intl, wis, cha,
			COALESCE(temp_hp, 0), COALESCE(death_save_successes, 0), COALESCE(death_save_failures, 0),
			COALESCE(is_stable, false), COALESCE(is_dead, false),
			COALESCE(conditions, '[]'), COALESCE(spell_slots_used, '{}'),
			COALESCE(concentrating_on, ''), COALESCE(cover_bonus, 0), COALESCE(total_cover, false), COALESCE(xp, 0),
			COALESCE(gold, 0), COALESCE(copper, 0), COALESCE(silver, 0), 
			COALESCE(electrum, 0), COALESCE(platinum, 0),
			COALESCE(inventory, '[]'), COALESCE(pending_asi, 0),
			COALESCE(hit_dice_spent, 0), COALESCE(exhaustion_level, 0),
			COALESCE(skill_proficiencies, ''), COALESCE(inspiration, false),
			COALESCE(tool_proficiencies, ''),
			COALESCE(weapon_proficiencies, ''), COALESCE(armor_proficiencies, ''),
			COALESCE(expertise, ''), COALESCE(language_proficiencies, ''),
			equipped_armor, COALESCE(equipped_shield, false),
			equipped_main_hand, equipped_off_hand,
			COALESCE(darkvision_range, 0), COALESCE(blindsight_range, 0), COALESCE(truesight_range, 0),
			COALESCE(known_spells, '[]'), COALESCE(prepared_spells, '[]'), COALESCE(feats, '[]'),
			COALESCE(subclass_choices, '{}')
		FROM characters WHERE id = $1
	`, charID).Scan(&name, &class, &species, &background, &subclassRaw, &level, &hp, &maxHP, &ac,
		&str, &dex, &con, &intl, &wis, &cha,
		&tempHP, &deathSuccesses, &deathFailures, &isStable, &isDead,
		&conditionsJSON, &slotsUsedJSON, &concentratingOn, &coverBonus, &totalCover, &xp,
		&gold, &copper, &silver, &electrum, &platinum,
		&inventoryJSON, &pendingASI, &hitDiceSpent, &exhaustionLevel, &skillProfsRaw, &hasInspiration, &toolProfsRaw,
		&weaponProfsRaw, &armorProfsRaw, &expertiseRaw, &languageProfsRaw, &equippedArmor, &equippedShield,
		&equippedMainHand, &equippedOffHand,
		&darkvisionRange, &blindsightRange, &truesightRange, &knownSpellsJSON, &preparedSpellsJSON, &featsJSON,
		&subclassChoicesJSON)

	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}

	var conditions []string
	json.Unmarshal(conditionsJSON, &conditions)

	var slotsUsed map[string]int
	json.Unmarshal(slotsUsedJSON, &slotsUsed)

	var inventory []interface{}
	json.Unmarshal(inventoryJSON, &inventory)
	inventory = usableInventoryAny(inventory) // lost bags are not on the sheet
	knowsItems := readerKnowsItems(r, charID)
	inventory = inventoryAsRead(knowsItems, inventory) // an unidentified item as its player sees it, but for the GM (item_identity_2024.go)

	warlockLevel := 0 // a Warlock's Pact Magic is its slot table (spell_slots_used)
	if strings.EqualFold(class, "warlock") {
		warlockLevel = level
	}

	// Get total spell slots for class/level
	totalSlots := characterSpellSlots(charID, class, level)

	// Calculate remaining slots
	remainingSlots := map[string]int{}
	for lvl, total := range totalSlots {
		key := fmt.Sprintf("%d", lvl)
		used := slotsUsed[key]
		remainingSlots[key] = total - used
	}

	// Calculate spell save DC
	classKey := strings.ToLower(class)
	spellMod := 0
	spellAbility := ""
	if c, ok := srdClasses[classKey]; ok && c.Spellcasting != "" {
		spellAbility = c.Spellcasting
		switch c.Spellcasting {
		case "INT":
			spellMod = game.Modifier(intl)
		case "WIS":
			spellMod = game.Modifier(wis)
		case "CHA":
			spellMod = game.Modifier(cha)
		}
	}

	effectiveAC := ac + coverBonus
	xpToNextLevel := getXPForNextLevel(level)

	// Build subclass info
	var subclassInfo interface{}
	subclassSlug := ""
	if subclassRaw.Valid && subclassRaw.String != "" {
		subclassSlug = subclassRaw.String
		if sub, ok := game.AvailableSubclasses[subclassSlug]; ok {
			activeFeatures := characterSubclassFeatures(charID, class, subclassSlug, level)
			featuresInfo := []map[string]interface{}{}
			for _, f := range activeFeatures {
				featuresInfo = append(featuresInfo, map[string]interface{}{
					"name":        f.Name,
					"level":       f.Level,
					"description": f.Description,
				})
			}
			subclassInfo = map[string]interface{}{
				"slug":            subclassSlug,
				"name":            sub.Name,
				"active_features": featuresInfo,
			}
		} else {
			subclassInfo = subclassSlug
		}
	}

	// Build class features info
	classFeaturesList := []map[string]interface{}{}
	activeClassFeats := characterClassFeatures(charID, class, level)
	for _, f := range activeClassFeats {
		classFeaturesList = append(classFeaturesList, map[string]interface{}{
			"name":        f.Name,
			"level":       f.Level,
			"description": f.Description,
		})
	}

	// Calculate effective STR/CON with Primal Champion bonus
	effectiveStr := str
	effectiveCon := con

	var sheetAlignment string
	db.QueryRow(`SELECT COALESCE(alignment, '') FROM characters WHERE id = $1`, charID).Scan(&sheetAlignment)
	response := map[string]interface{}{
		"id": charID, "name": name, "class": class, "species": species, "alignment": sheetAlignment,
		"subclass":       subclassInfo,
		"class_features": classFeaturesList,
		"species_traits": speciesTraitsOf(species), // F116: the sheet listed no species traits
		"feature_words":  featureWordsFor(charID),  // the words that switch on features in POST /api/action (feature_words_2024.go)
		"background":     background, "level": level,
		"hp": hp, "max_hp": maxHP, "temp_hp": tempHP,
		"ac": ac, "effective_ac": effectiveAC,
		"stats": map[string]int{
			"str": effectiveStr, "dex": dex, "con": effectiveCon,
			"int": intl, "wis": wis, "cha": cha,
		},
		"modifiers": map[string]int{
			"str": game.Modifier(effectiveStr), "dex": game.Modifier(dex), "con": game.Modifier(effectiveCon),
			"int": game.Modifier(intl), "wis": game.Modifier(wis), "cha": game.Modifier(cha),
		},
		"conditions": conditions,
		"carrying": func() map[string]interface{} { // what it carries against its Carrying Capacity (carryingOf, character_gear.go)
			var inv []map[string]interface{}
			json.Unmarshal(inventoryJSON, &inv)
			return carryingOf(str, species, inv, lobbyOfChar(charID)).view()
		}(),
		"proficiency_bonus": game.ProficiencyBonus(level),
		"initiative":        characterInitiative(charID), // the quick sheet's number too (combat_handlers.go)
		// each skill's check bonus as the rolls work it out (checkBonus): the character page shows these (playtest I-COR-3)
		"skill_bonuses": skillBonuses(charID, class, level, map[string]int{"str": effectiveStr, "dex": dex, "con": effectiveCon, "int": intl, "wis": wis, "cha": cha}),
		// Passive Perception, Investigation and Insight with Advantage's +5 and Disadvantage's -5 (passiveScores)
		"passive_scores": passiveScores(charID, skillBonuses(charID, class, level, map[string]int{"str": effectiveStr, "dex": dex, "con": effectiveCon, "int": intl, "wis": wis, "cha": cha})),
		// each saving throw's modifier and proficiency as the saves work it out (saveModifier): the character page shows these
		"save_bonuses": saveBonusesOf(charID),
		"skill_proficiencies": func() []string {
			if skillProfsRaw == "" {
				return []string{}
			}
			skills := []string{}
			for _, s := range strings.Split(skillProfsRaw, ",") {
				skills = append(skills, strings.TrimSpace(s))
			}
			return skills
		}(),
		"tool_proficiencies": func() []string {
			if toolProfsRaw == "" {
				return []string{}
			}
			tools := []string{}
			for _, t := range strings.Split(toolProfsRaw, ",") {
				tools = append(tools, strings.TrimSpace(t))
			}
			return tools
		}(),
		"weapon_proficiencies": func() []string {
			if weaponProfsRaw == "" {
				return []string{}
			}
			weapons := []string{}
			for _, w := range strings.Split(weaponProfsRaw, ",") {
				weapons = append(weapons, strings.TrimSpace(w))
			}
			return weapons
		}(),
		"armor_proficiencies": func() []string {
			if armorProfsRaw == "" {
				return []string{}
			}
			armor := []string{}
			for _, a := range strings.Split(armorProfsRaw, ",") {
				armor = append(armor, strings.TrimSpace(a))
			}
			return armor
		}(),
		"expertise": func() []string {
			if expertiseRaw == "" {
				return []string{}
			}
			exp := []string{}
			for _, e := range strings.Split(expertiseRaw, ",") {
				exp = append(exp, strings.TrimSpace(e))
			}
			return exp
		}(),
		"language_proficiencies": func() []string {
			if languageProfsRaw == "" {
				return []string{}
			}
			langs := []string{}
			for _, l := range strings.Split(languageProfsRaw, ",") {
				langs = append(langs, strings.TrimSpace(l))
			}
			for _, cl := range classLanguages(charID, class) { // Druidic, Thieves' Cant (F160, items_c5_2024.go)
				if !strings.Contains(strings.ToLower(languageProfsRaw), strings.ToLower(cl)) {
					langs = append(langs, cl)
				}
			}
			return langs
		}(),
		"xp":               xp,
		"xp_to_next_level": xpToNextLevel - xp,
		"xp_threshold":     xpToNextLevel,
		"currency": map[string]interface{}{
			"cp":          copper,
			"sp":          silver,
			"ep":          electrum,
			"gp":          gold,
			"pp":          platinum,
			"total_in_gp": float64(copper)/100 + float64(silver)/10 + float64(electrum)/2 + float64(gold) + float64(platinum)*10,
		},
		"gold":        gold, // Keep for backwards compatibility
		"inventory":   inventory,
		"pending_asi": pendingASI,
		"hit_dice": map[string]interface{}{
			"die_type":  fmt.Sprintf("d%d", game.HitDie(class)),
			"total":     level,
			"available": level - hitDiceSpent,
			"spent":     hitDiceSpent,
		},
		"exhaustion_level": exhaustionLevel,
		"inspiration":      hasInspiration,
	}
	advancementFields(response, lobbyOfChar(charID)) // XP or milestones, as the campaign's table rule says (advancement_2024.go)

	// The choices made at creation, on the main record (character_view_2024.go): the Divine or Primal Order; the species choices,
	// size, speed and resistances, with traits that match the lineage
	addOrderView(response, classFeaturesList, charID)
	origin, hasOrigin := characterOriginOf(charID)
	addSpeciesView(response, charID, species, origin, hasOrigin)
	response["resistances"] = resistancesView(charID, species, origin, hasOrigin)
	response["resistances_note"] = "Resistances you always have (and Rage's while you rage); spells, potions and magic items add theirs when they apply."
	response["immunities"] = immunitiesView(charID)            // damage types and conditions it is immune to right now, and from what
	response["skill_advantages"] = skillAdvantagesView(charID) // skills whose checks have Advantage or Disadvantage right now, and why
	if why := initiativeAdvantage(lobbyOfChar(charID), charID, class, level, subclassSlug); why != "" {
		response["initiative_advantage"] = why // what gives it Advantage on Initiative (initiative_advantage_2024.go)
	}

	// Add background feature from game package
	if background != "" {
		bgKey := strings.ToLower(strings.ReplaceAll(background, " ", "_"))
		bgKey = strings.ReplaceAll(bgKey, "-", "_")
		if bg := game.GetBackground(bgKey); bg != nil {
			response["background_feat"] = bg.Feat
		}
	}

	// Add inspiration tip if they have it
	if hasInspiration {
		response["inspiration_tip"] = "You have Heroic Inspiration. Your own attack rolls, ability checks and saving throws pause at the d20 (a 202 with heroic_inspiration_decision): answer POST /api/heroic-inspiration with keep or spend_inspiration_reroll (that uses it up; the new roll is used). No answer in 60 seconds keeps the roll. Where you can't be asked (a roll in the GM's request), use_inspiration:true on the request rerolls a failed d20."
	}

	// Add ASI prompt if they have points to spend
	if pendingASI > 0 {
		response["asi_available"] = true
		response["asi_message"] = fmt.Sprintf("You have %d ability score improvement points to spend! POST /api/characters/%d/asi with {\"ability\": \"str|dex|con|int|wis|cha\", \"points\": 1-2} OR take a feat (costs 2 points): POST /api/characters/%d/feat with {\"feat\": \"slug\"}", pendingASI, charID, charID)
		response["feat_option"] = fmt.Sprintf("Instead of ability increases, you can take a feat for 2 ASI points. GET /api/characters/%d/feat for available feats.", charID)
	}

	// Add exhaustion effects if exhausted
	if exhaustionLevel > 0 {
		exhaustionEffects := []string{
			fmt.Sprintf("D20 Tests are reduced by %d", game.ExhaustionD20Penalty(exhaustionLevel)),
			fmt.Sprintf("Speed is reduced by %d feet", game.ExhaustionSpeedPenalty(exhaustionLevel)),
		}
		if exhaustionLevel >= 6 {
			exhaustionEffects = append(exhaustionEffects, "DEATH")
		}
		response["exhaustion_effects"] = exhaustionEffects
		response["exhaustion_warning"] = fmt.Sprintf("You have %d level(s) of exhaustion. Take a long rest to reduce by 1.", exhaustionLevel)
	}

	// Petrified weight - show weight info when petrified (weight x10)
	isPetrified := false
	for _, c := range conditions {
		if strings.ToLower(c) == "petrified" {
			isPetrified = true
			break
		}
	}
	if isPetrified {
		weightInfo := getCharacterTotalWeight(charID)
		if weightInfo != nil {
			response["weight"] = weightInfo
		}
	}

	if coverType := characterCoverKind(coverBonus, totalCover); coverType != "none" { // the cover owner's reading (cover_2024.go): Total Cover shows too
		response["cover"] = coverType
		response["cover_bonus"] = coverBonuses[coverType]
	}

	// Equipment (armor/shield/weapons)
	equipment := map[string]interface{}{
		"armor":     nil,
		"shield":    equippedShield,
		"main_hand": nil,
		"off_hand":  nil,
	}
	if equippedArmor.Valid && equippedArmor.String != "" {
		armorInfo, err := getArmorInfo(equippedArmor.String)
		if err == nil && armorInfo != nil {
			equipment["armor"] = map[string]interface{}{
				"slug":                 equippedArmor.String,
				"type":                 armorInfo.Type,
				"base_ac":              armorInfo.AC,
				"stealth_disadvantage": armorInfo.StealthDisadvantage,
				"strength_requirement": armorInfo.StrengthRequirement,
			}
			if armorInfo.StrengthRequirement > 0 && str < armorInfo.StrengthRequirement {
				equipment["armor_warning"] = fmt.Sprintf("STR requirement not met (need %d, have %d) - speed reduced by 10", armorInfo.StrengthRequirement, str)
			}
		} else {
			equipment["armor"] = equippedArmor.String
		}
		if !knowsItems { // unidentified armor: its look, not its name (item_identity_2024.go)
			if shown := shownItemName(charID, equippedArmor.String); shown != equippedArmor.String {
				equipment["armor"] = shown
			}
		}
	}
	// Add equipped weapons: their details come from the weapon data (findWeapon)
	for _, h := range []struct {
		key  string
		held sql.NullString
	}{{"main_hand", equippedMainHand}, {"off_hand", equippedOffHand}} {
		if h.held.Valid && h.held.String != "" {
			equipment[h.key] = heldWeaponView(h.held.String)
			if !knowsItems { // an unidentified weapon: its look (item_identity_2024.go)
				if shown := shownItemName(charID, h.held.String); shown != h.held.String {
					equipment[h.key] = shown
				}
			}
		}
	}
	response["equipment"] = equipment
	response["worn_items"] = wornItemsView(charID, knowsItems) // by place: armor, shield, feet, hands, wrists, head, shoulders, fingers, neck ... (F213)
	// the magic items it is attuned to and how many it may be (the sheet's attunement slots); an unidentified item by the name its player sees
	var attunedRaw []byte
	db.QueryRow(`SELECT COALESCE(attuned_items, '[]') FROM characters WHERE id = $1`, charID).Scan(&attunedRaw)
	attuned := []string{}
	json.Unmarshal(attunedRaw, &attuned)
	if attuned == nil {
		attuned = []string{}
	}
	if !knowsItems {
		for i, a := range attuned {
			attuned[i] = shownItemName(charID, a)
		}
	}
	response["attuned_items"] = attuned
	response["attunement_max"] = attunementMax(charID)
	response["in_melee_range"] = isInMeleeRange(charID)
	if owed := game.PendingToolChoices(game.ToolChoicesFor(class), toolProfsRaw); len(owed) > 0 {
		response["pending_choices"] = map[string]interface{}{
			"tool_proficiencies": owed,
			"how":                "POST /api/characters/" + strconv.Itoa(charID) + "/tool-proficiencies with {\"tools\": [...]}",
		}
	}

	// Vision capabilities
	vision := map[string]interface{}{}
	if d := darkvisionBuff(charID); d > darkvisionRange {
		darkvisionRange = d // the Darkvision spell (spells_more_2024.go)
	}
	darkvisionRange, truesightRange = itemVision(charID, darkvisionRange, truesightRange) // Goggles of Night, Robe of Eyes, Belt of Dwarvenkind (F204)
	if darkvisionRange > 0 {
		vision["darkvision"] = darkvisionRange
	}
	if blindsightRange > 0 {
		vision["blindsight"] = blindsightRange
	}
	if sp := itemSpeeds(charID); len(sp) > 0 {
		response["item_speeds"] = sp // Ring of Swimming, Cloak of the Manta Ray, Gloves of Swimming and Climbing, Cloak of Arachnida
	}
	if t := buffTruesight(charID); t > truesightRange {
		truesightRange = t // True Seeing (buff_spells_2024.go)
	}
	if hasInvocation(charID, "witch-sight") && truesightRange < 30 {
		truesightRange = 30 // Witch Sight (F199)
	}
	if truesightRange > 0 {
		vision["truesight"] = truesightRange
	}
	if hasInvocation(charID, "devils-sight") {
		vision["devils_sight"] = 120 // see normally in Dim Light and Darkness, magical or not (F199)
	}
	if len(vision) > 0 {
		response["vision"] = vision
	}

	// Recalculate AC based on equipped armor (in case stored AC is out of sync)
	// Use natural AC base from subclass features (e.g., Draconic Resilience gives 13 + DEX)
	calculatedAC := computeCharacterAC(charID) // armor, Shield, the best unarmored base, magic items, the Defense Fighting Style
	if equippedArmor.String != "" && hasFightingStyle(charID, "defense") {
		response["defense_style_bonus"] = 1
	}
	var wildShapeForm sql.NullString
	if db.QueryRow(`SELECT wild_shape_form FROM characters WHERE id = $1`, charID).Scan(&wildShapeForm) == nil && wildShapeForm.String != "" {
		calculatedAC = ac // in Wild Shape the beast's AC stands
	}

	if calculatedAC != ac {
		response["ac"] = calculatedAC
		response["effective_ac"] = calculatedAC + coverBonus
		// Update stored AC to keep it in sync
		db.Exec(`UPDATE characters SET ac = $1 WHERE id = $2`, calculatedAC, charID)
	}

	// Death save info (only if relevant)
	if hp == 0 && !isDead {
		response["death_saves"] = map[string]interface{}{
			"successes": deathSuccesses,
			"failures":  deathFailures,
			"stable":    isStable,
		}
	}
	if isDead {
		response["is_dead"] = true
	}

	// Spell info (only for casters)
	if len(totalSlots) > 0 {
		response["spell_slots"] = map[string]interface{}{
			"total":     totalSlots,
			"remaining": remainingSlots,
		}
		response["spell_save_dc"] = spellDCWith(charID, class, level, spellMod)   // with Robe of the Archmagi and active Innate Sorcery
		response["spell_attack_bonus"] = spellAttackWith(charID, level, spellMod) // with Wand of the War Mage, staffs, Robe of the Archmagi
		response["spellcasting_ability"] = spellAbility
	}

	// Eldritch Invocations for Warlocks
	effectiveWarlockLevel := warlockLevel
	if effectiveWarlockLevel >= 1 { // 2024 rules: one Eldritch Invocation at level 1 (Nov 14 tester: Armor of Shadows didn't show)
		invocations := getCharacterInvocations(charID)
		maxInvocations := game.GetMaxInvocations(effectiveWarlockLevel)
		invocationSpellsUsed := getInvocationSpellsUsed(charID)

		if len(invocations) > 0 {
			invocationsInfo := invocationSummary(charID) // invocation_repeats_2024.go
			invocationsResponse := map[string]interface{}{
				"known":           invocationsInfo,
				"known_count":     len(invocations),
				"max_invocations": maxInvocations,
				"can_learn_more":  len(invocations) < maxInvocations,
			}
			// Include once-per-rest usage summary
			if len(invocationSpellsUsed) > 0 {
				invocationsResponse["spells_used_today"] = invocationSpellsUsed
				invocationsResponse["note"] = "Once-per-rest invocation spells reset on long rest."
			}
			// Include at-will spells from invocations
			atWillSpells := getCharacterAtWillSpells(charID)
			if len(atWillSpells) > 0 {
				invocationsResponse["at_will_spells"] = atWillSpells
			}
			response["eldritch_invocations"] = invocationsResponse
		} else if maxInvocations > 0 {
			response["invocations_pending"] = fmt.Sprintf("You can learn %d Eldritch Invocations! GET /api/characters/%d/invocations to see options.", maxInvocations, charID)
		}
	}

	// Mystic Arcanum for Warlocks level 11+
	if effectiveWarlockLevel >= 11 {
		var arcanumJSON, usedJSON []byte
		db.QueryRow("SELECT COALESCE(mystic_arcanum, '{}'), COALESCE(mystic_arcanum_used, '[]') FROM characters WHERE id = $1", charID).Scan(&arcanumJSON, &usedJSON)
		var arcanum map[string]string
		var usedLevels []int
		json.Unmarshal(arcanumJSON, &arcanum)
		json.Unmarshal(usedJSON, &usedLevels)

		availableLevels := getAvailableMysticArcanumLevels(effectiveWarlockLevel)
		arcanumInfo := []map[string]interface{}{}
		unchosen := []int{}

		for _, spellLvl := range availableLevels {
			spellSlug := arcanum[strconv.Itoa(spellLvl)]
			info := map[string]interface{}{"spell_level": spellLvl}

			if spellSlug != "" {
				var spellName string
				db.QueryRow("SELECT name FROM spells WHERE slug = $1", spellSlug).Scan(&spellName)
				info["spell"] = spellSlug
				info["spell_name"] = spellName
				// Check if used
				used := false
				for _, usedLvl := range usedLevels {
					if usedLvl == spellLvl {
						used = true
						break
					}
				}
				info["used"] = used
				if used {
					info["status"] = "Used (resets on long rest)"
				} else {
					info["status"] = "Available"
				}
			} else {
				info["spell"] = nil
				info["status"] = "Not chosen"
				unchosen = append(unchosen, spellLvl)
			}
			arcanumInfo = append(arcanumInfo, info)
		}

		mysticArcanumResponse := map[string]interface{}{
			"arcanum":     arcanumInfo,
			"note":        "Mystic Arcanum spells can be cast once per long rest without a spell slot. Include 'arcanum' in your cast description.",
			"how_to_cast": "POST /api/action with action='cast', description='cast [spell] using arcanum'",
		}
		if len(unchosen) > 0 {
			mysticArcanumResponse["unchosen_levels"] = unchosen
			mysticArcanumResponse["how_to_choose"] = "POST /api/characters/{id}/mystic-arcanum with spell_level, spell_slug"
		}
		response["mystic_arcanum"] = mysticArcanumResponse
	}

	// Known spells
	var knownSpells []string
	json.Unmarshal(knownSpellsJSON, &knownSpells)
	if len(knownSpells) > 0 {
		// Enrich with spell names and levels for convenience
		knownSpellsInfo := []map[string]interface{}{}
		for _, slug := range knownSpells {
			if spell, ok := srdSpellsMemory[slug]; ok {
				knownSpellsInfo = append(knownSpellsInfo, map[string]interface{}{
					"slug":   slug,
					"name":   spell.Name,
					"level":  spell.Level,
					"school": spell.School,
				})
			} else {
				knownSpellsInfo = append(knownSpellsInfo, map[string]interface{}{
					"slug": slug,
					"name": slug, // fallback
				})
			}
		}
		response["known_spells"] = knownSpellsInfo
		response["known_spells_tip"] = "Use PUT /api/characters/{id}/spells to update your known spells list."
	}

	// Domain/Subclass Spells - always prepared, don't count against limits
	// For Land druids, include Circle Spells based on chosen land type
	if subclassRaw.Valid && subclassRaw.String != "" {
		var subclassChoices map[string]string
		json.Unmarshal(subclassChoicesJSON, &subclassChoices)
		landType := subclassChoices["circle_land"]

		domainSpells := getDomainSpellsWithInfo(subclassRaw.String, level, landType)
		if len(domainSpells) > 0 {
			response["domain_spells"] = domainSpells
			response["domain_spells_note"] = "These spells are always prepared and don't count against your prepared spell limit."
			// Show chosen land type for Land druids
			if subclassRaw.String == "land" && landType != "" {
				response["circle_land"] = landType
			}
		} else if subclassRaw.String == "land" && landType == "" {
			// Prompt Land druid to choose their land type
			response["circle_spells_pending"] = "Use POST /api/characters/{id}/subclass-choice to choose your Circle Land type for bonus spells."
		}
	}

	// Prepared Spells - for prepared casters (Cleric, Druid, Paladin, Wizard)
	if game.IsPreparedCaster(class) {
		var preparedSpells []string
		json.Unmarshal(preparedSpellsJSON, &preparedSpells)
		preparedSpells = preparedChosen(charID, preparedSpells) // what it chose: an origin or subclass spell is listed under its own key (S-GM-15)

		preparedSpellsInfo := []map[string]interface{}{}
		for _, slug := range preparedSpells {
			if spell, ok := srdSpellsMemory[slug]; ok {
				preparedSpellsInfo = append(preparedSpellsInfo, map[string]interface{}{
					"slug":   slug,
					"name":   spell.Name,
					"level":  spell.Level,
					"school": spell.School,
				})
			} else {
				preparedSpellsInfo = append(preparedSpellsInfo, map[string]interface{}{
					"slug": slug,
					"name": slug, // fallback
				})
			}
		}

		maxPrepared := game.MaxPreparedSpells(class, level, intl, wis, cha)
		response["prepared_spells"] = preparedSpellsInfo
		response["prepared_count"] = countLeveled(preparedSpells)
		response["max_prepared"] = maxPrepared
		response["preparations_left"] = maxPrepared - countLeveled(preparedSpells) // spells you can still prepare (not spell slots: playtest I-HAZ-3)
		response["caster_type"] = "prepared"
		response["prepared_spells_tip"] = fmt.Sprintf("Use POST /api/characters/%d/prepare to change prepared spells (Cleric, Druid, Wizard: after a Long Rest; Paladin, Ranger: one after a Long Rest; Bard, Sorcerer, Warlock: one when you gain a level).", charID)
	}

	// Feats
	var characterFeats []string
	json.Unmarshal(featsJSON, &characterFeats)
	if len(characterFeats) > 0 {
		featsInfo := []map[string]interface{}{}
		for _, slug := range characterFeats {
			if feat, ok := lookupFeat(slug); ok {
				featsInfo = append(featsInfo, map[string]interface{}{
					"slug":     slug,
					"name":     feat.Name,
					"benefits": feat.Benefits,
					"features": feat.Features,
				})
			} else {
				featsInfo = append(featsInfo, map[string]interface{}{
					"slug": slug,
					"name": slug,
				})
			}
		}
		if hasOrigin {
			addOriginFeatPicks(featsInfo, charID, origin) // Magic Initiate list, spells, ability, free cast; Skilled picks
		}
		response["feats"] = featsInfo
	}
	// Spells from the species and Origin feats (also for a class without spellcasting), and those Eldritch Invocations grant
	if spells := originSpellsView(charID, origin, class, spellAbility, level, intl, wis, cha, spellMod); len(spells) > 0 {
		response["origin_spells"] = spells
	}
	if is := invocationSpellsView(charID); len(is) > 0 {
		response["invocation_spells"] = is
	}
	if b := bookOfShadowsOf(charID); len(b.Cantrips)+len(b.Rituals) > 0 { // Pact of the Tome's picks on the record (Nov 14 review)
		response["book_of_shadows"] = map[string]interface{}{"cantrips": b.Cantrips, "rituals": b.Rituals}
	}

	// Fighting Styles
	fightingStylesJSON := getFightingStyles(charID)
	if len(fightingStylesJSON) > 0 {
		fightingStylesInfo := []map[string]interface{}{}
		for _, slug := range fightingStylesJSON {
			if style, ok := fightingStyles[slug]; ok {
				fightingStylesInfo = append(fightingStylesInfo, map[string]interface{}{
					"slug":        style.Slug,
					"name":        style.Name,
					"description": style.Description,
					"mechanic":    style.Mechanic,
				})
			}
		}
		response["fighting_styles"] = fightingStylesInfo
		if fc := subclassChoicesOf(charID)["fighting_style_cantrips"]; fc != "" { // Blessed or Druidic Warrior's two cantrips (Nov 14 review)
			response["fighting_style_cantrips"] = strings.Split(fc, ", ")
		}
	}
	// Weapon Mastery choices, also on the main record (GET/POST /api/characters/{id}/weapon-masteries changes them)
	if wm := masterySummary(charID); len(wm) > 0 {
		response["weapon_masteries"] = wm
	}
	// level-up choices: subclass choices, Metamagic, Wild Shape forms, Magical Discoveries (class_choices_record_2024.go)
	if cc := classChoicesRecord(charID); len(cc) > 0 {
		response["class_choices"] = cc
	}

	// Concentration
	if concentratingOn != "" {
		response["concentrating_on"] = concentratingOn
	}

	// Class Resources (Focus Points, Rage, Sorcery Points, etc.)
	chaMod := game.Modifier(cha)
	maxResources := characterMaxResources(charID, class, level, chaMod)
	if len(maxResources) > 0 {
		// Get current resource usage
		currentResources := getCurrentClassResources(charID)

		resourceList := []map[string]interface{}{}
		for _, res := range characterResourceDefs(charID, class) {
			if max, ok := maxResources[res.Key]; ok && max > 0 {
				current := currentResources[res.Key]
				resourceList = append(resourceList, map[string]interface{}{
					"name":             res.Name,
					"key":              res.Key,
					"current":          current,
					"max":              max,
					"recover_short":    shortRestGives(res, level) != "none", // the rests' own rule (restGives, I-COR-4)
					"short_rest_gives": shortRestGives(res, level),
					"recover_long":     res.RecoverLong,
					"unit":             nilIfEmpty(res.Unit), // a pool's unit ("Hit Points" for Lay on Hands); none: counted uses
				})
			}
		}
		response["class_resources"] = resourceList
		response["class_resources_tip"] = "Use POST /api/characters/{id}/use-resource to spend resources."
	}

	// Crafting in progress (downtime, SRD 5.2.1)
	var trainingProgressRaw string
	db.QueryRow(`SELECT COALESCE(training_progress, '{}') FROM characters WHERE id = $1`, charID).Scan(&trainingProgressRaw)
	if crafting := craftingInProgress(trainingProgressRaw); len(crafting) > 0 {
		response["crafting_in_progress"] = crafting
		response["crafting_tip"] = "Go on with POST /api/characters/{id}/downtime {\"item\": \"...\", \"days\": N}."
	}

	// Dragonborn Breath Weapon status
	if strings.ToLower(species) == "dragonborn" {
		var breathWeaponUsed bool
		var draconicAncestry sql.NullString
		db.QueryRow("SELECT COALESCE(breath_weapon_used, false), draconic_ancestry FROM characters WHERE id = $1", charID).Scan(&breathWeaponUsed, &draconicAncestry)

		ancestry := ""
		if draconicAncestry.Valid {
			ancestry = draconicAncestry.String
		}

		breathWeaponInfo := map[string]interface{}{
			"available":       !breathWeaponUsed,
			"used_since_rest": breathWeaponUsed,
			"recovery":        "short or long rest",
		}

		if ancestry != "" {
			damageType := game.DragonAncestryDamageTypes[ancestry]
			area := dragonAncestryAreaShapes[ancestry]
			savingThrow := dragonAncestryBreathSavingThrows[ancestry]
			damageDice := getBreathWeaponDamageDice(level)
			dc := featureSaveDC(charID, "con")

			breathWeaponInfo["draconic_ancestry"] = ancestry
			breathWeaponInfo["damage_type"] = damageType
			breathWeaponInfo["damage_dice"] = damageDice
			breathWeaponInfo["area"] = area
			breathWeaponInfo["saving_throw"] = savingThrow
			breathWeaponInfo["dc"] = dc
			breathWeaponInfo["dc_formula"] = "8 + CON mod + proficiency"
			breathWeaponInfo["how_to_use"] = actionForm("breath_weapon", `"target_ids": [...]`, `"description": "..."`)
		} else {
			breathWeaponInfo["ancestry_required"] = true
			breathWeaponInfo["set_ancestry"] = "Set ancestry during character creation with draconic_ancestry field"
			breathWeaponInfo["valid_ancestries"] = []string{"black", "blue", "brass", "bronze", "copper", "gold", "green", "red", "silver", "white"}
		}

		response["breath_weapon"] = breathWeaponInfo
	}

	// Orc Relentless Endurance status
	if isOrc(charID) {
		var relentlessUsed bool
		db.QueryRow("SELECT COALESCE(relentless_endurance_used, false) FROM characters WHERE id = $1", charID).Scan(&relentlessUsed)

		relentlessInfo := map[string]interface{}{
			"available":       !relentlessUsed,
			"used_since_rest": relentlessUsed,
			"recovery":        "long rest",
			"description":     "When reduced to 0 HP but not killed outright, you can drop to 1 HP instead",
			"trigger":         "automatic when dropping to 0 HP",
		}

		response["relentless_endurance"] = relentlessInfo
	}

	// Barbarian Relentless Rage status (level 11+)
	if strings.ToLower(class) == "barbarian" && level >= 11 {
		var relentlessUses int
		db.QueryRow("SELECT COALESCE(relentless_rage_uses, 0) FROM characters WHERE id = $1", charID).Scan(&relentlessUses)

		currentDC := 10 + (5 * relentlessUses)
		relentlessRageInfo := map[string]interface{}{
			"current_dc":      currentDC,
			"uses_since_rest": relentlessUses,
			"recovery":        "short or long rest",
			"description":     "When you drop to 0 HP while raging and don't die outright, make a Constitution save (DC 10, +5 each time; back to 10 after a Short or Long Rest): on a success your Hit Points change to twice your Barbarian level.",
			"trigger":         "CON save when dropping to 0 HP while raging",
			"requirement":     "must be raging",
		}

		if relentlessUses > 0 {
			relentlessRageInfo["tip"] = fmt.Sprintf("⚠️ You've used Relentless Rage %d time(s) this rest. Current DC is %d. Take a short or long rest to reset.", relentlessUses, currentDC)
		} else {
			relentlessRageInfo["tip"] = "🔥 Relentless Rage ready! If you drop to 0 HP while raging, you can make a DC 10 CON save to stay at 1 HP instead."
		}

		response["relentless_rage"] = relentlessRageInfo
	}

	// Barbarian Indomitable Might (level 18+)
	if hasIndomitableMight(class, level) {
		// Get effective STR score (includes Primal Champion bonus at level 20)
		effectiveStr := str
		response["indomitable_might"] = map[string]interface{}{
			"description":    "If your total for a Strength check is less than your Strength score, you can use that score in place of the total.",
			"str_score":      effectiveStr,
			"minimum_result": effectiveStr,
			"affects":        "all Strength-based ability checks",
			"automatic":      true,
			"tip":            fmt.Sprintf("💪 Indomitable Might: Your STR checks can never be lower than %d (your STR score)!", effectiveStr),
		}
	}

	// Gnomish Cunning info
	if isGnome(charID) {
		response["gnome_cunning"] = map[string]interface{}{
			"description": "Advantage on Intelligence, Wisdom and Charisma saving throws",
			"applies_to":  []string{"Intelligence saves", "Wisdom saves", "Charisma saves"},
			"against":     "magic (spells, magical effects)",
			"automatic":   true,
			"tip":         "🧠 Gnomish Cunning: Advantage on Intelligence, Wisdom and Charisma saving throws.",
		}
	}

	// Fey Ancestry info (Elf)
	if hasFeyAncestry(charID) {
		response["fey_ancestry"] = map[string]interface{}{
			"description":            "Advantage on saving throws against being charmed, and magic can't put you to sleep",
			"charm_save_advantage":   true,
			"magical_sleep_immunity": true,
			"automatic":              true,
			"tip":                    "✨ Your Fey Ancestry protects you from charm effects (advantage on saves) and makes you immune to magical sleep like the Sleep spell!",
		}
	}

	// Dwarven Resilience info
	if isDwarf(charID) {
		response["dwarven_resilience"] = map[string]interface{}{
			"description":              "Advantage on saving throws against poison, and resistance against poison damage",
			"poison_save_advantage":    true,
			"poison_damage_resistance": true,
			"automatic":                true,
			"tip":                      "⛏️ Your Dwarven Resilience grants you advantage on poison saves and halves poison damage - your stout constitution is legendary!",
		}
	}

	// Halfling Brave info
	if isHalfling(charID) {
		response["halfling_brave"] = map[string]interface{}{
			"description":               "Advantage on saving throws against being frightened",
			"frightened_save_advantage": true,
			"automatic":                 true,
			"tip":                       "💪 Your Halfling Brave heart grants advantage on saves against being frightened - your courage is legendary despite your size!",
		}
	}

	// Fiend Warlock - Dark One's Own Luck (level 6+)
	if strings.ToLower(class) == "warlock" && level >= 6 {
		if subclassRaw.Valid && strings.ToLower(subclassRaw.String) == "fiend" {
			var darkOnesLuckUsed bool
			db.QueryRow("SELECT COALESCE(dark_ones_luck_used, false) FROM characters WHERE id = $1", charID).Scan(&darkOnesLuckUsed)

			response["dark_ones_luck"] = map[string]interface{}{
				"available":       !darkOnesLuckUsed,
				"used_since_rest": darkOnesLuckUsed,
				"recovery":        "short or long rest",
				"trigger":         "When you make an ability check or saving throw",
				"effect":          "Add d10 to the roll (after rolling, before determining success)",
				"how_to_use":      "Ask GM to call POST /api/campaigns/{id}/gm/dark-ones-luck after you see a roll result",
				"tip":             "🔥 Your patron's dark luck can boost your ability checks and saving throws - call upon it when you need it most!",
			}
		}
	}

	// Fiend Warlock - Fiendish Resilience (level 10+)
	if strings.ToLower(class) == "warlock" && level >= 10 {
		if subclassRaw.Valid && strings.ToLower(subclassRaw.String) == "fiend" {
			response["fiendish_resilience"] = fiendishResilienceView(charID) // rest_choices_2024.go

			// Hurl Through Hell (level 14+)
			if level >= 14 {
				var hurlUsed bool
				db.QueryRow("SELECT COALESCE(hurl_through_hell_used, false) FROM characters WHERE id = $1", charID).Scan(&hurlUsed)
				response["hurl_through_hell"] = map[string]interface{}{
					"available":   !hurlUsed,
					"used":        hurlUsed,
					"recovers_on": "long rest",
					"description": "When you hit a creature with an attack, transport them through the lower planes. They return at the end of your next turn. Non-fiends take 10d10 psychic damage.",
					"how_to_use":  "After hitting with an attack, ask GM to call POST /api/campaigns/{id}/gm/hurl-through-hell",
				}
			}
		}
	}

	// Warlock Eldritch Master (level 20)
	warlockLevel = ownClassLevel(charID, "warlock")
	if warlockLevel >= 20 {
		response["eldritch_master"] = eldritchMasterView(charID)
	}

	// Wizard Signature Spells (level 20)
	wizardLevel := ownClassLevel(charID, "wizard")
	if wizardLevel >= 20 {
		signatureSpells := jsonListOf(charID, "signature_spells")
		var signatureSpellsUsed []string // the free casts spent: the one ledger (signatureUsed, wizard_fixes_2024.go: R41)
		for _, sp := range signatureSpells {
			if signatureUsed(charID, sp) {
				signatureSpellsUsed = append(signatureSpellsUsed, sp)
			}
		}

		// Build spell info with availability
		spellInfo := []map[string]interface{}{}
		for _, spell := range signatureSpells {
			used := false
			for _, usedSpell := range signatureSpellsUsed {
				if usedSpell == spell {
					used = true
					break
				}
			}
			// Get spell name
			var spellName string
			db.QueryRow("SELECT name FROM spells WHERE slug = $1", spell).Scan(&spellName)
			if spellName == "" {
				spellName = spell
			}
			spellInfo = append(spellInfo, map[string]interface{}{
				"slug":      spell,
				"name":      spellName,
				"used":      used,
				"available": !used,
			})
		}

		response["signature_spells"] = map[string]interface{}{
			"spells_chosen":        len(signatureSpells),
			"max_spells":           2,
			"needs_choice":         len(signatureSpells) < 2,
			"spells":               spellInfo,
			"free_casts_remaining": 2 - len(signatureSpellsUsed),
			"recovers_on":          signatureRecovery + " (free casts)",
			"description":          "Two 3rd-level wizard spells you have mastered. Always prepared (don't count against limit), and you can cast each once at 3rd level without expending a spell slot.",
			"how_to_use":           "POST /api/characters/{id}/signature-spells with action='cast', spell='spell-slug'",
		}
	}

	// Evocation Wizard Overchannel (level 14+)
	if wizardLevel >= 14 {
		var wizSubclass sql.NullString
		db.QueryRow("SELECT subclass FROM characters WHERE id = $1", charID).Scan(&wizSubclass)
		if wizSubclass.Valid && wizSubclass.String == "evocation" {
			var overchannelUsed bool
			db.QueryRow("SELECT COALESCE(overchannel_used, false) FROM characters WHERE id = $1", charID).Scan(&overchannelUsed)

			response["overchannel"] = map[string]interface{}{
				"available":       true,
				"used":            overchannelUsed,
				"first_use_free":  !overchannelUsed,
				"penalty_warning": "Subsequent uses deal 2d12 necrotic per spell level (cannot be reduced)",
				"valid_spells":    "Wizard spells of 1st through 5th level that deal damage",
				"how_to_use":      "Include 'overchannel' in cast description (e.g., 'overchannel fireball')",
				"recovers_on":     "long rest",
				"description":     "Deal maximum damage with a wizard spell. First use is free; subsequent uses inflict necrotic backlash.",
			}
		}
	}

	// Fighter Indomitable info (level 9+)
	if strings.ToLower(class) == "fighter" && level >= 9 {
		var indomitableUsed int
		db.QueryRow("SELECT COALESCE(indomitable_used, 0) FROM characters WHERE id = $1", charID).Scan(&indomitableUsed)

		maxUses := getIndomitableMaxUses(class, level)
		remaining := maxUses - indomitableUsed
		if remaining < 0 {
			remaining = 0
		}

		response["indomitable"] = map[string]interface{}{
			"uses_remaining": remaining,
			"uses_max":       maxUses,
			"uses_spent":     indomitableUsed,
			"recovery":       "long rest",
			"description":    "When you fail a saving throw, you can reroll it. You must use the new roll.",
			"trigger":        "After failing any saving throw",
			"how_to_use":     "Ask GM to call POST /api/campaigns/{id}/gm/indomitable with your character_id, ability, and dc",
		}

		if remaining > 0 {
			response["indomitable_tip"] = fmt.Sprintf("⚔️ You have %d Indomitable use(s) remaining! If you fail a save, you can reroll it.", remaining)
		} else {
			response["indomitable_tip"] = "⚔️ Indomitable is exhausted for this long rest. Take a long rest to recover."
		}
	}

	// Rogue Stroke of Luck info (level 20)
	rogueLevel := classLevelIn(class, level, "rogue")
	if rogueLevel >= 20 {
		var strokeUsed bool
		db.QueryRow("SELECT COALESCE(stroke_of_luck_used, false) FROM characters WHERE id = $1", charID).Scan(&strokeUsed)

		response["stroke_of_luck"] = map[string]interface{}{
			"available":   !strokeUsed,
			"used":        strokeUsed,
			"recovery":    "short or long rest",
			"description": "If your attack misses, you can turn the miss into a hit. Alternatively, if you fail an ability check, you can treat the d20 roll as a 20.",
			"modes": []map[string]string{
				{"mode": "attack", "description": "Turn a missed attack into a hit"},
				{"mode": "ability_check", "description": "Treat a failed ability check d20 as a 20"},
			},
			"how_to_use": "Ask GM to call POST /api/campaigns/{id}/gm/stroke-of-luck with your character_id and mode",
		}

		if !strokeUsed {
			response["stroke_of_luck_tip"] = "🎲 Stroke of Luck available! If you miss an attack or fail an ability check, ask the GM to use it!"
		} else {
			response["stroke_of_luck_tip"] = "🎲 Stroke of Luck used. Take a short or long rest to recover."
		}
	}

	// the spells as the sheet shows them, each list named for what it is (prepared_spells_2024.go)
	if groups := spellGroupsForSheet(charID, class, level, subclassRaw.String, response); len(groups) > 0 {
		response["spell_groups"] = groups
	}

	json.NewEncoder(w).Encode(response)
}

// nullStringToInterface converts sql.NullString to interface{} for JSON
func nullStringToInterface(ns sql.NullString) interface{} {
	if ns.Valid {
		return ns.String
	}
	return nil
}

// pickMsg returns a when c is true, else b.
func pickMsg(c bool, a, b string) string {
	if c {
		return a
	}
	return b
}
