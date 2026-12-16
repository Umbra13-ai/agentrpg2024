package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// Owner, Dec 6: the Universe tab draws every category as the owner's prototype does. Each shelf has entries with a name and group, every
// filter it offers has values, and a monster is its player view (no Armor Class, hit points or actions).
func TestPostgresUniverseShelves(t *testing.T) {
	testPostgres(t)
	dump := os.Getenv("SHELF_DUMP") != ""
	for _, cat := range []string{"spells", "monsters", "magic-items", "weapons", "armor", "gear", "tools", "mounts-vehicles", "feats", "backgrounds", "conditions", "rules", "campaign-templates"} {
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/universe/shelf/"+cat, nil))
		var s shelf
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &s) != nil {
			t.Errorf("%s: %d %.200s", cat, w.Code, w.Body.String())
			continue
		}
		if len(s.Items) == 0 {
			t.Errorf("%s: no entries", cat)
			continue
		}
		for _, it := range s.Items {
			if it.Name == "" || it.Group == "" {
				t.Errorf("%s: an entry without a name or group: %+v", cat, it)
				break
			}
			if s.F1 != nil && it.F[s.F1.Key] == "" {
				t.Errorf("%s: %s has no %s", cat, it.Name, s.F1.Label)
				break
			}
		}
		if cat == "monsters" && (strings.Contains(w.Body.String(), `"ac"`) || strings.Contains(w.Body.String(), `"hp"`) || strings.Contains(w.Body.String(), "Multiattack")) {
			t.Errorf("the monsters' shelf shows a stat block")
		}
		if dump {
			b, _ := json.MarshalIndent(s.Items[len(s.Items)/2], "", " ")
			fmt.Printf("== %s: %d items, f1 %v f2 %v\n%s\n", cat, len(s.Items), s.F1, s.F2, b)
		}
	}
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/universe/shelf/nothing", nil))
	if w.Code != 404 {
		t.Errorf("an unknown category: %d", w.Code)
	}
}
