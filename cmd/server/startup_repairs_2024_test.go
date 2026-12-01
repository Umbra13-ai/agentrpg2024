package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A startup repair runs once per database at its version, runs again at a new version, and is tried again after a failure.
func TestPostgresStartupRepairsRunOnce(t *testing.T) {
	testPostgres(t)
	name := fmt.Sprintf("test_repair_%d", time.Now().UnixNano())
	t.Cleanup(func() { db.Exec(`DELETE FROM startup_repairs_done WHERE name = $1`, name) })
	ran, fail := 0, true
	repair := func(v int) []startupRepair {
		return []startupRepair{{name, v, func() error {
			ran++
			if fail {
				return errors.New("invented failure")
			}
			return nil
		}}}
	}
	runRepairs(repair(1))
	runRepairs(repair(1))
	if ran != 2 {
		t.Fatalf("a failed repair should be tried at each start: ran %d times", ran)
	}
	fail = false
	runRepairs(repair(1))
	runRepairs(repair(1))
	if ran != 3 {
		t.Errorf("a repair that succeeded ran again: %d", ran)
	}
	runRepairs(repair(2))
	runRepairs(repair(2))
	if ran != 4 {
		t.Errorf("a new version should run once: %d", ran)
	}
	// every repair of the list is recorded on this database (the test server's start ran them)
	for _, r := range startupRepairs {
		var done bool
		db.QueryRow(`SELECT EXISTS (SELECT 1 FROM startup_repairs_done WHERE name = $1 AND version = $2)`, r.Name, r.Version).Scan(&done)
		if !done {
			t.Errorf("startup repair %s (version %d) is not recorded", r.Name, r.Version)
		}
	}
}

// No code but the list calls a startup repair: a pass over every character at every start is what the list replaced.
func TestNoStartupPassOutsideTheRepairs(t *testing.T) {
	names := map[string]bool{}
	for _, r := range startupRepairs {
		names[strings.TrimSpace(fmt.Sprint(r.Name))] = true
	}
	repairFuncs := map[string]bool{"backfillProficiencies": true, "backfillItemWeights": true, "cleanFocusPlaceholders": true, "backfillPreparedLists": true, "repairHeldMarks": true}
	files, _ := filepath.Glob("*.go")
	fs := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fs, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if id, ok := c.Fun.(*ast.Ident); ok && repairFuncs[id.Name] {
				t.Errorf("%s calls %s: a startup repair runs only from startupRepairs", fs.Position(c.Pos()), id.Name)
			}
			return true
		})
	}
	if len(names) != len(startupRepairs) {
		t.Error("two startup repairs share a name")
	}
}
