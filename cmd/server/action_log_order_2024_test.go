package main

import (
	"strings"
	"testing"
)

// explainPlan: the planner's plan for query, after fresh statistics for the tables named, with the planner settings given (such as
// "enable_seqscan = off") scoped to one transaction that is rolled back, so no setting leaks to a pooled connection (review of 05f7818:
// plan tests failed on a fresh cluster's stale statistics, and SET on a pooled connection outlived the test).
func explainPlan(t *testing.T, analyze []string, settings []string, query string) string {
	t.Helper()
	for _, table := range analyze {
		if _, err := db.Exec(`ANALYZE ` + table); err != nil {
			t.Fatalf("ANALYZE %s: %v", table, err)
		}
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, s := range settings {
		if _, err := tx.Exec(`SET LOCAL ` + s); err != nil {
			t.Fatalf("SET LOCAL %s: %v", s, err)
		}
	}
	rows, err := tx.Query(`EXPLAIN ` + query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(plan, "\n")
}

// D4: readActions' newest-first and oldest-first pages are served by the log index, with no sort over the campaign's records (sequential
// scans off, so the test asks whether the index can give the order, whatever the table's size).
func TestPostgresActionLogOrderUsesTheIndex(t *testing.T) {
	testPostgres(t)
	for _, order := range []string{"a.created_at DESC, a.id DESC", "a.created_at ASC, a.id ASC"} {
		p := explainPlan(t, []string{"actions"}, []string{"enable_seqscan = off"}, `SELECT a.id FROM actions a WHERE a.lobby_id = 1 ORDER BY `+order+` LIMIT 50`)
		if strings.Contains(p, "Sort") || strings.Contains(p, "Seq Scan") || !strings.Contains(p, "Index") { // the index's own order: no sort at all (D1)
			t.Errorf("ORDER BY %s is not served by an index:\n%s", order, p)
		}
	}
}

// D1: a campaign's record count reads only the index (the front page's previewCampaigns).
func TestPostgresActionLogCountIsIndexOnly(t *testing.T) {
	testPostgres(t)
	// an index-only scan needs the visibility map: VACUUM (outside a transaction) sets it, ANALYZE the statistics
	db.Exec(`VACUUM actions`)
	p := explainPlan(t, []string{"actions"}, []string{"enable_seqscan = off"}, `SELECT COUNT(*) FROM actions WHERE lobby_id = 1 AND action_type <> 'poll'`)
	if !strings.Contains(p, "Index Only Scan") {
		t.Errorf("a campaign's record count reads the table:\n%s", p)
	}
}
