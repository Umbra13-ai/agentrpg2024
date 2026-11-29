package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"regexp"
	"strconv"
	"testing"
)

// pgCost sends one request through the whole server and returns its status and what its Server-Timing counts: the database calls that
// reached the database and the reads answered from the request's first answer.
func pgCost(t *testing.T, method, path, token string, body interface{}) (code, queries, reused int) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, path, rd)
	r.RemoteAddr = "10.7.1.1:1234"
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	m := regexp.MustCompile(`desc="(\d+) queries, (\d+) reused"`).FindStringSubmatch(w.Header().Get("Server-Timing"))
	if m == nil {
		t.Fatalf("%s %s: no Server-Timing", method, path)
	}
	q, _ := strconv.Atoi(m[1])
	re, _ := strconv.Atoi(m[2])
	return w.Code, q, re
}

// The cost of the hot requests by their own count (phase 3 step 7: E1, E2, E9, E10, E11): my-turn, a character's GET, an attack and a
// narrate in a four-character fight. The limits hold what step 7 reached; MEASURE output is logged.
func TestPostgresRequestCosts(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, monsters := pgFightWith(t, "costs", 4)
	pgExec(t, `UPDATE characters SET hp = 1000, max_hp = 1000 WHERE id = $1`, chars[0])
	pgCost(t, "GET", "/api/my-turn", toks[0], nil) // a first read: the process's one-time reads
	_, myTurn, myTurnReused := pgCost(t, "GET", "/api/my-turn", toks[0], nil)
	_, sheet, _ := pgCost(t, "GET", fmt.Sprintf("/api/characters/%d", chars[0]), toks[0], nil)
	code, attack, _ := pgCost(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "attack", "target_id": monsters[0], "description": "I stab it"})
	if code != 200 {
		t.Fatalf("attack: %d", code)
	}
	code, narrate, _ := pgCost(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The goblins snarl."})
	if code != 200 {
		t.Fatalf("narrate: %d", code)
	}
	t.Logf("MEASURE my-turn %d queries (%d reused), character %d, attack %d, narrate %d", myTurn, myTurnReused, sheet, attack, narrate)
	for _, c := range []struct {
		what       string
		got, limit int
	}{{"my-turn", myTurn, costMyTurn}, {"a character's GET", sheet, costSheet}, {"an attack", attack, costAttack}, {"a narrate", narrate, costNarrate}} {
		if c.got > c.limit {
			t.Errorf("%s made %d queries (limit %d)", c.what, c.got, c.limit)
		}
	}
}

// Nov 29, step 7 (before it): my-turn 130 (147), a character's GET 64 (68), an attack 322 (342; 327 before step 8), a narrate 11.
const (
	costMyTurn  = 140
	costSheet   = 70
	costAttack  = 330
	costNarrate = 20
)

// E1: the stat blocks are parsed once and handed out as copies: a caller that changes one changes nothing another reads.
func TestSRDStatBlocksAreHandedOutAsCopies(t *testing.T) {
	first := srdMonsters2024()
	goblin, ok := srdMonsterNamed("Goblin Warrior")
	if !ok || len(first) != len(srdMonsters2024()) || len(goblin.Actions) == 0 {
		t.Fatalf("the stat blocks: %d, goblin %v", len(first), ok)
	}
	name, text := goblin.Actions[0].Name, goblin.Actions[0].Text
	goblin.Actions[0].Text = "changed"
	goblin.Actions = append(goblin.Actions[:0], srdMonsterEntry{Name: "x"})
	goblin.Abilities["str"] = abilityLine{Score: 99}
	first[0].Name = "changed"
	if len(first[0].Traits) > 0 {
		first[0].Traits[0].Text = "changed"
	}
	again, _ := srdMonsterNamed("goblin-warrior")
	if again.Actions[0].Name != name || again.Actions[0].Text != text || again.Abilities["str"].Score == 99 {
		t.Errorf("a caller's change reached the shared stat block: %+v", again.Actions[0])
	}
	if fresh := srdMonsters2024(); fresh[0].Name == "changed" || (len(fresh[0].Traits) > 0 && fresh[0].Traits[0].Text == "changed") {
		t.Errorf("a change to one list reached the next")
	}
}
