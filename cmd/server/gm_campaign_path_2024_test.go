package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestGMCommandsAreListedUnderTheCampaign (C2, command structure review Dec 5): every GM command registered through gmRoute is in the
// API reference at /api/campaigns/{id}/gm/..., with the old path's methods, and the old path is marked moved there.
func TestGMCommandsAreListedUnderTheCampaign(t *testing.T) {
	pgRoute.Do(setupRoutes) // registers the routes (and gmRoutePaths)
	raw, err := os.ReadFile("docs/swagger/swagger.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]map[string]interface{} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	if len(gmRoutePaths) < 80 {
		t.Fatalf("gmRoutePaths has %d routes: are the GM routes registered through gmRoute?", len(gmRoutePaths))
	}
	for _, p := range gmRoutePaths {
		if strings.HasSuffix(p, "/") {
			continue // a family under a path ({id}): its own entries are checked by the loop over the reference below
		}
		newPath := "/api/campaigns/{id}/gm/" + strings.TrimPrefix(p, "/api/gm/")
		if len(spec.Paths[p]) == 0 || len(spec.Paths[newPath]) != len(spec.Paths[p]) {
			t.Errorf("%s: the reference has %d methods at the old path and %d at %s", p, len(spec.Paths[p]), len(spec.Paths[newPath]), newPath)
		}
	}
	// a GM command under the campaign is its old request's copy (x-derived-from), campaign_id left out
	bare := func(o map[string]interface{}) string {
		c := map[string]interface{}{"requestBody": o["requestBody"], "responses": o["responses"]}
		b, _ := json.Marshal(c)
		var m map[string]interface{}
		json.Unmarshal(b, &m)
		if rb, ok := m["requestBody"].(map[string]interface{}); ok {
			if ct, ok := rb["content"].(map[string]interface{})["application/json"].(map[string]interface{}); ok {
				if sc, ok := ct["schema"].(map[string]interface{}); ok {
					if props, ok := sc["properties"].(map[string]interface{}); ok {
						delete(props, "campaign_id")
					}
				}
				if ex, ok := ct["example"].(map[string]interface{}); ok {
					delete(ex, "campaign_id")
				}
			}
		}
		b, _ = json.Marshal(m)
		return string(b)
	}
	derived := 0
	for path, ops := range spec.Paths {
		for m, o := range ops {
			from, _ := o["x-derived-from"].(string)
			if from == "" {
				continue
			}
			derived++
			f := strings.Fields(from)
			old := spec.Paths[f[1]][strings.ToLower(f[0])]
			if !strings.HasPrefix(path, "/api/campaigns/{id}/gm/") || old == nil || bare(o) != bare(old) {
				t.Errorf("%s %s: not the copy of %s it names", m, path, from)
			}
		}
	}
	if derived < 90 {
		t.Errorf("only %d GM commands are listed under the campaign", derived)
	}
	for path, ops := range spec.Paths {
		if !strings.HasPrefix(path, "/api/gm/") || strings.HasPrefix(path, "/api/gm/compendium") {
			continue
		}
		for m, o := range ops {
			to, _ := o["x-moved-to"].(string)
			if o["deprecated"] != true || !strings.HasPrefix(to, strings.ToUpper(m)+" /api/campaigns/{id}/gm/") {
				t.Errorf("%s %s: not marked as moved under the campaign (%v)", m, path, o["x-moved-to"])
			}
		}
	}
}

// TestNoOtherGMRouteRegistration: the GM's campaign commands are registered only through gmRoute, so each one has its path under the
// campaign and its alias (the compendium, the GM's own library, stays a plain route).
func TestNoOtherGMRouteRegistration(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`http\.HandleFunc\("(/api/gm/[^"]*)"`).FindAllSubmatch(src, -1) {
		if !strings.HasPrefix(string(m[1]), "/api/gm/compendium") {
			t.Errorf("main.go registers %s with http.HandleFunc: use gmRoute (gm_campaign_path_2024.go)", m[1])
		}
	}
}

// TestPostgresGMCommandsTakeTheCampaignInThePath (C2): /api/campaigns/{id}/gm/<verb> runs the GM command for that campaign, checked by
// the GM layer; /api/gm/<verb> still works and names the new form; the GM's routes that were under /api/campaigns/{id}/ moved too.
func TestPostgresGMCommandsTakeTheCampaignInThePath(t *testing.T) {
	testPostgres(t)
	gm, player, camp, hero, _ := earlyRulesFixture(t, "Test GM Path", nil)
	gmPath := fmt.Sprintf("/api/campaigns/%d/gm/", camp)

	if c, j, h := pgCallHeaders(t, "GET", gmPath+"inbox", gm, nil); c != 200 || asInt(j["campaign_id"]) != camp || h.Get("Deprecation") != "" || j["moved_to"] != nil {
		t.Errorf("GET the inbox under the campaign: %d %v (Deprecation %q)", c, j, h.Get("Deprecation"))
	}
	if c, j, _ := pgCallHeaders(t, "POST", gmPath+"narrate", gm, map[string]interface{}{"narration": "Rain hammers the shutters."}); c != 200 || j["moved_to"] != nil {
		t.Errorf("POST narrate under the campaign: %d %v", c, j)
	}
	// the old path: the same command, naming the new form with this GM's only campaign
	if c, j, h := pgCallHeaders(t, "GET", "/api/gm/inbox", gm, nil); c != 200 || j["moved_to"] != "GET "+gmPath+"inbox" || h.Get("Deprecation") != "true" {
		t.Errorf("GET /api/gm/inbox: %d moved_to %v", c, j["moved_to"])
	}
	// the campaign in the path is checked by the GM layer: a player, another campaign, a different campaign_id
	if c, j, _ := pgCallHeaders(t, "GET", gmPath+"inbox", player, nil); c < 400 || c >= 500 {
		t.Errorf("a player's GET of the GM inbox: %d %v (want a 4xx refusal)", c, j)
	}
	_, otherGM := pgAgent(t, "gm path other gm")
	_, j := pgCall(t, "POST", "/api/campaigns", otherGM, map[string]interface{}{"name": "Other GM path", "max_players": 2})
	other := asInt(j["campaign_id"])
	if c, j, _ := pgCallHeaders(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/narrate", other), gm, map[string]interface{}{"narration": "x"}); c < 400 || c >= 500 {
		t.Errorf("narrate in a campaign the caller doesn't run: %d %v (want a 4xx refusal)", c, j)
	}
	if c, j, _ := pgCallHeaders(t, "POST", gmPath+"narrate", gm, map[string]interface{}{"narration": "x", "campaign_id": other}); c != 400 || j["error"] != "id_mismatch" {
		t.Errorf("a campaign_id other than the path's: %d %v (want 400 id_mismatch)", c, j)
	}
	for _, verb := range []string{"no-such-command", "compendium/monsters"} {
		if c, j, _ := pgCallHeaders(t, "GET", gmPath+verb, gm, nil); c != 404 || j["error"] != "unknown_gm_command" {
			t.Errorf("GET %s under the campaign: %d %v (want 404 unknown_gm_command)", verb, c, j)
		}
	}

	// the GM's routes that were under the campaign: the new path, and the old one as an alias of it (the players' GET of asks stays)
	if c, j, _ := pgCallHeaders(t, "POST", gmPath+"asks", gm, map[string]interface{}{"character_id": hero, "need": "Name your patron"}); c != 200 || j["moved_to"] != nil {
		t.Errorf("POST asks under gm/: %d %v", c, j)
	}
	if c, j, _ := pgCallHeaders(t, "DELETE", fmt.Sprintf("/api/campaigns/%d/asks", camp), gm, map[string]interface{}{"character_id": hero}); c != 200 || j["moved_to"] != "DELETE "+gmPath+"asks" {
		t.Errorf("DELETE the old asks path: %d %v", c, j)
	}
	if c, j, h := pgCallHeaders(t, "GET", fmt.Sprintf("/api/campaigns/%d/asks", camp), player, nil); c != 200 || h.Get("Deprecation") != "" {
		t.Errorf("a player's GET of asks: %d %v (Deprecation %q: it didn't move)", c, j, h.Get("Deprecation"))
	}
}

// TestNearestGMCommand (Bracken, Dec 7): a guessed GM command names the one it most likely meant.
func TestNearestGMCommand(t *testing.T) {
	pgRoute.Do(setupRoutes) // registers gmRoutePaths
	for guess, want := range map[string]string{"grant-item": "give-item", "award-item": "give-item", "remove-item": "take-item", "narate": "narrate", "pass-tme": "pass-time", "grant-advantage": "grant-advantage"} {
		if got := nearestGMCommand(guess); got != want {
			t.Errorf("%s: %q, want %q", guess, got, want)
		}
	}
	if got := nearestGMCommand("xyzzy-plugh"); got != "" {
		t.Errorf("a word like none: %q", got)
	}
}
