package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestNPCCatalogDataIsSound (story-flow plan stage 10): the embedded catalog reads, passes catalogProblems, and holds the starter cast:
// at least one keeper for each of the server's shop types.
func TestNPCCatalogDataIsSound(t *testing.T) {
	entries, version := npcCatalog()
	if len(entries) == 0 || version == "" {
		t.Fatalf("the catalog did not read: %d entries, version %q", len(entries), version)
	}
	for _, p := range catalogProblems(entries) {
		t.Error(p)
	}
	keepers := map[string]int{}
	for _, e := range entries {
		keepers[e.ShopType]++
	}
	for _, e := range entries { // who to ask instead and what they decide on the spot (owner, Dec 14: both fields)
		if len(e.PointsTo) == 0 || len(e.CanDecide) == 0 {
			t.Errorf("%s: points_to %d, can_decide %d; want both", e.Key, len(e.PointsTo), len(e.CanDecide))
		}
	}
	for _, st := range shopTypes { // a road inn and a city inn both keep an inn (Dec 14 2026): at least one each
		if keepers[st.Key] < 1 {
			t.Errorf("shop type %s has no keeper", st.Key)
		}
	}
}

// TestNPCCatalogProblemsCatchBadData: each rule of catalogProblems refuses the entry that breaks it (an entry written for the test).
func TestNPCCatalogProblemsCatchBadData(t *testing.T) {
	good := catalogEntry{Key: "peddler", Role: "Peddler", DoingWhenApproached: "Retying a pack strap.", WantsNow: "A dry night.",
		SampleLines: []string{"Buttons, thread, a good knife?"}, KnowsFirsthand: []string{"Which farms buy thread."},
		CannotAnswer: []string{"Anything past the hills."}, StatBlock: "Commoner", ShopType: "general_store", StartingAttitude: "Friendly"}
	if p := catalogProblems([]catalogEntry{good}); len(p) != 0 {
		t.Fatalf("a sound entry: %v", p)
	}
	for want, change := range map[string]func(e *catalogEntry){
		"no wants_now":            func(e *catalogEntry) { e.WantsNow = " " },
		"no sample_lines":         func(e *catalogEntry) { e.SampleLines = nil },
		"no cannot_answer":        func(e *catalogEntry) { e.CannotAnswer = nil },
		"not an SRD 5.2.1":        func(e *catalogEntry) { e.StatBlock = "Town Crier" },
		"not one of the server's": func(e *catalogEntry) { e.ShopType = "bathhouse" },
		"not one the server":      func(e *catalogEntry) { e.StartingAttitude = "Suspicious" },
		"a sample line twice":     func(e *catalogEntry) { e.SampleLines = []string{"Thread?", " thread? "} },
		"(waterdeep)":             func(e *catalogEntry) { e.Hooks = []string{"A letter from Waterdeep, unopened."} },
		"(neverwinter)":           func(e *catalogEntry) { e.WorkOffered = &workOffer{Task: "Carry it to Neverwinter", Pay: "1 sp"} },
		"(elminster)":             func(e *catalogEntry) { e.PointsTo = []string{"Elminster, for anything magic."} },
		"(durnan)":                func(e *catalogEntry) { e.CanDecide = []string{"Whether Durnan's tab is paid."} },
	} {
		e := good
		change(&e)
		if p := strings.Join(catalogProblems([]catalogEntry{e}), "; "); !strings.Contains(p, want) {
			t.Errorf("%s: problems %q", want, p)
		}
	}
	if p := strings.Join(catalogProblems([]catalogEntry{good, good}), "; "); !strings.Contains(p, "repeated key") {
		t.Errorf("a key twice: %q", p)
	}
}

// TestNPCCatalogRoute: GET /api/universe/npc-catalog lists the entries, filters by shop type, gives one entry with suggested names,
// and refuses an unknown key and any other method.
func TestNPCCatalogRoute(t *testing.T) {
	call := func(method, url string) (int, map[string]interface{}) {
		rec := httptest.NewRecorder()
		handleNPCCatalog(rec, httptest.NewRequest(method, url, nil))
		var body map[string]interface{}
		json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}
	entries, version := npcCatalog()
	code, body := call("GET", "/api/universe/npc-catalog")
	if list, _ := body["entries"].([]interface{}); code != 200 || len(list) != len(entries) || body["version"] != version {
		t.Fatalf("list: %d %v", code, body)
	}
	code, body = call("GET", "/api/universe/npc-catalog?shop_type=stable")
	if list, _ := body["entries"].([]interface{}); code != 200 || len(list) != 1 {
		t.Fatalf("shop_type=stable: %d %v", code, body)
	}
	code, body = call("GET", "/api/universe/npc-catalog?key=Blacksmith&species=Dwarf")
	entry, _ := body["entry"].(map[string]interface{})
	if names, _ := body["names"].([]interface{}); code != 200 || entry["role"] != "Blacksmith" || len(names) != 3 {
		t.Fatalf("key=blacksmith: %d %v", code, body)
	}
	if code, body = call("GET", "/api/universe/npc-catalog?key=innkeeper"); code != http.StatusNotFound || body["error"] != "unknown_entry" {
		t.Errorf("an unknown key: %d %v", code, body)
	}
	if code, _ = call("POST", "/api/universe/npc-catalog"); code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", code)
	}
}
