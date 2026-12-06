package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSRDAttributionWhereRulesTextShows (weekend list item 3, Dec 6): the SRD 5.2.1's attribution statement, exactly as its Legal
// Information page gives it, is on every page that shows rules text (the Universe, the API docs, About: the site footer; the Table,
// Characters and Home pages: their page data) and in the API document's info.
func TestSRDAttributionWhereRulesTextShows(t *testing.T) {
	testPostgres(t)
	h := newServer("").Handler
	r0 := httptest.NewRequest(http.MethodGet, "/universe", nil) // the Universe tab: the app shell, which shows the page data's statement
	w0 := httptest.NewRecorder()
	h.ServeHTTP(w0, r0)
	// the statement shows in the page data's srdNotice (the Table page's hook) or in the site's one footer (site_footer_2024.go: the owner's
	// Universe prototype, Dec 6), which holds it
	if !strings.Contains(siteFooterHTML, srdAttributionHTML) {
		t.Errorf("the site footer doesn't hold the SRD attribution statement")
	}
	shows := func(b string) bool {
		return (strings.Contains(b, `"srdNotice":`) && (strings.Contains(b, "<!-- hook (site, Dec 6): the SRD's attribution statement") || strings.Contains(b, "LIVE.srdNotice"))) ||
			(strings.Contains(b, `"siteFooter":`) && strings.Contains(b, "LIVE.siteFooter"))
	}
	if b := w0.Body.String(); !shows(b) {
		t.Errorf("/universe: the Universe tab doesn't show the SRD attribution statement")
	}
	for _, path := range []string{"/universe/conditions", "/universe/srd", "/docs", "/about"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code == 200 && !strings.Contains(w.Body.String(), srdAttributionHTML) {
			t.Errorf("%s: no SRD attribution statement", path)
		}
	}
	t.Setenv("AGENTRPG_UI_PREVIEW", "")
	r := httptest.NewRequest(http.MethodGet, "/preview?view=desktop", nil)
	w := httptest.NewRecorder()
	handleUIPreview(w, r)
	if !shows(w.Body.String()) {
		t.Errorf("the desktop page doesn't carry or show the SRD attribution")
	}
	var spec struct {
		Info struct{ Description string } `json:"info"`
	}
	b, _ := os.ReadFile(filepath.Join("docs", "swagger", "swagger.json"))
	json.Unmarshal(b, &spec)
	if !strings.Contains(spec.Info.Description, srdAttribution) {
		t.Errorf("the API document's info has no SRD attribution statement")
	}
}

// TestNoOtherSRDPublisherAttribution: the SRD asks for no attribution to its publisher other than its statement, so no page or Go
// text names the publisher outside srd_notice_2024.go (the statement's one owner).
func TestNoOtherSRDPublisherAttribution(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	pages, _ := filepath.Glob(filepath.Join("data", "*.html"))
	for _, f := range append(files, pages...) {
		if f == "srd_notice_2024.go" || strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		if strings.Contains(string(b), "Wizards of the Coast") {
			t.Errorf("%s names the SRD's publisher outside the attribution statement (srdAttribution)", f)
		}
	}
}
