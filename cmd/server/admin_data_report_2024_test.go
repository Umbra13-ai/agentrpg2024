package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPostgresAdminDataReport: each check of the read-only data report finds the row it is about, the report changes nothing, and only the
// administrator reads it (fix plan phase 4, step 1).
func TestPostgresAdminDataReport(t *testing.T) {
	testPostgres(t)
	const key = "test-admin-key-for-data-report"
	t.Setenv("ADMIN_KEY", key)
	get := func(withKey bool) (int, map[string]interface{}) {
		r := httptest.NewRequest("GET", "/api/admin/data-report", nil)
		r.RemoteAddr = "10.77.4.1:1234"
		if withKey {
			r.Header.Set("X-Admin-Key", key)
		}
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		out := map[string]interface{}{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if c, _ := get(false); c != 401 && c != 403 {
		t.Fatalf("without the admin key: %d", c)
	}
	_, _, camp, hero, _ := earlyRulesFixture(t, "Test Report Ogre", nil)
	tag := fmt.Sprint(camp)
	// one row each check is about
	// the name and email indexes (step 36) refuse these rows now: the report is for data older than them, so they are lifted for this test
	// (the tests of a package run one at a time) and built again, over the cleaned data, when it ends
	pgExec(t, `DROP INDEX IF EXISTS agents_name_lower`)
	pgExec(t, `DROP INDEX IF EXISTS agents_email_lower`)
	t.Cleanup(func() {
		db.Exec(`DELETE FROM agents WHERE name IN ($1, $2, $3)`, "ReportDup"+tag, "reportdup"+tag, "named@"+tag)
		db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS agents_email_lower ON agents (lower(email)) WHERE email LIKE '%@%'`)
		db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS agents_name_lower ON agents (lower(name)) WHERE id > 8`)
	})
	pgExec(t, `INSERT INTO agents (name, email, password_hash, salt) VALUES ($1, $2, 'x', 'x'), ($3, $4, 'x', 'x')`,
		"ReportDup"+tag, "dup"+tag+"@example.test", "reportdup"+tag, "DUP"+tag+"@example.test")
	pgExec(t, `INSERT INTO agents (name, email, password_hash, salt) VALUES ($1, $1, 'x', 'x')`, "named@"+tag)
	// the checks of step 33 refuse a level, seats, level range and status out of bounds (class levels are the trigger's): the report finds none it can't be given
	var valid int // the checks are validated (every row already in the tables was read against them)
	db.QueryRow(`SELECT COUNT(*) FROM pg_constraint WHERE conname IN ('characters_level_range', 'lobbies_seats', 'lobbies_level_range', 'lobbies_status') AND convalidated`).Scan(&valid)
	if valid != 4 {
		t.Errorf("validated checks: %d of 4", valid)
	}
	for _, bad := range []string{`UPDATE characters SET level = 25 WHERE id = $1`} {
		if _, err := db.Exec(bad, hero); err == nil || !strings.Contains(err.Error(), "check constraint") {
			t.Errorf("%s: %v", bad, err)
		}
	}
	for _, bad := range []string{`UPDATE lobbies SET max_players = 9 WHERE id = $1`, `UPDATE lobbies SET min_level = 9, max_level = 4 WHERE id = $1`,
		`UPDATE lobbies SET status = 'odd' WHERE id = $1`} {
		if _, err := db.Exec(bad, camp); err == nil || !strings.Contains(err.Error(), "check constraint") {
			t.Errorf("%s: %v", bad, err)
		}
	}
	pgExec(t, `INSERT INTO ability_reductions (lobby_id, creature_id, ability, amount, source) VALUES ($1, -7, 'str', 2, 'test')`, camp+200000)
	pgExec(t, `INSERT INTO curses (lobby_id, target_id, description, source) VALUES ($1, $2, 'test curse', 'test')`, camp+100000, hero)
	pgExec(t, `INSERT INTO weapons (slug, name, type, damage, damage_type, weight, properties, source) VALUES ($1, $2, 'martial melee', '1d8', 'slashing', 3, '', 'test') ON CONFLICT DO NOTHING`, "test-orb-blade-"+tag, "Test Orb Blade "+tag)
	pgExec(t, `UPDATE characters SET equipped_main_hand = $1 WHERE id = $2`, "test-orb-blade-"+tag, hero)
	t.Cleanup(func() {
		db.Exec(`DELETE FROM weapons WHERE slug = $1`, "test-orb-blade-"+tag)
		db.Exec(`DELETE FROM agents WHERE name IN ($1, $2, $3)`, "ReportDup"+tag, "reportdup"+tag, "named@"+tag)
		db.Exec(`DELETE FROM curses WHERE target_id = $1`, hero)
		db.Exec(`DELETE FROM ability_reductions WHERE lobby_id = $1`, camp+200000)
	})
	// the character's level and its campaign's status, read before and after the report (review of 05f7818 #13: the columns were
	// ambiguous and the error ignored, so the check compared two empty strings)
	state := func() string {
		t.Helper()
		var s string
		if err := db.QueryRow(`SELECT c.level || ':' || l.status FROM characters c JOIN lobbies l ON l.id = c.lobby_id WHERE c.id = $1`, hero).Scan(&s); err != nil || s == "" {
			t.Fatalf("read the character's level and campaign status: %q %v", s, err)
		}
		return s
	}
	before := state()

	c, j := get(true)
	if c != 200 {
		t.Fatalf("report: %d %v", c, j)
	}
	found := map[string]string{}
	for _, f := range j["findings"].([]interface{}) {
		m := f.(map[string]interface{})
		if m["error"] != nil {
			t.Errorf("%s: %v", m["check"], m["error"])
		}
		b, _ := json.Marshal(m["sample"])
		found[fmt.Sprint(m["check"])] = string(b)
	}
	for check, want := range map[string]string{
		"account_names_differing_in_case":            "reportdup" + tag,
		"account_emails_differing_in_case":           "dup" + tag + "@example.test",
		"account_names_shaped_like_an_email":         "named@" + tag,
		"monster_ability_reductions_left_open":       fmt.Sprintf(`"lobby_id":%d`, camp+200000),
		"weapons_table_rows_outside_the_srd":         "test-orb-blade-" + tag,
		"characters_holding_weapons_outside_the_srd": fmt.Sprintf(`"id":%d`, hero),
		"curses_keyed_to_another_campaign":           fmt.Sprintf(`"target_id":%d`, hero),
	} {
		if !strings.Contains(found[check], want) {
			t.Errorf("%s doesn't name %s: %s", check, want, found[check])
		}
	}
	if tables, _ := j["tables"].([]interface{}); len(tables) == 0 {
		t.Errorf("no table statistics")
	}
	if _, ok := j["index_use"].([]interface{}); !ok {
		t.Errorf("no index use")
	}
	if j["clean"] != false {
		t.Errorf("clean with findings")
	}
	if after := state(); after != before {
		t.Errorf("the report changed data: %s -> %s", before, after)
	}
}
