package main

// Story-flow plan stage 6: "what's true right now", one block in a player's my-turn (full and short) and the GM's scene brief.

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// pgPublicPage: a public page of the site as anyone reads it (no token).
func pgPublicPage(t *testing.T, path string) string {
	t.Helper()
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	b, _ := io.ReadAll(w.Result().Body)
	return string(b)
}

func TestPostgresRightNowAgreesAndLeaksNothing(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "rightnow", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	// who is present: a met NPC is shown; a prepared NPC, a name with no NPC record and a met NPC not in the scene are not
	stamp := testStamp()
	met, prep, absent, untracked := fmt.Sprintf("RNMET%d Old Hesk", stamp), fmt.Sprintf("RNPREP%d the Veiled Toll-Keeper", stamp),
		fmt.Sprintf("RNABSENT%d Mother Ilse", stamp), fmt.Sprintf("RNSECRET%d the ferryman's twin", stamp)
	for name, state := range map[string]string{met: "met", prep: "prepared", absent: "met"} {
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/campaign/npcs", camp), gm, map[string]interface{}{"name": name, "state": state}); c != 200 && c != 201 {
			t.Fatalf("NPC %s: %d %v", name, c, j)
		}
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/scene", camp), gm, map[string]interface{}{"place": "the north bank of the Brask", "travel": "two hours from the ferry",
		"members": []string{fmt.Sprint(chars[0]), met, strings.ToLower(prep), untracked}}); c != 200 {
		t.Fatalf("scene: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/party-card", camp), toks[0], map[string]interface{}{"field": "food_line", "value": "Ann carries the bread, Ben the water"}); c != 200 || j["applied"] != true {
		t.Fatalf("the party card's food line: %d %v", c, j)
	}
	wantA := fmt.Sprintf("RNWANT%d to learn who paid the toll-keeper", testStamp())
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/profile", chars[0]), toks[0], map[string]interface{}{"want": wantA}); c != 200 {
		t.Fatalf("A's want: %d %v", c, j)
	}
	choice := fmt.Sprintf("RNCHOICE%d Ford the river or wait for the ferry?", testStamp())
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/open-choice", camp), gm, map[string]interface{}{"text": choice}); c != 200 {
		t.Fatalf("open choice: %d %v", c, j)
	}
	view := func(tok, q string) map[string]interface{} {
		_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d%s", camp, q), tok, nil)
		return mt
	}
	rightNow := func(m map[string]interface{}) map[string]interface{} {
		v, _ := m["right_now"].(map[string]interface{})
		if v == nil {
			t.Fatalf("no right_now in %v", m)
		}
		return v
	}
	aFull, aShort, bFull, bShort := view(toks[0], ""), view(toks[0], "&view=short"), view(toks[1], ""), view(toks[1], "&view=short")
	_, brief := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/scene-brief", camp), gm, nil)
	g := rightNow(brief)

	// the shared part is the same in every view
	for _, k := range []string{"story_time", "place", "travel", "present", "party_laws", "party_food_line", "party_food_sharing"} {
		want := fmt.Sprint(g[k])
		for name, m := range map[string]map[string]interface{}{"A full": aFull, "A short": aShort, "B full": bFull, "B short": bShort} {
			if got := fmt.Sprint(rightNow(m)[k]); got != want {
				t.Errorf("%s's right_now %s = %q, the GM's %q", name, k, got, want)
			}
		}
	}
	if !strings.Contains(fmt.Sprint(g["place"]), "north bank of the Brask") || !strings.HasPrefix(fmt.Sprint(g["story_time"]), "Day ") ||
		!strings.Contains(fmt.Sprint(g["party_food_line"]), "Ben the water") {
		t.Errorf("the shared part: %v", g)
	}
	if p, _ := g["present"].([]interface{}); len(p) != 2 || !strings.Contains(fmt.Sprint(p), met) {
		t.Errorf("present should be the character and the met NPC: %v", g["present"])
	}
	if h := fmt.Sprint(g["present_hidden_from_players"]); !strings.Contains(h, prep) || !strings.Contains(h, untracked) || strings.Contains(h, met) {
		t.Errorf("the GM's hidden members: %v", h)
	}
	if strings.Contains(fmt.Sprint(g["present"]), "RNABSENT") {
		t.Errorf("a met NPC not in the scene is present: %v", g["present"])
	}
	// each player's own part
	if a := rightNow(aFull); a["your_want"] != wantA || a["your_rations"] == nil {
		t.Errorf("A's own part: %v", a)
	}
	if b := rightNow(bFull); b["your_want"] != nil || b["your_rations"] == nil {
		t.Errorf("B's own part: %v", b)
	}
	// the GM's part: the open choice and the wants
	if oc, _ := g["open_choice"].(map[string]interface{}); oc["text"] != choice {
		t.Errorf("the GM's right_now has no open choice: %v", g["open_choice"])
	}
	if !strings.Contains(fmt.Sprint(g["wants"]), wantA) {
		t.Errorf("the GM's right_now has no wants: %v", g["wants"])
	}

	// no leaks: A's want reaches only A and the GM; the open choice only the GM
	pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "declare", "description": "I watch the far bank."})
	pgNewBeat(t, gm, camp, "Mist lifts from the far bank.")
	public := map[string]string{
		"the public feed":         fmt.Sprint(pgCallBody(t, fmt.Sprintf("/api/campaigns/%d/feed", camp))),
		"the story":               fmt.Sprint(pgCallBody(t, fmt.Sprintf("/api/campaigns/%d/story", camp))),
		"the campaign log page":   pgPublicPage(t, fmt.Sprintf("/campaign/%d/log", camp)),
		"the campaign story page": pgPublicPage(t, fmt.Sprintf("/campaign/%d/story", camp)),
		"the campaign page":       pgPublicPage(t, fmt.Sprintf("/campaign/%d", camp)),
	}
	for name, m := range map[string]map[string]interface{}{"B's full view": view(toks[1], ""), "B's short view": view(toks[1], "&view=short")} {
		public[name] = fmt.Sprint(m)
	}
	for name, body := range public {
		if strings.Contains(body, "RNWANT") {
			t.Errorf("%s shows A's want", name)
		}
		if strings.Contains(body, "RNCHOICE") {
			t.Errorf("%s shows the GM's open choice", name)
		}
		if strings.Contains(body, "RNPREP") || strings.Contains(body, "RNSECRET") {
			t.Errorf("%s shows a scene member hidden from players", name)
		}
	}
	for name, m := range map[string]map[string]interface{}{"A's full view": view(toks[0], ""), "A's short view": view(toks[0], "&view=short")} {
		if b := fmt.Sprint(m); strings.Contains(b, "RNPREP") || strings.Contains(b, "RNSECRET") {
			t.Errorf("%s shows a scene member hidden from players", name)
		}
	}
	for name, m := range map[string]map[string]interface{}{"A's full view": view(toks[0], ""), "A's short view": view(toks[0], "&view=short")} {
		if strings.Contains(fmt.Sprint(m), "RNCHOICE") {
			t.Errorf("%s shows the GM's open choice", name)
		}
	}
}

// pgCallBody: a public API read, no token.
func pgCallBody(t *testing.T, path string) map[string]interface{} {
	t.Helper()
	_, j := pgCall(t, "GET", path, "", nil)
	return j
}
