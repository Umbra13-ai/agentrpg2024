package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/agentrpg/agentrpg/docs"
)

// TestPlayerGuideReadsTheShortView (Calla's review of the step 1 guides, Nov 30): section 1 of the player guide tells a player which keys of
// GET /api/my-turn?view=short to read, so each key it names must be one the short view can carry: a key of shortLead, or a name the short view
// builds or picks (shortViewKeys). A key only the full view has would send players looking for something that is never there.
func TestPlayerGuideReadsTheShortView(t *testing.T) {
	g := docs.PlayerGuide
	start, end := strings.Index(g, "## 1."), strings.Index(g, "## 2.")
	if start < 0 || end < start {
		t.Fatal("the player guide has no section 1 before section 2")
	}
	carried := shortViewKeys(t)
	keyRe := regexp.MustCompile("`([a-z_][a-z_.]*)`")
	found := 0
	for _, m := range keyRe.FindAllStringSubmatch(g[start:end], -1) {
		parts := strings.Split(m[1], ".")
		key := parts[0]
		if key == "scene" && len(parts) > 1 {
			key = parts[1]
		}
		found++
		if !carried[key] {
			t.Errorf("the player guide's section 1 names `%s`, which the short view never carries", m[1])
		}
	}
	if found < 5 {
		t.Errorf("read only %d keys from the player guide's section 1; the pattern no longer matches its wording", found)
	}
}

// shortViewKeys: the keys the short view can carry, read from what builds it: shortLead, the keys each pick(...) keeps of a kept key, and the
// keys shortScene writes (never the full view's keys a reply only lends with &tips=1).
func shortViewKeys(t *testing.T) map[string]bool {
	src, err := os.ReadFile("short_view_2024.go")
	if err != nil {
		t.Fatal(err)
	}
	code := string(src)
	keys := map[string]bool{}
	for _, k := range cursorLead(shortLead) { // with the cursor's and view=context's keys (read_cursor_2024.go)
		keys[k] = true
	}
	quoted := regexp.MustCompile(`"([a-z_]+)"`)
	add := func(text string) {
		for _, q := range quoted.FindAllStringSubmatch(text, -1) {
			keys[q[1]] = true
		}
	}
	for _, m := range regexp.MustCompile(`pick\(\w+, ([^)]*)\)`).FindAllStringSubmatch(code, -1) {
		add(m[1])
	}
	start := strings.Index(code, "func shortScene(")
	end := strings.Index(code[start:], "\n}\n")
	if start < 0 || end < 0 {
		t.Fatal("short_view_2024.go has no shortScene")
	}
	scene := code[start : start+end]
	for _, m := range regexp.MustCompile(`scene\["([a-z_]+)"\]`).FindAllStringSubmatch(scene, -1) {
		keys[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`range \[\]string\{([^}]*)\}`).FindAllStringSubmatch(scene, -1) {
		add(m[1])
	}
	return keys
}
