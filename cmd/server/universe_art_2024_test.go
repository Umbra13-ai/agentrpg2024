package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPostgresUniverseArtFromTheDatabase (owner, Dec 6: data in the database, never a list in a page): the artwork the server carries is a
// row of universe_art, and the Universe's routes read it from there; a class's role and kind of casting come from the server too.
func TestPostgresUniverseArtFromTheDatabase(t *testing.T) {
	testPostgres(t)
	seedUniverseArt()
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM universe_art WHERE category = 'species'`).Scan(&n)
	if n == 0 {
		t.Fatal("no species artwork in universe_art")
	}
	db.Exec(`UPDATE universe_art SET path = '/assets/test-elf.webp' WHERE category = 'species' AND slug = 'elf'`)
	defer seedUniverseArt()
	rec := httptest.NewRecorder()
	handleUniverseSpeciesList(rec, httptest.NewRequest("GET", "/api/universe/species", nil))
	if !strings.Contains(rec.Body.String(), "/assets/test-elf.webp") {
		t.Errorf("the species list doesn't read its art from universe_art")
	}
	rec = httptest.NewRecorder()
	handleUniverseClass(rec, httptest.NewRequest("GET", "/api/universe/classes/warlock", nil))
	body := rec.Body.String()
	for _, want := range []string{`"role":"Full Caster"`, `"spellcasting_kind":"pact"`, `"img":"/assets/class-warlock.webp"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the warlock's class reply has no %s", want)
		}
	}
	if strings.Contains(desktopPreviewHTML, "UNI_CLASS_ROLE") {
		t.Errorf("the Universe page keeps its own list of class roles")
	}
}
