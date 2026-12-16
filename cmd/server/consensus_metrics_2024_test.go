package main

// A11, D8: the consensus metrics count one campaign's records over a period: refusals apart from failures, off-slot refusals, queued turns by
// status, repeated unchanged cycles as an indicator (never named by player); only the operator reads them.

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPostgresConsensusMetrics(t *testing.T) {
	testPostgres(t)
	const key = "test-admin-key-for-metrics"
	t.Setenv("ADMIN_KEY", key)
	_, toks, camp, chars, mons := pgFightWith(t, "metrics", 2)
	get := func(path string, withKey bool) (int, map[string]interface{}) {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "10.77.5.1:1234"
		if withKey {
			r.Header.Set("X-Admin-Key", key)
		}
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		out := map[string]interface{}{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	path := fmt.Sprintf("/api/admin/consensus-metrics?campaign_id=%d", camp)
	if c, _ := get(path, false); c != 401 && c != 403 {
		t.Fatalf("without the admin key: %d", c)
	}
	// an off-slot fight turn (the second player's), a queued turn paused for the GM, three identical records in a row
	pgCall(t, "POST", "/api/action", toks[1], map[string]interface{}{"action": "attack", "target_id": mons[0], "description": "I stab it"})
	pgQueueTurn(t, camp, chars[1], []map[string]interface{}{{"action": "dodge"}}, nil)
	pgExec(t, `UPDATE pending_turns SET status = 'needs_gm' WHERE lobby_id = $1 AND character_id = $2 AND status = 'pending'`, camp, chars[1])
	for i := 0; i < 3; i++ {
		writeAction(db, camp, chars[0], "search", "I search the same wall again", "")
	}
	deadline := time.Now().Add(3 * time.Second) // the failure log row is written after the reply
	var n int
	for n == 0 && time.Now().Before(deadline) {
		db.QueryRow(`SELECT COUNT(*) FROM request_errors WHERE lobby_id = $1 AND error = 'not_your_turn'`, camp).Scan(&n)
		time.Sleep(20 * time.Millisecond)
	}
	c, m := get(path, true)
	if c != 200 {
		t.Fatalf("metrics: %d %v", c, m)
	}
	if asInt(m["route_refusals_off_slot"]) != 1 || !strings.Contains(fmt.Sprint(m["refusals_by_code"]), "not_your_turn:1") {
		t.Errorf("the off-slot refusal: %v / %v", m["route_refusals_off_slot"], m["refusals_by_code"])
	}
	if !strings.Contains(fmt.Sprint(m["queued_turns_by_status"]), "needs_gm:1") {
		t.Errorf("the queued turn paused for the GM: %v", m["queued_turns_by_status"])
	}
	cyc := fmt.Sprint(m["repeated_unchanged_cycles"])
	if !strings.Contains(cyc, "I search the same wall again") || !strings.Contains(cyc, "times:3") {
		t.Errorf("the repeated cycle: %s", cyc)
	}
	var name string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, chars[0]).Scan(&name)
	if b, _ := json.Marshal(m); strings.Contains(string(b), name) {
		t.Errorf("the metrics name a player: %s", b)
	}
	if c, _ := get(path+"&from=yesterday", true); c != 400 {
		t.Errorf("a from that is no time: %d", c)
	}
}
