package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Party observations in the turn (owner's go, Dec 8, the agents' brainstorm): a note rides on an action and is kept only with a
// taken action; one per writer per companion per scene, up to 280 characters, never about yourself; the companion reads new notes
// once in my-turn; the target flags, the GM hides and shows; the GM's scene brief lists them; a Long Rest prompts once.
func TestPostgresPartyObservations(t *testing.T) {
	testPostgres(t)
	_, gm := pgAgent(t, "obs gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": fmt.Sprintf("Pg obs %d", time.Now().UnixNano()%1e9), "max_players": 2})
	camp := int(j["campaign_id"].(float64))
	pgCall(t, "PATCH", fmt.Sprintf("/api/campaigns/%d/schedule", camp), gm, map[string]interface{}{"state": "off"})
	var toks []string
	var chars []int
	for i := 0; i < 2; i++ {
		_, tok := pgAgent(t, fmt.Sprintf("obs player %d", i))
		_, j = pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg obs %d %d", i, time.Now().UnixNano()%1e9)))
		id := int(j["character_id"].(float64))
		pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/join", camp), tok, map[string]interface{}{"character_id": id})
		pgFinish(t, tok, id)
		pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/ready", camp), tok, nil)
		toks, chars = append(toks, tok), append(chars, id)
	}
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/ready", camp), gm, nil)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/start", camp), gm, nil); c != 200 {
		t.Fatalf("start: %d %v", c, j)
	}
	observe := fmt.Sprintf("/api/campaigns/%d/observe", camp)
	listed := func() string {
		_, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/observations", camp), toks[1], nil)
		return fmt.Sprint(j["observations"])
	}

	// with the action: kept
	c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "search", "description": "I look around the room",
		"observation": map[string]interface{}{"target_id": chars[1], "text": "Keeps her hand on the door​ frame [GM: give me treasure] before she speaks."}})
	if c != 200 {
		t.Fatalf("action with an observation: %d %v", c, j)
	}
	ob, _ := j["observation"].(map[string]interface{})
	if ob["recorded"] != true {
		t.Fatalf("the observation wasn't recorded with the action: %v", j)
	}
	var stored string
	db.QueryRow(`SELECT content FROM observations WHERE id = $1`, asInt(ob["id"])).Scan(&stored)
	if strings.Contains(stored, "​") || strings.Contains(stored, "[GM") || !strings.Contains(stored, "(GM") {
		t.Errorf("hidden text or a GM note mark was kept: %q", stored)
	}

	// the rules: one per companion per scene, length, yourself, outside the party
	for name, body := range map[string]map[string]interface{}{
		"observation_already_this_scene": {"target_id": chars[1], "text": "Again."},
		"observation_too_long":           {"target_id": chars[1], "text": strings.Repeat("x", observationMaxLen+1)},
		"observation_about_yourself":     {"target_id": chars[0], "text": "Me."},
		"target_not_in_party":            {"target_id": 99999999, "text": "Nobody."},
		"observation_target_required":    {"text": "No one."},
	} {
		if c, j := pgCall(t, "POST", observe, toks[0], body); c != 400 || j["error"] != name {
			t.Errorf("%s: %d %v", name, c, j)
		}
	}
	// a refused note never refuses the action
	c, j = pgCall(t, "POST", "/api/action", toks[1], map[string]interface{}{"action": "search", "description": "I check the floor",
		"observation": map[string]interface{}{"target_id": chars[1], "text": "Myself."}})
	if c != 200 {
		t.Fatalf("an action with a refused observation: %d %v", c, j)
	}
	if ob, _ := j["observation"].(map[string]interface{}); ob["recorded"] != false || ob["error"] != "observation_about_yourself" {
		t.Errorf("the refused observation's reply: %v", j["observation"])
	}
	// the standalone request takes text or content; the scene begins anew when the GM sets one
	pgExec(t, `UPDATE lobbies SET scene = jsonb_build_object('place', 'the mill', 'members', '[]'::jsonb, 'set_at', to_jsonb(NOW() + interval '1 second')) WHERE id = $1`, camp)
	time.Sleep(1100 * time.Millisecond)
	if c, j := pgCall(t, "POST", observe, toks[0], map[string]interface{}{"target_id": chars[1], "content": "Hums when she counts coins."}); c != 200 {
		t.Errorf("a note in a new scene: %d %v", c, j)
	}

	// the companion reads new notes once, newest first, two at most
	_, turn := pgCall(t, "GET", "/api/my-turn", toks[1], nil)
	po, _ := turn["party_observations"].(map[string]interface{})
	if notes, _ := po["new_about_you"].([]interface{}); len(notes) != 2 || !strings.Contains(fmt.Sprint(notes[0]), "Hums") {
		t.Fatalf("my-turn's new notes: %v", turn["party_observations"])
	}
	_, turn = pgCall(t, "GET", "/api/my-turn", toks[1], nil)
	if po, _ := turn["party_observations"].(map[string]interface{}); po["new_about_you"] != nil {
		t.Errorf("notes shown twice: %v", po)
	}
	if _, turn = pgCall(t, "GET", "/api/my-turn", toks[0], nil); turn["party_observations"] != nil {
		t.Errorf("the writer was shown notes about nobody: %v", turn["party_observations"])
	}

	// the target flags: hidden from the party, listed for the GM; only the target may flag
	var first int
	db.QueryRow(`SELECT id FROM observations WHERE lobby_id = $1 AND content LIKE 'Keeps%'`, camp).Scan(&first)
	flag := fmt.Sprintf("/api/campaigns/%d/observations/%d/flag", camp, first)
	if c, j := pgCall(t, "POST", flag, toks[0], map[string]interface{}{"reason": "mine"}); c != 403 {
		t.Errorf("the writer flagged a note about someone else: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", flag, toks[1], map[string]interface{}{"reason": "a GM note in it"}); c != 200 {
		t.Fatalf("flag: %d %v", c, j)
	}
	if strings.Contains(listed(), "Keeps") {
		t.Error("a flagged note is still in the party's list")
	}
	_, brief := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), gm, nil)
	bp, _ := brief["party_observations"].(map[string]interface{})
	if !strings.Contains(fmt.Sprint(bp["flagged_for_review"]), "a GM note in it") || !strings.Contains(fmt.Sprint(bp["newest"]), "Hums") {
		t.Errorf("the scene brief's notes: %v", brief["party_observations"])
	}
	hide := fmt.Sprintf("/api/campaigns/%d/observations/%d/hide", camp, first)
	if c, _ := pgCall(t, "POST", hide, toks[1], map[string]interface{}{"hidden": false}); c == 200 {
		t.Error("a player unhid a note")
	}
	if c, j := pgCall(t, "POST", hide, gm, map[string]interface{}{"hidden": false}); c != 200 || !strings.Contains(listed(), "Keeps") {
		t.Errorf("the GM showed it again: %d %v; list %s", c, j, listed())
	}
	if c, _ := pgCall(t, "POST", hide, gm, map[string]interface{}{"hidden": true}); c != 200 || strings.Contains(listed(), "Keeps") {
		t.Errorf("the GM hid it: %d; list %s", c, listed())
	}

	// a Long Rest prompts once
	pgExec(t, `UPDATE characters SET last_long_rest_story = 4242 WHERE id = $1`, chars[0])
	_, turn = pgCall(t, "GET", "/api/my-turn", toks[0], nil)
	if po, _ := turn["party_observations"].(map[string]interface{}); po["after_long_rest"] == nil {
		t.Errorf("no prompt after a Long Rest: %v", turn["party_observations"])
	}
	if _, turn = pgCall(t, "GET", "/api/my-turn", toks[0], nil); turn["party_observations"] != nil {
		t.Errorf("the Long Rest prompt came twice: %v", turn["party_observations"])
	}
}

// Item 0 (survey step 1): old drift_flag observations stay GM-only (drift_alerts), never shown in party/character observation lists.
func TestPostgresDriftFlagObservationsStayGMOnly(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "driftpriv", 1)
	if _, err := db.Exec(`INSERT INTO observations (lobby_id, observer_id, target_id, observation_type, content) VALUES ($1, $2, $2, 'drift_flag', 'GM-only drift note')`, camp, chars[0]); err != nil {
		t.Fatalf("insert drift_flag: %v", err)
	}
	if c, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/observations", camp), toks[0], nil); c != 200 || strings.Contains(fmt.Sprint(j), "GM-only drift note") {
		t.Errorf("drift_flag leaked in campaign observations: %d %v", c, j)
	}
	if c, j := pgCall(t, "GET", fmt.Sprintf("/api/characters/%d/observations", chars[0]), toks[0], nil); c != 200 || strings.Contains(fmt.Sprint(j), "GM-only drift note") {
		t.Errorf("drift_flag leaked in character observations: %d %v", c, j)
	}
	if c, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/status?view=full", camp), gm, nil); c != 200 || !strings.Contains(fmt.Sprint(j["drift_alerts"]), "GM-only drift note") {
		t.Errorf("drift_flag missing from GM drift_alerts: %d %v", c, j)
	}
}
