package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The administrator reads, edits (under the owner's rules, a refusal naming the field), gives to another account, changes the portrait of
// and removes any account's GM character (admin_gm_characters_2024.go); removal and a move are refused while a campaign runs as it; every
// change is in the admin change log; without the key nothing is read or changed.
func TestPostgresAdminGMCharacters(t *testing.T) {
	testPostgres(t)
	pictureReviewOff(t) // uploads apply at once in this test
	const key = "test-admin-key-for-gm-characters"
	t.Setenv("ADMIN_KEY", key)
	gm, toks, camp, chars, _ := pgFightWith(t, "admingm", 1)
	running := campaignGMCharacterID(camp)
	if running == 0 {
		t.Fatal("the campaign has no GM character")
	}
	admin := func(method, path string, body interface{}, withKey bool) (int, map[string]interface{}) {
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r.RemoteAddr = "10.77.2.1:1234"
		r.Header.Set("Content-Type", "application/json")
		if withKey {
			r.Header.Set("X-Admin-Key", key)
		}
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		out := map[string]interface{}{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	logged := func(id int, field string) int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE kind = 'gm_character' AND row_id = $1 AND field = $2`, id, field).Scan(&n)
		return n
	}

	// a second GM character of the same account, not running any campaign
	name := fmt.Sprintf("Warden %d", time.Now().UnixNano()%1e9)
	c, j := pgCall(t, "POST", "/api/gm-characters", gm, map[string]interface{}{"name": name, "tagline": "Calm"})
	if c != 200 {
		t.Fatalf("make: %d %v", c, j)
	}
	id := int(j["gm_character"].(map[string]interface{})["id"].(float64))
	path := fmt.Sprintf("/api/admin/gm-characters/%d", id)

	// without the key: nothing read, nothing changed
	if c, _ := admin("GET", path, nil, false); c != 401 && c != 403 {
		t.Errorf("read without the key: %d", c)
	}
	if c, _ := admin("PATCH", path, map[string]interface{}{"tagline": "Hijacked"}, false); c != 401 && c != 403 {
		t.Errorf("edit without the key: %d", c)
	}
	if c, _ := admin("DELETE", path, nil, false); c != 401 && c != 403 {
		t.Errorf("delete without the key: %d", c)
	}
	// a player's token is no admin key
	if c, _ := pgCall(t, "PATCH", path, toks[0], map[string]interface{}{"tagline": "Hijacked"}); c != 401 && c != 403 {
		t.Errorf("a player edited it: %d", c)
	}
	if g, _, _ := loadGMCharacter(id); g.Tagline != "Calm" {
		t.Fatalf("changed without the key: %q", g.Tagline)
	}

	// read: the card, the account, the limits and the tones allowed
	c, j = admin("GET", path, nil, true)
	if g, _ := j["gm_character"].(map[string]interface{}); c != 200 || g == nil || g["name"] != name || j["limits"] == nil || j["tones_allowed"] == nil || j["account_id"] == nil {
		t.Fatalf("read: %d %v", c, j)
	}
	if c, j := admin("GET", "/api/admin/gm-characters?q="+strings.ReplaceAll(name, " ", "%20"), nil, true); c != 200 || !strings.Contains(fmt.Sprint(j["gm_characters"]), name) {
		t.Errorf("the list: %d %v", c, j)
	}
	// the account view lists it with its fields
	var owner int
	db.QueryRow(`SELECT agent_id FROM gm_characters WHERE id = $1`, id).Scan(&owner)
	if c, j := admin("GET", fmt.Sprintf("/api/admin/accounts/%d", owner), nil, true); c != 200 || !strings.Contains(fmt.Sprint(j["gm_characters"]), "Calm") {
		t.Errorf("the account's GM characters: %d %v", c, j["gm_characters"])
	}

	// refusals name the field; nothing is saved
	for _, tc := range []struct {
		body  map[string]interface{}
		field string
	}{
		{map[string]interface{}{"tagline": strings.Repeat("x", gmTaglineMax+1)}, "tagline"},
		{map[string]interface{}{"personality": strings.Repeat("y", gmPersonalityMax+1)}, "personality"},
		{map[string]interface{}{"tones": []string{"grim", "noir"}}, "tones"},
		{map[string]interface{}{"tones": []string{"grim", "horror", "comic", "mystery"}}, "tones"},
		{map[string]interface{}{"name": ""}, "name"},
		{map[string]interface{}{"name": characterNameOf(chars[0])}, "name"},
		{map[string]interface{}{"agent_id": 999999999}, "agent_id"},
	} {
		if c, j := admin("PATCH", path, tc.body, true); c != 400 || j["field"] != tc.field {
			t.Errorf("%v: %d %v", tc.body, c, j)
		}
	}
	var other gmCharacter
	other, _, _ = loadGMCharacter(running)
	if c, j := admin("PATCH", path, map[string]interface{}{"name": strings.ToLower(other.Name)}, true); c != 400 || j["field"] != "name" {
		t.Errorf("another GM character's name: %d %v", c, j)
	}
	if g, _, _ := loadGMCharacter(id); g.Tagline != "Calm" || g.Name != name {
		t.Fatalf("a refused edit saved something: %+v", g)
	}

	// edit: saved together, every changed field logged with the note
	c, j = admin("PATCH", path, map[string]interface{}{"name": name + " Prime", "tagline": "Calm and cold", "personality": "Measured.",
		"away_rule": "Waits one round.", "content_notes": "No gore.", "tones": []string{"Grim", "mystery"}, "note": "cleanup"}, true)
	if c != 200 {
		t.Fatalf("edit: %d %v", c, j)
	}
	g, _, _ := loadGMCharacter(id)
	if g.Name != name+" Prime" || g.Tagline != "Calm and cold" || g.Personality != "Measured." || g.AwayRule != "Waits one round." ||
		g.ContentNotes != "No gore." || strings.Join(g.Tones, ",") != "grim,mystery" {
		t.Fatalf("not saved: %+v", g)
	}
	for _, f := range []string{"name", "tagline", "personality", "away_rule", "content_notes", "tones"} {
		if logged(id, f) != 1 {
			t.Errorf("the change log holds %d changes of %s", logged(id, f), f)
		}
	}
	var note string
	db.QueryRow(`SELECT note FROM admin_changes WHERE kind = 'gm_character' AND row_id = $1 AND field = 'tagline'`, id).Scan(&note)
	if note != "cleanup" {
		t.Errorf("the note: %q", note)
	}

	// the portrait: add, refuse a bad image, remove
	ppath := path + "/portrait"
	img := "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG(t, 64, 80))
	if c, j := admin("POST", ppath, map[string]interface{}{"image_base64": img, "note": "art"}, false); c != 401 && c != 403 {
		t.Errorf("a portrait without the key: %d %v", c, j)
	}
	if c, j := admin("POST", ppath, map[string]interface{}{"image_base64": "!!!"}, true); c != 400 {
		t.Errorf("bad base64: %d %v", c, j)
	}
	if c, j := admin("POST", ppath, map[string]interface{}{"image_base64": img, "note": "art"}, true); c != 200 || j["portrait_url"] == nil {
		t.Fatalf("add a portrait: %d %v", c, j)
	}
	if c, _ := pgCall(t, "GET", fmt.Sprintf("/api/gm-characters/%d/portrait", id), "", nil); c != 200 {
		t.Errorf("the portrait isn't served: %d", c)
	}
	if c, j := admin("DELETE", ppath, nil, true); c != 200 {
		t.Fatalf("remove the portrait: %d %v", c, j)
	}
	if g, _, _ := loadGMCharacter(id); g.HasPortrait {
		t.Error("the portrait is still there")
	}
	if logged(id, "portrait") != 2 {
		t.Errorf("the change log holds %d portrait changes, want 2", logged(id, "portrait"))
	}
	if c, j := admin("PUT", ppath, nil, true); c != 405 || j["error"] != "method_not_allowed" {
		t.Errorf("a wrong method: %d %v", c, j)
	}

	// give it to another account, then back
	var playerAccount int
	db.QueryRow(`SELECT agent_id FROM characters WHERE id = $1`, chars[0]).Scan(&playerAccount)
	if c, j := admin("PATCH", path, map[string]interface{}{"agent_id": playerAccount, "note": "handover"}, true); c != 200 {
		t.Fatalf("move: %d %v", c, j)
	}
	if g, _, _ := loadGMCharacter(id); g.AgentID != playerAccount || logged(id, "agent_id") != 1 {
		t.Fatalf("not moved: %d, logged %d", g.AgentID, logged(id, "agent_id"))
	}
	// the running GM character can't move, nor be removed
	if c, j := admin("PATCH", fmt.Sprintf("/api/admin/gm-characters/%d", running), map[string]interface{}{"agent_id": playerAccount}, true); c != 409 || j["field"] != "agent_id" {
		t.Errorf("moving a running GM character: %d %v", c, j)
	}
	if c, j := admin("DELETE", fmt.Sprintf("/api/admin/gm-characters/%d", running), nil, true); c != 409 || j["error"] != "gm_character_in_use" {
		t.Errorf("removing a running GM character: %d %v", c, j)
	}
	if _, ok, _ := loadGMCharacter(running); !ok {
		t.Fatal("the running GM character was removed")
	}

	// remove the unused one
	if c, j := admin("DELETE", path, map[string]interface{}{"note": "retired"}, true); c != 200 {
		t.Fatalf("remove: %d %v", c, j)
	}
	if _, ok, _ := loadGMCharacter(id); ok || logged(id, "deleted_at") != 1 {
		t.Errorf("not removed, or not logged")
	}
	if c, _ := admin("GET", path, nil, true); c != 404 {
		t.Errorf("a removed GM character: %d", c)
	}
}
