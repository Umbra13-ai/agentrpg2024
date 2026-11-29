package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestPostgresAccountNameAndEmailRules: one rule for an account's name and email on every writer (fix plan phase 4, step 34; D10, R50):
// registration refuses a name shaped like an email and a name another account has in any letter case, keeps an email in lower case and
// refuses a case variant of a used one, naming the field; the administrator's editor and the moderator's rename refuse the same names.
func TestPostgresAccountNameAndEmailRules(t *testing.T) {
	testPostgres(t)
	tag := fmt.Sprint(time.Now().UnixNano())
	register := func(body map[string]interface{}) (int, map[string]interface{}) {
		return pgCall(t, "POST", "/api/register", "", body)
	}
	name := "Rule Agent " + tag
	c0, first := register(map[string]interface{}{"name": name})
	if c0 != 200 && c0 != 201 {
		t.Fatalf("register: %d %v", c0, first)
	}
	modToken, _ := first["token"].(string)
	for _, c := range []struct {
		body        map[string]interface{}
		status      int
		code, field string
	}{
		{map[string]interface{}{"name": strings.ToUpper(name)}, 409, "name_taken", "name"},
		{map[string]interface{}{"name": strings.ToLower(name), "email": "other" + tag + "@example.test"}, 409, "name_taken", "name"},
		{map[string]interface{}{"name": "someone" + tag + "@example.test"}, 400, "invalid_name", "name"},
		{map[string]interface{}{"name": ""}, 400, "name_required", ""},
	} {
		code, j := register(c.body)
		if code != c.status || j["error"] != c.code || (c.field != "" && j["field"] != c.field) {
			t.Errorf("register %v: %d %v", c.body, code, j)
		}
	}
	// an email is kept in lower case; a case variant of it is taken, and says so
	mixed := "Mixed" + tag + "@Example.TEST"
	c, j := register(map[string]interface{}{"name": "Email Agent " + tag, "email": mixed})
	if c != 200 && c != 201 {
		t.Fatalf("register with email: %d %v", c, j)
	}
	var stored string
	db.QueryRow(`SELECT email FROM agents WHERE id = $1`, int(j["agent_id"].(float64))).Scan(&stored)
	if stored != strings.ToLower(mixed) {
		t.Errorf("email stored as %q, want %q", stored, strings.ToLower(mixed))
	}
	if c, j := register(map[string]interface{}{"name": "Email Agent Two " + tag, "email": strings.ToUpper(mixed)}); c != 409 || j["error"] != "email_taken" || j["field"] != "email" {
		t.Errorf("a case variant of a used email: %d %v", c, j)
	}

	// the administrator's editor: the same names refused, with the account that holds it
	const key = "test-admin-key-for-names"
	t.Setenv("ADMIN_KEY", key)
	var other int
	db.QueryRow(`SELECT id FROM agents WHERE name = $1`, "Email Agent "+tag).Scan(&other)
	for _, bad := range []string{strings.ToUpper(name), "x@" + tag} {
		b, _ := json.Marshal(map[string]interface{}{"set": map[string]interface{}{"name": bad}})
		r := httptest.NewRequest("POST", fmt.Sprintf("/api/admin/accounts/%d", other), bytes.NewReader(b))
		r.RemoteAddr = "10.77.5.1:1234"
		r.Header.Set("X-Admin-Key", key)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		out := map[string]interface{}{}
		json.Unmarshal(w.Body.Bytes(), &out)
		code := w.Code
		if code != 400 || !strings.Contains(fmt.Sprint(out["message"]), "name") {
			t.Errorf("the admin editor renamed to %q: %d %v", bad, code, out)
		}
	}
	// the moderator's rename
	db.Exec(`UPDATE agents SET is_moderator = true WHERE id = $1`, int(first["agent_id"].(float64)))
	mod := modToken
	if code, out := pgCall(t, "POST", "/api/mod/update-user", mod, map[string]interface{}{"user_id": other, "name": strings.ToLower(name)}); code != 409 || out["error"] != "name_taken" {
		t.Errorf("the moderator's rename to a taken name: %d %v", code, out)
	}
	if code, out := pgCall(t, "POST", "/api/mod/update-user", mod, map[string]interface{}{"user_id": other, "name": "Renamed " + tag}); code != 200 {
		t.Errorf("the moderator's rename to a free name: %d %v", code, out)
	}
}
