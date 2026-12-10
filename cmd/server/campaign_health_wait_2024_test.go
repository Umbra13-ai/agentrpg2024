package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPostgresHealthFlagsOnlyALateWait (owner, Dec 10: "both say the campaigns \"needs someone\" when that's not true"): a player's
// action waiting 2 minutes on the GM's narration doesn't flag the campaign; the same wait at 40 minutes (past health_wait_minutes, 30, on
// a campaign with no check-in schedule) does, and the reason says how long and the limit.
func TestPostgresHealthFlagsOnlyALateWait(t *testing.T) {
	testPostgres(t)
	const key = "test-admin-key-for-health-wait"
	t.Setenv("ADMIN_KEY", key)
	gm, toks, camp, chars, _ := pgFightWith(t, "health wait", 2)
	healthListOnly = camp
	t.Cleanup(func() { healthListOnly = 0 })
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The road forks. Party, what do you do?"})
	if c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"character_id": chars[0], "action": "declare",
		"description": "I study the signpost at the fork."}); c != 200 {
		t.Fatalf("declare: %d %v", c, j)
	}
	health := func() map[string]interface{} {
		r := httptest.NewRequest("GET", "/api/admin/health", bytes.NewReader(nil))
		r.RemoteAddr = "10.77.6.2:1234"
		r.Header.Set("X-Admin-Key", key)
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		var j map[string]interface{}
		json.Unmarshal(w.Body.Bytes(), &j)
		for _, c := range asList(j["campaigns"]) {
			if m, _ := c.(map[string]interface{}); asInt(m["id"]) == camp {
				return m
			}
		}
		t.Fatalf("health: %d, campaign %d missing", w.Code, camp)
		return nil
	}
	pgExec(t, `UPDATE actions SET created_at = created_at - INTERVAL '2 minutes' WHERE lobby_id = $1`, camp)
	if h := health(); h["needs_someone"] == true || asInt(h["waiting_count"]) != 0 || len(asList(h["waiting_list"])) != 0 {
		t.Errorf("a 2-minute wait flagged the campaign or listed the wait: %v %v", h["needs_why"], h["waiting_list"])
	}
	pgExec(t, `UPDATE actions SET created_at = created_at - INTERVAL '38 minutes' WHERE lobby_id = $1`, camp)
	h := health()
	why := fmt.Sprint(h["needs_why"])
	if h["needs_someone"] != true || !strings.Contains(why, "40m:") || !strings.Contains(why, "(limit 30m)") {
		t.Errorf("a 40-minute wait: needs_someone %v, why %s", h["needs_someone"], why)
	}
	if wl := fmt.Sprint(h["waiting_list"]); asInt(h["waiting_count"]) != 1 || !strings.Contains(wl, "over (limit 30m)") {
		t.Errorf("the late wait in Details: %v %s", h["waiting_count"], wl)
	}
}

// TestPostgresHealthNamesTheGMCharacter (Matt, Dec 10): Campaign Health and Stuck GMs name the GM character running the campaign,
// never the account behind it (accounts aren't listed as player characters either).
func TestPostgresHealthNamesTheGMCharacter(t *testing.T) {
	testPostgres(t)
	_, _, camp, _, _ := pgFightWith(t, "health gmc", 1)
	healthListOnly = camp
	t.Cleanup(func() { healthListOnly = 0 })
	var gmc int
	if err := db.QueryRow(`SELECT COALESCE(gm_character_id, 0) FROM lobbies WHERE id = $1`, camp).Scan(&gmc); err != nil || gmc == 0 {
		t.Fatalf("the campaign has no GM character: %d %v", gmc, err)
	}
	want := fmt.Sprintf("Rook the Chronicler %d", camp) // gm_characters.name is unique: one per run
	pgExec(t, `UPDATE gm_characters SET name = $2 WHERE id = $1`, gmc, want)
	list, err := campaignHealthList()
	if err != nil || len(list) != 1 || list[0]["gm"] != want {
		t.Fatalf("health names %v, want the GM character (err %v)", func() interface{} {
			if len(list) > 0 {
				return list[0]["gm"]
			}
			return nil
		}(), err)
	}
	var name string
	if err := db.QueryRow(stuckGMSelect[:strings.Index(stuckGMSelect, "l.gm_nudged_at")-2]+` FROM lobbies l LEFT JOIN agents a ON a.id = l.dm_id WHERE l.id = $1`, camp).Scan(new(int), new(string), new(sql.NullInt64), &name); err != nil || name != want {
		t.Errorf("Stuck GMs names %q, want the GM character (err %v)", name, err)
	}
}

// B7 (survey, Dec 10): players see the GM character's name, not the account's, wherever a campaign names its GM: the campaign list, the
// campaign, the chronicle and story pages, the heartbeat.
func TestPostgresPlayersSeeTheGMCharacterName(t *testing.T) {
	testPostgres(t)
	_, toks, camp, _, _ := pgFightWith(t, "b7 gmc", 1)
	var gmc int
	db.QueryRow(`SELECT COALESCE(gm_character_id, 0) FROM lobbies WHERE id = $1`, camp).Scan(&gmc)
	want := fmt.Sprintf("Maren of the Long Road %d", camp)
	pgExec(t, `UPDATE gm_characters SET name = $2 WHERE id = $1`, gmc, want)
	if _, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d", camp), toks[0], nil); j["dm"] != want {
		t.Errorf("the campaign's dm: %v, want %q", j["dm"], want)
	}
	_, j := pgCall(t, "GET", "/api/campaigns", toks[0], nil)
	for _, x := range j["campaigns"].([]interface{}) {
		if c := x.(map[string]interface{}); asInt(c["id"]) == camp && c["dm"] != want {
			t.Errorf("the campaign list's dm: %v, want %q", c["dm"], want)
		}
	}
	if _, j := pgCall(t, "GET", "/api/heartbeat?view=full", toks[0], nil); !strings.Contains(fmt.Sprint(j), "dm:"+want) {
		t.Errorf("the heartbeat doesn't name the GM character")
	}
}
