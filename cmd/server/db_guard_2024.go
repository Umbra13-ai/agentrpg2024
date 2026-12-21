package main

// No request answers success when the database failed under it: one guarantee for every route.
//
// About 1,300 database calls in the server ignore their error, many inside helpers shared by dozens of routes, and a local fault
// test (Nov 15 2026) showed what that does: with a table broken, routes answered 200 with empty or partly saved results. Rather
// than trust every call site, the database driver itself reports each failure to the request it happened in:
//
//   - the server opens Postgres through "postgres-checked" (checkedDriver): the lib/pq driver, with every Exec, Query, Prepare,
//     Begin and Commit error noted for the goroutine that made it (database/sql runs a call in its caller's goroutine);
//   - withProtections runs each request through guardDB: the request's goroutine is watched, its reply is held until the handler
//     returns, and if a database call failed during it, any reply below 500 (a success, or a 4xx such as "not found" or "no fight"
//     that the server couldn't actually know) is replaced by 500 {"error": "database_error"}, saying that part of the request may
//     have been saved. So is a 5xx the handler wrote itself (it could carry the driver's text: registration once answered
//     "dial tcp ...: connection refused", HANDOFF item 27); only a reply written by the owner (db_errors_2024.go: writeDBError,
//     writeDBWriteError, writeDBErrorPage) stays, with its own words. The failing statements are logged. A handler that catches
//     a failure on purpose and answers it (a name already taken: 409) says so with handledDBError(err), and its reply stays.
//
// Work a request starts in another goroutine (the request log) isn't watched; background workers aren't either: they log.
// A missing row (sql.ErrNoRows) is not a failure and never reaches the driver as one. A NULL scanned into a Go string is not a
// database failure either: Postgres answered; that is the reader's bug (readActions, answerDBFailure).

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
)

func init() { sql.Register("postgres-checked", checkedDriver{&pq.Driver{}}) }

// ---------------------------------------------------------------- which goroutine is serving which request

type dbWatch struct {
	mu         sync.Mutex
	errors     []string
	combatWork map[string]int         // work captured by THIS request, not earlier interrupted commands
	answered   bool                   // the handler answered a database failure through the owner (db_errors_2024.go)
	req        *http.Request          // the request being served (requestAuthor reads who sent it)
	as         []int                  // the agents of the requests the server makes for an agent inside it, innermost last (serveAs)
	calls      int                    // the database calls made for this request (the reply's Server-Timing)
	dbTime     time.Duration          // the time they took, until each answered
	reads      map[string]*readResult // the request's answered reads, by statement and arguments (rereadOf)
	reused     int                    // the reads answered from reads (the reply's Server-Timing)
	deaths     []int                  // the death triggers this request recorded (pending_death_triggers ids): it resolves only those (monster_death_trigger_2024.go)
	standIn    []int                  // the characters this request stands in for: their spends ask standInSpendAllowed (stand_in_spend_2024.go)
	correction int                    // the GM who came in through a player's own route (requireOwnerOrGM): its records are corrections (gmCorrectionNow)
}

var (
	watchMu  sync.Mutex
	watching = map[uint64]*dbWatch{}
)

// goroutineID: the id of the calling goroutine (from its stack header, "goroutine 123 [running]:").
func goroutineID() uint64 {
	var buf [64]byte
	b := buf[:runtime.Stack(buf[:], false)]
	b = bytes.TrimPrefix(b, []byte("goroutine "))
	if i := bytes.IndexByte(b, ' '); i > 0 {
		id, _ := strconv.ParseUint(string(b[:i]), 10, 64)
		return id
	}
	return 0
}

// noteDBError records a failed database call for the request the calling goroutine serves (if it serves one).
func noteDBError(err error, what string) {
	if dbErrorCounts(err) { // the stack is walked only for a failure
		noteDBErrorIn(watchOf(), err, what)
	}
}

// dbErrorCounts: a failure the request's reply must answer (not a skip, a lost connection the pool retries, or a cancelled request).
func dbErrorCounts(err error) bool {
	return err != nil && !errors.Is(err, driver.ErrSkip) && !errors.Is(err, driver.ErrBadConn) &&
		!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
}

// noteDBErrorIn is noteDBError with the request's watch its caller already looked up (one stack walk a call: code review E7).
func noteDBErrorIn(wch *dbWatch, err error, what string) {
	if wch == nil || !dbErrorCounts(err) {
		return
	}
	if len(what) > 160 {
		what = what[:160] + "..."
	}
	wch.mu.Lock()
	wch.errors = append(wch.errors, err.Error()+" | "+strings.Join(strings.Fields(what), " "))
	wch.mu.Unlock()
}

// noteDBCall: one database call of the request the calling goroutine serves, counted with the time it took to answer (the reply's
// Server-Timing header, serverTiming), and its failure noted. A call the driver passes back (driver.ErrSkip: database/sql then
// prepares the statement and runs it again) isn't counted twice.
func noteDBCall(start time.Time, err error, q string) { noteDBCallIn(watchOf(), start, err, q) }

func noteDBCallIn(wch *dbWatch, start time.Time, err error, q string) {
	if errors.Is(err, driver.ErrSkip) {
		return
	}
	if wch != nil {
		d := time.Since(start)
		wch.mu.Lock()
		wch.calls++
		wch.dbTime += d
		wch.mu.Unlock()
	}
	noteDBErrorIn(wch, err, q)
}

// serverTiming: the reply's Server-Timing header (a standard header a browser's network panel and curl show): how many database
// calls the request made, the time they took and the request's whole time, so a slow page says where its time went on the server
// that served it (Nov 29: the live front page's time was its queries' round trips, which a local database doesn't show).
func serverTiming(h http.Header, wch *dbWatch, start time.Time) {
	wch.mu.Lock()
	calls, dbTime, reused := wch.calls, wch.dbTime, wch.reused
	wch.mu.Unlock()
	ms := func(d time.Duration) string { return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 1, 64) }
	h.Set("Server-Timing", `db;dur=`+ms(dbTime)+`;desc="`+strconv.Itoa(calls)+` queries, `+strconv.Itoa(reused)+` reused", total;dur=`+ms(time.Since(start)))
}

// ---------------------------------------------------------------- a read a request already made, made again
//
// A page is built by many rule owners, each reading what it needs itself: one character's card read the same equipped hands, class
// levels and spellcasting score once per weapon (Nov 29: the live front page made 324 queries, 914 ms of its 1,069 ms waiting on the
// hosted database's round trips). Within one request, a SELECT already made with the same arguments is answered from that answer
// (rereadOf): the owners keep their own reads, and a page reads each thing once; so does a write request (Nov 29, D13: an attack read
// the character's spell effects 28 times). Any other statement the request sends (a write, a prepared statement) forgets every read
// (forgetReads), so a request never reads its own write stale, and any statement that may change the database, sent by any request or
// worker of the process, moves dbChanges: a kept read holds only while it is the count the read was sent at. Only a plain SELECT outside
// a transaction is kept, never one that locks or calls a function that acts or changes.

type readResult struct {
	cols    []string
	rows    [][]driver.Value
	err     error  // the error the read ended with after these rows (not io.EOF)
	changes uint64 // dbChanges when the read was sent: the answer holds only while no change has been made since
}

// dbChanges counts what may have changed the database, in this process (the server runs as one process: the campaign lock is a
// mutex, combat_pause_2024.go): every statement that is not a kept read, counted once it is visible to other connections (after it ran,
// after a transaction's commit, after a write's returned rows are read). A kept read is answered again only while the count is the one
// it was sent at, so no request reads an answer another request's change has made stale (phase 3, D13: write requests keep reads too).
var dbChanges atomic.Uint64

func noteDBChange() { dbChanges.Add(1) }

// changeRows: the rows a statement that may write returns; the change counts once they are read (its autocommit ends with them).
type changeRows struct{ driver.Rows }

func (r changeRows) Close() error {
	err := r.Rows.Close()
	noteDBChange()
	return err
}

// readRows replays a kept read.
type readRows struct {
	r *readResult
	i int
}

func (r *readRows) Columns() []string { return r.r.cols }
func (r *readRows) Close() error      { return nil }
func (r *readRows) Next(dest []driver.Value) error {
	if r.i >= len(r.r.rows) {
		if r.r.err != nil {
			return r.r.err
		}
		return io.EOF
	}
	copy(dest, r.r.rows[r.i])
	r.i++
	return nil
}

var keptReadRe = regexp.MustCompile(`(?is)^\s*SELECT\b`)

// unkeptReadRe: a SELECT that locks, or calls a function whose answer changes or that acts (a lock or unlock, a sequence, a random
// number, the clock, a session setting): never answered again.
var unkeptReadRe = regexp.MustCompile(`(?i)\bFOR\s+(UPDATE|SHARE|NO\s+KEY\s+UPDATE|KEY\s+SHARE)\b|\b(nextval|setval|currval|lastval|random|gen_random_uuid|pg_\w+|clock_timestamp|statement_timestamp|timeofday|txid_\w+|set_config)\s*\(`)

// keptRead: a statement a request may answer again from its first answer.
func keptRead(q string) bool { return statementFactsOf(q).kept }

// statementFacts: what the driver's checks find in a statement's text, worked out once per text (code review E7: the two regexps ran on
// every call). The texts are the server's own statements, so few; past statementFactsMax the facts are worked out each time.
type statementFacts struct{ kept, schema bool }

var (
	statementFactsMemo sync.Map
	statementFactsN    atomic.Int64
)

const statementFactsMax = 20000

func statementFactsOf(q string) statementFacts {
	if f, ok := statementFactsMemo.Load(q); ok {
		return f.(statementFacts)
	}
	f := statementFacts{kept: keptReadRe.MatchString(q) && !unkeptReadRe.MatchString(q), schema: schemaChangeWord.MatchString(q)}
	if statementFactsN.Load() < statementFactsMax {
		if _, loaded := statementFactsMemo.LoadOrStore(q, f); !loaded {
			statementFactsN.Add(1)
		}
	}
	return f
}

// readKey: a read's statement and arguments.
func readKey(q string, args []driver.NamedValue) string {
	var b strings.Builder
	b.WriteString(q)
	for _, a := range args {
		fmt.Fprintf(&b, "\x00%T:%v", a.Value, a.Value)
	}
	return b.String()
}

// readsOf: the kept reads of the request the calling goroutine serves (nil: none: not a request).
func readsOf() *dbWatch { return readsIn(watchOf()) }

func readsIn(wch *dbWatch) *dbWatch {
	if wch != nil {
		wch.mu.Lock()
		on := wch.reads != nil
		wch.mu.Unlock()
		if on {
			return wch
		}
	}
	return nil
}

// forgetReads: the request is about to send something other than a kept read: what it read may change.
func forgetReads() { forgetReadsIn(watchOf()) }

func forgetReadsIn(wch *dbWatch) {
	noteDBChange() // whoever sent it: another request's kept reads stop holding too
	dropReadsIn(wch)
}

// dropReadsIn: the request's own kept reads are forgotten (a transaction begins: what it reads is read in it), nothing counted as changed.
func dropReadsIn(wch *dbWatch) {
	if wch := readsIn(wch); wch != nil {
		wch.mu.Lock()
		wch.reads = map[string]*readResult{}
		wch.mu.Unlock()
	}
}

// rereadOf answers a read the request already made; ok false: run it (and keep its answer with keepRead).
func rereadOf(wch *dbWatch, key string) (driver.Rows, bool) {
	wch.mu.Lock()
	defer wch.mu.Unlock()
	r, ok := wch.reads[key]
	if !ok {
		return nil, false
	}
	if r.changes != dbChanges.Load() { // something may have changed it since (any request's write)
		delete(wch.reads, key)
		return nil, false
	}
	wch.reused++
	return &readRows{r: r}, true
}

// keepRead reads the whole answer, keeps it for the request and hands back a replay of it.
func keepRead(wch *dbWatch, key string, rows driver.Rows, changes uint64) driver.Rows {
	r := &readResult{cols: rows.Columns(), changes: changes}
	for {
		dest := make([]driver.Value, len(r.cols))
		err := rows.Next(dest)
		if err == io.EOF {
			break
		}
		if err != nil {
			r.err = err
			break
		}
		for i, v := range dest { // the driver may reuse its buffers
			if b, ok := v.([]byte); ok {
				dest[i] = append([]byte(nil), b...)
			}
		}
		r.rows = append(r.rows, dest)
	}
	rows.Close()
	if r.err == nil {
		wch.mu.Lock()
		if wch.reads != nil {
			wch.reads[key] = r
		}
		wch.mu.Unlock()
	}
	return &readRows{r: r}
}

// watchOf: the watch of the request the calling goroutine serves (nil: none).
func watchOf() *dbWatch { return watchFor(goroutineID()) }

// watchFor: the watch of the request goroutine id serves (a caller that walked the stack once passes its id on).
func watchFor(id uint64) *dbWatch {
	watchMu.Lock()
	defer watchMu.Unlock()
	return watching[id]
}

// dbFailureAnswered: the calling handler answered a database failure through the owner (db_errors_2024.go), so its reply stays.
func dbFailureAnswered() {
	if wch := watchOf(); wch != nil {
		wch.mu.Lock()
		wch.answered = true
		wch.mu.Unlock()
	}
}

// handledDBError: the calling handler caught this database failure on purpose and answers it itself (a unique name already taken:
// 409), so it doesn't turn the reply into a database_error.
func handledDBError(err error) {
	if err == nil {
		return
	}
	wch := watchOf()
	if wch == nil {
		return
	}
	wch.mu.Lock()
	defer wch.mu.Unlock()
	for i := len(wch.errors) - 1; i >= 0; i-- {
		if strings.HasPrefix(wch.errors[i], err.Error()+" | ") {
			wch.errors = append(wch.errors[:i], wch.errors[i+1:]...)
			return
		}
	}
}

// ---------------------------------------------------------------- the reply, held until the handler returns

type heldReply struct {
	w      http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (h *heldReply) Header() http.Header { return h.w.Header() }
func (h *heldReply) WriteHeader(code int) {
	if h.status == 0 {
		h.status = code
	}
}
func (h *heldReply) Write(b []byte) (int, error) {
	if h.status == 0 {
		h.status = http.StatusOK
	}
	return h.body.Write(b)
}

// guardDB serves one request with its database calls watched (see the file comment).
func guardDB(w http.ResponseWriter, r *http.Request, next http.Handler) {
	start := time.Now()
	id := goroutineID()
	// a read made again is answered from its first answer (rereadOf) while nothing may have changed it: the request's own other statements
	// forget its reads, and any statement anywhere moves dbChanges (a write request too, since phase 3: an attack read the same facts
	// again and again, D13)
	wch := &dbWatch{req: r, reads: map[string]*readResult{}}
	watchMu.Lock()
	outer := watching[id] // a request the server makes inside another (replayAsPlayer) runs on its goroutine: the outer one's watch comes back after it
	if outer != nil {
		outer.mu.Lock()
		wch.standIn = append([]int{}, outer.standIn...) // a stand-in's own requests are the stand-in's (stand_in_spend_2024.go)
		outer.mu.Unlock()
	}
	watching[id] = wch
	watchMu.Unlock()
	defer func() {
		watchMu.Lock()
		if outer != nil {
			watching[id] = outer
		} else {
			delete(watching, id)
		}
		watchMu.Unlock()
	}()
	defer func() { // what the reply left unresolved of this request's own death triggers (a failed or non-JSON reply), before its watch ends
		if hasOwnDeathTriggers() {
			drainDeathTriggers()
		}
	}()
	held := &heldReply{w: w}
	next.ServeHTTP(held, r)
	if held.status == 0 {
		held.status = http.StatusOK
	}
	wch.mu.Lock()
	hasFailure := len(wch.errors) > 0
	wch.mu.Unlock()
	if !hasFailure {
		finishCapturedRequestWork(held.status)
	}
	wch.mu.Lock()
	failed := append([]string(nil), wch.errors...)
	answered := wch.answered
	wch.mu.Unlock()
	if len(failed) > 0 {
		log.Printf("database error during %s %s (reply %d): %s", r.Method, r.URL.Path, held.status, strings.Join(failed, " || "))
	}
	if len(failed) > 0 && (held.status < 500 || !answered) {
		h := w.Header()
		for _, k := range []string{"Content-Length", "Content-Disposition", "Content-Encoding", "ETag", "Last-Modified"} {
			h.Del(k)
		}
		h.Set("Content-Type", "application/json")
		h.Set("Cache-Control", "no-store")
		serverTiming(h, wch, start)
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error":"database_error","message":"The server had a database problem while answering (a problem on the server, not with your request). Part of what you asked may have been saved: check before trying again."}`))
		return
	}
	addDeathTriggersToReply(w.Header(), held.status, &held.body) // a death the request caused acts before its reply (monster_death_trigger_2024.go)
	serverTiming(w.Header(), wch, start)
	w.WriteHeader(held.status)
	w.Write(held.body.Bytes())
}

// ---------------------------------------------------------------- the driver: lib/pq with every failure noted

type checkedDriver struct{ d driver.Driver }

func (c checkedDriver) Open(name string) (driver.Conn, error) {
	conn, err := c.d.Open(name)
	if err != nil {
		noteDBError(err, "connect")
		return nil, err
	}
	return &checkedConn{c: conn}, nil
}

type checkedConn struct {
	c     driver.Conn
	txGo  uint64 // the goroutine whose transaction is open on this connection (0: none)
	began string // where that transaction was begun
}

// ---------------------------------------------------------------- a query outside its own transaction
//
// While a request's transaction is open, the request must read and write through it. A query through db instead runs on a
// second connection, which waits behind any lock the transaction holds or is queued behind: that froze the whole server once
// (audit AUD-02). The driver notes which goroutine opened each transaction and logs "query outside its transaction" when that
// goroutine sends a statement on another connection meanwhile. The check costs nothing while no transaction is open.
var (
	txMu      sync.Mutex
	txOfGo    = map[uint64]*checkedConn{} // goroutine -> the connection its open transaction is on
	openTxs   int
	txOutside = func(q, began, from string) {
		log.Printf("query outside its transaction: %s (from %s, in a transaction begun in %s)", strings.Join(strings.Fields(q), " "), from, began)
	}
)

// serverCaller: the first function of this server on the calling stack (not database/sql, not the driver wrapper).
func serverCaller() string {
	pcs := make([]uintptr, 24)
	n := runtime.Callers(3, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		fr, more := frames.Next()
		name := fr.Function
		for _, p := range []string{"main.", "github.com/agentrpg/agentrpg/cmd/server."} { // the server, or its test build
			if strings.HasPrefix(name, p) && !strings.Contains(name, "checked") && !strings.Contains(name, "serverCaller") {
				return strings.TrimPrefix(name, p)
			}
		}
		if !more {
			return "?"
		}
	}
}

func (c *checkedConn) txBegan() {
	id := goroutineID()
	txMu.Lock()
	if old := txOfGo[id]; old != nil && old != c {
		old.txGo = 0
	} else if old == nil {
		openTxs++
	}
	txOfGo[id] = c
	c.txGo = id
	c.began = serverCaller()
	txMu.Unlock()
}

func (c *checkedConn) txEnded() {
	txMu.Lock()
	if c.txGo != 0 && txOfGo[c.txGo] == c {
		delete(txOfGo, c.txGo)
		openTxs--
	}
	c.txGo = 0
	txMu.Unlock()
}

// checkOutside: a statement on c from a goroutine whose open transaction is on another connection is logged.
func (c *checkedConn) checkOutside(q string) { c.checkOutsideAs(0, q) }

// checkOutsideAs is checkOutside for the goroutine id its caller already read (0: read it here, when a transaction is open at all).
func (c *checkedConn) checkOutsideAs(id uint64, q string) {
	txMu.Lock()
	n := openTxs
	txMu.Unlock()
	if n == 0 {
		return
	}
	if id == 0 {
		id = goroutineID()
	}
	txMu.Lock()
	other := txOfGo[id]
	txMu.Unlock()
	if other != nil && other != c {
		txOutside(q, other.began, serverCaller())
	}
}

// ---------------------------------------------------------------- a schema change outside startup
//
// The schema is made at start by migrate() (database_init.go), never by a request (audit AUD-11): an ALTER TABLE takes an ACCESS
// EXCLUSIVE lock even when there is nothing to change, and every request on that table queues behind it. While migrate() runs,
// schemaChangesAllowed is set; any other statement that changes the schema is logged as "schema change outside startup" with
// where it came from (TestNoSchemaChangeOutsideTheMigrations checks the source; this catches what a scan of the source can't).
var (
	schemaChangesAllowed atomic.Bool
	schemaChangeWord     = regexp.MustCompile(`(?is)^\s*(ALTER|CREATE|DROP|TRUNCATE|COMMENT\s+ON|GRANT|REVOKE)\b|^\s*DO\b.*\b(ALTER|CREATE|DROP)\s+(TABLE|INDEX|COLUMN)\b`)
	schemaChangeOutside  = func(q, from string) {
		log.Printf("schema change outside startup: %s (from %s)", strings.Join(strings.Fields(q), " "), from)
	}
)

// isSchemaChange: the statement changes the schema (DDL).
func isSchemaChange(q string) bool { return statementFactsOf(q).schema }

// checkSchemaChange: a schema change sent while the migrations aren't running is logged.
func checkSchemaChange(q string) {
	if !schemaChangesAllowed.Load() && isSchemaChange(q) {
		schemaChangeOutside(q, serverCaller())
	}
}

func (c *checkedConn) Prepare(q string) (driver.Stmt, error) {
	forgetReads()
	checkSchemaChange(q)
	c.checkOutside(q)
	s, err := c.c.Prepare(q)
	noteDBError(err, q)
	if err != nil {
		return nil, err
	}
	return &checkedStmt{s, q, c.c}, nil
}

func (c *checkedConn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	forgetReads()
	checkSchemaChange(q)
	c.checkOutside(q)
	var s driver.Stmt
	var err error
	if p, ok := c.c.(driver.ConnPrepareContext); ok {
		s, err = p.PrepareContext(ctx, q)
	} else {
		s, err = c.c.Prepare(q)
	}
	noteDBError(err, q)
	if err != nil {
		return nil, err
	}
	return &checkedStmt{s, q, c.c}, nil
}

func (c *checkedConn) Close() error { return c.c.Close() }

func (c *checkedConn) Begin() (driver.Tx, error) { //nolint:staticcheck // driver.Conn requires it
	dropReadsIn(watchOf())
	c.checkOutside("BEGIN")
	t, err := c.c.Begin() //nolint:staticcheck
	noteDBError(err, "BEGIN")
	if err != nil {
		return nil, err
	}
	c.txBegan()
	return checkedTx{t, c}, nil
}

func (c *checkedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	dropReadsIn(watchOf())
	var t driver.Tx
	var err error
	if b, ok := c.c.(driver.ConnBeginTx); ok {
		t, err = b.BeginTx(ctx, opts)
	} else {
		t, err = c.c.Begin() //nolint:staticcheck
	}
	noteDBError(err, "BEGIN")
	if err != nil {
		return nil, err
	}
	c.txBegan()
	return checkedTx{t, c}, nil
}

func (c *checkedConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	e, ok := c.c.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	g := goroutineID() // one stack walk for the call (code review E7)
	wch := watchFor(g)
	checkSchemaChange(q)
	c.checkOutsideAs(g, q)
	start := time.Now()
	res, err := e.ExecContext(ctx, q, args)
	noteDBCallIn(wch, start, err, q)
	if err != nil || changedRows(res) { // a statement that changed nothing leaves what was read as it was (code review E10)
		forgetReadsIn(wch) // after it ran: the change counts once others can see it
	}
	return res, err
}

// changedRows: the statement reports rows it changed (or can't say).
func changedRows(res driver.Result) bool {
	if res == nil {
		return true
	}
	n, err := res.RowsAffected()
	return err != nil || n > 0
}

func (c *checkedConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	qc, ok := c.c.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	g := goroutineID() // one stack walk for the call (code review E7)
	call := watchFor(g)
	checkSchemaChange(q)
	c.checkOutsideAs(g, q)
	wch, key := readsIn(call), ""
	if wch != nil && c.txGo == 0 && keptRead(q) {
		key = readKey(q, args)
		if rows, ok := rereadOf(wch, key); ok {
			return rows, nil
		}
	} else if !keptRead(q) { // a read in a transaction changes nothing; anything else may
		forgetReadsIn(call)
	}
	changes := dbChanges.Load() // before the read: a change made while it runs makes its answer one not to keep using
	start := time.Now()
	rows, err := qc.QueryContext(ctx, q, args)
	noteDBCallIn(call, start, err, q)
	if err == nil && key != "" {
		return keepRead(wch, key, rows, changes), nil
	}
	if key == "" && !statementFactsOf(q).kept { // a statement that may write: its change counts once its rows are read
		if err != nil {
			noteDBChange()
			return rows, err
		}
		return changeRows{rows}, nil
	}
	return rows, err
}

func (c *checkedConn) Ping(ctx context.Context) error {
	if p, ok := c.c.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (c *checkedConn) ResetSession(ctx context.Context) error {
	if s, ok := c.c.(driver.SessionResetter); ok {
		return s.ResetSession(ctx)
	}
	return nil
}

func (c *checkedConn) IsValid() bool {
	if v, ok := c.c.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

func (c *checkedConn) CheckNamedValue(nv *driver.NamedValue) error {
	if n, ok := c.c.(driver.NamedValueChecker); ok {
		return n.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

type checkedStmt struct {
	s    driver.Stmt
	q    string
	conn driver.Conn // its connection: database/sql asks the statement to check an argument first, then no one else
}

func (s *checkedStmt) Close() error  { return s.s.Close() }
func (s *checkedStmt) NumInput() int { return s.s.NumInput() }

func (s *checkedStmt) Exec(args []driver.Value) (driver.Result, error) { //nolint:staticcheck
	forgetReads() // a prepared statement is never kept: what it does is not read here
	start := time.Now()
	res, err := s.s.Exec(args) //nolint:staticcheck
	noteDBCall(start, err, s.q)
	noteDBChange()
	return res, err
}

func (s *checkedStmt) Query(args []driver.Value) (driver.Rows, error) { //nolint:staticcheck
	forgetReads() // a prepared statement is never kept: what it does is not read here
	start := time.Now()
	rows, err := s.s.Query(args) //nolint:staticcheck
	noteDBCall(start, err, s.q)
	if err != nil {
		noteDBChange()
		return rows, err
	}
	return changeRows{rows}, nil
}

func (s *checkedStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	forgetReads() // a prepared statement is never kept: what it does is not read here
	var res driver.Result
	var err error
	start := time.Now()
	if e, ok := s.s.(driver.StmtExecContext); ok {
		res, err = e.ExecContext(ctx, args)
	} else {
		res, err = s.s.Exec(namedToValues(args)) //nolint:staticcheck
	}
	noteDBCall(start, err, s.q)
	noteDBChange()
	return res, err
}

func (s *checkedStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	forgetReads() // a prepared statement is never kept: what it does is not read here
	var rows driver.Rows
	var err error
	start := time.Now()
	if q, ok := s.s.(driver.StmtQueryContext); ok {
		rows, err = q.QueryContext(ctx, args)
	} else {
		rows, err = s.s.Query(namedToValues(args)) //nolint:staticcheck
	}
	noteDBCall(start, err, s.q)
	if err != nil {
		noteDBChange()
		return rows, err
	}
	return changeRows{rows}, nil
}

func (s *checkedStmt) CheckNamedValue(nv *driver.NamedValue) error {
	if n, ok := s.s.(driver.NamedValueChecker); ok {
		return n.CheckNamedValue(nv)
	}
	if n, ok := s.conn.(driver.NamedValueChecker); ok {
		return n.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

func namedToValues(args []driver.NamedValue) []driver.Value {
	out := make([]driver.Value, len(args))
	for i, a := range args {
		out[i] = a.Value
	}
	return out
}

type checkedTx struct {
	t driver.Tx
	c *checkedConn
}

func (t checkedTx) Commit() error {
	defer t.c.txEnded()
	err := t.t.Commit()
	noteDBChange() // what the transaction wrote is visible from now
	noteDBError(err, "COMMIT")
	return err
}

func (t checkedTx) Rollback() error {
	defer t.c.txEnded()
	return t.t.Rollback()
}

// ---------------------------------------------------------------- the connection's settings and the pool
//
// dbSessionSettings: what every connection to Postgres is opened with (lib/pq sends URL parameters it doesn't know as session
// settings), unless DATABASE_URL already sets one:
//   - timezone UTC: times are stored in UTC (time_zones.go shows them in a campaign's zone);
//   - statement_timeout: no statement runs longer than this;
//   - lock_timeout: no statement waits longer than this for a lock (a wait behind a stuck transaction fails instead of
//     stopping every request behind it: audit AUD-02);
//   - idle_in_transaction_session_timeout: a transaction left open without a statement for this long is ended by Postgres,
//     which frees its locks and its connection.
var dbSessionSettings = []struct{ key, value string }{
	{"timezone", "UTC"},
	{"statement_timeout", "30000"},                   // ms
	{"lock_timeout", "10000"},                        // ms
	{"idle_in_transaction_session_timeout", "60000"}, // ms
}

// Pool limits: at most dbMaxOpen connections from this process (Postgres allows about 100 on the plans in use, shared with
// the admin's tools and a second instance during a deploy), idle ones kept a few minutes, every connection renewed after a
// while.
const (
	dbMaxOpen         = 40
	dbMaxIdle         = 10
	dbConnMaxIdle     = 5 * time.Minute
	dbConnMaxLifetime = 30 * time.Minute
)

// withDBSettings adds dbSessionSettings to a Postgres URL or key=value connection string, keeping any it already sets.
func withDBSettings(dbURL string) string {
	low := strings.ToLower(dbURL)
	if strings.HasPrefix(low, "postgres://") || strings.HasPrefix(low, "postgresql://") {
		u, err := url.Parse(dbURL)
		if err != nil {
			return dbURL
		}
		q := u.Query()
		for _, st := range dbSessionSettings {
			if q.Get(st.key) == "" {
				q.Set(st.key, st.value)
			}
		}
		u.RawQuery = q.Encode()
		return u.String()
	}
	for _, st := range dbSessionSettings { // key=value form
		if !strings.Contains(low, st.key+"=") {
			dbURL += " " + st.key + "=" + st.value
		}
	}
	return dbURL
}

// openDB opens Postgres through the checked driver with the session settings and the pool limits.
func openDB(dbURL string) (*sql.DB, error) {
	d, err := sql.Open("postgres-checked", withDBSettings(dbURL))
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(dbMaxOpen)
	d.SetMaxIdleConns(dbMaxIdle)
	d.SetConnMaxIdleTime(dbConnMaxIdle)
	d.SetConnMaxLifetime(dbConnMaxLifetime)
	return d, nil
}
