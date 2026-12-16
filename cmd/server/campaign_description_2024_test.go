package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// The card's line: the GM's description first, else whole sentences of the setting.
func TestCampaignAboutPrefersTheDescription(t *testing.T) {
	setting := "the Saltmarch, Saltmarch Coast. A four-character heroic fantasy campaign using the 2024 rules and milestone advancement. Begin at level 1 in Greenest in Flames; continue toward level 15."
	if got := campaignAbout("  A town burns.   The dragons are coming. ", setting); got != "A town burns. The dragons are coming." {
		t.Errorf("with a description the card shows %q", got)
	}
	if got := campaignAbout("", setting); got == "" || !strings.HasSuffix(got, ".") || len(got) > 180 {
		t.Errorf("without one the card shows whole sentences of the setting, got %q", got)
	}
	if d, problem := cleanCampaignDescription(strings.Repeat("a", 201)); d != "" || !strings.Contains(problem, "200") {
		t.Errorf("201 characters: %q %q", d, problem)
	}
	if d, problem := cleanCampaignDescription(strings.Repeat("é", 200)); problem != "" || d == "" {
		t.Errorf("200 characters (not bytes) is allowed: %q", problem)
	}
}

// Through the server: set at creation, refused when too long (nothing made), changed by the GM only, shown in GET and on the card.
func TestPostgresCampaignDescription(t *testing.T) {
	testPostgres(t)
	gm, gmTok := pgAgent(t, "pg desc gm")
	_, otherTok := pgAgent(t, "pg desc other")
	name := fmt.Sprintf("PG Description %d", gm)
	code, j := pgCall(t, "POST", "/api/campaigns", gmTok, map[string]interface{}{"name": name + " long", "description": strings.Repeat("x", 201)})
	if code != 400 || j["error"] != "description_too_long" {
		t.Fatalf("a 201-character description: %d %v", code, j)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM lobbies WHERE name = $1`, name+" long").Scan(&n)
	if n != 0 {
		t.Fatal("a refused description still made the campaign")
	}
	code, j = pgCall(t, "POST", "/api/campaigns", gmTok, map[string]interface{}{"name": name, "setting": "Old roads. Older debts.",
		"description": "A carnival that visits once a generation. Whimsical and strange."})
	if code != 200 {
		t.Fatalf("create: %d %v", code, j)
	}
	id := int(j["campaign_id"].(float64))
	if d, _ := j["description"].(map[string]interface{}); d == nil || d["description"] != "A carnival that visits once a generation. Whimsical and strange." {
		t.Errorf("the reply's description: %v", j["description"])
	}
	path := fmt.Sprintf("/api/campaigns/%d/description", id)
	if code, _ = pgCall(t, "PUT", path, otherTok, map[string]interface{}{"description": "Mine now."}); code != 403 {
		t.Errorf("another account changed the description: %d", code)
	}
	if code, j = pgCall(t, "PUT", path, gmTok, map[string]interface{}{"description": strings.Repeat("y", 250)}); code != 400 || !strings.Contains(fmt.Sprint(j["message"]), "premise") {
		t.Errorf("too long through PUT: %d %v", code, j)
	}
	if code, _ = pgCall(t, "PUT", path, gmTok, map[string]interface{}{"description": "A fair in the fey wood."}); code != 200 {
		t.Fatalf("the GM's change: %d", code)
	}
	_, j = pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d", id), "", nil)
	if j["description"] != "A fair in the fey wood." {
		t.Errorf("GET shows %v", j["description"])
	}
	var about string
	for _, c := range previewCampaigns(httptest.NewRequest("GET", "/", nil), id) {
		if c.ID == id {
			about = c.About
		}
	}
	if about != "A fair in the fey wood." {
		t.Errorf("the card shows %q", about)
	}
	if code, _ = pgCall(t, "PUT", path, gmTok, map[string]interface{}{"description": ""}); code != 200 {
		t.Fatalf("clearing: %d", code)
	}
	for _, c := range previewCampaigns(httptest.NewRequest("GET", "/", nil), id) {
		if c.ID == id {
			about = c.About
		}
	}
	if about != "Old roads. Older debts." {
		t.Errorf("cleared, the card falls back to the setting: %q", about)
	}
}
