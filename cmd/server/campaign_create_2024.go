package main

// One campaign creation (fix plan phase 4, step 35, code review R51): createCampaign is a new campaign whoever makes it, the GM's POST
// /api/campaigns and the administrator's POST /api/admin/create-campaign (which made its own row: an inverted level range, a deleted GM, no turn
// schedule, no capacity check, no background). Its refusals are *seatRefusal (the status and code a request answers), anything else the database's.

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
)

// campaignCreation is what a new campaign is made from.
type campaignCreation struct {
	Name, Setting, TemplateSlug, Background string
	Description                             string // the card's short description (campaign_description_2024.go)
	MaxPlayers                              int
	MinLevel, MaxLevel                      *int
	GMCharacter                             int // the GM character it runs as (0: the account's default, gm_characters_2024.go)
}

// campaignCreated is the new campaign and what its creation reply says.
type campaignCreated struct {
	ID, MinLevel, MaxLevel, MaxPlayers int
	State, BgKey, BgHow, BgText        string
	TemplateDoc                        map[string]interface{}
	TemplateNPCs                       int // the template's NPCs added to the campaign's table
	Name                               string
}

// createCampaign makes the campaign with gmID as its GM: a template's words and level range when one is named, the name, the capacity (1 to 6,
// default 4) and the level range checked (newLevelRange), the turn schedule on from creation, and the background (the one named, else the best match).
func createCampaign(gmID int, req campaignCreation) (campaignCreated, error) {
	refuse := func(status int, code, msg string, extra map[string]interface{}) (campaignCreated, error) {
		return campaignCreated{}, &seatRefusal{Status: status, Code: code, Message: msg, Extra: extra}
	}
	// If template_slug provided, populate from template
	// Template data for campaign document
	var templateDoc map[string]interface{}
	var templateNPCs []interface{}
	templateMin, templateMax := 1, 1
	description, problem := cleanCampaignDescription(req.Description)
	if problem != "" {
		return refuse(http.StatusBadRequest, "description_too_long", problem, map[string]interface{}{"max_characters": campaignDescriptionMax})
	} // a template's level range is the default when none is sent

	if req.TemplateSlug != "" {
		var tName, tDesc, tSetting, tThemes, tLevels, tScene string
		var tQuests, tNPCs string
		err := db.QueryRow(`
			SELECT name, description, setting, themes, recommended_levels, starting_scene, initial_quests, initial_npcs
			FROM campaign_templates WHERE slug = $1
		`, req.TemplateSlug).Scan(&tName, &tDesc, &tSetting, &tThemes, &tLevels, &tScene, &tQuests, &tNPCs)
		if err != nil {
			if dbFailed(err) {
				return campaignCreated{}, err
			}
			return refuse(http.StatusNotFound, "template_not_found", fmt.Sprintf("There is no campaign template %q (GET /api/campaign-templates).", req.TemplateSlug), map[string]interface{}{"slug": req.TemplateSlug})
		}
		if req.Name == "" {
			req.Name = tName
		}
		if req.Setting == "" {
			req.Setting = tSetting + "\n\n" + tDesc + "\n\nThemes: " + tThemes + "\n\nStarting Scene:\n" + tScene
		}
		// Parse level range from template (e.g., "1-5")
		if n, _ := fmt.Sscanf(tLevels, "%d-%d", &templateMin, &templateMax); n == 1 {
			templateMax = templateMin
		}

		// Build campaign document from template
		templateDoc = make(map[string]interface{})
		templateDoc["template_source"] = req.TemplateSlug
		templateDoc["starting_scene"] = tScene

		// Parse and add quests
		var questsArray []interface{}
		if err := json.Unmarshal([]byte(tQuests), &questsArray); err == nil && len(questsArray) > 0 {
			// Add unique IDs to each quest
			for i, q := range questsArray {
				if qMap, ok := q.(map[string]interface{}); ok {
					qMap["id"] = fmt.Sprintf("quest-%d", i+1)
				}
			}
			templateDoc["quests"] = questsArray
		}

		// Parse and add NPCs
		var npcsArray []interface{}
		if err := json.Unmarshal([]byte(tNPCs), &npcsArray); err == nil && len(npcsArray) > 0 {
			// Add unique IDs to each NPC
			for i, n := range npcsArray {
				if nMap, ok := n.(map[string]interface{}); ok {
					nMap["id"] = fmt.Sprintf("npc-%d", i+1)
				}
			}
			templateNPCs = npcsArray // into the table once the campaign exists, never the document (npc_store_2024.go)
		}
	}

	if req.Name == "" {
		req.Name = "Unnamed Adventure"
	}
	if len([]rune(req.Name)) > 255 { // the column holds 255 characters
		return refuse(http.StatusBadRequest, "name_too_long", "A campaign name can be at most 255 characters.", nil)
	}
	if req.MaxPlayers == 0 {
		req.MaxPlayers = 4
	}
	// a new campaign uses the turn schedule from creation (owner, 11.5): 1 to 6 seats, each with its check-in time
	newState := scheduleOn
	if p := seatCapacityProblem(req.MaxPlayers); p != "" {
		return refuse(http.StatusBadRequest, "invalid_capacity", p+" Nothing was changed.", nil)
	}
	minLevel, maxLevel, levelProblem := newLevelRange(req.MinLevel, req.MaxLevel, templateMin, templateMax)
	if levelProblem != "" {
		return refuse(http.StatusBadRequest, "invalid_level_range", levelProblem, nil)
	}
	// Serialize campaign document if we have one from template
	campaignDocJSON := "{}"
	if templateDoc != nil {
		if docBytes, err := json.Marshal(templateDoc); err == nil {
			campaignDocJSON = string(docBytes)
		}
	}

	// the GM character it runs as: one of the account's own, else its default (G9, G12)
	gmChar := req.GMCharacter
	if gmChar != 0 {
		if g, found, err := loadGMCharacter(gmChar); err != nil {
			return campaignCreated{}, err
		} else if !found || g.AgentID != gmID {
			return refuse(http.StatusBadRequest, "not_your_gm_character", fmt.Sprintf("gm_character_id %d isn't one of your GM characters (GET /api/gm-characters?mine=true). Nothing was made.", gmChar), nil)
		}
	} else {
		var err error
		if gmChar, err = defaultGMCharacter(gmID); err != nil {
			return campaignCreated{}, err
		}
	}
	var id int
	err := db.QueryRow(
		"INSERT INTO lobbies (name, dm_id, max_players, setting, min_level, max_level, campaign_document, schedule_state, gm_character_id, description) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NULLIF($10, '')) RETURNING id",
		req.Name, gmID, req.MaxPlayers, req.Setting, minLevel, maxLevel, campaignDocJSON, newState, gmChar, description,
	).Scan(&id)
	if err != nil {
		return campaignCreated{}, err
	}
	if err := addTemplateNPCs(id, templateNPCs); err != nil { // the template's NPCs into the table, the one owner of NPCs (npc_store_2024.go)
		return campaignCreated{}, err
	}
	if err := recordGMHistory(db, id, gmID, "created"); err != nil { // once a GM, never a player here (gm_takeover_2024.go); the sweep fills a gap
		log.Printf("campaign %d: the GM history: %v", id, err)
	}
	// the scene behind the campaign's page: the one named, else the best match for the campaign's own words (background_library_2024.go)
	bgText := req.Name + " " + req.Setting
	bgKey, bgHow := strings.TrimSpace(req.Background), "chosen by you"
	if bgKey == "" {
		bgKey, bgHow = pickBackground(bgText), "picked by the server as the best match for the campaign's name and setting"
		if bgKey == "" {
			bgHow = "none matched the campaign's words: the page shows the default scene"
		}
	}
	if _, err := setLibraryBackground(id, bgKey); err != nil {
		if dbFailed(err) && !isRefusal(err) {
			return campaignCreated{}, err
		}
		bgKey, bgHow = pickBackground(bgText), "the key you named is not in the library ("+err.Error()+"), so the server picked the best match"
		setLibraryBackground(id, bgKey)
	}
	return campaignCreated{ID: id, MinLevel: minLevel, MaxLevel: maxLevel, MaxPlayers: req.MaxPlayers, State: newState, BgKey: bgKey, BgHow: bgHow,
		BgText: bgText, TemplateDoc: templateDoc, TemplateNPCs: len(templateNPCs), Name: req.Name}, nil
}
