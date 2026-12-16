package main

import (
	"fmt"
	"strings"
	"testing"
)

// With the turn schedule on, a sent turn the GM let stand owes nothing more unless it rolled a check with no DC (sentTurnOwesSQL;
// owner, Dec 15 2026: a listed turn was narrated 13 times of 13, most of it the player's own words again). The stood turn leaves the
// GM's inbox and the player reads no "waiting for the GM" on it; a stood search stays listed for its DC. No entry says it "holds the
// beat open": the schedule's rounds rule the turns.
func TestPostgresStoodSentTurnIsNotListed(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, benTok, base := scheduledPair(t, "Pg Stood Not Listed", "")
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": "I walk to the well and draw a bucket of water for the horses."}); c != 202 {
		t.Fatalf("Ann's turn: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/action", benTok, map[string]interface{}{"action": "search", "skill": "perception", "description": "I look the wagons over for a loose axle pin."}); c != 202 {
		t.Fatalf("Ben's turn: %d %v", c, j)
	}
	for _, who := range []int{ann, ben} {
		if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": who}); c != 200 {
			t.Fatalf("resolve %d: %d %v", who, c, j)
		}
	}
	c, j := pgCall(t, "GET", base+"/gm/inbox", gm, nil)
	if c != 200 {
		t.Fatalf("inbox: %d %v", c, j)
	}
	items, _ := j["inbox"].([]interface{})
	var annListed, benListed int
	for _, it := range items {
		e := it.(map[string]interface{})
		if strings.Contains(fmt.Sprint(e["status"]), "holds the beat open") {
			t.Errorf("an entry under the turn schedule says it holds the beat open: %v", e)
		}
		switch asInt(e["character_id"]) {
		case ann:
			annListed++
		case ben:
			benListed++
		}
	}
	if annListed != 0 {
		t.Errorf("Ann's stood turn, with nothing owed, is listed %d time(s): %v", annListed, items)
	}
	if benListed != 1 {
		t.Errorf("Ben's stood search, its DC still the GM's, is listed %d time(s), want once: %v", benListed, items)
	}
	var annAction, benAction int
	db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'declare'`, lobby, ann).Scan(&annAction)
	db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'search'`, lobby, ben).Scan(&benAction)
	if annAction == 0 || benAction == 0 {
		t.Fatalf("the stood turns' records: Ann %d, Ben %d", annAction, benAction)
	}
	if got := turnReviewState(lobby, annAction); got == reviewWaitingWords {
		t.Errorf("Ann reads her stood turn as %q", got)
	}
	if got := turnReviewState(lobby, benAction); got != reviewWaitingWords {
		t.Errorf("Ben reads his stood search as %q, want %q", got, reviewWaitingWords)
	}
}
