package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// A declaration that reads as casting a spell is listed for the GM with a line saying nothing was cast and no slot spent.
func TestPostgresDeclaredCastToldToTheGM(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "declcast", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	status := func() string {
		c, j := pgCall(t, "GET", fmt.Sprintf("/api/gm/inbox?campaign_id=%d", camp), gm, nil)
		if c != 200 {
			t.Fatalf("inbox %d %v", c, j)
		}
		var all []string
		items, _ := j["inbox"].([]interface{})
		for _, it := range items {
			all = append(all, fmt.Sprint(it.(map[string]interface{})["status"]))
		}
		return strings.Join(all, " | ")
	}
	if c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "declare",
		"description": "She kneels beside the guard and casts Cure Wounds on him (one level 1 spell slot)."}); c != 200 && c != 202 {
		t.Fatalf("declare: %d %v", c, j)
	}
	if s := status(); !strings.Contains(s, "no spell was cast and no spell slot was spent") {
		t.Errorf("the GM is not told the declared cast did nothing: %s", s)
	}
}

// declaredCastGMNote speaks only of a declaration that reads as a cast.
func TestDeclaredCastGMNote(t *testing.T) {
	for _, c := range []struct {
		action, text string
		want         bool
	}{
		{"declare", "She casts Cure Wounds on him (one level 1 spell slot).", true},
		{"other", "I spend a spell slot to heal him.", true},
		{"declare", "I pry the idol from the altar.", false},
		{"declare", "With nothing left in her to cast, she says a prayer.", false},
		{"declare", "She spends no spell slots and just watches.", false},
		{"cast", "She casts Cure Wounds on him (one level 1 spell slot).", false},
	} {
		if got := declaredCastGMNote(c.action, c.text) != ""; got != c.want {
			t.Errorf("%s %q: %v, want %v", c.action, c.text, got, c.want)
		}
	}

}

// A turn saved in a round is read from its request bodies: a declared cast among them is named, a plain step is not.
func TestSubmittedDeclaredCastNote(t *testing.T) {
	cast := `{"action": "declare", "description": "She casts Cure Wounds on him (one level 1 spell slot)."}`
	plain := `{"action": "declare", "description": "I keep watch by the fire."}`
	if declaredCastInBody(cast) == "" || declaredCastInBody(plain) != "" || declaredCastInBody("not json") != "" {
		t.Error("declaredCastInBody reads one body wrong")
	}
	list := func(bodies ...string) string { b, _ := json.Marshal(bodies); return string(b) }
	if submittedDeclaredCastNote(list(plain, cast)) == "" {
		t.Error("a declared cast in the second step is missed")
	}
	if submittedDeclaredCastNote(list(plain)) != "" || submittedDeclaredCastNote("[]") != "" {
		t.Error("a plain turn is named")
	}
}
