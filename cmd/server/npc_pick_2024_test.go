package main

// Story-flow plan stage 10: a GM picks an NPC from the catalog. The pick is a prepared NPC, the GM's editable copy of the entry,
// recording the entry and the catalog's version; what it knows firsthand is world facts it holds, written with it or not at all; its
// name is the GM's or a suggestion; its starting attitude is only suggested; a retried pick (one Idempotency-Key) makes one NPC and a
// second pick of the same entry makes a second person.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPostgresNPCPick(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "npcpick", 1)
	player := toks[0]
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pick := func(tok, key string, body map[string]interface{}) (int, map[string]interface{}, string) {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", base+"/campaign/npcs/pick", bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+tok)
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		out := map[string]interface{}{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out, w.Header().Get("Idempotent-Replay")
	}
	entries, version := npcCatalog()
	var smith catalogEntry
	for _, e := range entries {
		if e.Key == "blacksmith" {
			smith = e
		}
	}
	if smith.Key == "" {
		t.Fatal("the catalog has no blacksmith")
	}
	fromCatalog := func() int {
		var n int
		db.QueryRow(`SELECT count(*) FROM campaign_npcs WHERE lobby_id = $1 AND catalog_entry = 'blacksmith'`, camp).Scan(&n)
		return n
	}
	held := func(name string) int {
		var n int
		db.QueryRow(`SELECT count(*) FROM world_facts WHERE lobby_id = $1 AND holder = $2 AND scope = 'knows'`, camp, name).Scan(&n)
		return n
	}

	// a pick with a suggested name: prepared, the entry and its version, the role as title, the profile, the knowledge as facts
	key := fmt.Sprintf("pick-%d", testStamp())
	c, j, replay := pick(gm, key, map[string]interface{}{"entry": "Blacksmith", "species": "Dwarf"})
	if c != 200 || replay != "" {
		t.Fatalf("the pick: %d %v", c, j)
	}
	npc, _ := j["npc"].(map[string]interface{})
	id, name := fmt.Sprint(npc["id"]), fmt.Sprint(npc["name"])
	if npc["state"] != npcPrepared || npc["catalog_entry"] != "blacksmith" || npc["catalog_version"] != version || npc["title"] != smith.Role ||
		j["name_suggested"] != true || name == "" {
		t.Errorf("the picked NPC: %v", j)
	}
	if p, _ := npc["profile"].(map[string]interface{}); p["wants_now"] != smith.WantsNow || p["knows_firsthand"] != nil {
		t.Errorf("the profile is the entry's playing notes, without what becomes facts: %v", npc["profile"])
	}
	if got := held(name); got != len(smith.KnowsFirsthand) {
		t.Errorf("the facts %s holds: %d, want %d", name, got, len(smith.KnowsFirsthand))
	}
	sa, _ := j["suggested_attitude"].(map[string]interface{})
	if sa["attitude"] != smith.StartingAttitude {
		t.Errorf("the suggested attitude: %v", j["suggested_attitude"])
	}
	if _, a := pgCall(t, "GET", base+"/gm/attitude", gm, nil); strings.Contains(fmt.Sprint(a["attitudes"]), name) {
		t.Errorf("the suggested attitude was set by itself: %v", a["attitudes"])
	}

	// the same key again: the first reply, no second NPC; a second pick of the same entry: a second person
	if c, again, replay := pick(gm, key, map[string]interface{}{"entry": "blacksmith", "species": "Dwarf"}); c != 200 || replay != "true" ||
		fmt.Sprint(again["npc"].(map[string]interface{})["id"]) != id {
		t.Errorf("the retried pick: %d replay %q %v", c, replay, again)
	}
	if n := fromCatalog(); n != 1 {
		t.Errorf("after a retry: %d blacksmiths, want 1", n)
	}
	c, j, _ = pick(gm, key+"-2", map[string]interface{}{"entry": "blacksmith", "name": "Hilda Coalhand"})
	if c != 200 || j["npc"].(map[string]interface{})["name"] != "Hilda Coalhand" || j["name_suggested"] != nil {
		t.Fatalf("a second pick with the GM's name: %d %v", c, j)
	}
	if n := fromCatalog(); n != 2 || held("Hilda Coalhand") != len(smith.KnowsFirsthand) {
		t.Errorf("two picks: %d blacksmiths, Hilda holds %d facts", n, held("Hilda Coalhand"))
	}

	// players: a prepared pick is not theirs to see; met, it shows without the GM's profile and catalog fields
	if _, l := pgCall(t, "GET", base+"/campaign/npcs", player, nil); strings.Contains(fmt.Sprint(l), name) {
		t.Errorf("a player sees a prepared pick: %v", l)
	}
	if c, j := pgCall(t, "PUT", base+"/campaign/npcs/"+id, gm, map[string]interface{}{"state": "met"}); c != 200 {
		t.Fatalf("meet: %d %v", c, j)
	}
	_, l := pgCall(t, "GET", base+"/campaign/npcs", player, nil)
	if s := fmt.Sprint(l); !strings.Contains(s, name) || strings.Contains(s, "profile") || strings.Contains(s, "catalog_") || strings.Contains(s, smith.WantsNow) {
		t.Errorf("a player's view of a met pick: %s", s)
	}

	// refusals add nothing
	for _, tc := range []struct {
		tok  string
		body map[string]interface{}
		code int
		err  string
	}{
		{gm, map[string]interface{}{"entry": "dragon-tamer"}, 404, "unknown_entry"},
		{gm, map[string]interface{}{"entry": "blacksmith", "species": "Treant"}, 400, "unknown_species"},
		{gm, map[string]interface{}{"entry": "blacksmith", "nme": "typo"}, 400, ""},
		{player, map[string]interface{}{"entry": "blacksmith"}, 403, ""},
	} {
		if c, j, _ := pick(tc.tok, "", tc.body); c != tc.code || (tc.err != "" && j["error"] != tc.err) {
			t.Errorf("%v: %d %v, want %d %s", tc.body, c, j, tc.code, tc.err)
		}
	}
	if n := fromCatalog(); n != 2 {
		t.Errorf("a refused pick added an NPC: %d", n)
	}

	// all or nothing: a fact the world history refuses leaves no NPC and no fact behind
	_, err := addCampaignNPCKnowing(camp, campaignNPC{Name: "Half Made", State: npcPrepared, CatalogEntry: "blacksmith", CatalogVersion: version},
		[]worldFactInput{{AboutKind: "other", About: "ok", Scope: "knows", Fact: "fine"}, {AboutKind: "other", About: "", Scope: "knows", Fact: "no topic"}})
	if err == nil {
		t.Fatal("a refused fact: no error")
	}
	if n := fromCatalog(); n != 2 || held("Half Made") != 0 {
		t.Errorf("a refused fact left %d blacksmiths and %d facts", n, held("Half Made"))
	}
}
