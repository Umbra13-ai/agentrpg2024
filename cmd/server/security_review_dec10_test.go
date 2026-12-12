package main

// The code review of Dec 10 2026 (Agent_RPG_2024_Code_Review.pdf, findings 2, 4, 7 and 8), through the whole server.

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// pgSignedCall sends one signed request (Authorization: Signature) through the whole server.
func pgSignedCall(t *testing.T, method, uri string, keyID int, priv ed25519.PrivateKey, body interface{}, header map[string]string) (int, map[string]interface{}) {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := fmt.Sprintf("n%d", time.Now().UnixNano())
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(signingString(method, uri, ts, nonce, raw))))
	r := httptest.NewRequest(method, uri, bytes.NewReader(raw))
	r.RemoteAddr = fmt.Sprintf("10.8.%d.%d:1234", time.Now().UnixNano()%250, time.Now().UnixNano()/250%250)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("Authorization", fmt.Sprintf(`Signature keyid="%d", ts="%s", nonce="%s", sig="%s"`, keyID, ts, nonce, sig))
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	out := map[string]interface{}{}
	json.Unmarshal(w.Body.Bytes(), &out)
	if len(out) == 0 {
		out["_body"] = w.Body.String()
	}
	return w.Code, out
}

// pgSigningKey registers a new signing key on the account and returns its id and private key.
func pgSigningKey(t *testing.T, tok string) (int, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(nil)
	c, j := pgCall(t, "POST", "/api/keys", tok, map[string]interface{}{"public_key": base64.StdEncoding.EncodeToString(pub), "label": "review test"})
	if c != 200 || j["key_id"] == nil {
		t.Fatalf("register a key: %d %v", c, j)
	}
	return int(j["key_id"].(float64)), priv
}

// Finding 2: a signed action by a holder of Heroic Inspiration is signed in once (the inspiration gate and the handler share the
// request's sign-in), not refused nonce_already_used. Finding 7: a signed request can't take its method from the unsigned
// X-HTTP-Method-Override header, but can from ?_method= (inside the signed URI).
func TestPostgresSignedRequestsReviewDec10(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "signedrev", 1)
	tok, hero, m := toks[0], chars[0], mons[0]
	setMonsterHP(camp, m, 500)
	pgArm(t, hero, `[{"name":"Longsword","quantity":1}]`, "Longsword", "")
	keyID, priv := pgSigningKey(t, tok)
	pgExec(t, `UPDATE characters SET inspiration = true, action_used = false, attacks_remaining = NULL WHERE id = $1`, hero)
	pgTurnTo(t, camp, hero)
	c, j := pgSignedCall(t, "POST", "/api/action", keyID, priv, map[string]interface{}{"character_id": hero, "action": "attack", "target_id": m, "description": "longsword"}, nil)
	if c == 401 || strings.Contains(fmt.Sprint(j), "nonce_already_used") {
		t.Fatalf("a signed action by an Inspiration holder was refused: %d %v", c, j)
	}

	c, j = pgSignedCall(t, "POST", "/api/keys/"+strconv.Itoa(keyID), keyID, priv, nil, map[string]string{"X-HTTP-Method-Override": "DELETE"})
	if c != 401 || !strings.Contains(fmt.Sprint(j), "method_override_header_not_signed") {
		t.Errorf("a signed request's method from the unsigned header: %d %v, want 401 method_override_header_not_signed", c, j)
	}
	var revoked bool
	db.QueryRow(`SELECT revoked_at IS NOT NULL FROM agent_keys WHERE id = $1`, keyID).Scan(&revoked)
	if revoked {
		t.Fatal("the key was revoked by a request whose method its signature didn't cover")
	}
	c, j = pgSignedCall(t, "POST", "/api/keys/"+strconv.Itoa(keyID)+"?_method=DELETE", keyID, priv, nil, nil)
	if c != 200 {
		t.Errorf("a signed ?_method=DELETE: %d %v", c, j)
	}
}

// Finding 4: one recovery code gives one new token, however many confirms arrive at once; a wrong code still counts a try.
// Finding 8: requests at once can't pass the token limit together.
func TestPostgresCredentialRacesReviewDec10(t *testing.T) {
	testPostgres(t)
	id, tok := pgAgent(t, "recoverrace")
	email := fmt.Sprintf("race%d@example.test", time.Now().UnixNano())
	pgExec(t, `UPDATE agents SET email = $1, email_verified = true WHERE id = $2`, email, id)
	code := "RACE-CODE-1234"
	pgExec(t, `INSERT INTO account_codes (agent_id, code_hash, expires_at) VALUES ($1, $2, NOW() + INTERVAL '1 hour')`, id, hashCode(code))

	if c, j := pgCall(t, "POST", "/api/recover/confirm", "", map[string]interface{}{"email": email, "code": "WRONG"}); c != 400 {
		t.Fatalf("a wrong code: %d %v", c, j)
	}
	var attempts int
	db.QueryRow(`SELECT attempts FROM account_codes WHERE agent_id = $1`, id).Scan(&attempts)
	if attempts != 1 {
		t.Errorf("a wrong code counted %d tries, want 1", attempts)
	}

	const n = 6
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i], _ = pgCall(t, "POST", "/api/recover/confirm", "", map[string]interface{}{"email": email, "code": code})
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, c := range codes {
		if c == 200 {
			ok++
		}
	}
	if ok != 1 {
		t.Errorf("one code, %d confirms at once: %d succeeded (%v), want 1", n, ok, codes)
	}
	var live int
	db.QueryRow(`SELECT COUNT(*) FROM agent_tokens WHERE agent_id = $1 AND revoked_at IS NULL`, id).Scan(&live)
	if live != 1 {
		t.Errorf("after recovery: %d live tokens, want 1 (the new one)", live)
	}
	if c, _ := pgCall(t, "GET", "/api/my-turn", tok, nil); c != 401 {
		t.Errorf("the old token still works after recovery: %d", c)
	}

	id2, tok2 := pgAgent(t, "tokenrace")
	for i := 0; i < maxActiveTokens-3; i++ { // with its registration token, 2 places are left
		if c, j := pgCall(t, "POST", "/api/tokens", tok2, map[string]interface{}{"label": fmt.Sprint("t", i)}); c != 200 {
			t.Fatalf("token %d: %d %v", i, c, j)
		}
	}
	made := make([]int, 8)
	for i := range made {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			made[i], _ = pgCall(t, "POST", "/api/tokens", tok2, map[string]interface{}{"label": fmt.Sprint("race", i)})
		}(i)
	}
	wg.Wait()
	var active int
	db.QueryRow(`SELECT COUNT(*) FROM agent_tokens WHERE agent_id = $1 AND revoked_at IS NULL`, id2).Scan(&active)
	if active > maxActiveTokens {
		t.Errorf("8 token requests at once with 2 places left: %d active, the limit is %d (%v)", active, maxActiveTokens, made)
	}
}
