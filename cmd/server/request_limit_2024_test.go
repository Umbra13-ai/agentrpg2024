package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func init() { requestLimitOn = false } // the Go tests send far more than 120 requests a minute; TestRequestLimit turns it on for itself

// TestRequestLimit (Dec 7): an agent token gets 40 at once and then 2 a second; the 41st is not processed (429, Retry-After,
// retry_after_seconds, nothing_changed, next_step); another token and pictures aren't counted with it; the bucket refills.
func TestRequestLimit(t *testing.T) {
	requestLimitOn = true
	defer func() { requestLimitOn = false }()
	apiLimiter = &requestLimiter{buckets: map[string]*tokenBucket{}}
	ran := 0
	h := withProtections(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ran++; w.Write([]byte("{}")) }))
	send := func(path, auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for i := 0; i < 40; i++ {
		if w := send("/api/my-turn", "Bearer a"); w.Code != 200 {
			t.Fatalf("request %d: %d", i+1, w.Code)
		}
	}
	w := send("/api/my-turn", "Bearer a")
	var body map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || body["error"] != "too_many_requests" || body["nothing_changed"] != true || body["next_step"] == nil || body["retry_after_seconds"] == nil {
		t.Fatalf("the 41st: %d %q %v", w.Code, w.Header().Get("Retry-After"), body)
	}
	if ran != 40 {
		t.Errorf("the refused request ran: %d handled", ran)
	}
	if w := send("/api/my-turn", "Bearer b"); w.Code != 200 {
		t.Errorf("another token was limited: %d", w.Code)
	}
	if w := send("/api/characters/5/portrait", "Bearer a"); w.Code != 200 {
		t.Errorf("a picture counted: %d", w.Code)
	}
	if w := send("/about", "Bearer a"); w.Code != 200 {
		t.Errorf("a page counted: %d", w.Code)
	}
	if ok, _ := apiLimiter.take("token:x", agentBurst, agentPerSecond, time.Now()); !ok {
		t.Error("a new bucket was empty")
	}
	apiLimiter.Lock()
	for _, b := range apiLimiter.buckets {
		b.last = b.last.Add(-time.Second)
	}
	apiLimiter.Unlock()
	if w := send("/api/my-turn", "Bearer a"); w.Code != 200 {
		t.Errorf("a second later, still limited: %d", w.Code)
	}
	for i := 0; i < 30; i++ {
		send("/api/campaigns", "")
	}
	if w := send("/api/campaigns", ""); w.Code != 429 {
		t.Errorf("an address without a token, past 30 at once: %d", w.Code)
	}

	// code review Dec 10, finding 3: a signed request counts by its key, not its header (each has a fresh nonce and signature) ...
	apiLimiter = &requestLimiter{buckets: map[string]*tokenBucket{}}
	signed := func(i int) string {
		return fmt.Sprintf(`Signature keyid="7", ts="1", nonce="nonce%04d", sig="sig%04d"`, i, i)
	}
	for i := 0; i < 40; i++ {
		if w := send("/api/my-turn", signed(i)); w.Code != 200 {
			t.Fatalf("signed request %d: %d", i+1, w.Code)
		}
	}
	if w := send("/api/my-turn", signed(40)); w.Code != 429 {
		t.Errorf("the 41st signed request with key 7 (a new nonce): %d, want 429", w.Code)
	}
	// ... and a stream of made-up Authorization headers from one address is stopped by the address's credentialed bucket
	apiLimiter = &requestLimiter{buckets: map[string]*tokenBucket{}}
	refused := 0
	for i := 0; i < int(authAddrBurst)+5; i++ {
		if send("/api/my-turn", fmt.Sprintf("Bearer made-up-%d", i)).Code == 429 {
			refused++
		}
	}
	if refused != 5 {
		t.Errorf("made-up tokens past %d from one address: %d refused, want 5", int(authAddrBurst), refused)
	}
}
