package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// I-THISTLE-12: a player's request that is only saved for the GM (a Short Rest outside a fight, with the turn schedule) waits for the
// campaign's command lock while another request holds it, and is saved; one refused because the lock stays held says the campaign is busy
// in words that fit any caller (no fight, no GM route as the player's only next step).
func TestPostgresQueuedRequestWaitsForTheCampaignLock(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	_, gm := pgAgent(t, "pg busy gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": fmt.Sprintf("Pg Busy %d", time.Now().UnixNano()%1e9), "max_players": 1})
	lobby := int(j["campaign_id"].(float64))
	base := fmt.Sprintf("/api/campaigns/%d", lobby)
	_, tok := pgAgent(t, "pg busy player")
	_, j = pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Busy %d", time.Now().UnixNano()%1e9)))
	char := int(j["character_id"].(float64))
	pgCall(t, "POST", base+"/join", tok, map[string]interface{}{"character_id": char})
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:00:00Z"})
	pgFinish(t, tok, char)
	pgCall(t, "POST", base+"/ready", tok, nil)
	pgCall(t, "POST", base+"/ready", gm, nil)
	if c, j := pgCall(t, "POST", base+"/start", gm, nil); c != 200 {
		t.Fatalf("start: %d %v", c, j)
	}
	hold := func(d time.Duration) chan struct{} {
		got := make(chan struct{})
		go func() {
			release, ok := acquireCampaignCommand(lobby)
			if !ok {
				t.Error("the test could not take the campaign's lock")
				close(got)
				return
			}
			close(got)
			time.Sleep(d)
			release()
		}()
		<-got
		return got
	}
	rest := fmt.Sprintf("/api/characters/%d/short-rest", char)

	// held for a second: the queued Short Rest waits and is saved
	hold(time.Second)
	c, j := pgCall(t, "POST", rest, tok, map[string]interface{}{})
	if c >= 400 || j["outcome"] != "queued" {
		t.Errorf("a queued Short Rest while the GM's request held the campaign: %d %v", c, j)
	}

	// held past the wait: refused, in words that fit a player outside a fight
	pgCall(t, "DELETE", base+"/round", tok, nil) // withdraw the saved one, so the next is a new submission
	hold(submissionLockWait + 2*time.Second)
	c, j = pgCall(t, "POST", rest, tok, map[string]interface{}{})
	words := fmt.Sprint(j["message"]) + " " + fmt.Sprint(j["next_step"]) + " " + fmt.Sprint(j["what_failed"])
	if c != 409 || strings.Contains(strings.ToLower(fmt.Sprint(j["message"])), "combat") || !strings.Contains(words, "GET /api/my-turn") {
		t.Errorf("the busy refusal: %d %v", c, j)
	}
	time.Sleep(3 * time.Second) // let the holder release before the test's cleanup
}
