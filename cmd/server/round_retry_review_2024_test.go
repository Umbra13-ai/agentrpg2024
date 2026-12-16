package main

import (
	"fmt"
	"testing"
)

// TestPostgresRoundResolveRetryAppliesOnce (review of 05f7818 #8): a resolution that fails after the action ran (recording the
// step's result fails) and is tried again does not run the action a second time. The retry can't know whether the step happened, so
// the step is unresolved, never reported as applied (story-flow plan stage 2: no invented success), until the GM rules on it.
func TestPostgresRoundResolveRetryAppliesOnce(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	_, gm := pgAgent(t, "pg retry gm")
	c, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": "Pg Retry", "max_players": 2})
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	lobby := int(j["campaign_id"].(float64))
	join := func(who string) (int, string) {
		_, tok := pgAgent(t, "pg retry "+who)
		c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg %s %d", who, testStamp())))
		if c != 200 {
			t.Fatalf("create %s: %d %v", who, c, j)
		}
		id := int(j["character_id"].(float64))
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/join", lobby), tok, map[string]interface{}{"character_id": id}); c != 200 {
			t.Fatalf("join %s: %d %v", who, c, j)
		}
		return id, tok
	}
	ann, annTok := join("Ann")
	ben, benTok := join("Ben")
	base := fmt.Sprintf("/api/campaigns/%d", lobby)
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:00:00Z"})
	pgFinish(t, annTok, ann)
	pgFinish(t, benTok, ben)
	pgCall(t, "POST", base+"/ready", annTok, nil)
	pgCall(t, "POST", base+"/ready", benTok, nil)
	pgCall(t, "POST", base+"/ready", gm, nil)
	if c, j := pgCall(t, "POST", base+"/start", gm, nil); c != 200 {
		t.Fatalf("start: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "search", "description": "I search the room"}); c != 202 {
		t.Fatalf("submit: %d %v", c, j)
	}
	var sid int
	if err := db.QueryRow(`SELECT s.id FROM round_submissions s JOIN campaign_rounds r ON r.id = s.round_id WHERE r.lobby_id = $1 AND s.character_id = $2`, lobby, ann).Scan(&sid); err != nil {
		t.Fatal(err)
	}
	searches := func() int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM actions WHERE character_id = $1 AND action_type = 'search'`, ann).Scan(&n)
		return n
	}
	// recording this step's result fails: the action has run by then
	if _, err := db.Exec(fmt.Sprintf(`ALTER TABLE round_submissions ADD CONSTRAINT review_retry_hold CHECK (status = 'pending' OR id <> %d) NOT VALID`, sid)); err != nil {
		t.Fatal(err)
	}
	dropped := false
	drop := func() {
		if !dropped {
			db.Exec(`ALTER TABLE round_submissions DROP CONSTRAINT IF EXISTS review_retry_hold`)
			dropped = true
		}
	}
	defer drop()
	if c, _ := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann}); c < 500 {
		t.Fatalf("the first try should fail on recording the result, got %d", c)
	}
	if n := searches(); n != 1 {
		t.Fatalf("after the failed try the search ran %d times", n)
	}
	drop()
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann}); c != 200 {
		t.Fatalf("the retry: %d %v", c, j)
	}
	if n := searches(); n != 1 {
		t.Errorf("the retry ran the search again: %d search records", n)
	}
	var status string
	db.QueryRow(`SELECT status FROM round_submissions WHERE id = $1`, sid).Scan(&status)
	if status != "unresolved" {
		t.Errorf("the step's status after the retry: %q", status)
	}
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann, "ruling": "The search happened."}); c != 200 {
		t.Fatalf("the ruling: %d %v", c, j)
	}
	if n := searches(); n != 1 {
		t.Errorf("the ruling ran the search: %d search records", n)
	}
	db.QueryRow(`SELECT status FROM round_submissions WHERE id = $1`, sid).Scan(&status)
	if status != "ruled" {
		t.Errorf("the step's status after the ruling: %q", status)
	}
}
