package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestNoOtherNarrationCutoff: only the cutoffs' owner (gm_cutoffs_2024.go) reads a narration's time to measure the GM's work.
// A declaration outside the allowed list that names a narration and created_at together fails, so the next cutoff can't be
// written beside the owner (story-flow plan stage 0).
func TestNoOtherNarrationCutoff(t *testing.T) {
	allowed := map[string]string{
		"newestNarrationTimeSQL":      "the owner",
		"npcQuestionWaiting":          "counts narrations after a time, another question",
		"roundWrapTime":               "counts narrations after a time, another question",
		"gmPersonaRecord":             "a GM persona's record across campaigns: a report, not a cutoff",
		"watchableCampaigns":          "the newest narration's words for the live table's list, not a cutoff",
		"handleGMUpdateNarrationTime": "finds the narrations to move by their words; moves them through setActionTime",
		"loadWordsRecord":             "an edit's window: a narration written after a record (by id) and the record's own age, not a cutoff",
	}
	narration := regexp.MustCompile(`'narration'|\bactionNarration\b`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "gm_cutoffs_2024.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			name := ""
			if fn, ok := d.(*ast.FuncDecl); ok {
				name = fn.Name.Name
			}
			body := string(src[fs.Position(d.Pos()).Offset:fs.Position(d.End()).Offset])
			if !narration.MatchString(body) || !strings.Contains(body, "created_at") {
				continue
			}
			if name == "" {
				name = "a declaration"
			}
			if _, ok := allowed[name]; !ok {
				t.Errorf("%s: %s reads a narration's time; use beatStart, gmLastActed or lastNarratedAt (gm_cutoffs_2024.go)", fs.Position(d.Pos()), name)
			}
		}
	}
}

// TestNoOtherActionTimeWriter: a log record's time is moved only by setActionTime (the GM's two repair tools and the round wrap
// go through it); the schema step that fills old empty times is the one other writer.
func TestNoOtherActionTimeWriter(t *testing.T) {
	write := regexp.MustCompile(`(?is)UPDATE\s+actions\s+SET\s+[^;` + "`" + `]*created_at\s*=`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "database_init.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		n := len(write.FindAllIndex(src, -1))
		if f == "action_log_2024.go" {
			n-- // setActionTime
		}
		if n != 0 {
			t.Errorf("%s writes an action's time outside setActionTime (%d place(s))", f, n)
		}
	}
}

// TestPostgresCutoffsFollowTheNarrationTimeTool: the GM's last acted and last narrated answer the newest narration's time, and when the
// GM moves it with update-narration-time, both and the scene brief follow it (story-flow plan stage 0). The beat start is the beat's own
// end record (stage 2, beats_2024.go): a narration that left nothing owed ended the beat, and moving that narration's time later does
// not move the beat, which ended when it ended.
func TestPostgresCutoffsFollowTheNarrationTimeTool(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "cutoffs", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, nil)
	if c := gmCutoffsOf(camp); !c.BeatStart.IsZero() || !c.LastActed.IsZero() || !c.LastNarrated.IsZero() {
		t.Fatalf("before any narration: %+v", c)
	}
	first := fmt.Sprintf("CUTA%d the mill wheel stops.", testStamp())
	second := fmt.Sprintf("CUTB%d the river rises.", testStamp())
	for _, text := range []string{first, second} {
		if code, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/narrate", camp), gm, map[string]interface{}{"narration": text}); code != 200 {
			t.Fatalf("narrate: %d %v", code, j)
		}
	}
	n, ok := newestNarration(camp)
	if !ok || !strings.HasPrefix(n.Description, "CUTB") {
		t.Fatalf("newest narration: %v %q", ok, n.Description)
	}
	same := func(a, b time.Time) bool { return a.Sub(b).Abs() < time.Millisecond }
	c := gmCutoffsOf(camp)
	for name, got := range map[string]time.Time{"last acted": c.LastActed, "last narrated": c.LastNarrated,
		"gmLastActed": gmLastActed(camp), "lastNarratedAt": lastNarratedAt(camp)} {
		if !same(got, n.At) {
			t.Errorf("%s = %v, want the newest narration's %v", name, got, n.At)
		}
	}
	_, ended, err := currentBeat(db, camp)
	if err != nil || ended.IsZero() || !same(c.BeatStart, ended) || !same(beatStart(camp), ended) || ended.Before(n.At) {
		t.Fatalf("beat start %v / %v, want the beat's own end %v (%v), at or after the narration's %v", c.BeatStart, beatStart(camp), ended, err, n.At)
	}
	// the GM moves the newest narration an hour back: the first is now the newest, and every cutoff follows
	back := n.At.Add(-time.Hour).UTC()
	moved := back.Format(time.RFC3339)
	if code, j := pgCall(t, "POST", "/api/gm/update-narration-time", gm, map[string]interface{}{"campaign_id": camp, "text_match": second[:14], "timestamp": moved}); code != 200 || j["rows_updated"] != float64(1) {
		t.Fatalf("update-narration-time: %d %v", code, j)
	}
	n2, _ := newestNarration(camp)
	if !strings.HasPrefix(n2.Description, "CUTA") {
		t.Fatalf("after the move the newest is %q", n2.Description)
	}
	c = gmCutoffsOf(camp)
	if !same(c.LastActed, n2.At) || !same(c.LastNarrated, n2.At) {
		t.Errorf("after the move: %+v, want %v", c, n2.At)
	}
	if !same(c.BeatStart, ended) {
		t.Errorf("after the move the beat start is %v, want its own end record's %v, unmoved", c.BeatStart, ended)
	}
	_, brief := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/scene-brief", camp), gm, nil)
	at, err := time.Parse(time.RFC3339Nano, fmt.Sprint(brief["your_last_narration_at"]))
	if err != nil || !same(at, n2.At) {
		t.Errorf("scene brief's your_last_narration_at = %v (%v), want %v", brief["your_last_narration_at"], err, n2.At)
	}
	if s := storyStaleness(camp); s.LastNarrationAt == nil || !same(*s.LastNarrationAt, n2.At) {
		t.Errorf("story staleness: %v", s.LastNarrationAt)
	}
}
