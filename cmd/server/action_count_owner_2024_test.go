package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresActionCountMatchesItsRows: a page's total is the count of the rows it lists (countActions and readActions read one
// filter, actionFilter.where). A poll record with no description is listed and counted. Before Dec 3 (#32) the Chronicle counted with
// its own SQL, which left such a row out of the total (NOT (TRUE AND NULL) is NULL) while the page listed it.
func TestPostgresActionCountMatchesItsRows(t *testing.T) {
	testPostgres(t)
	_, gm := pgAgent(t, "action count gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": "Action count", "max_players": 2})
	camp := int(j["campaign_id"].(float64))
	pgExec(t, `INSERT INTO actions (lobby_id, action_type, description, result) VALUES ($1, 'narration', 'The gate opens.', ''),
		($1, 'poll', NULL, ''), ($1, 'poll', 'Checked game status', '')`, camp)
	f := actionFilter{lobby: camp}
	rows, err := readActions(f)
	if err != nil {
		t.Fatal(err)
	}
	n, err := countActions(f)
	if err != nil || n != len(rows) {
		t.Errorf("count %d (%v), rows %d: the total and the page disagree", n, err, len(rows))
	}
}

// TestNoOtherActionCount: the action log's records are counted by countActions only (the Chronicle's total); no page counts them
// with its own copy of the filter (the routine poll records).
func TestNoOtherActionCount(t *testing.T) {
	re := regexp.MustCompile(`COUNT\(\*\) FROM actions[^` + "`" + `]*Checked game status`)
	files, _ := os.ReadDir(".")
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") || f.Name() == "action_log_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f.Name())
		if re.Match(b) {
			t.Errorf("%s counts the action log with its own filter: countActions (action_log_2024.go)", f.Name())
		}
	}
}
