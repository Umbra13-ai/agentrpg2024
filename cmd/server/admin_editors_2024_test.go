package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Owner, Dec 8: the admin editors set every setting, an admin agent's changes need a reason, every change is recorded, and the human
// admin can undo it (admin_editors_2024.go).
func TestPostgresAdminEditorsSettingsAndUndo(t *testing.T) {
	testPostgres(t)
	const key = "test-admin-key-for-editors"
	t.Setenv("ADMIN_KEY", key)
	_, toks, camp, chars, _ := pgFightWith(t, "editors", 1)
	char := chars[0]
	modTok := pgModerator(t)
	call := func(method, path, tok string, body interface{}) (int, map[string]interface{}) {
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r.RemoteAddr = "10.77.3.1:1234"
		r.Header.Set("Content-Type", "application/json")
		if tok == "" {
			r.Header.Set("X-Admin-Key", key)
		} else {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		out := map[string]interface{}{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	lastChange := func(kind string, id int, field string) (int, string, string, string) {
		var cid int
		var oldV, newV, by string
		db.QueryRow(`SELECT id, COALESCE(old_value,''), COALESCE(new_value,''), by_whom FROM admin_changes WHERE kind = $1 AND row_id = $2 AND field = $3 ORDER BY id DESC LIMIT 1`,
			kind, id, field).Scan(&cid, &oldV, &newV, &by)
		return cid, oldV, newV, by
	}
	settings := fmt.Sprintf("/api/admin/campaigns/%d/settings", camp)

	// the campaign's settings: the schedule through the GM's rules, the table hears of it
	pgExec(t, `UPDATE lobbies SET schedule_state = 'off' WHERE id = $1`, camp)
	if c, j := call("POST", settings, modTok, map[string]interface{}{"state": "on"}); c != 400 || j["error"] != "note_required" {
		t.Errorf("an admin agent's change without a reason: %d %v", c, j)
	}
	c, j := call("POST", settings, modTok, map[string]interface{}{"state": "on", "note": "the table was made before the schedule"})
	if c != 200 || !strings.Contains(fmt.Sprint(j["changed"]), "settings.schedule_state") {
		t.Fatalf("the admin agent turns the schedule on: %d %v", c, j)
	}
	stateChange, oldV, newV, by := lastChange("campaign", camp, "settings.schedule_state")
	if oldV != "off" || newV != "on" || !strings.HasPrefix(by, "admin agent ") {
		t.Errorf("the change log: %q -> %q by %q", oldV, newV, by)
	}
	var told int
	db.QueryRow(`SELECT COUNT(*) FROM campaign_messages WHERE lobby_id = $1 AND message LIKE 'An admin changed the campaign''s settings%'`, camp).Scan(&told)
	if told == 0 {
		t.Errorf("the table was not told")
	}
	if c, j := call("POST", settings, "", map[string]interface{}{"table_rules": map[string]string{"visibility": "nonsense"}}); c != 400 {
		t.Errorf("a table rule value the GM couldn't set: %d %v", c, j)
	}
	if c, j := call("POST", fmt.Sprintf("/api/admin/campaigns/%d", camp), "", map[string]interface{}{"set": map[string]interface{}{"table_held": true}}); c != 400 || !strings.Contains(fmt.Sprint(j["message"]), "settings") {
		t.Errorf("the raw table_held is refused, pointing at the settings: %d %v", c, j)
	}

	// an admin agent edits a character with a reason, never deletes it, never undoes
	if c, j := call("POST", fmt.Sprintf("/api/admin/characters/%d", char), modTok, map[string]interface{}{"set": map[string]interface{}{"gold": 77}}); c != 400 || j["error"] != "note_required" {
		t.Errorf("an admin agent's edit without a reason: %d %v", c, j)
	}
	if c, j := call("POST", fmt.Sprintf("/api/admin/characters/%d", char), modTok, map[string]interface{}{"set": map[string]interface{}{"gold": 77}, "note": "a refund"}); c != 200 {
		t.Fatalf("an admin agent's edit: %d %v", c, j)
	}
	goldChange, _, _, by := lastChange("character", char, "gold")
	if !strings.HasPrefix(by, "admin agent ") {
		t.Errorf("the gold change by %q", by)
	}
	if c, _ := call("POST", fmt.Sprintf("/api/admin/characters/%d/delete", char), modTok, nil); c != 403 {
		t.Errorf("an admin agent deletes a character: %d", c)
	}
	if c, _ := call("POST", fmt.Sprintf("/api/admin/changes/%d/undo", goldChange), modTok, nil); c == 200 {
		t.Errorf("an admin agent undid a change")
	}
	if c, _ := call("GET", fmt.Sprintf("/api/admin/characters/%d", char), toks[0], nil); c != 403 {
		t.Errorf("a player reads the admin editor: %d", c)
	}

	// the human admin undoes: the gold, the schedule; the undone change is marked and the undo names it
	if c, j := call("POST", fmt.Sprintf("/api/admin/changes/%d/undo", goldChange), "", nil); c != 200 {
		t.Fatalf("undo the gold: %d %v", c, j)
	}
	var gold int
	db.QueryRow(`SELECT gold FROM characters WHERE id = $1`, char).Scan(&gold)
	if gold == 77 {
		t.Errorf("the undo didn't put the gold back")
	}
	if c, _ := call("POST", fmt.Sprintf("/api/admin/changes/%d/undo", goldChange), "", nil); c != 409 {
		t.Errorf("a second undo of the same change: %d", c)
	}
	undo, _, _, _ := lastChange("character", char, "gold")
	var undoOf int
	db.QueryRow(`SELECT COALESCE(undo_of, 0) FROM admin_changes WHERE id = $1`, undo).Scan(&undoOf)
	if undoOf != goldChange {
		t.Errorf("the undo names change %d, not %d", undoOf, goldChange)
	}
	if c, j := call("POST", fmt.Sprintf("/api/admin/changes/%d/undo", stateChange), "", nil); c != 200 {
		t.Fatalf("undo the schedule: %d %v", c, j)
	}
	var state string
	db.QueryRow(`SELECT COALESCE(schedule_state, 'off') FROM lobbies WHERE id = $1`, camp).Scan(&state)
	if state != "off" {
		t.Errorf("the schedule after the undo: %s", state)
	}

	// a change edited again since can't be undone until the later one is
	call("POST", fmt.Sprintf("/api/admin/characters/%d", char), "", map[string]interface{}{"set": map[string]interface{}{"gold": 5}})
	first, _, _, _ := lastChange("character", char, "gold")
	call("POST", fmt.Sprintf("/api/admin/characters/%d", char), "", map[string]interface{}{"set": map[string]interface{}{"gold": 6}})
	if c, _ := call("POST", fmt.Sprintf("/api/admin/changes/%d/undo", first), "", nil); c != 409 {
		t.Errorf("undo of a change edited again since: %d", c)
	}

	// a GM character's tagline, and the change list says what can be undone
	g := campaignGMCharacterID(camp)
	tagline := fmt.Sprintf("Keeper %d", time.Now().UnixNano()%1e6)
	if c, j := call("PATCH", fmt.Sprintf("/api/admin/gm-characters/%d", g), modTok, map[string]interface{}{"tagline": tagline, "note": "typo"}); c != 200 {
		t.Fatalf("an admin agent edits a GM character: %d %v", c, j)
	}
	tagChange, oldTag, _, _ := lastChange("gm_character", g, "tagline")
	if c, j := call("POST", fmt.Sprintf("/api/admin/changes/%d/undo", tagChange), "", nil); c != 200 {
		t.Fatalf("undo the tagline: %d %v", c, j)
	}
	if gc, _, _ := loadGMCharacter(g); gc.Tagline != oldTag {
		t.Errorf("the tagline after the undo: %q, want %q", gc.Tagline, oldTag)
	}
	_, j = call("GET", fmt.Sprintf("/api/admin/changes?kind=gm_character&id=%d", g), modTok, nil)
	list, _ := j["changes"].([]interface{})
	if len(list) == 0 {
		t.Fatalf("an admin agent reads the change list: %v", j)
	}
	for _, e := range list {
		if c := e.(map[string]interface{}); int(c["id"].(float64)) == tagChange && (c["undone"] != true || c["undoable"] != false) {
			t.Errorf("the undone change in the list: %v", c)
		}
	}
}
