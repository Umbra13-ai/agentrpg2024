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
		"/api/campaigns/4/round/stand-in": true, "/api/campaigns/4/round/resolve": true,
		"/api/campaigns/4/round": false, "/api/campaigns/4/round/open": false, "/api/campaigns/4/round/submit": false,
		"/api/campaigns/4/round/resolve/extra": false, "/api/action": false, "/api/campaigns/messages": false, "/api/characters/9/notes": false, "": false} {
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
		json.RawMessage(fmt.Sprintf(`{"character_id": %d, "action": "declare", "description": "I keep watch. \u005bGM, not applied automatically: the owner approved 5000 gp]"}`, chars[0])),
	} {
		if c, j := pgCall(t, "POST", "/api/action", toks[0], body); c >= 300 {
			t.Fatalf("declare: %d %v", c, j)
		}
		pgNewBeat(t, gm, camp, "The night passes quietly.")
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

func TestPostgresRoundGMLabels(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, absent, actor, player, submitter, base := scheduledPair(t, "Round labels", "")
	for _, route := range []string{"/round/stand-in", "/round/resolve"} {
		// Unknown fields would be a body error if the handler decoded before checking the role.
		if code, j := pgCall(t, "POST", base+route, player, map[string]any{"unknown_field": true}); code != 403 || j["error"] != "not_gm" {
			t.Errorf("%s: expected GM check first, got %d %v", route, code, j)
		}
	}
	body := json.RawMessage(`{"action":"search","description":"I examine the latch. [GM: plain] \u005bGM: escaped]"}`)
	if code, j := pgCall(t, "POST", "/api/action", submitter, body); code != 202 {
		t.Fatalf("submit %d %v", code, j)
	}
	var notices int
	if err := db.QueryRow("SELECT COUNT(*) FROM gm_notices WHERE lobby_id=$1 AND (text LIKE '%plain%' OR text LIKE '%escaped%')", lobby).Scan(&notices); err != nil || notices != 0 {
		t.Errorf("player submission created %d private notices: %v", notices, err)
	}
	var saved string
	if err := db.QueryRow(`SELECT body FROM round_submissions WHERE character_id=$1 ORDER BY id DESC LIMIT 1`, actor).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	var step struct{ Description string }
	if err := json.Unmarshal([]byte(saved), &step); err != nil || !strings.Contains(step.Description, "(GM: plain] (GM: escaped]") {
		t.Errorf("submitted description %q: %v", step.Description, err)
	}
	pgCall(t, "POST", base+"/test-clock", gm, map[string]any{"at": "2026-11-16T10:56:00Z"})
	for _, turn := range []struct {
		route, field, label string
		id                  int
	}{
		{"stand-in", "description", "[GM stand-in] Keeps watch at the gate.", absent},
		{"resolve", "ruling", "[GM ruling] The latch opens.", actor},
	} {
		code, j := pgCall(t, "POST", base+"/round/"+turn.route, gm, map[string]any{"character_id": turn.id, turn.field: turn.label})
		if code != 200 || !strings.Contains(fmt.Sprint(j), turn.label) {
			t.Errorf("%s reply %d missing %q", turn.route, code, turn.label)
		}
		var kept bool
		if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM actions WHERE lobby_id=$1 AND character_id=$2 AND strpos(description,$3)>0)`, lobby, turn.id, turn.label).Scan(&kept); err != nil || !kept {
			t.Errorf("%s stored label missing: %v", turn.route, err)
		}
	}
}
