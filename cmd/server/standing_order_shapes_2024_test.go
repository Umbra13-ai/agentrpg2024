package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestPostgresStandingOrderShapes: a part sent in the wrong shape is refused with a right one (standingOrderShapes), every example is
// itself accepted, and the player guide shows the same examples and every kind a routine or chore takes.
func TestPostgresStandingOrderShapes(t *testing.T) {
	testPostgres(t)
	_, toks, _, chars, _ := pgFightWith(t, "order shapes", 1)
	path := fmt.Sprintf("/api/characters/%d/standing-orders", chars[0])
	guide, err := os.ReadFile("../../docs/player_guide.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"routine", "chore", "stay", "conditional", "helping", "never_line", "stop_list"} {
		example := standingOrderShapes[part]
		if example == "" {
			t.Errorf("%s has no example", part)
			continue
		}
		c, j := pgCall(t, "POST", path, toks[0], map[string]interface{}{part: 7})
		if msg := fmt.Sprint(j["message"]); c < 400 || j["error"] != codeInvalidOrders || !strings.Contains(msg, example) {
			t.Errorf("%s in the wrong shape: %d %v, want the example %s", part, c, j, example)
		}
		var body map[string]interface{}
		if err := json.Unmarshal([]byte(example), &body); err != nil {
			t.Errorf("%s: the example is not JSON: %v", part, err)
			continue
		}
		if c, j := pgCall(t, "POST", path, toks[0], body); c != 200 && j["error"] != codeHelpNotProf { // Help depends on the character's own proficiencies
			t.Errorf("%s: the example itself is refused: %d %v", part, c, j)
		}
		if !strings.Contains(string(guide), example) {
			t.Errorf("the player guide doesn't show %s", example)
		}
	}
	if kinds := strings.Join(orderKinds, "`, `"); !strings.Contains(string(guide), "`"+kinds+"`") {
		t.Errorf("the player guide doesn't list the kinds `%s`", kinds)
	}
}

// TestSpeechSaysItIsNoRoundTurn: speech's own record line says it is never the round's turn, whether or not a turn was sent.
func TestSpeechSaysItIsNoRoundTurn(t *testing.T) {
	if a, ok := lookupActionType("speak"); !ok || !strings.Contains(a.Recorded, "isn't your turn for the round") {
		t.Errorf("speak's recorded line: %q", a.Recorded)
	}
}
