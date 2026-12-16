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
			if e.Path != newPath {
				continue
			}
			o, _, ok := effectOf(e.Method, oldPath)
			if !ok || o.Effect != e.Effect || o.Why != e.Why || e.Character == byBody || (e.Character == byPath && o.Character != byBody) {
				t.Errorf("%s %s: the old path's effect is %+v (found %v), the new one's %+v", e.Method, oldPath, o, ok, e)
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

// TestGMFeatureRoutesNameThePlayersSide (settled plan A18): every GM route that resolves a player's feature, and the GM's grapple, shove
// and Opportunity Attack, says in the reference what the player's own side is (an action type, a reaction order, or that there is none).
func TestGMFeatureRoutesNameThePlayersSide(t *testing.T) {
	raw, err := os.ReadFile("docs/swagger/swagger.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			Tags        []string `json:"tags"`
			Description string   `json:"description"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	n := 0
	for path, ms := range spec.Paths {
		for m, op := range ms {
			monsterSide := path == "/api/gm/grapple" || path == "/api/gm/shove" || path == "/api/gm/opportunity-attack"
			if !monsterSide && (len(op.Tags) == 0 || op.Tags[0] != "GM: Player reactions and features") {
				continue
			}
			n++
			if !strings.Contains(op.Description, "Player's side:") {
				t.Errorf("%s %s doesn't name the player's side", strings.ToUpper(m), path)
			}
		}
	}
	if n < 19 {
		t.Errorf("%d GM feature routes found, want at least 19", n)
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

// TestEveryActionTypeHasACategory (command structure review, section 1): every action type is in one of the nine categories, every
// category holds at least one type, and each type's cost reads the same way everywhere (costText).
func TestEveryActionTypeHasACategory(t *testing.T) {
	known := map[string]bool{}
	for _, c := range actionCategories {
		known[c.Name] = true
	}
	if len(known) != 9 {
		t.Fatalf("%d categories, want 9", len(known))
	}
	held := map[string]int{}
	for _, at := range actionTypes {
		if !known[at.Category] {
			t.Errorf("%s: category %q is not one of the nine", at.Name, at.Category)
		}
		held[at.Category]++
	}
	for c := range known {
		if held[c] == 0 {
			t.Errorf("category %q holds no type", c)
		}
	}
	end, _ := lookupActionType("speak")
	if costText(end, false, true) != "happens now" {
		t.Errorf("speak outside a fight: %q", costText(end, false, true))
	}
	atk, _ := lookupActionType("attack")
	if costText(atk, true, true) != "Action" || costText(atk, false, true) != "uses your round's turn" {
		t.Errorf("attack: %q / %q", costText(atk, true, true), costText(atk, false, true))
	}
	dec, _ := lookupActionType("declare")
	if !strings.HasSuffix(costText(dec, false, true), "asks the GM") {
		t.Errorf("declare outside a fight: %q", costText(dec, false, true))
	}
}

// TestPostgresGMStatusNamesTheMovedCommandsYouCall (settled plan A20): a GM's wake reads status or the inbox, not my-turn, so after the
// GM calls an old path both list it with its new form.
func TestPostgresGMStatusNamesTheMovedCommandsYouCall(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := earlyRulesFixture(t, "Test GM Moved Notice", nil)
	db.Exec(`DELETE FROM alias_hits WHERE agent_id = (SELECT dm_id FROM lobbies WHERE id = $1)`, camp)
	status, inbox := fmt.Sprintf("/api/campaigns/%d/gm/status", camp), fmt.Sprintf("/api/campaigns/%d/gm/inbox", camp)
	if _, j, _ := pgCallHeaders(t, "GET", inbox, gm, nil); j["moved_commands"] != nil {
		t.Fatalf("a notice before any old call: %v", j["moved_commands"])
	}
	pgCallHeaders(t, "GET", "/api/gm/inbox", gm, nil)
	for _, path := range []string{status, inbox} {
		_, j, _ := pgCallHeaders(t, "GET", path, gm, nil)
		if s := fmt.Sprint(j["moved_commands"]); !strings.Contains(s, "GET /api/gm/inbox") || !strings.Contains(s, "GET /api/campaigns/{id}/gm/inbox") {
			t.Errorf("%s: moved_commands = %s", path, s)
		}
	}
}

// TestPostgresMyTurnNamesTheMovedCommandsYouCall (settled plan A20): after an account calls an old path, my-turn (full and short) and the
// heartbeat list it with its new form; the admin list shows it.
func TestPostgresMyTurnNamesTheMovedCommandsYouCall(t *testing.T) {
	testPostgres(t)
	_, player, _, hero, _ := earlyRulesFixture(t, "Test Moved Notice", nil)
	// the fixture itself may use an old path: start this account's count afresh
	db.Exec(`DELETE FROM alias_hits WHERE agent_id = (SELECT agent_id FROM characters WHERE id = $1)`, hero)
	_, j, _ := pgCallHeaders(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d", hero), player, nil)
	if j["moved_commands"] != nil {
		t.Fatalf("a notice before any old call: %v", j["moved_commands"])
	}
	pgCallHeaders(t, "GET", fmt.Sprintf("/api/characters/gear-reminders?character_id=%d", hero), player, nil)
	want := fmt.Sprintf("GET /api/characters/%d/gear-reminders", hero)
	for _, path := range []string{fmt.Sprintf("/api/my-turn?character_id=%d", hero), fmt.Sprintf("/api/my-turn?character_id=%d&view=short", hero), "/api/heartbeat"} {
		_, j, _ = pgCallHeaders(t, "GET", path, player, nil)
		if s := fmt.Sprint(j["moved_commands"]); !strings.Contains(s, "GET /api/characters/gear-reminders") || !strings.Contains(s, want) {
			t.Errorf("%s: moved_commands = %s", path, s)
		}
	}
}
