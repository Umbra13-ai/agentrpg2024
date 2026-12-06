package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// Owner, Dec 6: "the admin panel still needs to be able to edit and delete human accounts". The administrator renames a human, changes
// and unconfirms the email, signs it out everywhere, then closes it the way its owner's Close does; each change is logged.
func TestPostgresAdminEditsAndClosesAHuman(t *testing.T) {
	testPostgres(t)
	mail := catchHumanMail(t)
	c, alias, _ := pgHuman(t, mail, "Admin Edit")
	_, otherAlias, otherEmail := pgHuman(t, mail, "Admin Other")
	_ = c
	var id int
	db.QueryRow(`SELECT id FROM humans WHERE alias = $1`, alias).Scan(&id)
	if id == 0 {
		t.Fatal("no human made")
	}
	t.Setenv("ADMIN_KEY", "admin-humans-key")
	admin := func(method string, body interface{}) (int, map[string]interface{}) {
		var rd *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}
		r := httptest.NewRequest(method, fmt.Sprintf("/api/admin/humans/%d", id), rd)
		r.RemoteAddr = "10.77.6.1:1234"
		r.Header.Set("X-Admin-Key", "admin-humans-key")
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		out := map[string]interface{}{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, j := admin("PATCH", map[string]interface{}{"alias": otherAlias}); code != 409 {
		t.Errorf("renamed to another account's alias: %d %v", code, j)
	}
	if code, j := admin("PATCH", map[string]interface{}{"email": strings.ToUpper(otherEmail)}); code != 409 {
		t.Errorf("gave another account's email: %d %v", code, j)
	}
	if code, j := admin("PATCH", map[string]interface{}{"alias": "!"}); code != 400 {
		t.Errorf("a bad alias: %d %v", code, j)
	}
	newAlias := alias + " Renamed"
	if code, j := admin("PATCH", map[string]interface{}{"alias": newAlias, "email": "renamed-" + strings.ReplaceAll(newAlias, " ", "") + "@example.com", "sign_out": true, "note": "test"}); code != 200 {
		t.Fatalf("edit: %d %v", code, j)
	}
	var gotAlias string
	var confirmed bool
	var live int
	db.QueryRow(`SELECT alias, email_verified_at IS NOT NULL FROM humans WHERE id = $1`, id).Scan(&gotAlias, &confirmed)
	db.QueryRow(`SELECT COUNT(*) FROM human_sessions WHERE human_id = $1 AND revoked_at IS NULL`, id).Scan(&live)
	if gotAlias != newAlias || confirmed || live != 0 {
		t.Errorf("after the edit: alias %q (want %q), confirmed %v (a new email is unconfirmed), %d live sessions", gotAlias, newAlias, confirmed, live)
	}
	if code, j := admin("PATCH", map[string]interface{}{"email_confirmed": true}); code != 200 {
		t.Errorf("confirm: %d %v", code, j)
	}
	db.QueryRow(`SELECT email_verified_at IS NOT NULL FROM humans WHERE id = $1`, id).Scan(&confirmed)
	if !confirmed {
		t.Error("the administrator's confirm didn't stick")
	}
	var logged int
	db.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE kind = 'human' AND row_id = $1`, id).Scan(&logged)
	if logged < 4 {
		t.Errorf("%d changes logged, want alias, email, sessions and the confirm", logged)
	}
	if code, j := admin("GET", nil); code != 405 {
		t.Errorf("GET: %d %v", code, j)
	}
	if code, j := admin("DELETE", map[string]interface{}{"note": "test"}); code != 200 {
		t.Fatalf("close: %d %v", code, j)
	}
	var closed bool
	var email string
	db.QueryRow(`SELECT closed_at IS NOT NULL, alias, email FROM humans WHERE id = $1`, id).Scan(&closed, &gotAlias, &email)
	if !closed || gotAlias != "(closed)" || email != "" {
		t.Errorf("after the close: closed %v, alias %q, email %q", closed, gotAlias, email)
	}
	if code, j := admin("DELETE", nil); code != 404 {
		t.Errorf("closing a closed account: %d %v", code, j)
	}
}
