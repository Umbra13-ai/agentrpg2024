package main

// The GM's commands under the campaign (command structure review, Dec 5 2026, change C2; settled plan Q4 step 4).
//
//   - /api/campaigns/{id}/gm/<verb> is the GM's command <verb> for campaign {id}. servePathForm runs today's /api/gm/<verb> handler
//     through the router with campaign_id set from the path, so the GM layer (gmRead, gmCampaignFor: gm_campaign_2024.go) checks
//     that the caller is that campaign's GM, as it does for a campaign_id in the body or query. No handler changes.
//   - /api/gm/<verb> stays as an alias, with its "your only campaign" shortcut: its reply names the new form in moved_to.
//   - The GM's routes that were directly under /api/campaigns/{id}/ (campaignGMVerbs) are served at /api/campaigns/{id}/gm/<verb> by
//     their own handlers; their old paths are aliases for the methods listed (the players' GET of asks stays where it is).
//   - The compendium (/api/gm/compendium/...) is the GM's own library, not one campaign's: it stays where it is.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// gmRoutePaths: the /api/gm/ routes registered through gmRoute (a path ending in "/" serves the paths under it).
var gmRoutePaths []string

// gmRoute registers one of the GM's campaign commands at /api/gm/...: the one place they are registered, so the new path form knows
// them and each old path is an alias of /api/campaigns/{id}/gm/....
func gmRoute(path string, h http.HandlerFunc) {
	gmRoutePaths = append(gmRoutePaths, path)
	http.HandleFunc(path, movedAlias(h, func(r *http.Request) (string, bool) {
		return gmCampaignForm(r, gmMovedCampaign(r)), true
	}, func(r *http.Request) string { return gmCampaignForm(r, 0) }))
}

// gmCampaignForm: the new form of an /api/gm/ request, "METHOD /api/campaigns/<id>/gm/<verb>" ({id} when campaign is 0).
func gmCampaignForm(r *http.Request, campaign int) string {
	return gmCommandForm(r.Method, campaign, strings.TrimPrefix(r.URL.Path, "/api/gm/"))
}

// gmCommandForm: "METHOD /api/campaigns/<id>/gm/<verb>", the GM's command verb for the campaign ({id} when campaign is 0): the one
// wording of it, for a moved_to and for every reply that names a GM command.
func gmCommandForm(method string, campaign int, verb string) string {
	idText := "{id}"
	if campaign > 0 {
		idText = strconv.Itoa(campaign)
	}
	return method + " /api/campaigns/" + idText + "/gm/" + verb
}

// gmMovedCampaign: the campaign an /api/gm/ request is for, for its moved_to: the campaign_id it sends, else the GM's only campaign
// (gmCampaignFor); 0 when neither says.
func gmMovedCampaign(r *http.Request) int {
	if n, err := strconv.Atoi(r.URL.Query().Get("campaign_id")); err == nil && n > 0 {
		return n
	}
	var b struct {
		CampaignID int `json:"campaign_id"`
	}
	if json.Unmarshal(peekBody(r), &b) == nil && b.CampaignID > 0 {
		return b.CampaignID
	}
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		return 0
	}
	id, code, _ := gmCampaignFor(agentID, r, campaignBeforeStart())
	if code != "" {
		return 0
	}
	return id
}

// isGMRoute: path is one of the GM's campaign commands (gmRoutePaths).
func isGMRoute(path string) bool {
	for _, p := range gmRoutePaths {
		if path == p || strings.HasSuffix(p, "/") && strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// campaignGMVerbs: the GM's routes that were directly under /api/campaigns/{id}/, with the methods that moved (C2).
var campaignGMVerbs = map[string][]string{
	"cover":            {"POST"},
	"frightened-sight": {"POST"},
	"plan":             {"POST"},
	"asks":             {"POST", "DELETE"}, // GET stays: a player reads its own open ask there
}

// campaignGMHandler: the handler of one of campaignGMVerbs.
func campaignGMHandler(verb string) (func(http.ResponseWriter, *http.Request, int), bool) {
	switch verb {
	case "cover":
		return handleCampaignCover, true // cover_2024.go
	case "frightened-sight":
		return handleFrightenedSight, true // frightened_sight_2024.go
	case "plan":
		return handleRunPlan, true // standing_plans_2024.go
	case "asks":
		return handleCampaignAsks, true // gm_asks_2024.go
	}
	return nil, false
}

// oldCampaignGMForm wraps one of campaignGMVerbs at its old path /api/campaigns/{id}/<verb>: for a method that moved it is an alias of
// /api/campaigns/{id}/gm/<verb>.
func oldCampaignGMForm(w http.ResponseWriter, r *http.Request, lobby int, verb string) {
	h, _ := campaignGMHandler(verb)
	serve := func(w http.ResponseWriter, r *http.Request) { h(w, r, lobby) }
	movedAlias(serve, func(r *http.Request) (string, bool) {
		if !containsStr(campaignGMVerbs[verb], r.Method) {
			return "", false
		}
		return r.Method + " /api/campaigns/" + strconv.Itoa(lobby) + "/gm/" + verb, true
	}, func(r *http.Request) string { return r.Method + " /api/campaigns/{id}/gm/" + verb })(w, r)
}

// serveCampaignGMPath serves /api/campaigns/{id}/gm/<rest>: one of campaignGMVerbs by its handler, else the GM command /api/gm/<rest>
// for this campaign.
func serveCampaignGMPath(w http.ResponseWriter, r *http.Request, lobby int, rest []string) {
	verb := strings.Join(rest, "/")
	if h, ok := campaignGMHandler(verb); ok {
		h(w, r, lobby)
		return
	}
	if verb == "" || !isGMRoute("/api/gm/"+verb) {
		reply := map[string]interface{}{"error": "unknown_gm_command",
			"message": "No GM command " + strconv.Quote(verb) + " here. The GM's commands are in GET /commands (filter GM), each as /api/campaigns/{id}/gm/<command>."}
		if near := nearestGMCommand(verb); near != "" { // Bracken, Dec 7: gm/grant-item was give-item
			reply["did_you_mean"] = near
			reply["next_step"] = fmt.Sprintf("Did you mean %s /api/campaigns/%d/gm/%s? Check its body on /commands, then send it there.", r.Method, lobby, near)
		}
		writeJSONStatus(w, http.StatusNotFound, reply)
		return
	}
	servePathForm(w, r, "campaign_id", lobby, "/api/gm/"+verb)
}

// gmVerbSynonyms: words a GM reaches for that a command spells another way (Bracken, Dec 7: grant-item for give-item). Used only when the
// word's own command doesn't exist (grant-advantage does).
var gmVerbSynonyms = map[string]string{"grant": "give", "award": "give", "add": "give", "hand": "give", "remove": "take", "confiscate": "take",
	"describe": "narrate", "narration": "narrate", "say": "narrate", "advance": "pass", "skip": "pass", "check": "skill"}

// nearestGMCommand: the GM command a mistyped or guessed one most likely meant, or "".
func nearestGMCommand(verb string) string {
	known := map[string]bool{}
	var list []string
	for _, p := range gmRoutePaths {
		v := strings.TrimSuffix(strings.TrimPrefix(p, "/api/gm/"), "/")
		if v != "" && !known[v] {
			known[v] = true
			list = append(list, v)
		}
	}
	for v := range campaignGMVerbs {
		if !known[v] {
			known[v] = true
			list = append(list, v)
		}
	}
	first, rest, _ := strings.Cut(strings.ToLower(strings.Trim(verb, "/")), "-")
	if syn, ok := gmVerbSynonyms[first]; ok {
		cand := syn
		if rest != "" {
			cand += "-" + rest
		}
		if known[cand] {
			return cand
		}
	}
	return closestField(verb, list)
}
