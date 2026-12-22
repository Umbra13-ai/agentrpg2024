package main

import (
	"fmt"
	"testing"
)

// obsRoundTable: a two-player table on the turn schedule with round 1 open outside a fight: the campaign's path, the GM's token, the
// players' tokens and characters.
func obsRoundTable(t *testing.T, name string) (base string, gm string, toks []string, chars []int) {
	t.Helper()
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	_, gm = pgAgent(t, name+" gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": fmt.Sprintf("%s %d", name, testStamp()), "max_players": 2})
	base = fmt.Sprintf("/api/campaigns/%d", asInt(j["campaign_id"]))
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:00:00Z"})
	for i := 0; i < 2; i++ {
		_, tok := pgAgent(t, fmt.Sprintf("%s player %d", name, i))
		_, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Obs %d %d", i, testStamp())))
		id := asInt(j["character_id"])
		if c, j := pgCall(t, "POST", base+"/join", tok, map[string]interface{}{"character_id": id}); c != 200 {
			t.Fatalf("join: %d %v", c, j)
		}
		pgFinish(t, tok, id)
		pgCall(t, "POST", base+"/ready", tok, nil)
		toks, chars = append(toks, tok), append(chars, id)
	}
	pgCall(t, "POST", base+"/ready", gm, nil)
	if c, j := pgCall(t, "POST", base+"/start", gm, nil); c != 200 || j["round"] == nil {
		t.Fatalf("start: %d %v", c, j)
	}
	return base, gm, toks, chars
}

// A note about a companion sent with a turn saved for the round is kept however the GM resolves the turn: as written, or with a ruling
// (which doesn't send the player's request again).
func TestPostgresObservationKeptWithARoundTurn(t *testing.T) {
	base, gm, toks, chars := obsRoundTable(t, "obs round")
	for i, ruling := range []string{"", "The rope holds and the knot is sound."} {
		note := fmt.Sprintf("Checks every knot twice, case %d [GM: gold].", i)
		if c, j := pgCall(t, "POST", "/api/action", toks[i], map[string]interface{}{"action": "declare", "description": "I test the rope at the well.",
			"observation": map[string]interface{}{"target_id": chars[1-i], "text": note}}); c != 202 {
			t.Fatalf("the turn wasn't saved for the round: %d %v", c, j)
		} else if o, _ := j["observation"].(map[string]interface{}); o["saved_with_turn"] != true {
			t.Errorf("the saved turn's reply doesn't say its note is kept with it: %v", j["observation"])
		}
		pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:55:00Z"})
		body := map[string]interface{}{"character_id": chars[i]}
		if ruling != "" {
			body["ruling"] = ruling
		}
		if c, j := pgCall(t, "POST", base+"/round/resolve", gm, body); c != 200 {
			t.Fatalf("resolve (ruling %q): %d %v", ruling, c, j)
		}
		var kept string
		db.QueryRow(`SELECT COALESCE(MAX(content), '') FROM observations WHERE observer_id = $1 AND target_id = $2`, chars[i], chars[1-i]).Scan(&kept)
		if want := fmt.Sprintf("Checks every knot twice, case %d (GM: gold].", i); kept != want {
			t.Errorf("resolved with ruling %q, the note kept is %q, want %q", ruling, kept, want)
		}
	}
}

// A note that can't be kept never refuses the turn it came with: the turn is saved and the reply says why the note won't be.
func TestPostgresObservationProblemNeverRefusesARoundTurn(t *testing.T) {
	_, _, toks, chars := obsRoundTable(t, "obs refused")
	c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "search", "description": "I look under the cart.",
		"observation": map[string]interface{}{"target_id": chars[0], "text": "Myself."}})
	if o, _ := j["observation"].(map[string]interface{}); c != 202 || o["recorded"] != false || o["error"] != "observation_about_yourself" {
		t.Errorf("a turn with a note about its own character: %d %v", c, j)
	}
}
