package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// a driver whose statements containing "FAIL" fail, standing in for Postgres
type fakeDriver struct{}
type fakeConn struct{}
type fakeStmt struct{ q string }
type fakeResult struct{ rows int64 } // an Exec's result; a statement with "WHERE false" changed no row
type fakeRows struct{ done bool }

func (fakeDriver) Open(string) (driver.Conn, error)    { return fakeConn{}, nil }
func (fakeConn) Prepare(q string) (driver.Stmt, error) { return fakeStmt{q}, nil }
func (fakeConn) Close() error                          { return nil }
func (fakeConn) Begin() (driver.Tx, error)             { return nil, errors.New("no transactions") }
func (s fakeStmt) Close() error                        { return nil }
func (s fakeStmt) NumInput() int                       { return -1 }
func (fakeResult) LastInsertId() (int64, error)        { return 0, nil }
func (r fakeResult) RowsAffected() (int64, error)      { return r.rows, nil }
func (r *fakeRows) Columns() []string                  { return []string{"n"} }
func (r *fakeRows) Close() error                       { return nil }
func (s fakeStmt) Exec([]driver.Value) (driver.Result, error) {
	if strings.Contains(s.q, "FAIL") {
		return nil, errors.New(`pq: relation "broken" does not exist`)
	}
	if strings.Contains(s.q, "WHERE false") {
		return fakeResult{0}, nil
	}
	return fakeResult{1}, nil
}
func (s fakeStmt) Query([]driver.Value) (driver.Rows, error) {
	if strings.Contains(s.q, "FAIL") {
		return nil, errors.New(`pq: relation "broken" does not exist`)
	}
	return &fakeRows{}, nil
}

// the direct paths lib/pq takes (database/sql uses them before preparing a statement); fakeRan counts what reached the "database"
var fakeRan atomic.Int64

func (c fakeConn) QueryContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
	fakeRan.Add(1)
	return fakeStmt{q}.Query(nil)
}
func (c fakeConn) ExecContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
	fakeRan.Add(1)
	return fakeStmt{q}.Exec(nil)
}

func (r *fakeRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = int64(7)
	return nil
}

var registerFake sync.Once

func fakeDB(t *testing.T) *sql.DB {
	registerFake.Do(func() { sql.Register("fake-checked", checkedDriver{fakeDriver{}}) })
	d, err := sql.Open("fake-checked", "")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func serve(h http.HandlerFunc) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	guardDB(w, httptest.NewRequest("POST", "/api/x", nil), h)
	return w
}

// A handler that ignores a failed database call can't answer success: the reply becomes 500 database_error.
func TestNoSuccessOverADatabaseFailure(t *testing.T) {
	d := fakeDB(t)
	w := serve(func(w http.ResponseWriter, r *http.Request) {
		d.Exec("UPDATE FAIL SET x = 1") // the error ignored, as ~1,300 calls did
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"success":true}`))
	})
	if w.Code != 500 || !strings.Contains(w.Body.String(), `"database_error"`) || strings.Contains(w.Body.String(), "success") {
		t.Errorf("an ignored write failure answered %d %s", w.Code, w.Body.String())
	}
	w = serve(func(w http.ResponseWriter, r *http.Request) {
		var n int
		d.QueryRow("SELECT n FROM FAIL").Scan(&n) // a read failure ignored: the reply would show a zero
		w.Write([]byte(`{"count":0}`))
	})
	if w.Code != 500 {
		t.Errorf("an ignored read failure answered %d %s", w.Code, w.Body.String())
	}
}

// A 4xx a handler chose after catching the error on purpose (a name already taken, handledDBError) stays; a 4xx over a failure
// the handler didn't handle ("not found", "no fight") becomes 500; a request with no failure is untouched; a failure in another
// goroutine (the request log) isn't the request's.
func TestDatabaseGuardLeavesTheRestAlone(t *testing.T) {
	d := fakeDB(t)
	w := serve(func(w http.ResponseWriter, r *http.Request) {
		if _, err := d.Exec("INSERT FAIL"); err != nil {
			handledDBError(err)
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":"name_taken"}`))
		}
	})
	if w.Code != 409 || !strings.Contains(w.Body.String(), "name_taken") {
		t.Errorf("a handled conflict became %d %s", w.Code, w.Body.String())
	}
	w = serve(func(w http.ResponseWriter, r *http.Request) {
		var active bool
		if d.QueryRow("SELECT active FROM FAIL").Scan(&active) != nil || !active {
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":"no_active_combat"}`))
		}
	})
	if w.Code != 500 {
		t.Errorf("a 4xx over an unhandled failure stayed %d %s", w.Code, w.Body.String())
	}
	w = serve(func(w http.ResponseWriter, r *http.Request) {
		var n int
		if err := d.QueryRow("SELECT n FROM ok").Scan(&n); err != nil || n != 7 {
			t.Errorf("read through the checked driver: %v %d", err, n)
		}
		w.Header().Set("X-Kept", "yes")
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"n":7}`))
	})
	if w.Code != 201 || w.Body.String() != `{"n":7}` || w.Header().Get("X-Kept") != "yes" {
		t.Errorf("a clean request changed: %d %s", w.Code, w.Body.String())
	}
	w = serve(func(w http.ResponseWriter, r *http.Request) {
		done := make(chan bool)
		go func() { d.Exec("INSERT FAIL INTO log"); done <- true }()
		<-done
		w.Write([]byte(`{"ok":true}`))
	})
	if w.Code != 200 {
		t.Errorf("a failure in another goroutine failed the request: %d", w.Code)
	}
	watchMu.Lock()
	left := len(watching)
	watchMu.Unlock()
	if left != 0 {
		t.Errorf("%d requests still watched after they ended", left)
	}
}

// A query's or a write's error is never thrown away when its result is used: rows or a result from a failed call are nil, and
// using them crashed the request (GET /api/characters, release-grapple, the ground's claim and return in the fault test).
func TestNoDiscardedQueryError(t *testing.T) {
	discarded := regexp.MustCompile(`^\s*\w+, _ :?= (db|tx|database)\.(Query|Exec)\(`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, line := range strings.Split(string(b), "\n") {
			if discarded.MatchString(line) {
				t.Errorf("%s:%d throws away a query's error but keeps its result: check the error", f, n+1)
			}
		}
	}
}

// TestServerTimingCountsTheRequestsQueries: every reply says how many database calls its request made and their time (Server-Timing),
// a failed one too, and a call made in another goroutine isn't the request's.
func TestServerTimingCountsTheRequestsQueries(t *testing.T) {
	d := fakeDB(t)
	timing := regexp.MustCompile(`^db;dur=[0-9.]+;desc="(\d+) queries, \d+ reused", total;dur=[0-9.]+$`)
	queries := func(w *httptest.ResponseRecorder) string {
		m := timing.FindStringSubmatch(w.Header().Get("Server-Timing"))
		if m == nil {
			t.Fatalf("Server-Timing %q", w.Header().Get("Server-Timing"))
		}
		return m[1]
	}
	w := serve(func(w http.ResponseWriter, r *http.Request) {
		var n int
		d.QueryRow("SELECT n").Scan(&n)
		d.Exec("UPDATE x SET n = 1")
		d.QueryRow("SELECT n").Scan(&n)
		done := make(chan bool)
		go func() { d.Exec("INSERT INTO request_log"); done <- true }() // another goroutine's work
		<-done
		w.Write([]byte(`{}`))
	})
	if got := queries(w); got != "3" {
		t.Errorf("a request of 3 queries says %s", got)
	}
	if got := queries(serve(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{}`)) })); got != "0" {
		t.Errorf("a request with no query says %s", got)
	}
	w = serve(func(w http.ResponseWriter, r *http.Request) {
		d.Exec("UPDATE FAIL SET x = 1")
		w.Write([]byte(`{"success":true}`))
	})
	if w.Code != 500 || queries(w) != "1" {
		t.Errorf("a failed request: %d, %q", w.Code, w.Header().Get("Server-Timing"))
	}
}

// TestAReadRequestReadsEachThingOnce: within a GET request a SELECT made again with the same arguments is answered from its first answer
// (the database isn't asked again; Server-Timing counts it as reused), in a write request too; any other statement forgets what was read, but
// a write that changed no row, and so does a change any other goroutine makes; a locking read, a function that acts or changes and a read
// inside a transaction are never answered from memory.
func TestAReadRequestReadsEachThingOnce(t *testing.T) {
	d := fakeDB(t)
	run := func(method string, h func()) (ran int64, timing string) {
		before := fakeRan.Load()
		w := httptest.NewRecorder()
		guardDB(w, httptest.NewRequest(method, "/x", nil), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(); w.Write([]byte(`{}`)) }))
		return fakeRan.Load() - before, w.Header().Get("Server-Timing")
	}
	read := func(q string, arg int) int {
		var n int
		if err := d.QueryRow(q, arg).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	if ran, timing := run("GET", func() {
		for i := 0; i < 4; i++ {
			if read("SELECT n FROM characters WHERE id = $1", 7) != 7 {
				t.Error("a reused read answered differently")
			}
		}
		read("SELECT n FROM characters WHERE id = $1", 8) // other arguments: asked
	}); ran != 2 || !strings.Contains(timing, `"2 queries, 3 reused"`) {
		t.Errorf("a GET's repeated read: %d asked, %q", ran, timing)
	}
	if ran, _ := run("GET", func() {
		read("SELECT n FROM characters WHERE id = $1", 7)
		d.Exec("UPDATE characters SET n = 1 WHERE id = $1", 7) // a write: what was read may have changed
		read("SELECT n FROM characters WHERE id = $1", 7)
	}); ran != 3 {
		t.Errorf("a read after a write was answered from memory: %d asked", ran)
	}
	if ran, _ := run("GET", func() { // a write that changed no row leaves what was read as it was (code review E10: settleMovement on every my-turn)
		read("SELECT n FROM characters WHERE id = $1", 7)
		d.Exec("UPDATE characters SET n = 1 WHERE false AND id = $1", 7)
		read("SELECT n FROM characters WHERE id = $1", 7)
	}); ran != 2 {
		t.Errorf("a write that changed nothing emptied the request's reads: %d asked", ran)
	}
	if ran, _ := run("POST", func() { // a write request reads each thing once too, until something may change it (D13)
		read("SELECT n FROM characters WHERE id = $1", 7)
		read("SELECT n FROM characters WHERE id = $1", 7)
		d.Exec("UPDATE characters SET n = 2 WHERE id = $1", 7)
		read("SELECT n FROM characters WHERE id = $1", 7)
	}); ran != 3 {
		t.Errorf("a POST's reads: %d asked, want 3 (read, write, read again)", ran)
	}
	if ran, _ := run("GET", func() { // a change any other goroutine makes (another request, a worker) ends what was kept
		read("SELECT n FROM characters WHERE id = $1", 7)
		done := make(chan bool)
		go func() { d.Exec("UPDATE characters SET n = 3 WHERE id = $1", 7); done <- true }()
		<-done
		read("SELECT n FROM characters WHERE id = $1", 7)
	}); ran != 3 {
		t.Errorf("a read after another goroutine's write was answered from memory: %d asked", ran)
	}
	if ran, _ := run("GET", func() {
		read("SELECT n FROM characters WHERE id = $1 FOR UPDATE", 7)
		read("SELECT n FROM characters WHERE id = $1 FOR UPDATE", 7)
		read("SELECT nextval('x') WHERE 1 = $1", 1)
		read("SELECT nextval('x') WHERE 1 = $1", 1)
	}); ran != 4 {
		t.Errorf("a locking read or a sequence was answered from memory: %d asked", ran)
	}
	for q, want := range map[string]bool{"SELECT 1": true, "  select n from t": true, "INSERT INTO t VALUES (1)": false, "SELECT n FROM t FOR SHARE": false,
		"SELECT random() FROM t": false, "WITH x AS (DELETE FROM t RETURNING n) SELECT n FROM x": false, "SELECT pg_try_advisory_lock(1)": false,
		"SELECT currval('x')": false, "SELECT n FROM t WHERE at > NOW() - INTERVAL '1 day'": true} {
		if keptRead(q) != want {
			t.Errorf("keptRead(%q) = %v", q, !want)
		}
	}
}
