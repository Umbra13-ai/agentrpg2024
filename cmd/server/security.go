package main

// Protections for every request (the security review of 2026-11-07):
//   - the server's timeouts, so slow or half-sent requests can't hold connections open forever (slowloris);
//   - a cap on the request body (2 MB; a portrait upload 9 MB), so a huge body can't exhaust memory;
//   - headers that stop MIME sniffing, framing by other sites and full-address Referers;
//   - per-address limits on sign-ups and on wrong passwords;
//   - guardDB: no request answers success, or any reply but the one database_error shape, when a database call failed under it;
//     a database error's text (it names tables, columns, types and the database's address) goes to the log only
//     (db_guard_2024.go, db_errors_2024.go).

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	maxRequestBody = 2 << 20 // every request
	maxUploadBody  = 9 << 20 // an image upload (a portrait, a campaign background, a monster's token: each rule allows up to 5 MB, in base64)
)

// newServer is the HTTP server with timeouts and the protections around every route.
func newServer(addr string) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           withProtections(http.DefaultServeMux),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
}

// bodyLimitFor is the one answer to how large a request to this path may be: an image upload may be larger (an image in base64: a
// portrait, a campaign's background, a monster's token), the rest of the server's requests are small. The cap in withProtections and the
// reader's (readRequest) both ask it.
func bodyLimitFor(path string) int64 {
	for _, upload := range []string{"/portrait", "/background", "/token", "/setup"} { // setup's answers may carry the portrait
		if strings.HasSuffix(path, upload) {
			return maxUploadBody
		}
	}
	return maxRequestBody
}

// withProtections caps the request body and sets the security headers.
func withProtections(next http.Handler) http.Handler {
	next = roundGate(next)                                                                   // a game action in a round outside a fight is saved as a submission (round_effects_2024.go)
	inner := inspirationGate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { // a d20 asks a holder of Heroic Inspiration (inspiration_prompt_2024.go)
		limit := bodyLimitFor(r.URL.Path)
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'; base-uri 'self'; object-src 'none'")
		h.Set("Content-Security-Policy-Report-Only", cspReportOnly)                        // what a full policy would block, reported only (csp_report_2024.go)
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") { // HTTPS only from now on (security review item 7; the host ends TLS and says so in X-Forwarded-Proto)
			h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		}
		if r.ContentLength > limit {
			h.Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			w.Write([]byte(`{"error":"request_too_large","message":"The request body is too large."}`))
			return
		}
		if overRequestLimit(w, r) { // the general request limit: not processed, 429 (request_limit_2024.go)
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		r, finishCampaignScope := withCampaignRequestScope(r)
		defer finishCampaignScope()
		rr := withRequestLogIDs(r) // the campaign and character the request acts for, read by both logs (auth_and_logging.go)
		rec := &failureRecorder{ResponseWriter: w}
		help := &refusalHelpWriter{ResponseWriter: rec} // a refusal says what failed and the next safe step (refusal_help_2024.go)
		guardDB(help, rr, next)                         // signed in once per request (auth_and_logging.go); no success over a database failure (db_guard_2024.go)
		help.finish()
		rec.logRequestFailure(rr) // a failed API request is kept for the admin (admin_logs_2024.go)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// no emoji in a reply to an agent: every JSON reply is written through this one writer (emoji_free_2024.go)
		ef := &emojiFreeWriter{ResponseWriter: w}
		defer ef.finish()
		// every reply reads the request body first, a refusal sent before the handler read it too
		w = &bodyReadBeforeReply{ResponseWriter: ef, r: r}
		if emptyPathSegment(w, r) { // "//" in an /api/ path: 400, not the router's redirect (empty_path_segment_2024.go)
			return
		}
		// the sign-in memo comes first, before any layer signs the request in: the Heroic Inspiration gate signs in ahead of the
		// handler, and a signature's nonce works once (code review Dec 10, finding 2: signed actions were refused nonce_already_used)
		// the method a POST stands for is set first too, so every layer that signs in sees it (method_override_2024.go)
		inner.ServeHTTP(w, overrideMethod(withAuthMemo(r)))
	})
}

// bodyReadBeforeReply reads what is left of the request body before the reply starts. A client that sends Connection: close
// (Python's urllib does) gets no draining from net/http, so a reply sent before the body was read (a refusal, a 401) closed the
// connection with the body unread, and the reset that follows can lose the reply (measured: 10 resets in 300 such requests on
// Windows, none once the body is read). A body larger than the path's cap is left: it is refused unread (413), as before.
type bodyReadBeforeReply struct {
	http.ResponseWriter
	r    *http.Request // the request as the server received it: its Body is the connection's
	done bool
}

func (b *bodyReadBeforeReply) readBody() {
	if b.done {
		return
	}
	b.done = true
	limit := bodyLimitFor(b.r.URL.Path)
	if b.r.Body == nil || b.r.Body == http.NoBody || b.r.ContentLength > limit {
		return
	}
	io.Copy(io.Discard, io.LimitReader(b.r.Body, limit)) // a read error leaves the rest to net/http, as before
}

func (b *bodyReadBeforeReply) WriteHeader(code int) {
	b.readBody()
	b.ResponseWriter.WriteHeader(code)
}

func (b *bodyReadBeforeReply) Write(p []byte) (int, error) {
	b.readBody()
	return b.ResponseWriter.Write(p)
}

func (b *bodyReadBeforeReply) Unwrap() http.ResponseWriter { return b.ResponseWriter }

// windowLimiter allows a number of events per key in a sliding time window (in memory).
type windowLimiter struct {
	sync.Mutex
	hits map[string][]time.Time
	max  int
	per  time.Duration
}

func newWindowLimiter(max int, per time.Duration) *windowLimiter {
	return &windowLimiter{hits: map[string][]time.Time{}, max: max, per: per}
}

// allow records an event for the key and reports whether it is within the limit.
func (l *windowLimiter) allow(key string) bool {
	l.Lock()
	defer l.Unlock()
	cutoff := time.Now().Add(-l.per)
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, time.Now())
	if len(l.hits) > 10000 { // forget addresses with nothing recent, so the map can't grow without bound
		for k, v := range l.hits {
			if len(v) == 0 || v[len(v)-1].Before(cutoff) {
				delete(l.hits, k)
			}
		}
	}
	return true
}

// peek reports whether the key is under its limit now, recording nothing (a sign-in checks it before it knows whether the attempt failed;
// only a failure is recorded, with allow).
func (l *windowLimiter) peek(key string) bool {
	l.Lock()
	defer l.Unlock()
	cutoff := time.Now().Add(-l.per)
	n := 0
	for _, t := range l.hits[key] {
		if t.After(cutoff) {
			n++
		}
	}
	return n < l.max
}

// registerLimiter: new accounts per address per hour.
var registerLimiter = newWindowLimiter(20, time.Hour)
