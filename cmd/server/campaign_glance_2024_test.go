package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
)

// The compact read (owner's go, Dec 8; campaign_glance_2024.go): gm/inbox's at_a_glance has the party with each seat's missed rounds,
// needs_you and the story clock, under 4 KB; the admins' health view lists the same for every running campaign.
func TestPostgresCampaignGlance(t *testing.T) {
	testPostgres(t)
	const key = "test-admin-key-for-glance"
	t.Setenv("ADMIN_KEY", key)
	gm, _, camp, chars, _ := pgFightWith(t, "glance", 3)
	pgCall(t, "PATCH", fmt.Sprintf("/api/campaigns/%d/schedule", camp), gm, map[string]interface{}{"state": "on"})
	pgExec(t, `UPDATE campaign_seats SET joined_at = NOW() - INTERVAL '2 days' WHERE lobby_id = $1`, camp)
	// three closed rounds: chars[0] played none, chars[1] played every one (its own turn), chars[2] played the oldest only
	for i := 3; i >= 1; i-- {
		var rid int
		if err := db.QueryRow(`INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at)
			VALUES ($1, 'noncombat', $2, NOW() - make_interval(hours => $3 + 1), NOW() - make_interval(hours => $3 + 1), NOW() - make_interval(hours => $3)) RETURNING id`,
			camp, 100+(4-i), i).Scan(&rid); err != nil {
			t.Fatal(err)
		}
		pgExec(t, `INSERT INTO turn_results (round_id, combatant_id, name, how, at) VALUES ($1, $2, 'x', 'own', NOW())`, rid, chars[1])
		pgExec(t, `INSERT INTO turn_results (round_id, combatant_id, name, how, at) VALUES ($1, $2, 'x', 'stand_in', NOW())`, rid, chars[0])
		if i == 3 {
			pgExec(t, `INSERT INTO turn_results (round_id, combatant_id, name, how, at) VALUES ($1, $2, 'x', 'own', NOW())`, rid, chars[2])
		}
	}

	r := httptest.NewRequest("GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", camp), nil)
	r.Header.Set("Authorization", "Bearer "+gm)
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	var j map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &j)
	top, _ := j["at_a_glance"].(map[string]interface{})
	if w.Code != 200 || top == nil {
		t.Fatalf("inbox: %d %s", w.Code, w.Body.String())
	}
	raw, _ := json.Marshal(top)
	if len(raw) > 4096 {
		t.Errorf("at_a_glance is %d bytes (over 4 KB)", len(raw))
	}
	if top["story_clock"] == nil || top["needs_you"] == nil {
		t.Errorf("story_clock / needs_you: %v", top)
	}
	party, _ := top["party"].([]interface{})
	if len(party) != 3 {
		t.Fatalf("party: %v", top["party"])
	}
	byID := map[int]map[string]interface{}{}
	for _, p := range party {
		m := p.(map[string]interface{})
		byID[asInt(m["id"])] = m
	}
	if p := byID[chars[0]]; p["missed_7d"] != "3 of 3" || asInt(p["missed_in_a_row"]) != 3 || asInt(p["stand_ins_7d"]) != 3 || p["check_in"] == nil || p["hp"] == nil {
		t.Errorf("the absent seat: %v", p)
	}
	if p := byID[chars[1]]; p["missed_7d"] != "0 of 3" || p["missed_in_a_row"] != nil {
		t.Errorf("the present seat: %v", p)
	}
	if p := byID[chars[2]]; p["missed_7d"] != "2 of 3" || asInt(p["missed_in_a_row"]) != 2 {
		t.Errorf("the seat that came once: %v", p)
	}

	// the admins' health view: the same party, and the table needs someone (3 missed in a row)
	healthListOnly = camp
	t.Cleanup(func() { healthListOnly = 0 })
	r = httptest.NewRequest("GET", "/api/admin/health", bytes.NewReader(nil))
	r.RemoteAddr = "10.77.6.1:1234"
	r.Header.Set("X-Admin-Key", key)
	w = httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	json.Unmarshal(w.Body.Bytes(), &j)
	var mine map[string]interface{}
	for _, c := range asList(j["campaigns"]) {
		if m, _ := c.(map[string]interface{}); asInt(m["id"]) == camp {
			mine = m
		}
	}
	if w.Code != 200 || mine == nil || mine["needs_someone"] != true || len(asList(mine["party"])) != 3 {
		t.Errorf("health: %d %v", w.Code, mine)
	}
}
