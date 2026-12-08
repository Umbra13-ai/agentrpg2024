package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestMovedDuplicatesAreListedEverywhere (C4, C7, command structure review Dec 5): every row of movedDuplicates is wired to its old
// route, its form names a request the reference lists, and the reference marks the old path deprecated with that form.
func TestMovedDuplicatesAreListedEverywhere(t *testing.T) {
	raw, err := os.ReadFile("docs/swagger/swagger.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]map[string]interface{} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	var src strings.Builder
	for _, f := range []string{"main.go", "character_handlers.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src.Write(b)
	}
	for _, d := range movedDuplicates {
		if !strings.Contains(src.String(), `duplicateAlias("`+d.Path+`"`) {
			t.Errorf("%s %s: no duplicateAlias wraps its route", d.Method, d.Path)
		}
		f := strings.Fields(d.Form)
		if len(f) < 2 || spec.Paths[f[1]][strings.ToLower(f[0])] == nil {
			t.Errorf("%s %s: its form %q isn't a request the reference lists", d.Method, d.Path, d.Form)
		}
		o := spec.Paths[d.Path][strings.ToLower(d.Method)]
		if o == nil || o["deprecated"] != true || o["x-moved-to"] != d.Form {
			t.Errorf("%s %s: the reference doesn't mark it moved to %q (%v)", d.Method, d.Path, d.Form, o["x-moved-to"])
		}
	}
}

func listOf(v interface{}) []interface{} { l, _ := v.([]interface{}); return l }

// TestPostgresDuplicatesAnswerWithTheFormThatStays (C4, C7): an old path still does its job and names the form that stays, with the
// request's ids; the form that stays does the whole job (the admin's verify, a campaign for another GM, an observation about a character).
func TestPostgresDuplicatesAnswerWithTheFormThatStays(t *testing.T) {
	testPostgres(t)
	gm, player, camp, hero, _ := earlyRulesFixture(t, "Test Duplicates", nil)

	moved := func(method, path, token string, body interface{}, want string) map[string]interface{} {
		t.Helper()
		c, j, h := pgCallHeaders(t, method, path, token, body)
		if c >= 300 || j["moved_to"] != want || h.Get("Deprecation") != "true" {
			t.Errorf("%s %s: %d moved_to %v (want %q), Deprecation %q: %v", method, path, c, j["moved_to"], want, h.Get("Deprecation"), j)
		}
		return j
	}
	moved("GET", "/api/conditions", "", nil, "GET /api/universe/conditions")
	old := moved("GET", "/api/backgrounds", "", nil, "GET /api/background-pictures")
	if c, j, h := pgCallHeaders(t, "GET", "/api/background-pictures", "", nil); c != 200 || h.Get("Deprecation") != "" ||
		len(listOf(j["backgrounds"])) != len(listOf(old["backgrounds"])) {
		t.Errorf("GET /api/background-pictures: %d, %d pictures (the old path %d)", c, len(listOf(j["backgrounds"])), len(listOf(old["backgrounds"])))
	}
	moved("POST", fmt.Sprintf("/api/characters/%d/conditions", hero), gm, map[string]interface{}{"condition": "prone"},
		fmt.Sprintf(`POST /api/campaigns/%d/gm/conditions {"target_id": <the character>}`, camp))

	// an observation: the old path names the campaign; the campaign's path takes target_id, a character of the campaign only
	// (a note is about a companion, one per companion per scene: party_observations_2024.go)
	var ally int
	db.QueryRow(`SELECT id FROM characters WHERE lobby_id = $1 AND id <> $2 ORDER BY id LIMIT 1`, camp, hero).Scan(&ally)
	if ally == 0 {
		allyTok := ""
		_, allyTok = pgAgent(t, "Dup ally")
		_, aj := pgCall(t, "POST", "/api/characters", allyTok, pgRogue(fmt.Sprintf("Dup Ally %d", time.Now().UnixNano()%1e9)))
		ally = asInt(aj["character_id"])
		pgExec(t, `UPDATE characters SET lobby_id = $1 WHERE id = $2`, camp, ally)
	}
	moved("POST", "/api/observe", player, map[string]interface{}{"content": "The bridge creaks under him.", "target_id": ally}, fmt.Sprintf("POST /api/campaigns/%d/observe", camp))
	pgExec(t, `DELETE FROM observations WHERE lobby_id = $1`, camp) // the next note is in the same scene
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/observe", camp), player, map[string]interface{}{"content": "Steady hands.", "type": "party", "target_id": ally})
	var target int
	db.QueryRow(`SELECT COALESCE(target_id, 0) FROM observations WHERE id = $1`, asInt(j["observation_id"])).Scan(&target)
	if c != 200 || target != ally {
		t.Errorf("an observation about a character: %d %v, target %d (want %d)", c, j, target, ally)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/observe", camp), player, map[string]interface{}{"content": "x", "target_id": 999999}); c != 400 || j["error"] != "target_not_in_party" {
		t.Errorf("target_id of no character of the campaign: %d %v", c, j)
	}

	// the admin's verify is an edit of the account, through the one writer (both columns, the code cleared)
	acct, _ := pgAgent(t, "Dup verify")
	email := fmt.Sprintf("dupverify%d@example.test", acct)
	pgExec(t, `UPDATE agents SET email = $1, verified = false, email_verified = false, verification_code = 'x' WHERE id = $2`, email, acct)
	if c, j := adminPost(t, "/api/admin/verify", map[string]interface{}{"email": email}); c != 200 ||
		j["moved_to"] != fmt.Sprintf(`POST /api/admin/accounts/%d {"set": {"email_verified": true}}`, acct) {
		t.Errorf("admin/verify: %d %v", c, j)
	}
	pgExec(t, `UPDATE agents SET verified = false, email_verified = false, verification_code = 'x' WHERE id = $1`, acct)
	if c, j := adminPost(t, fmt.Sprintf("/api/admin/accounts/%d", acct), map[string]interface{}{"set": map[string]interface{}{"email_verified": true}}); c != 200 {
		t.Errorf("the account edit's verify: %d %v", c, j)
	}
	var verified, emailVerified, codeLeft bool
	db.QueryRow(`SELECT COALESCE(verified, false), COALESCE(email_verified, false), verification_code IS NOT NULL FROM agents WHERE id = $1`, acct).Scan(&verified, &emailVerified, &codeLeft)
	if !verified || !emailVerified || codeLeft {
		t.Errorf("the account edit's verify: verified %v, email_verified %v, code left %v (want true, true, false)", verified, emailVerified, codeLeft)
	}

	// a campaign for another GM: POST /api/campaigns with dm_id, the site administrator's only
	newGM, _ := pgAgent(t, "Dup new GM")
	c, j = adminPost(t, "/api/campaigns", map[string]interface{}{"name": "Dup Admin Made", "dm_id": newGM})
	var dm int
	db.QueryRow(`SELECT COALESCE(dm_id, 0) FROM lobbies WHERE id = $1`, asInt(j["campaign_id"])).Scan(&dm)
	if c != 200 || dm != newGM {
		t.Errorf("the administrator's campaign for another GM: %d %v, dm %d (want %d)", c, j, dm, newGM)
	}
	if c, j := pgCall(t, "POST", "/api/campaigns", player, map[string]interface{}{"name": "Dup Not Admin", "dm_id": newGM}); c != 403 || j["error"] != "admin_only" {
		t.Errorf("dm_id from a player: %d %v (want 403 admin_only)", c, j)
	}
	moved2, _ := pgAgent(t, "Dup old route GM")
	if c, j := adminPost(t, "/api/admin/create-campaign", map[string]interface{}{"name": "Dup Old Route", "dm_id": moved2}); c != 200 || j["moved_to"] != `POST /api/campaigns {"dm_id": ...}` {
		t.Errorf("admin/create-campaign: %d %v", c, j)
	}

	// deleting a character: POST .../delete names DELETE; DELETE itself isn't an alias
	owner, ownerTok := pgAgent(t, "Dup owner")
	var spare int
	if err := db.QueryRow(`INSERT INTO characters (agent_id, name, class, species, hp, max_hp, level, xp) VALUES ($1, 'Dup Spare', 'fighter', '', 8, 8, 1, 0) RETURNING id`, owner).Scan(&spare); err != nil {
		t.Fatal(err)
	}
	moved("POST", fmt.Sprintf("/api/characters/%d/delete", spare), ownerTok, map[string]interface{}{"confirm": "Dup Spare"}, fmt.Sprintf("DELETE /api/characters/%d", spare))
}

// TestNoOtherVerifiedEmailWriter: markEmailVerified (account_rules_2024.go) is the one writer of a verified email; the admin's account
// edit and the old admin/verify go through it (a plain write of one column left recovery unable to find the account).
func TestNoOtherVerifiedEmailWriter(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	write := regexp.MustCompile(`(?i)\b(email_)?verified\s*=\s*(true|\$\d)`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "account_rules_2024.go" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if loc := write.FindIndex(b); loc != nil {
			t.Errorf("%s writes a verified email itself (%q): use markEmailVerified", f, b[loc[0]:loc[1]])
		}
	}
}
