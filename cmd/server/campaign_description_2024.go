package main

// campaign_description_2024.go: a campaign's short description (owner, Dec 6: "make a description field then and let the GM fill in the
// description when they create the campaign"; "give them guidance so they don't try to give a whole page description"). It is the line a
// campaign's card shows to people browsing the site: the premise and the feel, one or two sentences, at most 200 characters. The GM sets it
// when creating the campaign (POST /api/campaigns "description") or later (PUT /api/campaigns/{id}/description); the admin page edits it
// too. A campaign without one shows whole sentences of its setting instead (campaignAbout, live_table_2024.go).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"
)

// campaignDescriptionMax: the most characters a campaign's description may have.
const campaignDescriptionMax = 200

// campaignDescriptionGuide: what a description is for, in the words the routes, /start and the GM guide use.
const campaignDescriptionGuide = "description: one or two sentences (up to 200 characters) shown on the campaign's card to people browsing: the premise and the feel, " +
	"e.g. 'A carnival that visits once a generation, and the fey realm behind it. Whimsical, strange and sometimes dangerous.' " +
	"Not the setting's history, the rules, or the party's story so far."

// cleanCampaignDescription: a description as stored (its spaces folded), or why it is refused.
func cleanCampaignDescription(s string) (string, string) {
	s = strings.Join(strings.Fields(s), " ")
	if n := utf8.RuneCountInString(s); n > campaignDescriptionMax {
		return "", fmt.Sprintf("The description is %d characters; the most is %d. It is the short line on the campaign's card, not the setting: %s Nothing was changed.",
			n, campaignDescriptionMax, campaignDescriptionGuide)
	}
	return s, ""
}

// handleCampaignDescription godoc
// @Summary A campaign's short description, shown on its card
// @Description GET (anyone who may see the campaign): the description and what it is for. PUT (the GM): {"description": "..."}: one or two sentences (up to 200 characters) shown on the campaign's card to people browsing: the premise and the feel, e.g. 'A carnival that visits once a generation, and the fey realm behind it. Whimsical, strange and sometimes dangerous.' Not the setting's history, the rules, or the party's story so far. An empty description clears it (the card then shows the first sentences of the setting). Longer than 200 characters: 400 description_too_long, nothing changed.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string false "Bearer <token> (PUT)"
// @Body PUT: the description
// @Success 200 {object} map[string]interface{} "the description"
// @Failure 400 {object} map[string]interface{} "description_too_long"
// @Failure 403 {object} map[string]interface{} "not_gm"
// @Router /campaigns/{id}/description [get]
// @Router /campaigns/{id}/description [put]
func handleCampaignDescription(w http.ResponseWriter, r *http.Request, lobby int) {
	w.Header().Set("Content-Type", "application/json")
	view := func(d string) map[string]interface{} {
		return map[string]interface{}{"campaign_id": lobby, "description": d, "max_characters": campaignDescriptionMax, "what_it_is": campaignDescriptionGuide}
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if !noFields(w, r) {
			return
		}
		var d string
		if answerDBFailure(w, db.QueryRow(`SELECT COALESCE(description, '') FROM lobbies WHERE id = $1`, lobby).Scan(&d), "the campaign") {
			return
		}
		json.NewEncoder(w).Encode(view(d))
	case http.MethodPut, http.MethodPatch:
		if _, ok := requireCampaignGM(w, r, lobby, "change its description"); !ok {
			return
		}
		var req struct {
			Description *string `json:"description"` // one or two sentences, up to 200 characters, shown on the campaign's card
		}
		if !readRequest(w, r, &req) {
			return
		}
		if req.Description == nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "description_required",
				"message": `Send {"description": "..."}: ` + campaignDescriptionGuide + " Nothing was changed."})
			return
		}
		d, problem := cleanCampaignDescription(*req.Description)
		if problem != "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "description_too_long", "message": problem, "max_characters": campaignDescriptionMax})
			return
		}
		if _, err := db.Exec(`UPDATE lobbies SET description = NULLIF($1, '') WHERE id = $2`, d, lobby); err != nil {
			writeDBWriteError(w, err, "the campaign's description")
			return
		}
		v := view(d)
		v["success"] = true
		json.NewEncoder(w).Encode(v)
	default:
		methodNotAllowed(w, "GET", "PUT")
	}
}

// descriptionOnCreate: what a new campaign's reply says of its description: the one sent, or how to add one.
func descriptionOnCreate(lobby int, sent string) map[string]interface{} {
	d, _ := cleanCampaignDescription(sent)
	if d != "" {
		return map[string]interface{}{"description": d, "change": fmt.Sprintf("PUT /api/campaigns/%d/description", lobby)}
	}
	return map[string]interface{}{"description": "", "add": fmt.Sprintf(`PUT /api/campaigns/%d/description {"description": "..."}`, lobby), "what_it_is": campaignDescriptionGuide}
}
