package main

// Consensus step 5: standing plans. A plan runs only when the GM runs it in an open round outside a fight, gives an otherwise empty turn the
// step as the member's own turn with no roll and nothing spent, and stops for everyone before anything is recorded: on an unrecorded place,
// at a member's change (the first spend of any kind), at the GM's surprise or stop, when a member leaves.

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPostgresStandingPlans(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	_, gm := pgAgent(t, "pg plan gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": "Pg Plans", "max_players": 2})
	lobby := int(j["campaign_id"].(float64))
	base := fmt.Sprintf("/api/campaigns/%d", lobby)
	join := func(who string) (int, string) {
		_, tok := pgAgent(t, "pg plan "+who)
		_, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Plan %s %d", who, time.Now().UnixNano()%1e9)))
		id := int(j["character_id"].(float64))
		pgCall(t, "POST", base+"/join", tok, map[string]interface{}{"character_id": id})
		return id, tok
	}
	ann, annTok := join("Ann")
	ben, benTok := join("Ben")
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:00:00Z"})
	pgFinish(t, annTok, ann)
	pgFinish(t, benTok, ben)
	pgCall(t, "POST", base+"/ready", annTok, nil)
	pgCall(t, "POST", base+"/ready", benTok, nil)
	pgCall(t, "POST", base+"/ready", gm, nil)
	if c, j := pgCall(t, "POST", base+"/start", gm, nil); c != 200 {
		t.Fatalf("start: %d %v", c, j)
	}
	planPath := func(id int) string { return fmt.Sprintf("/api/characters/%d/plan", id) }
	write := func() int {
		t.Helper()
		c, j := pgCall(t, "POST", planPath(ann), annTok, map[string]interface{}{"goal": "reach the ford by dusk", "limit_rounds": 4, "expires_in_hours": 24,
			"steps": []map[string]interface{}{{"kind": "travel", "text": "follow the river road north"}, {"kind": "watch", "text": "keep watch in pairs"}}})
		if c != 200 {
			t.Fatalf("write a plan: %d %v", c, j)
		}
		p := j["your_plan"].(map[string]interface{})["plan"].(map[string]interface{})
		id := asInt(p["plan_id"])
		if c, j := pgCall(t, "POST", planPath(ben), benTok, map[string]interface{}{"join": id, "stop_if": []string{"anyone at half Hit Points"}}); c != 200 {
			t.Fatalf("join: %d %v", c, j)
		}
		return id
	}
	run := func(body map[string]interface{}) map[string]interface{} {
		t.Helper()
		c, j := pgCall(t, "POST", base+"/plan", gm, body)
		if c != 200 {
			t.Fatalf("run %v: %d %v", body, c, j)
		}
		return j
	}
	steps := func() int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'plan_step'`, lobby).Scan(&n)
		return n
	}
	// refusals: a step that would spend or roll is no plan step; a player doesn't run a plan
	if c, _ := pgCall(t, "POST", planPath(ann), annTok, map[string]interface{}{"goal": "x", "limit_rounds": 1, "expires_in_hours": 1,
		"steps": []map[string]interface{}{{"kind": "search", "text": "search the cellar"}}}); c != 400 {
		t.Errorf("a search step: %d", c)
	}
	// an unrecorded place stops it, before anything is recorded
	p1 := write()
	if c, _ := pgCall(t, "POST", base+"/plan", annTok, map[string]interface{}{"plan_id": p1}); c == 200 {
		t.Errorf("a player ran the plan")
	}
	pgCall(t, "POST", "/api/gm/scene", gm, map[string]interface{}{"campaign_id": lobby, "place": "the river road", "members": []string{}})
	out := run(map[string]interface{}{"plan_id": p1})
	if out["ran"] != false || !strings.Contains(fmt.Sprint(out["reason"]), "no record") || steps() != 0 {
		t.Errorf("an unrecorded place: %v (steps logged %d)", out, steps())
	}
	// a recorded place: the member with an empty turn takes the step as its own; the one who submitted keeps its own turn
	pgCall(t, "POST", base+"/campaign/history", gm, map[string]interface{}{"about_kind": "location", "about": "The River Road", "scope": "exit:north", "fact": "to the ford"})
	p2 := write()
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "search", "description": "I look for tracks"}); c != 202 {
		t.Fatalf("Ann's own turn: %d %v", c, j)
	}
	out = run(map[string]interface{}{"plan_id": p2})
	if out["ran"] != true || !strings.Contains(fmt.Sprint(out["members"]), "Ben") || strings.Contains(fmt.Sprint(out["members"]), "Ann") || steps() != 1 {
		t.Fatalf("the step: %v (steps logged %d)", out, steps())
	}
	var line string
	db.QueryRow(`SELECT description || ' ' || COALESCE(result, '') FROM actions WHERE lobby_id = $1 AND action_type = 'plan_step'`, lobby).Scan(&line)
	if !strings.Contains(line, "follow the river road north") || strings.Contains(strings.ToLower(line), "d20") || strings.Contains(strings.ToLower(line), "roll") {
		t.Errorf("the step's log line never rolls: %q", line)
	}
	if _, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d&view=short", ben), benTok, nil); !strings.Contains(fmt.Sprint(j["your_plan"]), "keep watch in pairs") {
		t.Errorf("my-turn's your_plan names the next step: %v", j["your_plan"])
	}
	_, b := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", lobby), gm, nil)
	if !strings.Contains(fmt.Sprint(b["plans"]), "reach the ford by dusk") {
		t.Errorf("the scene brief's plans: %v", b["plans"])
	}
	// the first change of any kind (here, Hit Points) stops it for everyone, before anything is recorded
	pgExec(t, `UPDATE characters SET hp = hp - 1 WHERE id = $1`, ben)
	out = run(map[string]interface{}{"plan_id": p2})
	if out["ran"] != false || !strings.Contains(fmt.Sprint(out["reason"]), "changed since joining") || steps() != 1 {
		t.Errorf("a member's change: %v", out)
	}
	if _, j := pgCall(t, "GET", planPath(ann), annTok, nil); !strings.Contains(fmt.Sprint(j["your_plan"]), "stopped") {
		t.Errorf("Ann sees why it stopped: %v", j["your_plan"])
	}
	// the GM's surprise stops every active plan; leaving stops it for everyone
	p3 := write()
	if out = run(map[string]interface{}{"surprise": "an ambush at the ford"}); asInt(out["stopped"]) != 1 {
		t.Errorf("the surprise: %v", out)
	}
	write()
	pgCall(t, "DELETE", planPath(ben), benTok, nil)
	if _, j := pgCall(t, "GET", planPath(ann), annTok, nil); !strings.Contains(fmt.Sprint(j["your_plan"]), "left the plan") {
		t.Errorf("a member left: %v", j["your_plan"])
	}
	_ = p3
}
