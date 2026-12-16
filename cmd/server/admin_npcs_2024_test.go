package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// The admin's read of a campaign's NPCs (admin_npcs_2024.go): prepared and met, the GM's fields, and the world facts about each NPC or
// held by it; read only; the admin key is required.
func TestPostgresAdminCampaignNPCs(t *testing.T) {
	testPostgres(t)
	const key = "test-admin-key-for-npcs"
	t.Setenv("ADMIN_KEY", key)
	gm, toks, camp, _, _ := pgFightWith(t, "adminnpcs", 1)
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	call := func(method, path string, admin bool, tok string) (int, map[string]interface{}) {
		r := httptest.NewRequest(method, path, bytes.NewReader(nil))
		r.RemoteAddr = "10.77.3.9:1234"
		if admin {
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
	c, j := pgCall(t, "POST", base+"/campaign/npcs", gm, map[string]interface{}{"name": "Wenna Reed", "state": "prepared", "gm_notes": "the smuggler"})
	if c != 200 {
		t.Fatalf("NPC: %d %v", c, j)
	}
	wenna := fmt.Sprint(j["npc"].(map[string]interface{})["id"])
	pgCall(t, "POST", base+"/campaign/npcs", gm, map[string]interface{}{"name": "Old Tam", "state": "met"})
	if c, j := pgCall(t, "POST", base+"/campaign/npcs/"+wenna+"/knows", gm, map[string]interface{}{"fact": "the ferry runs at dusk"}); c != 200 {
		t.Fatalf("knows: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/campaign/history", gm, map[string]interface{}{"about_kind": "npc", "about": "Old Tam", "scope": "whereabouts", "fact": "at the mill"}); c != 200 {
		t.Fatalf("history: %d %v", c, j)
	}

	path := fmt.Sprintf("/api/admin/campaigns/%d/npcs", camp)
	c, j = call("GET", path, true, "")
	if c != 200 || fmt.Sprint(j["prepared"]) != "1" || fmt.Sprint(j["met"]) != "1" {
		t.Fatalf("the admin's read: %d %v", c, j)
	}
	got := map[string]string{}
	for _, e := range j["npcs"].([]interface{}) {
		n := e.(map[string]interface{})
		got[fmt.Sprint(n["name"])] = fmt.Sprint(n)
	}
	if w := got["Wenna Reed"]; !strings.Contains(w, "the smuggler") || !strings.Contains(w, "the ferry runs at dusk") || !strings.Contains(w, "prepared") {
		t.Errorf("Wenna: her gm_notes, state and the fact she holds: %s", w)
	}
	if o := got["Old Tam"]; !strings.Contains(o, "at the mill") || strings.Contains(o, "ferry") {
		t.Errorf("Old Tam: only the fact about him: %s", o)
	}
	if c, _ := call("POST", path, true, ""); c != 405 {
		t.Errorf("a POST to the read: %d", c)
	}
	if c, _ := call("GET", path, false, toks[0]); c != 401 && c != 403 {
		t.Errorf("a player's read: %d", c)
	}
	if c, _ := call("GET", fmt.Sprintf("/api/admin/campaigns/%d/npcs", camp+1000000), true, ""); c != 404 {
		t.Errorf("no such campaign: %d", c)
	}
}
