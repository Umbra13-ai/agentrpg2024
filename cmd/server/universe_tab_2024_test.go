package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The desktop Universe tab (owner, Dec 6: the prototype, with the real information): every category the Universe lists reads as groups
// of entries from its own page, an entry with a page reads as a reader without the page's back link, and a monster's reader is the
// player view (no stat block).
func TestPostgresUniverseTabBrowse(t *testing.T) {
	testPostgres(t)
	h := newServer("").Handler
	get := func(path string) (int, map[string]interface{}) {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out map[string]interface{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	type entry = universeTabEntry
	readers := 0
	for _, c := range universeCategories() {
		code, out := get("/api/universe/browse/" + c.Key)
		if code != 200 {
			t.Errorf("%s: %d %v", c.Key, code, out)
			continue
		}
		raw, _ := json.Marshal(out["groups"])
		var groups []universeTabGroup
		json.Unmarshal(raw, &groups)
		n, withBody, sample := 0, 0, entry{}
		for _, g := range groups {
			for _, e := range g.Entries {
				n++
				if e.Name == "" {
					t.Errorf("%s: an entry with no name in group %q", c.Key, g.Name)
				}
				if e.Body != "" {
					withBody++
				}
				if sample.Name == "" {
					sample = e
				}
			}
		}
		t.Logf("%-20s %-22s %3d entries in %2d groups, %3d with a body; first %q (%s) key %q", c.Key, c.Count, n, len(groups), withBody, sample.Name, sample.Meta, sample.Key)
		if c.Key == "rules" && n == 0 {
			continue // the glossary may be unseeded in a test database
		}
		if n == 0 && !strings.HasPrefix(c.Count, "0 ") {
			t.Errorf("%s: no entries read (the page says %s)", c.Key, c.Count)
		}
		if sample.Key != "" && sample.Body == "" {
			code, rd := get("/api/universe/browse/" + c.Key + "/" + sample.Key)
			body, _ := rd["body"].(string)
			if code != 200 || rd["title"] == "" || body == "" || strings.Contains(body, "← All") || strings.Contains(body, "← Back") {
				t.Errorf("%s/%s reader: %d %q %.200q", c.Key, sample.Key, code, rd["title"], body)
			}
			readers++
			if c.Key == "monsters" && (strings.Contains(body, "Armor Class") || strings.Contains(body, "Hit Points")) {
				t.Errorf("a monster's reader shows its stat block: %.300q", body)
			}
		}
	}
	if readers < 5 {
		t.Errorf("only %d categories read an entry's page", readers)
	}
	if code, _ := get("/api/universe/browse/nothing"); code != 404 {
		t.Errorf("an unknown category: %d", code)
	}
	if code, _ := get("/api/universe/browse/spells/no-such-spell-anywhere"); code != 404 {
		t.Errorf("an unknown spell: %d", code)
	}
}
