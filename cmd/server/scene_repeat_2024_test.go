package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestRepeatSubject(t *testing.T) {
	for in, want := range map[string]string{
		"I watch the shadowing figure":                "figure shadowing",
		"Is the figure still following the caravan?":  "caravan figure following",
		"I look around carefully [ctx close_range=1]": "close range",
		"Search the chests for traps":                 "chest trap",
		"":                                            "",
		"I look for footprints":                       "footprint",
	} {
		if got := repeatSubject(in); got != want {
			t.Errorf("repeatSubject(%q) = %q, want %q", in, got, want)
		}
	}
	if got := sharedWords("caravan figure following", "figure shadowing"); len(got) != 1 || got[0] != "figure" {
		t.Errorf("sharedWords = %v", got)
	}
}

// Ticket #8: the same check on the same thing again and again gives the GM a private hint that says why; other checks do not.
func TestPostgresRepeatedCheckHint(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "repeat hint", 2)
	mara, nib := chars[0], chars[1]
	// in a fight the same check every turn is the fight, not a stuck scene: no hint
	for i := 0; i < 3; i++ {
		if h := noteRepeatedCheck(camp, mara, "perception", "I look for the hidden archer"); h != "" {
			t.Fatalf("a hint during a fight: %q", h)
		}
	}
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `DELETE FROM scene_checks WHERE lobby_id = $1`, camp)
	notices := func() []string {
		list, err := pendingGMNotices(camp)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, n := range list {
			if strings.HasPrefix(n.Text, "Scene hint:") {
				out = append(out, n.Text)
			}
		}
		return out
	}
	resolveCheckAction("search", "I watch the shadowing figure", mara, "rogue", 1, 10, 12, 10)
	resolveCheckAction("search", "I search the chest for traps [ctx close_range=1]", nib, "rogue", 1, 10, 12, 10)
	resolveCheckAction("search", "Does the figure come any closer?", nib, "rogue", 1, 10, 12, 10)
	if n := notices(); len(n) != 0 {
		t.Fatalf("a hint after two checks on the figure: %v", n)
	}
	// the third check on the figure, by the GM: the reply carries the hint, and gm/status shows it while it holds; it is never saved as a
	// notice, which would stay after the party has moved on (ticket #51)
	_, j := pgCall(t, "POST", "/api/gm/skill-check", gm, map[string]interface{}{"campaign_id": camp, "character_id": mara,
		"skill": "perception", "dc": 15, "description": "Is the figure still following the caravan?"})
	hint, _ := j["scene_hint"].(string)
	for _, want := range []string{"3 Perception checks", "the words they share: figure", "since", "\"I watch the shadowing figure\"",
		"\"Does the figure come any closer?\"", "moving the scene on", "A hint only"} {
		if !strings.Contains(hint, want) {
			t.Errorf("the hint lacks %q: %q", want, hint)
		}
	}
	if strings.Contains(hint, "chest") {
		t.Errorf("the chest search is not the same thing: %q", hint)
	}
	status := func() map[string]interface{} {
		_, st := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?campaign_id=%d", camp), gm, nil)
		return st
	}
	if h, _ := status()["scene_hint"].(string); !strings.Contains(h, "3 Perception checks") {
		t.Errorf("gm/status lacks the hint: %q", h)
	}
	// a fourth: in the GM's reply again
	_, j = pgCall(t, "POST", "/api/gm/skill-check", gm, map[string]interface{}{"campaign_id": camp, "character_id": nib,
		"skill": "perception", "dc": 15, "description": "the figure again"})
	if h, _ := j["scene_hint"].(string); !strings.Contains(h, "4 Perception checks") {
		t.Errorf("the fourth check's reply: %q", h)
	}
	if n := notices(); len(n) != 0 {
		t.Errorf("the hint was saved as a notice, which never expires: %v", n)
	}
	// another skill on the same figure does not count with Perception
	_, j = pgCall(t, "POST", "/api/gm/skill-check", gm, map[string]interface{}{"campaign_id": camp, "character_id": mara,
		"skill": "insight", "dc": 15, "description": "What does the figure want?"})
	if _, ok := j["scene_hint"]; ok {
		t.Errorf("an Insight check took the Perception count: %v", j["scene_hint"])
	}
	// nothing reaches the players: the shared action log has no hint
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND (description LIKE '%Scene hint%' OR result LIKE '%Scene hint%')`, camp).Scan(&n); err != nil || n != 0 {
		t.Errorf("the hint in the action log: %d %v", n, err)
	}
}

// Ticket #51: once the party has moved on, nothing on gm/status repeats the old scene's words; other notices stay until acknowledged. The
// schema step clears the hints saved before the fix and leaves every other notice.
func TestPostgresOldSceneHintLeavesTheGMStatus(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "old scene hint", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	status := func() string {
		_, st := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?campaign_id=%d", camp), gm, nil)
		return fmt.Sprint(st["scene_hint"], st["gm_tasks"], st["gm_notices"])
	}
	addGMNotice(camp, "The Sphere needs your ruling.")
	for i := 0; i < 3; i++ {
		resolveCheckAction("search", "I watch the peddler", chars[0], "rogue", 1, 10, 12, 10)
	}
	if s := status(); !strings.Contains(s, "Scene hint:") || !strings.Contains(s, "I watch the peddler") {
		t.Fatalf("no hint while the scene repeats: %s", s)
	}
	for i := 0; i < sceneMovedOn; i++ {
		pgExec(t, `INSERT INTO actions (lobby_id, character_id, action_type, description, result) VALUES ($1, $2, 'declare', 'I walk on', '')`, camp, chars[0])
	}
	if s := status(); strings.Contains(s, "Scene hint:") || !strings.Contains(s, "The Sphere needs your ruling.") {
		t.Errorf("after the party moved on, the old hint must be gone and the other notice kept: %s", s)
	}
	addGMNotice(camp, "Scene hint: 3 Perception checks about the same thing. An old saved one.")
	steps := 0
	for _, st := range schemaSteps {
		if strings.Contains(st.sql, "LIKE 'Scene hint: %'") {
			pgExec(t, st.sql)
			steps++
		}
	}
	if steps != 1 {
		t.Fatalf("%d steps clear the saved hints, want 1", steps)
	}
	if s := status(); strings.Contains(s, "An old saved one") || !strings.Contains(s, "The Sphere needs your ruling.") {
		t.Errorf("the step must clear the saved hint only: %s", s)
	}
}
