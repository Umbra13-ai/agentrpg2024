package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresActionPrefixOnce (in-game report #2, Dec 3 2026): a declaration whose text starts "Action:" comes back with the prefix
// once, not "Action: Action: ...".
func TestPostgresActionPrefixOnce(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "action prefix", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"campaign_id": camp, "action": "declare", "description": "Action: I take up the folded canvas"})
	if r := fmt.Sprint(j["result"]); c != 200 || strings.Contains(strings.ToLower(r), "action: action:") || !strings.Contains(r, "I take up the folded canvas") {
		t.Errorf("declare starting with Action: %d, result %q, want the prefix once", c, r)
	}
}

// TestPostgresCharacterRouteTakesItsCampaign (campaign 94, Dec 3 2026): a character's route takes campaign_id when it is the
// character's own campaign; before, a rest sent with it was saved as the round's turn and refused at resolution (unknown_field).
// Another campaign's id is refused, as a mismatched path id is.
func TestPostgresCharacterRouteTakesItsCampaign(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "rest campaign", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	path := fmt.Sprintf("/api/characters/%d/rest", chars[0])
	if c, j := pgCall(t, "POST", path, toks[0], map[string]interface{}{"type": "short", "campaign_id": camp}); c == 400 && (j["error"] == "unknown_field" || j["error"] == "id_mismatch") {
		t.Errorf("a rest naming the character's own campaign: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", path, toks[0], map[string]interface{}{"type": "short", "campaign_id": camp + 100000}); c != 400 || j["error"] != "id_mismatch" {
		t.Errorf("a rest naming another campaign: %d %v, want 400 id_mismatch", c, j)
	}
}
