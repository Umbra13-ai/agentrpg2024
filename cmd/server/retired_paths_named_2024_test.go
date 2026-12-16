package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// What the server tells an agent to send is a route that works: no reply, hint or how_to_use names a path the router answers 410
// "moved" (moved_routes_2024.go: the router's aliases are the one list of retired paths). Every "METHOD /api/..." written in the
// server's code, a handler's @Description (the API reference) or a guide or page the server serves (data/*.md, data/*.html) is sent through the router as a GM and as a player: an alias answers with moved_to (410 since the aliases ended; an old
// character route missing its character_id, 400) before its handler runs. So that a route that hasn't moved refuses without acting, its
// ids and placeholders name no record (999999999) and its body isn't JSON.
func TestPostgresNoReplyNamesARetiredPath(t *testing.T) {
	testPostgres(t)
	gm, toks, _, _, _ := pgFightWith(t, "retired", 1)
	named := regexp.MustCompile("\\b(GET|POST|PUT|PATCH|DELETE) (/api/[A-Za-z0-9_{}<>%/.-]+)")
	placeholder := regexp.MustCompile(`\{[^}/]*\}|<[^>/]*>|%[dsv]|\bN\b`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	pages, err := filepath.Glob("data/*.*") // the guides and pages the server serves
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		if strings.HasSuffix(p, ".md") || strings.HasSuffix(p, ".html") {
			files = append(files, p)
		}
	}
	type use struct{ where []string }
	found := map[string]*use{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if c := strings.TrimSpace(line); strings.HasSuffix(f, ".go") && strings.HasPrefix(c, "//") && !strings.HasPrefix(c, "// @Description") {
				continue // a code comment tells no agent anything; a handler's @Description is the API reference's text
			}
			for _, m := range named.FindAllStringSubmatch(line, -1) {
				path := strings.TrimRight(placeholder.ReplaceAllString(m[2], "999999999"), "/.")
				key := m[1] + " " + path
				if found[key] == nil {
					found[key] = &use{}
				}
				found[key].where = append(found[key].where, f+":"+itoa(i+1))
			}
		}
	}
	keys := make([]string, 0, len(found))
	for k := range found {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := newServer("").Handler
	for _, k := range keys {
		method, path, _ := strings.Cut(k, " ")
		for _, tok := range []string{gm, toks[0]} {
			r := httptest.NewRequest(method, path, strings.NewReader("{"))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer "+tok)
			r.RemoteAddr = "10.7.3.1:1234"
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if strings.Contains(w.Body.String(), `"moved_to"`) {
				t.Errorf("%s is retired (%s); named at %s", k, movedToOf(w.Body.String()), strings.Join(found[k].where, ", "))
				break
			}
		}
	}
}

func movedToOf(body string) string {
	if m := regexp.MustCompile(`"moved_to":"([^"]*)"`).FindStringSubmatch(body); m != nil {
		return "moved to " + m[1]
	}
	return "moved"
}

// actionForm names an action type the server has (lookupActionType): a reply that tells a player to send an action names one that runs.
func TestActionFormNamesAnActionType(t *testing.T) {
	call := regexp.MustCompile(`actionForm\("([a-z_]+)"`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			n++
			if _, ok := lookupActionType(m[1]); !ok {
				t.Errorf("%s: actionForm(%q) names no action type", f, m[1])
			}
		}
	}
	if n == 0 {
		t.Fatal("no actionForm call found: the pattern no longer matches the code")
	}
}
