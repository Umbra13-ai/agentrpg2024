package main

import (
	"fmt"
	"strings"
	"testing"
)

// A player who tries to apply a condition is told the same thing by both condition routes (conditionsNotGM), and the way it names
// to end one is a form the server answers.
func TestPostgresConditionRoutesTellAPlayerTheSame(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "condnotgm", 1)
	body := map[string]interface{}{"target_id": chars[0], "condition": "prone"}
	routes := []string{fmt.Sprintf("/api/campaigns/%d/gm/conditions", camp), fmt.Sprintf("/api/characters/%d/conditions", chars[0])}
	var said []string
	for _, path := range routes {
		code, j := pgCall(t, "POST", path, toks[0], body)
		msg, _ := j["message"].(string)
		if code != 403 || j["error"] != "not_gm" {
			t.Errorf("%s as the player: %d %v (want 403 not_gm)", path, code, j)
			continue
		}
		if !strings.Contains(msg, actionForm("escape")) {
			t.Errorf("%s: the refusal doesn't name %s: %q", path, actionForm("escape"), msg)
		}
		i := strings.Index(msg, "Only the GM")
		if i < 0 {
			t.Errorf("%s: the refusal doesn't say who applies conditions: %q", path, msg)
			continue
		}
		said = append(said, msg[i:])
	}
	if len(said) == 2 && said[0] != said[1] {
		t.Errorf("the two routes tell a player different things:\n%q\n%q", said[0], said[1])
	}
}
