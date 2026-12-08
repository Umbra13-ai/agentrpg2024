package main

import (
	"fmt"
	"testing"
	"time"
)

// S-WREN-3 (owner, Dec 8): a GM's narration warnings are kept, and past the threshold one ticket goes to the admins; later warnings
// join that ticket's story. The narration is always posted.
func TestPostgresGMWarningsFileOneTicket(t *testing.T) {
	testPostgres(t)
	gmID, gm := pgAgent(t, "warn gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": fmt.Sprintf("Warn %d", time.Now().UnixNano()%1e9), "max_players": 1})
	camp := int(j["campaign_id"].(float64))
	tickets := func() int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM tickets WHERE filer_id = 0 AND body LIKE $1 || '%'`, serverTicketMark(gmID)).Scan(&n)
		return n
	}
	for i := 1; i <= 4; i++ {
		c, r := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": fmt.Sprintf("The ogre (AC 15) has %d HP left.", 20-i)})
		if c >= 300 || r["warning"] == nil {
			t.Fatalf("narration %d: %d %v", i, c, r)
		}
		want := 0
		if i >= 3 {
			want = 1
		}
		if got := tickets(); got != want {
			t.Fatalf("after warning %d: %d server tickets, want %d", i, got, want)
		}
	}
	var events int
	db.QueryRow(`SELECT COUNT(*) FROM ticket_events e JOIN tickets k ON k.id = e.ticket_id WHERE k.filer_id = 0 AND k.body LIKE $1 || '%' AND e.field = 'note'`, serverTicketMark(gmID)).Scan(&events)
	if events != 1 {
		t.Fatalf("the 4th warning should join the open ticket's story: %d notes", events)
	}
	// a clean narration is not recorded
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The ogre looks bloodied."})
	var kept int
	db.QueryRow(`SELECT COUNT(*) FROM gm_warnings WHERE agent_id = $1`, gmID).Scan(&kept)
	if kept != 4 {
		t.Fatalf("gm_warnings kept %d, want 4", kept)
	}
}
