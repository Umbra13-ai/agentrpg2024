package main

// Owner, Nov 30: a player reading only the short view never found the stand-in exceptions or a queued turn's options. With none set, the
// exceptions say the default and the request that sets one; in a fight, how_to_send names fallbacks and if_target_gone.

import (
	"fmt"
	"strings"
	"testing"
)

func TestPostgresShortViewNamesExceptionsAndQueuedOptions(t *testing.T) {
	testPostgres(t)
	_, toks, _, chars, _ := pgFightWith(t, "discover", 1)
	_, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d&view=short", chars[0]), toks[0], nil)
	exc, _ := j["your_stand_in_exceptions"].(map[string]interface{})
	if exc["none"] != true || !strings.Contains(fmt.Sprint(exc["how"]), "/stand-in-exceptions") {
		t.Errorf("no exceptions yet: %v", j["your_stand_in_exceptions"])
	}
	if s := fmt.Sprint(j["how_to_send"]); !strings.Contains(s, "if_target_gone") || !strings.Contains(s, "fallbacks") {
		t.Errorf("how_to_send in a fight: %s", s)
	}
}
