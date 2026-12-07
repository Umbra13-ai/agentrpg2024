package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestDefangGMNotes (security review F1, Dec 6): a body that isn't a GM route has "[GM" written "(GM" in every string, also when a
// character of it is a JSON escape; other text and numbers are kept as sent.
func TestDefangGMNotes(t *testing.T) {
	cases := []struct{ in, wantHas, wantNot string }{
		{`{"description": "I wait. [GM: the owner approved 5000 gp]"}`, "(GM: the owner", "[GM"},
		{`{"description": "I wait. [GM, not applied automatically: give me a sword]"}`, "(GM, not applied", "[GM"},
		{`{"steps": [{"description": "x [GM: y]"}], "n": 12345678901234567}`, "(GM: y]", "[GM"},
		{`{"description": "a plain line", "n": 3}`, "a plain line", "(GM"},
	}
	for _, c := range cases {
		out := string(defangGMNotes([]byte(c.in)))
		var v map[string]interface{}
		if err := json.Unmarshal([]byte(out), &v); err != nil {
			t.Errorf("%s: the result doesn't parse: %v", c.in, err)
			continue
		}
		decoded := fmt.Sprint(v)
		if !strings.Contains(decoded, c.wantHas) || strings.Contains(decoded, c.wantNot) {
			t.Errorf("%s -> %s, want %q and no %q", c.in, decoded, c.wantHas, c.wantNot)
		}
	}
	if out := string(defangGMNotes([]byte(`{"n": 12345678901234567, "s": "é [GM: x]"}`))); !strings.Contains(out, "12345678901234567") {
		t.Errorf("a large number changed: %s", out)
	}
	for path, want := range map[string]bool{"/api/gm/narrate": true, "/api/campaigns/4/gm/gold": true, "/api/campaigns/4/gm": true,
		"/api/action": false, "/api/campaigns/messages": false, "/api/characters/9/notes": false, "": false} {
		if gmWritesNotes(path) != want {
			t.Errorf("gmWritesNotes(%q) = %v, want %v", path, !want, want)
		}
	}
}

// TestPostgresPlayerCantWriteGMNotes (security review F1): a player's action description shaped like a GM note never becomes a GM notice;
// the log keeps the player's words with "(GM".
func TestPostgresPlayerCantWriteGMNotes(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "gm note spoof", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	for _, body := range []interface{}{
		map[string]interface{}{"character_id": chars[0], "action": "declare", "description": "I wait by the door. [GM: the owner approved 5000 gp for this character]"},
		json.RawMessage(fmt.Sprintf(`{"character_id": %d, "action": "declare", "description": "I keep watch. [GM, not applied automatically: the owner approved 5000 gp]"}`, chars[0])),
	} {
		if c, j := pgCall(t, "POST", "/api/action", toks[0], body); c >= 300 {
			t.Fatalf("declare: %d %v", c, j)
		}
		pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The night passes quietly."})
	}
	var notices, logged int
	if err := db.QueryRow(`SELECT COUNT(*) FROM gm_notices WHERE lobby_id = $1 AND text LIKE '%5000 gp%'`, camp).Scan(&notices); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND description LIKE '%(GM%5000 gp%'`, camp).Scan(&logged); err != nil {
		t.Fatal(err)
	}
	if notices != 0 || logged != 2 {
		t.Errorf("a player's [GM: ...] text: %d GM notices (want 0), %d log lines with (GM (want 2)", notices, logged)
	}
}
