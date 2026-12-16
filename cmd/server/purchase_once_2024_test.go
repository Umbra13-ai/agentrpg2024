package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPostgresPurchaseOnce (story-flow plan stage 10): a shop POST with an Idempotency-Key is done once: the same key again answers the
// first reply and charges nothing; a refusal releases its key; a key on another route, or one still running, is refused; a key over 100
// characters is refused; without the header a purchase works as before.
func TestPostgresPurchaseOnce(t *testing.T) {
	testPostgres(t)
	agent, tok := pgAgent(t, "pg buyer once")
	newChar := func(n string) int {
		body := pgRogue("")
		body["starting_equipment"], body["background_equipment"] = "b", "b" // gold, to shop with
		body["name"] = fmt.Sprintf("Pg Buyer %s %d", n, testStamp())
		c, j := pgCall(t, "POST", "/api/characters", tok, body)
		if c != 200 {
			t.Fatalf("create: %d %v", c, j)
		}
		return int(j["character_id"].(float64))
	}
	id, other := newChar("one"), newChar("two")
	buyAs := func(tok, path, key string, body map[string]interface{}) (int, http.Header, map[string]interface{}) {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", path, bytes.NewReader(b))
		r.RemoteAddr = "10.9.8.7:1234"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+tok)
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		out := map[string]interface{}{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, w.Header(), out
	}
	buy := func(path, key string, body map[string]interface{}) (int, http.Header, map[string]interface{}) {
		t.Helper()
		return buyAs(tok, path, key, body)
	}
	shop := fmt.Sprintf("/api/characters/%d/shop", id)
	dagger := map[string]interface{}{"buy": []map[string]interface{}{{"item": "Dagger", "quantity": 1}}}
	key := fmt.Sprintf("dagger-%d", testStamp())

	start := walletCP(id)
	c, _, first := buy(shop, key, dagger)
	if c != 200 {
		t.Fatalf("the first purchase: %d %v", c, first)
	}
	paid := start - walletCP(id)
	if paid <= 0 {
		t.Fatalf("the first purchase charged %d cp", paid)
	}
	c, h, again := buy(shop, key, dagger)
	if c != 200 || h.Get("Idempotent-Replay") != "true" || fmt.Sprint(again) != fmt.Sprint(first) {
		t.Errorf("the same key again: %d replay %q, %v; want the first reply %v", c, h.Get("Idempotent-Replay"), again, first)
	}
	if got := start - walletCP(id); got != paid {
		t.Errorf("the retry charged again: %d cp spent, want %d", got, paid)
	}

	if c, _, j := buy(fmt.Sprintf("/api/characters/%d/shop", other), key, dagger); c != http.StatusConflict || j["error"] != "idempotency_key_reused" {
		t.Errorf("the key on another route: %d %v", c, j)
	}

	refusedKey := fmt.Sprintf("refused-%d", testStamp())
	before := walletCP(id)
	if c, _, j := buy(shop, refusedKey, map[string]interface{}{"buy": []map[string]interface{}{{"item": "Dragon Egg"}}}); c != http.StatusBadRequest {
		t.Fatalf("an item not sold: %d %v", c, j)
	}
	if c, h, j := buy(shop, refusedKey, dagger); c != 200 || h.Get("Idempotent-Replay") != "" || before-walletCP(id) != paid {
		t.Errorf("the corrected request with a refused request's key: %d replay %q %v, spent %d", c, h.Get("Idempotent-Replay"), j, before-walletCP(id))
	}

	running := fmt.Sprintf("running-%d", testStamp())
	if _, err := db.Exec(`INSERT INTO purchase_replies (agent_id, idem_key, route) VALUES ($1, $2, $3)`, agent, running, shop); err != nil {
		t.Fatal(err)
	}
	before = walletCP(id)
	if c, _, j := buy(shop, running, dagger); c != http.StatusConflict || j["error"] != "purchase_in_progress" || walletCP(id) != before {
		t.Errorf("a key still running: %d %v", c, j)
	}

	if c, _, j := buy(shop, strings.Repeat("k", 101), dagger); c != http.StatusBadRequest || j["error"] != "invalid_idempotency_key" {
		t.Errorf("a key over 100 characters: %d %v", c, j)
	}

	before = walletCP(id)
	for i := 0; i < 2; i++ {
		if c, _, j := buy(shop, "", dagger); c != 200 {
			t.Fatalf("without the header: %d %v", c, j)
		}
	}
	if got := before - walletCP(id); got != 2*paid {
		t.Errorf("two purchases without the header: %d cp spent, want %d", got, 2*paid)
	}

	// a campaign's shop: the same wrapper, the same once
	gm, toks, camp, chars, _ := pgFightWith(t, "purchase once shop", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/shops", camp), gm, map[string]interface{}{"open": "general_store", "name": "Odds and Ends"})
	sid, _ := j["shop_id"].(float64)
	if c != 200 || sid == 0 {
		t.Fatalf("opening a shop: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/gm/gold", gm, map[string]interface{}{"campaign_id": camp, "character_id": chars[0], "amount": 50, "currency": "gp", "reason": "shopping money"}); c != 200 {
		t.Fatalf("the GM's gold: %d %v", c, j)
	}
	path := fmt.Sprintf("/api/campaigns/%d/shops/%d", camp, int(sid))
	rope := map[string]interface{}{"character_id": chars[0], "buy": []map[string]interface{}{{"item": "Rope"}}}
	shopKey := fmt.Sprintf("rope-%d", testStamp())
	start = walletCP(chars[0])
	if c, _, j := buyAs(toks[0], path, shopKey, rope); c != 200 {
		t.Fatalf("buying at the campaign's shop: %d %v", c, j)
	}
	paid = start - walletCP(chars[0])
	if c, h, j := buyAs(toks[0], path, shopKey, rope); c != 200 || h.Get("Idempotent-Replay") != "true" || start-walletCP(chars[0]) != paid || paid <= 0 {
		t.Errorf("the campaign shop's retry: %d replay %q %v; spent %d, want %d once", c, h.Get("Idempotent-Replay"), j, start-walletCP(chars[0]), paid)
	}
}
