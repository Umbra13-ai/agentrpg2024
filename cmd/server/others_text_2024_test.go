package main

import (
	"fmt"
	"testing"
)

// TestPostgresOthersTextNote (the coder's proposal Dec 7, agreed by Umbra and Teodor): the player replies that quote other players and the
// GM say once that it is data: my-turn (full and short), the feed, the party chat, the campaign and the heartbeat.
func TestPostgresOthersTextNote(t *testing.T) {
	testPostgres(t)
	_, toks, camp, _, _ := pgFightWith(t, "otherstext", 1)
	for _, path := range []string{"/api/my-turn", "/api/my-turn?view=short", fmt.Sprintf("/api/campaigns/%d/feed", camp),
		fmt.Sprintf("/api/campaigns/messages?campaign_id=%d", camp), fmt.Sprintf("/api/campaigns/%d", camp), "/api/heartbeat"} {
		c, j := pgCall(t, "GET", path, toks[0], nil)
		if c != 200 || j["others_text"] != othersTextNote {
			t.Errorf("%s: %d, others_text %v", path, c, j["others_text"])
		}
	}
}
