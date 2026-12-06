package main

// A human's pins (pins_2024.go): the Live tab opens the pinned campaign and the Character tab the pinned character, whatever table moved
// last; a pin that no longer works is cleared and the page says so; the campaign page and the character sheet carry the pin button.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPostgresPinsOpenTheTabs(t *testing.T) {
	testPostgres(t)
	_, _, campA, heroA, _ := earlyRulesFixture(t, "Test Pin Host A", nil)
	_, _, campB, _, _ := earlyRulesFixture(t, "Test Pin Host B", nil) // the newer table: what the tabs open without a pin
	get := func(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		return w
	}
	pin := func(name string, id int) *http.Cookie { return &http.Cookie{Name: name, Value: fmt.Sprint(id)} }
	pinOf := func(w *httptest.ResponseRecorder) string {
		for _, c := range w.Result().Cookies() {
			if c.Name == pinClearedCookie {
				return c.Value
			}
		}
		return ""
	}
	writeAction(db, campB, 0, actionNarration, "The newest scene of any table.", "")                        // B is the table that moved last
	opened := func(w *httptest.ResponseRecorder) int { return appShellData(t, w.Body.String()).CampaignID } // the campaign the Current tab shows
	if w := get("/live"); opened(w) != campB {
		t.Fatalf("without a pin the Live tab opens the newest table (%d): code %d, opened %d", campB, w.Code, opened(w))
	}
	w := get("/live", pin(pinCampaignCookie, campA))
	if opened(w) != campA || pinOf(w) != "" {
		t.Errorf("the pinned campaign %d: not opened", campA)
	}
	// a pin that no longer works: cleared, and the page says so
	// it opens what the tab opens without a pin: the newest table, a real one (not compared with B: other tests on the same database
	// write to their own tables all the time, so the newest one can change between two reads)
	w = get("/live", pin(pinCampaignCookie, 99999999))
	if got := opened(w); pinOf(w) != "campaign" || got <= 0 || got == 99999999 || w.Code != 200 {
		t.Errorf("a pin of no campaign: cleared %q, opened %d (want a real table, as with no pin), code %d", pinOf(w), got, w.Code)
	}
	// the Character tab: the pinned character, else the pinned campaign's party
	if w = get("/character", pin(pinCharacterCookie, heroA)); w.Code != 302 || w.Header().Get("Location") != fmt.Sprintf("/character/%d", heroA) {
		t.Errorf("the pinned character: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w = get("/character", pin(pinCampaignCookie, campA)); w.Code != 302 || w.Header().Get("Location") != fmt.Sprintf("/character/%d", heroA) {
		t.Errorf("the pinned campaign's party: %d %s", w.Code, w.Header().Get("Location"))
	}
	pgExec(t, `UPDATE characters SET deleted_at = NOW() WHERE id = $1`, heroA)
	if w = get("/character", pin(pinCharacterCookie, heroA)); pinOf(w) != "character" || w.Header().Get("Location") == fmt.Sprintf("/character/%d", heroA) {
		t.Errorf("a deleted character's pin: cleared %q, went to %s", pinOf(w), w.Header().Get("Location"))
	}
	pgExec(t, `UPDATE characters SET deleted_at = NULL WHERE id = $1`, heroA)
	// the sheet carries its pin button
	if w = get(fmt.Sprintf("/character/%d?view=mobile", heroA)); !strings.Contains(w.Body.String(), fmt.Sprintf(`data-pin="character" data-pin-id="%d"`, heroA)) {
		t.Errorf("the character sheet has no pin button")
	}
}

// TestPostgresPartyWithoutSpeciesStillServes: a character not yet built (no class or species) never makes the whole table page a 500
// (the full suite of Dec 6: another test's character with no species broke /campaigns and /pinned on a desktop).
func TestPostgresPartyWithoutSpeciesStillServes(t *testing.T) {
	testPostgres(t)
	_, _, camp, hero, _ := earlyRulesFixture(t, "Test No Species Host", nil)
	pgExec(t, `UPDATE characters SET species = NULL, class = NULL WHERE id = $1`, hero)
	for _, path := range []string{fmt.Sprintf("/campaign/%d", camp), "/campaigns", "/pinned"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/130")
		r.AddCookie(&http.Cookie{Name: pinCampaignCookie, Value: fmt.Sprint(camp)})
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Errorf("%s with a character of no species: %d", path, w.Code)
		}
	}
}
