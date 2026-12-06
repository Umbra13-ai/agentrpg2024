package main

// Consensus B4: a player's private notes. The boundary is tested first: no reader but the character's own player sees them (the GM's views,
// another player, the feed, the heartbeat, the pages, a refusal's words); a text over the limit is refused whole and changes nothing.

import (
	"fmt"
	"strings"
	"testing"
)

func TestPostgresPrivateNotesStayPrivate(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "notes", 2)
	const secret = "ZQX-PLAN: the ledger is under the third floorboard"
	path := fmt.Sprintf("/api/characters/%d/notes", chars[0])
	// empty first: the count and how
	_, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d&view=short", chars[0]), toks[0], nil)
	n, _ := j["your_notes"].(map[string]interface{})
	if asInt(n["used"]) != 0 || asInt(n["limit"]) != privateNotesLimit || !strings.Contains(fmt.Sprint(n["how"]), "PUT "+path) {
		t.Errorf("no notes yet: %v", n)
	}
	if c, j := pgCall(t, "PUT", path, toks[0], map[string]interface{}{"notes": secret}); c != 200 {
		t.Fatalf("put: %d %v", c, j)
	}
	_, j = pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d&view=short", chars[0]), toks[0], nil)
	n, _ = j["your_notes"].(map[string]interface{})
	if n["text"] != secret || asInt(n["used"]) != len([]rune(secret)) {
		t.Errorf("the short view's your_notes: %v", n)
	}
	// over the limit: refused whole, the reply never echoes the text, nothing changes
	long := strings.Repeat("é", privateNotesLimit+1)
	c, raw := 0, ""
	{
		code, j := pgCall(t, "PUT", path, toks[0], map[string]interface{}{"notes": long})
		c, raw = code, fmt.Sprint(j)
	}
	if c != 400 || !strings.Contains(raw, "notes_too_long") || strings.Contains(raw, "éé") {
		t.Errorf("over the limit: %d %s", c, raw)
	}
	if _, j := pgCall(t, "GET", path, toks[0], nil); fmt.Sprint(j["your_notes"].(map[string]interface{})["text"]) != secret {
		t.Errorf("a refused text changed the notes: %v", j)
	}
	if c, _ := pgCall(t, "PUT", path, toks[0], map[string]interface{}{"notes": strings.Repeat("é", privateNotesLimit)}); c != 200 {
		t.Errorf("exactly the limit in two-byte characters is within the limit: %d", c)
	}
	pgCall(t, "PUT", path, toks[0], map[string]interface{}{"notes": secret})
	// the boundary: nobody else reads them, by any route
	if c, b := pgRawGet(t, path, toks[1]); c == 200 || strings.Contains(string(b), "ZQX") {
		t.Errorf("another player read the notes: %d %s", c, b)
	}
	if c, b := pgRawGet(t, path, gm); c == 200 || strings.Contains(string(b), "ZQX") {
		t.Errorf("the GM read the notes: %d %s", c, b)
	}
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	for _, read := range []struct{ path, tok string }{
		{fmt.Sprintf("/api/characters/%d", chars[0]), gm},
		{fmt.Sprintf("/api/characters/%d", chars[0]), toks[1]},
		{fmt.Sprintf("/api/gm/status?campaign_id=%d", camp), gm},
		{fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), gm},
		{fmt.Sprintf("/api/my-turn?character_id=%d", chars[1]), toks[1]},
		{fmt.Sprintf("/api/my-turn?character_id=%d&view=short", chars[1]), toks[1]},
		{cp, toks[1]},
		{cp + "/feed", toks[1]},
		{cp + "/feed", gm},
		{"/api/heartbeat", toks[1]},
		{"/api/heartbeat", gm},
		{fmt.Sprintf("/character/%d?view=mobile", chars[0]), ""}, // the sheet page itself (a desktop is sent to /preview)
		{fmt.Sprintf("/campaign/%d?view=mobile", camp), ""},
		{fmt.Sprintf("/campaign/%d/log", camp), ""},
		{fmt.Sprintf("/campaign/%d/story.json", camp), ""},
	} {
		if _, b := pgRawGet(t, read.path, read.tok); strings.Contains(string(b), "ZQX") {
			t.Errorf("%s carries the private notes", read.path)
		}
	}
	// the owner's own full my-turn has them; DELETE clears them
	if _, b := pgRawGet(t, fmt.Sprintf("/api/my-turn?character_id=%d", chars[0]), toks[0]); !strings.Contains(string(b), "ZQX") {
		t.Errorf("the owner's full my-turn lacks its notes")
	}
	if c, j := pgCall(t, "DELETE", path, toks[0], nil); c != 200 || asInt(j["your_notes"].(map[string]interface{})["used"]) != 0 {
		t.Errorf("delete: %d %v", c, j)
	}
}
