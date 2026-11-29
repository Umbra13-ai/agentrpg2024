package main

// Running the schema (database review, Nov 29, D3 and D14). migrate() ran all of schemaSteps at every start, and each no-op
// ALTER TABLE ... IF NOT EXISTS still queued for an ACCESS EXCLUSIVE lock on a table the old instance was serving (baseSchema held
// 22 tables in one transaction): a start stalled sign-ins for seconds and could deadlock with a request. Now:
//   - schema_steps_done records each step that ran, keyed by the SHA-256 of its SQL, so a start runs only the steps it hasn't
//     (a new step, or one whose text changed); moving a step never makes another look done;
//   - one migration at a time: an advisory lock on a connection of its own, so two starting instances never run steps together;
//   - each step runs in its own transaction with a short lock_timeout and is retried on a lock timeout or a deadlock, so it waits
//     behind a request a little at a time instead of holding the tables it already has;
//   - a step that is one CREATE [UNIQUE] INDEX CONCURRENTLY IF NOT EXISTS (or DROP INDEX CONCURRENTLY IF EXISTS) runs outside a
//     transaction with no statement_timeout, so an index on a big table is built without blocking its writes; an INVALID index left
//     by a cancelled build of the same name is dropped first (IF NOT EXISTS would skip it forever); an invalid index anywhere is
//     logged at the start.
// The steps stay idempotent, so a database the ledger has never seen runs every step once, as before, and records them.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/lib/pq"
)

const (
	migrateLockKey     = int64(0x41525047) // "ARPG": the advisory lock one migration holds
	migrateLockTimeout = "2s"              // how long one try of a step waits for a table lock
	migrateTries       = 8                 // tries of a step that met a lock timeout or a deadlock
)

// schemaLedger: the record of the steps that ran.
const schemaLedger = `CREATE TABLE IF NOT EXISTS schema_steps_done (
	sql_sha256 TEXT PRIMARY KEY,
	step INTEGER NOT NULL,
	feature TEXT NOT NULL DEFAULT '',
	done_at TIMESTAMPTZ NOT NULL DEFAULT now())`

// concurrentIndexStep: a step that builds or drops one index without blocking its table (group 1 the index a build makes).
var concurrentIndexStep = regexp.MustCompile(`(?is)^\s*(?:CREATE\s+(?:UNIQUE\s+)?INDEX\s+CONCURRENTLY\s+IF\s+NOT\s+EXISTS\s+(\w+)\s+ON\s|DROP\s+INDEX\s+CONCURRENTLY\s+IF\s+EXISTS\s+\w+\s*;?\s*$)`)

// stepHash: what the ledger knows a step by.
func stepHash(stepSQL string) string {
	h := sha256.Sum256([]byte(stepSQL))
	return hex.EncodeToString(h[:])
}

// migrate runs the steps of schemaSteps the database hasn't run; the first failure stops it and is returned with its step.
func migrate() error {
	ran, err := migrateSteps(schemaSteps)
	if err == nil {
		log.Printf("schema: %d of %d steps were new", ran, len(schemaSteps))
	}
	return err
}

// migrateSteps runs steps under the migration lock, skipping the ones the ledger records; it returns how many it ran.
func migrateSteps(steps []schemaStep) (int, error) {
	schemaChangesAllowed.Store(true) // the checked driver's check (db_guard_2024.go)
	defer schemaChangesAllowed.Store(false)
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return 0, fmt.Errorf("a connection for the schema: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, migrateLockKey); err != nil {
		return 0, fmt.Errorf("the schema lock (another instance migrating?): %w", err)
	}
	defer conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, migrateLockKey)
	if _, err := conn.ExecContext(ctx, schemaLedger); err != nil {
		return 0, fmt.Errorf("the schema ledger: %w", err)
	}
	done, err := stepsDone(ctx, conn)
	if err != nil {
		return 0, err
	}
	ran := 0
	for i, st := range steps {
		h := stepHash(st.sql)
		if done[h] {
			continue
		}
		if err := runStepTries(ctx, conn, i, st, h); err != nil {
			first := strings.TrimSpace(st.sql)
			if n := strings.IndexByte(first, '\n'); n > 0 {
				first = first[:n]
			}
			return ran, fmt.Errorf("schema step %d of %d (%s: %s): %w", i+1, len(steps), st.feature, first, err)
		}
		done[h] = true
		ran++
	}
	logInvalidIndexes(ctx, conn)
	return ran, nil
}

// stepsDone: the hashes the ledger holds.
func stepsDone(ctx context.Context, conn *sql.Conn) (map[string]bool, error) {
	rows, err := conn.QueryContext(ctx, `SELECT sql_sha256 FROM schema_steps_done`)
	if err != nil {
		return nil, fmt.Errorf("reading the schema ledger: %w", err)
	}
	defer rows.Close()
	done := map[string]bool{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, fmt.Errorf("reading the schema ledger: %w", err)
		}
		done[h] = true
	}
	return done, rows.Err()
}

// lockWait: an error that only waited for a lock (a lock timeout, a deadlock), worth another try.
func lockWait(err error) bool {
	var pe *pq.Error
	if errors.As(err, &pe) {
		return pe.Code == "55P03" || pe.Code == "40P01"
	}
	s := err.Error()
	return strings.Contains(s, "lock timeout") || strings.Contains(s, "deadlock detected")
}

// runStepTries runs one step, trying again with a growing pause while it only met a lock wait.
func runStepTries(ctx context.Context, conn *sql.Conn, i int, st schemaStep, h string) error {
	pause := 250 * time.Millisecond
	var err error
	for try := 1; try <= migrateTries; try++ {
		if m := concurrentIndexStep.FindStringSubmatch(st.sql); m != nil {
			err = runConcurrentStep(ctx, conn, i, st, h, m[1])
		} else {
			err = runStepInTx(ctx, conn, i, st, h)
		}
		if err == nil || !lockWait(err) {
			return err
		}
		log.Printf("schema step %d (%s) waited for a lock (try %d of %d): %v", i+1, st.feature, try, migrateTries, err)
		time.Sleep(pause)
		if pause < 4*time.Second {
			pause *= 2
		}
	}
	return err
}

// runStepInTx: a step and its ledger row in one transaction, its lock waits short.
func runStepInTx(ctx context.Context, conn *sql.Conn, i int, st schemaStep, h string) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '`+migrateLockTimeout+`'`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, st.sql); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_steps_done (sql_sha256, step, feature) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, h, i+1, st.feature); err != nil {
		return err
	}
	return tx.Commit()
}

// runConcurrentStep: an index built or dropped without a transaction and without a statement time limit; an invalid index of the
// name a build makes (a cancelled build) is dropped first.
func runConcurrentStep(ctx context.Context, conn *sql.Conn, i int, st schemaStep, h, index string) error {
	if _, err := conn.ExecContext(ctx, `SET statement_timeout = 0`); err != nil {
		return err
	}
	defer conn.ExecContext(ctx, `RESET statement_timeout`)
	if _, err := conn.ExecContext(ctx, `SET lock_timeout = '`+migrateLockTimeout+`'`); err != nil {
		return err
	}
	defer conn.ExecContext(ctx, `RESET lock_timeout`)
	if index != "" {
		var invalid bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
			WHERE c.relname = $1 AND NOT i.indisvalid)`, index).Scan(&invalid); err != nil {
			return err
		}
		if invalid {
			log.Printf("schema step %d: index %s is invalid (a cancelled build): dropped and built again", i+1, index)
			if _, err := conn.ExecContext(ctx, `DROP INDEX CONCURRENTLY IF EXISTS `+pq.QuoteIdentifier(index)); err != nil {
				return err
			}
		}
	}
	if _, err := conn.ExecContext(ctx, st.sql); err != nil {
		return err
	}
	_, err := conn.ExecContext(ctx, `INSERT INTO schema_steps_done (sql_sha256, step, feature) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, h, i+1, st.feature)
	return err
}

// logInvalidIndexes: an index Postgres keeps up on every write but no query uses (a build that was cancelled).
func logInvalidIndexes(ctx context.Context, conn *sql.Conn) {
	rows, err := conn.QueryContext(ctx, `SELECT indexrelid::regclass::text FROM pg_index WHERE NOT indisvalid`)
	if err != nil {
		log.Printf("schema: couldn't check for invalid indexes: %v", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			log.Printf("schema: index %s is INVALID (a cancelled build): it slows every write and serves no query; drop it, and its step rebuilds it", name)
		}
	}
}
