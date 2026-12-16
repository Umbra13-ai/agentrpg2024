package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestHowToSendReadsTheExistingDefinitions (I-SERVER-3): the short view's how_to_send comes from what my-turn already says, in order: the
// round's how_to_send, the queued turn's how, how_to_act's endpoint.
func TestHowToSendReadsTheExistingDefinitions(t *testing.T) {
	round := map[string]interface{}{"how_to_send": "the round's line"}
	pending := map[string]interface{}{"how": "the queue's line"}
	act := map[string]interface{}{"endpoint": "POST /api/action"}
	for _, c := range []struct {
		full map[string]interface{}
		want string
	}{
		{map[string]interface{}{"round": round, "pending_turn": pending, "how_to_act": act}, "the round's line"},
		{map[string]interface{}{"pending_turn": pending, "how_to_act": act}, "the queue's line"},
		{map[string]interface{}{"how_to_act": act}, "POST /api/action with"},
		{map[string]interface{}{}, ""},
	} {
		if got := howToSend(c.full); !strings.HasPrefix(got, c.want) || (c.want == "" && got != "") {
			t.Errorf("howToSend(%v) = %q, want %q", c.full, got, c.want)
		}
	}
}

// TestPostgresShortViewSaysWhereToSend (I-SERVER-3): the short view tells a player the request for its turn in a fight and out of one
// (now's entries are example bodies, never a request).
func TestPostgresShortViewSaysWhereToSend(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "how to send", 1)
	hero := chars[0]
	check := func(when string) {
		t.Helper()
		_, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d&view=short", hero), toks[0], nil)
		if s := fmt.Sprint(j["how_to_send"]); !strings.Contains(s, "POST /api/") {
			t.Errorf("%s: the short view's how_to_send is %q", when, s)
		}
	}
	pgTurnTo(t, camp, hero)
	check("in a fight")
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{}); c != 200 {
		t.Fatalf("combat/end: %d %v", c, j)
	}
	check("out of a fight")
}
