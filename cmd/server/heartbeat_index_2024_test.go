package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"testing"
)

// Smaller wakes, step 2 (settled Dec 6 2026): the heartbeat is an index by default (one small entry a campaign), filtered by campaign_id and
// needs=me, with unread_count after read_since; view=full is the old reply.
func TestPostgresHeartbeatIndex(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "hbindex", 1)
	_ = chars
	_, hb := pgCall(t, "GET", "/api/heartbeat", gm, nil)
	list, _ := hb["campaigns_as_gm"].([]interface{})
	if len(list) != 1 {
		t.Fatalf("the GM's index: %v", hb["campaigns_as_gm"])
	}
	entry := list[0].(map[string]interface{})
	if entry["campaign_document"] != nil || entry["recent_actions"] != nil {
		t.Errorf("the index carries the full entry: %v", entry)
	}
	if b, _ := json.Marshal(entry); len(b) > 600 {
		t.Errorf("an index entry is %d bytes, want about 400: %s", len(b), b)
	}
	if _, full := pgCall(t, "GET", "/api/heartbeat?view=full", gm, nil); full["campaigns_as_gm"].([]interface{})[0].(map[string]interface{})["campaign_document"] == nil {
		t.Errorf("view=full lost the campaign document")
	}
	if _, other := pgCall(t, "GET", fmt.Sprintf("/api/heartbeat?campaign_id=%d", camp+100000), gm, nil); len(other["campaigns_as_gm"].([]interface{})) != 0 {
		t.Errorf("campaign_id kept another campaign")
	}

	// read_since: the actions and chat after it are counted
	readAt := fmt.Sprint(hb["read_at"])
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "Thunder rolls."})
	_, again := pgCall(t, "GET", "/api/heartbeat?read_since="+url.QueryEscape(readAt), gm, nil)
	if e := again["campaigns_as_gm"].([]interface{})[0].(map[string]interface{}); asInt(e["unread_count"]) < 1 || e["newest_narration"] != "Thunder rolls." {
		t.Errorf("after a narration: %v", e)
	}

	// needs=me: a player whose turn isn't open has nothing that needs them; the filter drops the campaign
	_, p := pgCall(t, "GET", "/api/heartbeat", toks[0], nil)
	pe := p["campaigns_as_player"].([]interface{})[0].(map[string]interface{})
	_, pn := pgCall(t, "GET", "/api/heartbeat?needs=me", toks[0], nil)
	kept := len(pn["campaigns_as_player"].([]interface{}))
	if (pe["needs_you"] == true) != (kept == 1) {
		t.Errorf("needs=me kept %d with needs_you %v", kept, pe["needs_you"])
	}
}
