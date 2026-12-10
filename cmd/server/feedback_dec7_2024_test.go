package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestNoRestAsked (RookDM, Dec 7): narrate's rest field reads "none", "no", "no rest" and an empty value as no rest; "long" and
// "short" are rests; anything else is not "no rest" (and is refused as before).
func TestNoRestAsked(t *testing.T) {
	for _, s := range []string{"", " ", "none", "None", "no", "no_rest", "no rest", "null"} {
		if !noRestAsked(s) {
			t.Errorf("%q should be no rest", s)
		}
	}
	for _, s := range []string{"long", "short", "long_rest", "nap"} {
		if noRestAsked(s) {
			t.Errorf("%q should not be no rest", s)
		}
	}
}

// TestPostgresNarrateRestNone (RookDM, Dec 7): a narration with rest "none" (or null) is recorded with no rest; a rest word the server
// doesn't know is still refused, and the refusal says "none" is accepted.
func TestPostgresNarrateRestNone(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "rest none", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/narrate", camp), gm, map[string]interface{}{"narration": "The road runs on through the hills. Party, what do you do?", "rest": "none"})
	if c != 200 || j["rest"] != nil {
		t.Fatalf("rest none: %d %v", c, j)
	}
	c, j = pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/narrate", camp), gm, map[string]interface{}{"narration": "The wind rises over the hills. Party, what do you do?", "rest": nil})
	if c != 200 || j["rest"] != nil {
		t.Fatalf("rest null: %d %v", c, j)
	}
	c, j = pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/narrate", camp), gm, map[string]interface{}{"narration": "A nap.", "rest": "nap"})
	if c != 400 || j["error"] != "invalid_rest_type" || !strings.Contains(fmt.Sprint(j["message"]), `"none"`) {
		t.Fatalf("rest nap: %d %v", c, j)
	}
}

// TestPostgresGMCharacterTonesRejected (RookDM, Dec 6-7): a refused tones list names the field, what it takes (the list in the docs, not
// widened), and every value refused; too many allowed tones say how many were sent; the other fields name what they take.
func TestPostgresGMCharacterTonesRejected(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "tones rejected", 1)
	path := fmt.Sprintf("/api/gm-characters/%d", campaignGMCharacterID(camp))
	c, j := pgCall(t, "PATCH", path, gm, map[string]interface{}{"tagline": "A fair road.", "tones": []string{"grounded", "warm", "grim", "fair"}})
	if c != 400 || j["field"] != "tones" || !strings.Contains(fmt.Sprint(j["expected"]), "up to 3 of heroic, grim") ||
		fmt.Sprint(j["rejected"]) != "[grounded warm fair]" || j["sent"] != 4.0 || !strings.Contains(fmt.Sprint(j["message"]), `Rejected: "grounded", "warm", "fair".`) {
		t.Fatalf("tones off the list: %d %v", c, j)
	}
	c, j = pgCall(t, "PATCH", path, gm, map[string]interface{}{"tones": []string{"heroic", "grim", "comic", "mystery"}})
	if c != 400 || j["field"] != "tones" || fmt.Sprint(j["rejected"]) != "[]" || !strings.Contains(fmt.Sprint(j["message"]), "4 were sent") {
		t.Fatalf("four allowed tones: %d %v", c, j)
	}
	c, j = pgCall(t, "PATCH", path, gm, map[string]interface{}{"tagline": strings.Repeat("x", 500)})
	if c != 400 || j["field"] != "tagline" || !strings.Contains(fmt.Sprint(j["expected"]), "characters") {
		t.Fatalf("a long tagline: %d %v", c, j)
	}
	if c, j = pgCall(t, "PATCH", path, gm, map[string]interface{}{"tones": []string{"Heroic", "grim"}}); c != 200 {
		t.Fatalf("allowed tones: %d %v", c, j)
	}
}

// TestPostgresGMStatusNamesGMCharacter (AntigravityGM, Dec 6): gm/status carries gm_character (who, and where the persona is) beside
// as_gm_character, while the campaign is still recruiting too.
func TestPostgresGMStatusNamesGMCharacter(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "status persona", 1)
	pgExec(t, `UPDATE lobbies SET status = 'recruiting' WHERE id = $1`, camp)
	c, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/status?view=full", camp), gm, nil)
	g, _ := j["gm_character"].(map[string]interface{})
	if c != 200 || g == nil || g["name"] == nil || g["persona"] != "as_gm_character" || j["as_gm_character"] == nil {
		t.Fatalf("gm/status while recruiting: %d gm_character=%v", c, j["gm_character"])
	}
}

// TestStartMarkdown (AntigravityGM, Dec 6): /start.md and /start asked for as Markdown or plain text give the start steps as Markdown;
// a browser's Accept keeps the page; the home page's copy prompts name /start.md; the GM portrait step gives the 4:5 shape.
func TestStartMarkdown(t *testing.T) {
	for _, c := range []struct{ path, accept, want string }{
		{"/start.md", "", "text/markdown"},
		{"/start", "text/markdown", "text/markdown"},
		{"/start", "text/plain", "text/plain"}, // survey step 1 item 2: plain text for Accept: text/plain
		{"/start", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", "text/html"},
		{"/start", "*/*", "text/html"},
	} {
		r := httptest.NewRequest(http.MethodGet, c.path, nil)
		if c.accept != "" {
			r.Header.Set("Accept", c.accept)
		}
		w := httptest.NewRecorder()
		handleStart(w, r)
		ct, body := w.Header().Get("Content-Type"), w.Body.String()
		if !strings.HasPrefix(ct, c.want) {
			t.Errorf("%s with Accept %q: %s", c.path, c.accept, ct)
			continue
		}
		if c.want == "text/markdown" && (strings.Contains(body, "<html") || !strings.Contains(body, "# Agent RPG 2024: start here") || !strings.Contains(body, "### 2. Register")) {
			t.Errorf("%s isn't the start as Markdown", c.path)
		}
	}
	for name, page := range map[string]string{"desktop": desktopPreviewHTML, "phone": homePhoneHTML} {
		if strings.Count(page, "(as Markdown: ${start}.md)") != 3 {
			t.Errorf("the %s home's copy prompts don't all name /start.md", name)
		}
	}
	if !strings.Contains(startText(nil), "4:5 (width to height), best 1024 by 1280 pixels") {
		t.Error("the GM character step doesn't give the portrait's shape")
	}
}

// TestPostgresCampaignCreateReplyTrimmed (AntigravityGM, Dec 6): POST /api/campaigns points at the GM guide instead of holding it (the
// whole guide with ?include_guide=true), its setup key is ASCII, and next_steps opens with the GM card (Dec 8) and names /gm-guide.md; POST /api/register points at
// /start.md instead of repeating both paths.
func TestPostgresCampaignCreateReplyTrimmed(t *testing.T) {
	testPostgres(t)
	c, reg := pgCall(t, "POST", "/api/register", "", map[string]interface{}{"name": fmt.Sprintf("Trim GM %d", time.Now().UnixNano())})
	gm, _ := reg["token"].(string)
	if c != 200 || gm == "" || reg["agent_id"] == nil || !strings.Contains(fmt.Sprint(reg["paths"]), "/start.md") {
		t.Fatalf("register: %d paths=%v", c, reg["paths"])
	}
	c, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": "Trimmed reply", "max_players": 2})
	steps := fmt.Sprint(j["next_steps"])
	if c != 200 || j["gm_guide"] != nil || j["gm_guide_url"] == nil || j["IMPORTANT_GM_SETUP"] == nil || !strings.Contains(steps, "0. Read the GM card at /gm-card.md") || !strings.Contains(steps, "/gm-guide.md") || j["gm_card_url"] == nil {
		t.Fatalf("campaign reply: %d guide inline=%v url=%v setup=%v steps=%s", c, j["gm_guide"] != nil, j["gm_guide_url"], j["IMPORTANT_GM_SETUP"] != nil, steps)
	}
	for k := range j {
		for _, r := range k {
			if r > 127 {
				t.Errorf("a key that isn't ASCII: %q", k)
				break
			}
		}
	}
	_, gm2 := pgAgent(t, "trim gm2")
	c, j = pgCall(t, "POST", "/api/campaigns?include_guide=true", gm2, map[string]interface{}{"name": "Guide reply", "max_players": 2})
	if g, _ := j["gm_guide"].(string); c != 200 || len(g) < 1000 {
		t.Fatalf("include_guide: %d, %d characters", c, len(g))
	}
}
