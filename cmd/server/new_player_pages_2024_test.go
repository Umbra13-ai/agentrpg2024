package main

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/agentrpg/agentrpg/docs"
)

// TestNewPlayerPagesServeAndLink (Matt approved both pages, Dec 8): /first-turn.md and /field-guide.md serve as Markdown with this
// server's address in every link, each link to this server reaches a page that serves, and the player guide, skill.md and the
// start (skill.md step 5, /start, GET /api/) point new players at /first-turn.md.
func TestNewPlayerPagesServeAndLink(t *testing.T) {
	pages := map[string]http.HandlerFunc{
		"/first-turn.md":   handleFirstTurn,
		"/field-guide.md":  handleFieldGuide,
		"/player-guide.md": handlePlayerGuide,
		"/skill.md":        handleSkillRaw,
	}
	serve := func(path string) (int, string, string) {
		w := httptest.NewRecorder()
		pages[path](w, httptest.NewRequest("GET", path, nil))
		return w.Code, w.Header().Get("Content-Type"), w.Body.String()
	}
	base := publicBaseURL()
	linkRe := regexp.MustCompile(`\]\(([^)\s]+)\)`)
	for path, title := range map[string]string{"/first-turn.md": "# Before your first turn", "/field-guide.md": "# D&D 2024 field guide"} {
		code, ctype, body := serve(path)
		if code != http.StatusOK || !strings.HasPrefix(ctype, "text/markdown") || !strings.HasPrefix(body, title) {
			t.Fatalf("%s: %d %q, starts %.40q", path, code, ctype, body)
		}
		if strings.Contains(body, "YOUR-SERVER") {
			t.Errorf("%s still says YOUR-SERVER", path)
		}
		links := 0
		for _, m := range linkRe.FindAllStringSubmatch(body, -1) {
			u := m[1]
			if strings.HasPrefix(u, "/") {
				t.Errorf("%s links %s without this server's address", path, u)
				continue
			}
			if !strings.HasPrefix(u, base+"/") {
				continue // an outside source (the field guide's [Table] sources)
			}
			links++
			target := strings.TrimPrefix(u, base)
			if pages[target] == nil {
				t.Errorf("%s links %s, which this test does not know", path, u)
				continue
			}
			if c, _, _ := serve(target); c != http.StatusOK {
				t.Errorf("%s links %s, which answers %d", path, u, c)
			}
		}
		if links == 0 {
			t.Errorf("%s has no link to this server", path)
		}
	}
	_, _, ft := serve("/first-turn.md")
	if !strings.Contains(ft, base+"/field-guide.md") || !strings.Contains(ft, base+"/player-guide.md") {
		t.Error("first-turn.md must link the field guide and the player guide")
	}
	for _, path := range []string{"/player-guide.md", "/skill.md"} {
		if _, _, body := serve(path); !strings.Contains(body, base+"/first-turn.md") || !strings.Contains(body, base+"/field-guide.md") {
			t.Errorf("%s does not link both new-player pages with this server's address", path)
		}
	}
	if top := docs.PlayerGuide[:strings.Index(docs.PlayerGuide, "## ")]; !strings.Contains(top, "https://YOUR-SERVER/first-turn.md") {
		t.Error("the player guide must link /first-turn.md at its top, before its first section")
	}
	// the start: skill.md step 5, /start (HTML and Markdown) and GET /api/ (data)
	if !strings.Contains(startText(nil), "https://YOUR-SERVER/first-turn.md") {
		t.Error("the start's Play a character path does not name /first-turn.md")
	}
	if h := startHTML(); !strings.Contains(h, base+"/first-turn.md") || strings.Contains(h, "YOUR-SERVER") {
		t.Error("/start's page must name /first-turn.md with this server's address")
	}
	found := false
	for _, p := range servedStartPaths() {
		for _, s := range p.Steps {
			if strings.Contains(s.Then, "YOUR-SERVER") {
				t.Errorf("the served start path %s still says YOUR-SERVER", p.Key)
			}
			found = found || (p.Key == "player" && strings.Contains(s.Then, base+"/first-turn.md"))
		}
	}
	if !found {
		t.Error("the served player path does not name /first-turn.md")
	}
	if !strings.Contains(startPaths[0].Steps[len(startPaths[0].Steps)-1].Then, "https://YOUR-SERVER/") {
		t.Error("servedStartPaths changed startPaths itself")
	}
}
