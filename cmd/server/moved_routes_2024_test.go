package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestMovedCharacterRoutesAreListedEverywhere (C3, command structure review Dec 5): every route moved into the path keeps its round
// effect at the new path, with the character named by the path, and the API reference lists the new path and marks the old one
// deprecated with its successor.
func TestMovedCharacterRoutesAreListedEverywhere(t *testing.T) {
	raw, err := os.ReadFile("docs/swagger/swagger.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]map[string]interface{} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	for _, verb := range characterPathVerbs {
		oldPath, newPath := "/api/characters/"+verb, "/api/characters/{id}/"+verb
		for _, e := range routeEffects {
			if e.Path != oldPath {
				continue
			}
			n, _, ok := effectOf(e.Method, "/api/characters/7/"+verb)
			if !ok || n.Effect != e.Effect || n.Why != e.Why || (e.Character == byBody && n.Character != byPath) {
				t.Errorf("%s %s: the new path's effect is %+v (found %v), the old one's %+v", e.Method, newPath, n, ok, e)
			}
		}
		if len(spec.Paths[oldPath]) == 0 || len(spec.Paths[newPath]) != len(spec.Paths[oldPath]) {
			t.Errorf("%s: the reference has %d methods at the old path and %d at the new", verb, len(spec.Paths[oldPath]), len(spec.Paths[newPath]))
		}
		for m, o := range spec.Paths[oldPath] {
			if o["deprecated"] != true || o["x-moved-to"] != strings.ToUpper(m)+" "+newPath {
				t.Errorf("%s %s: not marked as moved to %s (%v, %v)", m, oldPath, newPath, o["deprecated"], o["x-moved-to"])
			}
		}
	}
}

// pgCallHeaders is pgCall that also returns the reply's headers.
func pgCallHeaders(t *testing.T, method, path, token string, body interface{}) (int, map[string]interface{}, http.Header) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, path, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	out := map[string]interface{}{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out, w.Header()
}

// TestPostgresCharacterRoutesTakeTheCharacterInThePath (C3): /api/characters/{id}/<verb> does what the old route did with character_id;
// the old route still works and says where it moved (moved_to in the body, Deprecation and Link headers) and is counted; a
// character_id that names another character is refused and changes nothing.
func TestPostgresCharacterRoutesTakeTheCharacterInThePath(t *testing.T) {
	testPostgres(t)
	_, player, _, hero, _ := earlyRulesFixture(t, "Test Path Form", nil)
	newPath := fmt.Sprintf("/api/characters/%d/reminders", hero)

	// a read and a change in the new form: no moved_to, no Deprecation
	code, j, h := pgCallHeaders(t, "GET", newPath, player, nil)
	if code != 200 || j["moved_to"] != nil || h.Get("Deprecation") != "" || asInt(j["character_id"]) != hero {
		t.Fatalf("GET %s: %d %v %v", newPath, code, j, h)
	}
	code, j, _ = pgCallHeaders(t, "POST", newPath, player, map[string]interface{}{"kind": "turn", "mode": "off"})
	if code != 200 || j["moved_to"] != nil {
		t.Fatalf("POST %s: %d %v", newPath, code, j)
	}
	_, j, _ = pgCallHeaders(t, "GET", newPath, player, nil)
	if !strings.Contains(fmt.Sprint(j["reminders"]), "off") {
		t.Errorf("the change in the new form wasn't kept: %v", j["reminders"])
	}

	// the old form: the same result, and it says where the route went
	var before int
	db.QueryRow(`SELECT COALESCE(SUM(hits), 0) FROM alias_hits WHERE route = 'POST /api/characters/reminders'`).Scan(&before)
	code, j, h = pgCallHeaders(t, "POST", "/api/characters/reminders", player, map[string]interface{}{"character_id": hero, "kind": "turn", "mode": "brief"})
	if code != 200 || j["moved_to"] != "POST "+newPath || h.Get("Deprecation") != "true" || !strings.Contains(h.Get("Link"), newPath) {
		t.Fatalf("the old form: %d %v %v", code, j, h)
	}
	var after int
	db.QueryRow(`SELECT COALESCE(SUM(hits), 0) FROM alias_hits WHERE route = 'POST /api/characters/reminders'`).Scan(&after)
	if after != before+1 {
		t.Errorf("the alias call wasn't counted: %d then %d", before, after)
	}
	code, j, _ = pgCallHeaders(t, "GET", fmt.Sprintf("/api/characters/reminders?character_id=%d", hero), player, nil)
	if code != 200 || j["moved_to"] != "GET "+newPath || !strings.Contains(fmt.Sprint(j["reminders"]), "brief") {
		t.Errorf("the old read: %d %v", code, j)
	}

	// a body or query naming another character is refused
	code, j, _ = pgCallHeaders(t, "POST", newPath, player, map[string]interface{}{"character_id": hero + 1, "kind": "turn", "mode": "off"})
	if code != 400 || j["error"] != "id_mismatch" {
		t.Errorf("another character in the body: %d %v", code, j)
	}
	code, j, _ = pgCallHeaders(t, "GET", newPath+fmt.Sprintf("?character_id=%d", hero+1), player, nil)
	if code != 400 || j["error"] != "id_mismatch" {
		t.Errorf("another character in the query: %d %v", code, j)
	}
	// the same character in the body is fine
	code, j, _ = pgCallHeaders(t, "POST", newPath, player, map[string]interface{}{"character_id": hero, "kind": "turn", "mode": "full"})
	if code != 200 {
		t.Errorf("the same character in the body: %d %v", code, j)
	}

	// a route under guardCharacterRead, read in the new form
	code, j, _ = pgCallHeaders(t, "GET", fmt.Sprintf("/api/characters/%d/weapon-masteries", hero), player, nil)
	if code != 200 || j["moved_to"] != nil {
		t.Errorf("GET weapon-masteries in the new form: %d %v", code, j)
	}
}
