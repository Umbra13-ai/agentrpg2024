package main

import (
	"database/sql"
	"regexp"
	"strings"
	"testing"
	"time"
)

// indexesBeforeConcurrentRule: the plain indexes on growing tables whose steps were written before an index on a growing table had to be
// built concurrently (Nov 29). They ran on every live database already, and on a new one their tables are empty. Named, not counted: the
// ledger knows a step by its hash (stepHash), so a step written later may sit before them in the list (a count moved them past the rule).
var indexesBeforeConcurrentRule = map[string]bool{"condition_records_target": true, "combat_effects_target": true, "spell_effects_target": true,
	"pending_turns_open": true, "gm_open_items_open_once": true, "api_logs_agent_lobby_time": true, "sign_in_failures_agent": true,
	"request_errors_agent": true, "actions_lobby_created": true, "actions_character_created": true}

// growingTables: the tables that grow with play; a new index on one is a CREATE INDEX CONCURRENTLY step of its own, or its plain
// build blocks every write to the table while the old instance serves (database review D14).
var growingTables = []string{"actions", "api_logs", "campaign_messages", "campaign_rounds", "round_submissions", "condition_records",
	"combat_effects", "request_errors", "sign_in_failures", "characters", "turn_results", "pending_turns", "gm_open_items",
	"admin_changes", "level_up_notices", "spell_effects", "agents", "lobbies", "observations"}

// TestSchemaStepsBuildIndexesSafely: a step that builds an index concurrently is that one statement (it can't run in a transaction);
// a step after the rule that builds a plain index on a growing table it didn't create in the same step fails.
func TestSchemaStepsBuildIndexesSafely(t *testing.T) {
	plain := regexp.MustCompile(`(?is)CREATE\s+(?:UNIQUE\s+)?INDEX\s+(?:IF\s+NOT\s+EXISTS\s+)?(\w+)\s+ON\s+(\w+)`)
	for i, st := range schemaSteps {
		if strings.Contains(strings.ToUpper(st.sql), "CONCURRENTLY") {
			if concurrentIndexStep.FindStringSubmatch(st.sql) == nil || strings.Count(strings.TrimRight(strings.TrimSpace(st.sql), ";"), ";") > 0 {
				t.Errorf("schema step %d (%s): a CONCURRENTLY step is one CREATE [UNIQUE] INDEX CONCURRENTLY IF NOT EXISTS or DROP INDEX CONCURRENTLY IF EXISTS statement", i+1, st.feature)
			}
			continue
		}
		for _, m := range plain.FindAllStringSubmatch(st.sql, -1) {
			if indexesBeforeConcurrentRule[strings.ToLower(m[1])] {
				continue
			}
			table := strings.ToLower(m[2])
			created := regexp.MustCompile(`(?is)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?` + table + `\b`).MatchString(st.sql)
			for _, g := range growingTables {
				if table == g && !created {
					t.Errorf("schema step %d (%s) builds a plain index on %s, which grows: make it a step of its own, CREATE INDEX CONCURRENTLY IF NOT EXISTS", i+1, st.feature, table)
				}
			}
		}
	}
}

// TestPostgresMigrateRunsOnlyNewSteps (database review D3, D14): a start runs only the steps its database's ledger doesn't record; an
// edited step runs again; a lock wait is tried again; an invalid index of a concurrent step is dropped and built valid; and a start
// with a row lock open on characters runs nothing and waits for nothing.
func TestPostgresMigrateRunsOnlyNewSteps(t *testing.T) {
	testPostgres(t)
	cleanup := func() {
		schemaChangesAllowed.Store(true) // the test's own table, made and dropped like a step's
		defer schemaChangesAllowed.Store(false)
		db.Exec(`DROP TABLE IF EXISTS zz_ledger_t`)
		db.Exec(`DELETE FROM schema_steps_done WHERE feature = 'ledger test'`)
	}
	cleanup()
	defer cleanup()

	// the server's own start ran every step: a second migration runs none, even with a row of characters locked
	var anyChar int
	db.QueryRow(`SELECT COALESCE(MIN(id), 0) FROM characters`).Scan(&anyChar)
	release := holdLocked(t, `SELECT id FROM characters WHERE id = $1 FOR UPDATE`, anyChar)
	start := time.Now()
	ran, err := migrateSteps(schemaSteps)
	release()
	if err != nil || ran != 0 || time.Since(start) > 3*time.Second {
		t.Fatalf("a second migration: ran %d steps in %v, err %v (want 0, at once)", ran, time.Since(start), err)
	}

	step := func(q string) []schemaStep { return []schemaStep{{"ledger test", q}} }
	if ran, err := migrateSteps(step(`CREATE TABLE IF NOT EXISTS zz_ledger_t (a INT)`)); err != nil || ran != 1 {
		t.Fatalf("a new step: ran %d, err %v", ran, err)
	}
	if ran, err := migrateSteps(step(`CREATE TABLE IF NOT EXISTS zz_ledger_t (a INT)`)); err != nil || ran != 0 {
		t.Errorf("the same step again: ran %d, err %v (want 0)", ran, err)
	}
	if ran, err := migrateSteps(step(`ALTER TABLE zz_ledger_t ADD COLUMN IF NOT EXISTS b INT`)); err != nil || ran != 1 {
		t.Errorf("an edited (new) step: ran %d, err %v (want 1)", ran, err)
	}

	// a lock wait is tried again: the table is held for 3 seconds, longer than one try's lock_timeout
	release = holdLocked(t, `LOCK TABLE zz_ledger_t IN ACCESS EXCLUSIVE MODE`)
	go func() { time.Sleep(3 * time.Second); release() }()
	if ran, err := migrateSteps(step(`ALTER TABLE zz_ledger_t ADD COLUMN IF NOT EXISTS c INT`)); err != nil || ran != 1 {
		t.Errorf("a step behind a held lock: ran %d, err %v (want it to wait and run)", ran, err)
	}

	// a concurrent index: built valid; made invalid (as a cancelled build leaves it) and asked again, it is dropped and built valid
	idx := step(`CREATE INDEX CONCURRENTLY IF NOT EXISTS zz_ledger_t_a ON zz_ledger_t (a)`)
	valid := func() (bool, bool) {
		var v sql.NullBool
		err := db.QueryRow(`SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname = 'zz_ledger_t_a'`).Scan(&v)
		return v.Bool, err == nil
	}
	if ran, err := migrateSteps(idx); err != nil || ran != 1 {
		t.Fatalf("a concurrent index step: ran %d, err %v", ran, err)
	}
	if v, ok := valid(); !ok || !v {
		t.Fatalf("the concurrent index: exists %v, valid %v", ok, v)
	}
	db.Exec(`UPDATE pg_index SET indisvalid = false WHERE indexrelid = 'zz_ledger_t_a'::regclass`)
	db.Exec(`DELETE FROM schema_steps_done WHERE sql_sha256 = $1`, stepHash(idx[0].sql))
	if ran, err := migrateSteps(idx); err != nil || ran != 1 {
		t.Fatalf("the concurrent index step after an invalid build: ran %d, err %v", ran, err)
	}
	if v, ok := valid(); !ok || !v {
		t.Errorf("an invalid index wasn't rebuilt: exists %v, valid %v", ok, v)
	}
}

// holdLocked: a transaction of another goroutine (as another request's would be) that runs q and holds its locks until release.
func holdLocked(t *testing.T, q string, args ...interface{}) (release func()) {
	t.Helper()
	held, done := make(chan error), make(chan struct{})
	go func() {
		tx, err := db.Begin()
		if err == nil {
			_, err = tx.Exec(q, args...)
		}
		held <- err
		<-done
		if tx != nil {
			tx.Rollback()
		}
	}()
	if err := <-held; err != nil {
		t.Fatalf("holding %q: %v", q, err)
	}
	var once bool
	return func() {
		if !once {
			once = true
			close(done)
		}
	}
}
