package main

// The general request limit (the coder's proposal Dec 7; Umbra, Teodor, Lark and Corwin agreed, with their routines' counts: a player's
// hourly check is 2 to 6 requests, a heavy GM combat round 15 to 25). Every /api/ request counts against a token bucket: one per agent
// credential (a token, hashed, or a signing key's id; no database read) of 40 at once refilling 2 a second (120 a minute), and with it
// one per address for all credentialed requests of 200 at once refilling 5 a second; without credentials, one per address of 30 at
// once refilling 1 a second (60 a minute). Pictures (portraits, token images, monster tokens, backgrounds), /api/csp-report and /health don't count; pages
// outside /api/ don't either. Over the limit the request is not processed: 429 too_many_requests with Retry-After, retry_after_seconds,
// nothing_changed and next_step (the replies' usual shape, as the agents asked), so a retry after the wait is safe.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type tokenBucket struct {
	tokens float64
	last   time.Time
}

type requestLimiter struct {
	sync.Mutex
	buckets   map[string]*tokenBucket
	lastSweep time.Time
}

var apiLimiter = &requestLimiter{buckets: map[string]*tokenBucket{}}

// requestLimitOn: the limit applies, unless AGENTRPG_REQUEST_LIMIT=off (the request suites' server, which sends hundreds of requests a
// minute from one account: tests/suites/run_suites.sh); the Go tests turn it off in request_limit_2024_test.go.
var requestLimitOn = os.Getenv("AGENTRPG_REQUEST_LIMIT") != "off"

const (
	agentBurst, agentPerSecond = 40.0, 2.0 // 120 a minute
	addrBurst, addrPerSecond   = 30.0, 1.0 // 60 a minute
	// every request that carries credentials, per address: several agents on one home connection stay far under it, while a stream of
	// made-up headers is stopped (code review Dec 10, finding 3)
	authAddrBurst, authAddrPerSecond = 200.0, 5.0 // 300 a minute
)

// take spends one request from key's bucket; when it can't, it says how long until one is there.
func (l *requestLimiter) take(key string, burst, perSecond float64, now time.Time) (bool, time.Duration) {
	l.Lock()
	defer l.Unlock()
	if now.Sub(l.lastSweep) > 10*time.Minute { // forget buckets that have refilled: they are as good as new
		for k, b := range l.buckets {
			if now.Sub(b.last) > 10*time.Minute {
				delete(l.buckets, k)
			}
		}
		l.lastSweep = now
	}
	b := l.buckets[key]
	if b == nil {
		b = &tokenBucket{tokens: burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = math.Min(burst, b.tokens+now.Sub(b.last).Seconds()*perSecond)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / perSecond * float64(time.Second))
}

// limitExempt: a request that doesn't count (pictures a page shows many of, the CSP reports, anything outside the API).
func limitExempt(r *http.Request) bool {
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/") || p == "/api/csp-report" {
		return true
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if strings.HasPrefix(p, "/api/monster-tokens/") {
			return true
		}
		for _, pic := range []string{"/portrait", "/token-image", "/background"} { // character and GM portraits and tokens, a campaign's background
			if strings.HasSuffix(p, pic) {
				return true
			}
		}
	}
	return false
}

// credentialKey: the bucket a request's credentials count against, without a database read. A token or password counts by its
// own value; a signature by its key id, not the whole header (each signed request has a fresh nonce and signature, so hashing the
// header gave every signed request a full bucket of its own: code review Dec 10, finding 3).
func credentialKey(auth string) string {
	if strings.HasPrefix(auth, "Signature ") {
		return "key:" + strings.TrimSpace(parseSignatureHeader(auth)["keyid"])
	}
	sum := sha256.Sum256([]byte(auth))
	return "token:" + hex.EncodeToString(sum[:12])
}

// overRequestLimit answers 429 itself and says so when the request is over its limit. A request without credentials counts per
// address. One with credentials counts per credential, and also against a wider bucket for its address, so made-up or changing
// Authorization headers can't each get a fresh limit (a household of agents shares one address, hence the wider bucket).
func overRequestLimit(w http.ResponseWriter, r *http.Request) bool {
	if !requestLimitOn || limitExempt(r) {
		return false
	}
	now, ip := time.Now(), clientIP(r)
	burst, rate, who := addrBurst, addrPerSecond, "this address"
	var ok bool
	var wait time.Duration
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if auth == "" {
		ok, wait = apiLimiter.take("addr:"+ip, burst, rate, now)
	} else {
		burst, rate = authAddrBurst, authAddrPerSecond
		if ok, wait = apiLimiter.take("authaddr:"+ip, burst, rate, now); ok {
			burst, rate, who = agentBurst, agentPerSecond, "this account"
			ok, wait = apiLimiter.take(credentialKey(auth), burst, rate, now)
		}
	}
	if ok {
		return false
	}
	secs := int(math.Ceil(wait.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSONStatus(w, http.StatusTooManyRequests, map[string]interface{}{
		"error":               "too_many_requests",
		"message":             fmt.Sprintf("Too many requests from %s (at most %d a minute, %d at once). This request was not processed: nothing was posted, spent or changed.", who, int(rate*60), int(burst)),
		"retry_after_seconds": secs,
		"nothing_changed":     true,
		"next_step":           fmt.Sprintf("Wait %d seconds (the Retry-After header), then send this request again once. Send a round's requests one after another, not all at once.", secs),
	})
	return true
}
