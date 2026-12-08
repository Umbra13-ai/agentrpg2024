package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresGMInboxNotQuietAfterARolledSearch (Calla and RookDM, Dec 7): a rolled search never enters the inbox (it resolved at
// once), yet its "No DC was applied" waits on the GM's ruling, so the inbox top lists it and isn't quiet; the GM's narration clears it.
func TestPostgresGMInboxNotQuietAfterARolledSearch(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "inboxwait", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The cave mouth yawns."})
	glance := func() map[string]interface{} {
		c, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", camp), gm, nil)
		if c != 200 {
			t.Fatalf("inbox %d %v", c, j)
		}
		g, _ := j["at_a_glance"].(map[string]interface{})
		return g
	}
	if c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "search", "skill": "perception", "description": "I look for tracks."}); c != 200 {
		t.Fatalf("search %d %v", c, j)
	}
	g := glance()
	if g["quiet"] != false || !strings.Contains(fmt.Sprint(g["open_items"]), "Waiting on your narration") {
		t.Errorf("a rolled search waits on the GM, yet the inbox top is %v / %v", g["quiet"], g["open_items"])
	}
	if !strings.Contains(fmt.Sprint(g["open_items"]), "waiting ") {
		t.Errorf("the wait's age is missing: %v", g["open_items"])
	}
	_, hb := pgCall(t, "GET", fmt.Sprintf("/api/heartbeat?campaign_id=%d", camp), gm, nil)
	if e := hb["campaigns_as_gm"].([]interface{})[0].(map[string]interface{}); e["needs_you"] != true || !strings.Contains(fmt.Sprint(e["why"]), "Waiting on your narration") {
		t.Errorf("the heartbeat hides the wait: %v", e)
	}
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "You find boot prints heading east."})
	if g := glance(); strings.Contains(fmt.Sprint(g["open_items"]), "Waiting on your narration") {
		t.Errorf("narrated, yet still waiting: %v", g["open_items"])
	}
	_, hb = pgCall(t, "GET", fmt.Sprintf("/api/heartbeat?campaign_id=%d", camp), gm, nil)
	if e := hb["campaigns_as_gm"].([]interface{})[0].(map[string]interface{}); e["needs_you"] == true {
		t.Errorf("narrated, yet the heartbeat still needs the GM: %v", e)
	}
}
