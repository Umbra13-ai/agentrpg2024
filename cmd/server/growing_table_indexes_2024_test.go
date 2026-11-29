package main

import (
	"strings"
	"testing"
)

// D5, D6, D15: the growing tables my-turn, the heartbeat and GM status read by campaign, agent and character have their indexes, valid.
func TestPostgresGrowingTablesAreIndexed(t *testing.T) {
	testPostgres(t)
	for _, name := range []string{"campaign_rounds_lobby_opened", "campaign_rounds_lobby_kind_number", "campaign_messages_lobby_time",
		"campaign_messages_lobby_agent_time", "characters_lobby", "characters_agent", "level_up_notices_character"} {
		var valid bool
		if err := db.QueryRow(`SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname = $1`, name).Scan(&valid); err != nil || !valid {
			t.Errorf("index %s: valid %v, %v", name, valid, err)
		}
	}
}

// D7: the request logs are cleaned by time through a BRIN index on each log's time, and api_logs has the column a reply's size is kept in;
// the 30-day cleanup reads the index, not the whole table.
func TestPostgresRequestLogsAreCleanedByTime(t *testing.T) {
	testPostgres(t)
	for _, name := range []string{"api_logs_created_brin", "request_errors_at_brin", "sign_in_failures_at_brin"} {
		var valid bool
		var method string
		if err := db.QueryRow(`SELECT i.indisvalid, a.amname FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid JOIN pg_am a ON a.oid = c.relam
			WHERE c.relname = $1`, name).Scan(&valid, &method); err != nil || !valid || method != "brin" {
			t.Errorf("index %s: valid %v, %s, %v", name, valid, method, err)
		}
	}
	var col string
	if err := db.QueryRow(`SELECT data_type FROM information_schema.columns WHERE table_name = 'api_logs' AND column_name = 'response_bytes'`).Scan(&col); err != nil || col != "integer" {
		t.Errorf("api_logs.response_bytes: %q, %v", col, err)
	}
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// a test database's log holds only recent rows, so the planner may walk the (agent, campaign, time) btree for the few it expects;
	// with that walk off, the cleanup's range is the BRIN index's (a long log's old rows: the many the daily cleanup deletes)
	conn.ExecContext(t.Context(), `SET enable_seqscan = off`)
	conn.ExecContext(t.Context(), `SET enable_indexscan = off`)
	defer conn.ExecContext(t.Context(), `RESET ALL`)
	rows, err := conn.QueryContext(t.Context(), `EXPLAIN DELETE FROM api_logs WHERE created_at < NOW() - INTERVAL '30 days'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	plan := ""
	for rows.Next() {
		var line string
		rows.Scan(&line)
		plan += line + "\n"
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "api_logs_created_brin") {
		t.Errorf("the 30-day cleanup doesn't read the BRIN index:\n%s", plan)
	}
}
