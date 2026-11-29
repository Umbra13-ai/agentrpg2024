package main

import (
	"context"
	"regexp"
	"strings"
	"testing"
)

// D4: readActions' newest-first and oldest-first pages are served by the log index, with no sort over the campaign's records (sequential
// scans off, so the test asks whether the index can give the order, whatever the table's size).
func TestPostgresActionLogOrderUsesTheIndex(t *testing.T) {
	testPostgres(t)
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.ExecContext(context.Background(), `SET enable_seqscan = off`)
	for _, order := range []string{"a.created_at DESC, a.id DESC", "a.created_at ASC, a.id ASC"} {
		rows, err := conn.QueryContext(context.Background(), `EXPLAIN SELECT a.id FROM actions a WHERE a.lobby_id = 1 ORDER BY `+order+` LIMIT 50`)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var line string
			rows.Scan(&line)
			plan = append(plan, line)
		}
		rows.Close()
		p := strings.Join(plan, "\n")
		fullSort := regexp.MustCompile(`(?m)(^|->\s+)Sort\s+\(`).MatchString(p) // a Sort node; an Incremental Sort on the id tie-break is allowed
		if fullSort || strings.Contains(p, "Seq Scan") || !strings.Contains(p, "Index") {
			t.Errorf("ORDER BY %s is not served by an index:\n%s", order, p)
		}
	}
}
