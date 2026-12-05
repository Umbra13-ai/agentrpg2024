package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The rules ledger (docs/rules/README.md): one row per SRD 5.2.1 rule clause, with the code that owns it, the tests that check it
// and a verdict. TestRulesLedgerIsTrue reads every docs/rules/ledger/*.tsv and keeps the ledger honest without a database:
//
//   - every row has the eleven columns and an id that no other row (in any file) uses;
//   - the status is one of the seven known values;
//   - a "matches" row names at least one test, and every test it names is a func in a _test.go file of cmd/server or game;
//   - every Go name a "matches" row gives as its owner is declared in cmd/server or game;
//   - a "differs" or "partial" row says what differs in its finding column.
//
// It then writes docs/rules/COVERAGE.md (rows per file and status) when the counts change.

var ledgerColumns = []string{"id", "src", "kind", "clause", "book_xref", "owner", "tests", "status", "finding", "checked_on", "checked_by"}

var ledgerStatuses = []string{"matches", "differs", "partial", "not-implemented", "gm-adjudicated", "n/a", "unchecked"}

// ledgerRoot is the repository root, and ledgerCodeDirs the Go packages whose names a row may give, seen from cmd/server.
var (
	ledgerRoot     = filepath.Join("..", "..")
	ledgerCodeDirs = []string{".", filepath.Join("..", "..", "game")}
)

type ledgerRow map[string]string

func readLedgerFile(t *testing.T, path string) []ledgerRow {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	var rows []ledgerRow
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimRight(sc.Text(), "\r")
		if text == "" {
			continue
		}
		cells := strings.Split(text, "\t")
		if line == 1 {
			if strings.Join(cells, "\t") != strings.Join(ledgerColumns, "\t") {
				t.Fatalf("%s: header is %q, want the columns %q", path, cells, ledgerColumns)
			}
			continue
		}
		if len(cells) != len(ledgerColumns) {
			t.Errorf("%s:%d: %d columns, want %d", path, line, len(cells), len(ledgerColumns))
			continue
		}
		row := ledgerRow{"_where": fmt.Sprintf("%s:%d", filepath.Base(path), line)}
		for i, c := range ledgerColumns {
			row[c] = strings.TrimSpace(cells[i])
		}
		rows = append(rows, row)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return rows
}

// goNames returns the funcs (tests apart) and the other declared names of the Go files in dirs.
func goNames(t *testing.T, dirs ...string) (tests, decls map[string]bool) {
	t.Helper()
	tests, decls = map[string]bool{}, map[string]bool{}
	funcRe := regexp.MustCompile(`(?m)^func (?:\([^)]*\) )?([A-Za-z_][A-Za-z0-9_]*)`)
	declRe := regexp.MustCompile(`(?m)^(?:var|const|type) ([A-Za-z_][A-Za-z0-9_]*)|^\t([A-Za-z_][A-Za-z0-9_]*)\s+(?:=|[A-Za-z\[\]*.]+\s*=|[A-Za-z\[\]*.]+$)`)
	for _, dir := range dirs {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			isTest := strings.HasSuffix(file, "_test.go")
			for _, m := range funcRe.FindAllStringSubmatch(string(src), -1) {
				if isTest && strings.HasPrefix(m[1], "Test") {
					tests[m[1]] = true
				} else {
					decls[m[1]] = true
				}
			}
			for _, m := range declRe.FindAllStringSubmatch(string(src), -1) {
				for _, n := range m[1:] {
					if n != "" {
						decls[n] = true
					}
				}
			}
		}
	}
	return tests, decls
}

// ledgerList splits a tests or owner cell: names separated by ";" or ",", each maybe "pkg.Name" or "file.go:Name".
func ledgerList(cell string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(cell, func(r rune) bool { return r == ';' || r == ',' }) {
		part = strings.TrimSpace(part)
		if i := strings.LastIndex(part, ":"); i >= 0 {
			part = part[i+1:]
		}
		if i := strings.LastIndex(part, "."); i >= 0 && !strings.HasSuffix(part, ".go") {
			part = part[i+1:]
		}
		part = strings.TrimSuffix(strings.TrimSpace(part), "()")
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

var goIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func TestRulesLedgerIsTrue(t *testing.T) {
	root := ledgerRoot
	files, err := filepath.Glob(filepath.Join(root, "docs", "rules", "ledger", "*.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no ledger files in docs/rules/ledger")
	}
	sort.Strings(files)
	tests, decls := goNames(t, ledgerCodeDirs...)
	known := map[string]bool{}
	for _, s := range ledgerStatuses {
		known[s] = true
	}

	seen := map[string]string{}
	counts := map[string]map[string]int{}
	var names []string
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".tsv")
		names = append(names, name)
		counts[name] = map[string]int{}
		for _, row := range readLedgerFile(t, file) {
			id, where, status := row["id"], row["_where"], row["status"]
			if id == "" {
				t.Errorf("%s: empty id", where)
				continue
			}
			if first, dup := seen[id]; dup {
				t.Errorf("%s: id %s is already used at %s", where, id, first)
			}
			seen[id] = where
			if !known[status] {
				t.Errorf("%s: %s has unknown status %q (known: %s)", where, id, status, strings.Join(ledgerStatuses, ", "))
				continue
			}
			counts[name][status]++
			switch status {
			case "matches":
				named := ledgerList(row["tests"])
				if len(named) == 0 {
					t.Errorf("%s: %s says matches but names no test", where, id)
				}
				for _, test := range named {
					if !tests[test] {
						t.Errorf("%s: %s names test %s, which no _test.go file in cmd/server or game declares", where, id, test)
					}
				}
				for _, owner := range ledgerList(row["owner"]) {
					if strings.HasSuffix(owner, ".go") || !goIdent.MatchString(owner) {
						continue // a file or a prose owner ("the GM") is not checked by name
					}
					if !decls[owner] && !tests[owner] {
						t.Errorf("%s: %s names owner %s, which cmd/server and game do not declare", where, id, owner)
					}
				}
			case "differs", "partial":
				if row["finding"] == "" {
					t.Errorf("%s: %s is %s but its finding column is empty", where, id, status)
				}
			}
		}
	}
	if t.Failed() {
		return
	}

	var b strings.Builder
	b.WriteString("# Rules ledger coverage\n\nGenerated by `TestRulesLedgerIsTrue` (`cmd/server/rules_ledger_test.go`) from `docs/rules/ledger/*.tsv`; do not edit by hand. " +
		"What the statuses mean: `docs/rules/README.md`.\n\n")
	b.WriteString("| Ledger | Rows | " + strings.Join(ledgerStatuses, " | ") + " |\n")
	b.WriteString("|---|---:|" + strings.Repeat("---:|", len(ledgerStatuses)) + "\n")
	total := map[string]int{}
	all := 0
	for _, name := range names {
		n := 0
		for _, s := range ledgerStatuses {
			n += counts[name][s]
		}
		all += n
		b.WriteString(fmt.Sprintf("| %s | %d |", name, n))
		for _, s := range ledgerStatuses {
			total[s] += counts[name][s]
			b.WriteString(fmt.Sprintf(" %d |", counts[name][s]))
		}
		b.WriteString("\n")
	}
	b.WriteString(fmt.Sprintf("| **all** | **%d** |", all))
	for _, s := range ledgerStatuses {
		b.WriteString(fmt.Sprintf(" **%d** |", total[s]))
	}
	b.WriteString("\n")
	out := filepath.Join(root, "docs", "rules", "COVERAGE.md")
	if old, err := os.ReadFile(out); err == nil && string(old) == b.String() {
		return
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		t.Fatalf("write %s: %v", out, err)
	}
}
