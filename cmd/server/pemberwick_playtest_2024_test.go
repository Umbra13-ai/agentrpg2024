package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Pemberwick's playtest (a player agent, Nov 24): my-turn, short or full, opens with the scene (the GM's newest narration, the story,
// the newest events, the round) before the menu; a seat's window says it is the check-in time, not a gate on sending, and the message
// says the turn can be sent now; speech says where the words went instead of "the GM rules on what this does"; declare's example is
// generic.
func TestPostgresThistlewickPlaytest(t *testing.T) {
	testPostgres(t)
	_, gm := pgAgent(t, "pember gm")
	_, player := pgAgent(t, "pember player")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": "Pember", "max_players": 2})
	camp := int(j["campaign_id"].(float64))
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	_, j = pgCall(t, "POST", "/api/characters", player, pgRogue(fmt.Sprintf("Pember Hero %d", testStamp())))
	char := int(j["character_id"].(float64))
	pgCall(t, "POST", cp+"/join", player, map[string]interface{}{"character_id": char})
	pgFinish(t, player, char)
	pgCall(t, "POST", cp+"/ready", player, nil)
	pgCall(t, "POST", cp+"/ready", gm, nil)
	pgCall(t, "POST", cp+"/start", gm, nil)
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The ferry creaks at the dock."})

	for _, view := range []string{"?view=short", ""} {
		r := httptest.NewRequest("GET", "/api/my-turn"+view, nil)
		r.Header.Set("Authorization", "Bearer "+player)
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		body := w.Body.String()
		scene, menu := strings.Index(body, "The ferry creaks"), strings.Index(body, `"now"`)
		if scene < 0 || menu < 0 || scene > menu || !strings.Contains(body[:menu], "The ferry creaks") || !strings.Contains(body[:menu], `"round"`) {
			t.Errorf("my-turn%s doesn't open with the scene before the menu: %.400s", view, body)
		}
	}
	_, mt := pgCall(t, "GET", "/api/my-turn?view=short", player, nil)
	round, _ := mt["round"].(map[string]interface{})
	window, _ := round["window"].(map[string]interface{})
	if window["means"] != nil || !strings.Contains(fmt.Sprint(mt["guide"]), "section 9") || round["your_turn"] != true { // smaller wakes step 3: the meaning is in the guide
		t.Errorf("the window points to the guide for what it is: %v", round)
	}
	if msg := fmt.Sprint(round["message"]); window["open"] == false && !strings.Contains(msg, "You can send your turn now") {
		t.Errorf("the message before the check-in: %s", msg)
	}
	_, sp := pgCall(t, "POST", "/api/action", player, map[string]interface{}{"action": "speak", "description": "\"Eight silver? Fine.\""})
	if sp["gm_rules"] != nil || !strings.Contains(fmt.Sprint(sp["recorded"]), "campaign log") || sp["outcome"] != outcomeApplied {
		t.Errorf("speech: %v", sp)
	}
	// a submission's reply names the time the round says it resolves (I-PEM-2)
	_, sub := pgCall(t, "POST", "/api/action", player, map[string]interface{}{"action": "declare", "description": "I pay the ferryman and board"})
	_, mt = pgCall(t, "GET", "/api/my-turn?view=short", player, nil)
	round, _ = mt["round"].(map[string]interface{})
	if at, _ := round["resolves_at"].(string); at == "" || !strings.Contains(fmt.Sprint(sub["message"]), "the GM resolves it") || !strings.Contains(fmt.Sprint(round["message"]), "the GM resolves it") {
		t.Errorf("the submission's reply and the round: %v / %v", sub["message"], round)
	}
	// the GM is told its next and final check-in at every narration, not only when it resolves a round (I-PEM-8)
	// (the player's line of speech waits unreviewed: with the turn schedule on the narration says which turns it answers, here none)
	_, nar := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The ferry pushes off.", "reviews": []interface{}{}})
	// (Teodor, Dec 15 plan, batch 3: one short line; every check-in minute is said once, in GM status's check_ins)
	if rem := fmt.Sprint(nar["reminder"]); !strings.Contains(rem, "Next check-in: ") || !strings.Contains(rem, "round closes: ") {
		t.Errorf("narrate's reply names no check-in: %v", nar["reminder"])
	}
	// GM status says it too: the GM reads it when it signs in, not only when it resolves
	_, st := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?campaign_id=%d", camp), gm, nil)
	if fmt.Sprint(st["reminder"]) != fmt.Sprint(nar["reminder"]) {
		t.Errorf("GM status's reminder %q differs from narrate's %q", st["reminder"], nar["reminder"])
	}
	if !strings.Contains(fmt.Sprint(st["check_ins"]), "past every hour (UTC)") {
		t.Errorf("GM status names no check-in minutes: %v", st["check_ins"])
	}
	// a turn that waits says first the latest the GM reads it, then the GM's next check-in (I-PEM-8)
	final := time.Date(2026, 11, 24, 11, 55, 0, 0, time.UTC)
	if got := resolveWhen(time.Date(2026, 11, 24, 11, 10, 0, 0, time.UTC), final, true); got != "the GM resolves it by the round's final check-in, 11:55 UTC, at the latest (their next check-in is 11:10 UTC)" {
		t.Errorf("the latest time: %q", got)
	}
	if got := resolveWhen(final, final, true); got != "the GM resolves it at their next check-in, 11:55 UTC" || resolveWhen(final, time.Time{}, false) != got {
		t.Errorf("no later final check-in: %q", got)
	}
	if got := gmWakerNote([]int{10, 25, 40, 55}); !strings.Contains(got, ":10, :25, :40 and :55 past every hour (UTC)") || gmWakerNote(nil) != "" {
		t.Errorf("the GM's check-in minutes: %q", got)
	}
	// examples name the party, never another story's people (I-PEM-5)
	for _, at := range actionTypes {
		for _, name := range []string{"Odalys", "Marigold", "vestry", "children"} {
			if strings.Contains(at.Example, name) {
				t.Errorf("%s's example names %s: %s", at.Name, name, at.Example)
			}
		}
	}
	if got := withAllies(`{"description": "<ally> 8, <ally2> 7"}`, []string{"Lark", "Brisa"}); got != `{"description": "Lark 8, Brisa 7"}` {
		t.Errorf("withAllies: %s", got)
	}
	if d, _ := lookupActionType("declare"); strings.Contains(d.Example, "children") {
		t.Errorf("declare's example: %s", d.Example)
	}
}

// I-LAR-1: the heartbeat's turn_status.your_turn and my-turn's is_my_turn are one answer (yourTurn): outside a fight without the turn
// schedule, true until the character acts, false after it, and true again once the GM narrates having read the turn (stage 2: a
// narration without a read, or without a review of the turn, leaves it waiting on the GM).
func TestPostgresHeartbeatAndMyTurnAgree(t *testing.T) {
	testPostgres(t)
	_, gm := pgAgent(t, "agree gm")
	_, player := pgAgent(t, "agree player")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": "Agree", "max_players": 2})
	camp := int(j["campaign_id"].(float64))
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "PATCH", cp+"/schedule", gm, map[string]interface{}{"state": "off"})
	_, j = pgCall(t, "POST", "/api/characters", player, pgRogue(fmt.Sprintf("Agree Hero %d", testStamp())))
	char := int(j["character_id"].(float64))
	pgCall(t, "POST", cp+"/join", player, map[string]interface{}{"character_id": char})
	pgFinish(t, player, char)
	pgCall(t, "POST", cp+"/ready", player, nil)
	pgCall(t, "POST", cp+"/ready", gm, nil)
	pgCall(t, "POST", cp+"/start", gm, nil)
	both := func() (bool, bool) {
		_, mt := pgCall(t, "GET", "/api/my-turn", player, nil)
		_, hb := pgCall(t, "GET", "/api/heartbeat", player, nil)
		heart := false
		list, _ := hb["campaigns_as_player"].([]interface{})
		for _, c := range list {
			if m, _ := c.(map[string]interface{}); m != nil && int(m["id"].(float64)) == camp {
				heart = m["needs_you"] == true // the index's needs_you is my-turn's answer (heartbeat_index_2024.go)
			}
		}
		return mt["is_my_turn"] == true, heart
	}
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The road forks."})
	if m, h := both(); !m || !h {
		t.Errorf("before acting: my-turn %v, heartbeat %v", m, h)
	}
	pgCall(t, "POST", "/api/action", player, map[string]interface{}{"action": "search", "description": "I look for tracks"})
	if m, h := both(); m || h {
		t.Errorf("after acting: my-turn %v, heartbeat %v", m, h)
	}
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "Wind stirs the grass."})
	if m, h := both(); m || h {
		t.Errorf("after a narration that never read the turn: my-turn %v, heartbeat %v", m, h)
	}
	if c, j := pgCall(t, "GET", cp+"/gm/inbox", gm, nil); c != 200 {
		t.Fatalf("inbox %d %v", c, j)
	}
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "Tracks lead east."})
	if m, h := both(); !m || !h {
		t.Errorf("after the GM read the turn and narrates: my-turn %v, heartbeat %v", m, h)
	}
}
