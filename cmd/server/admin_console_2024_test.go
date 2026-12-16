package main

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// Owner, Dec 7: one admin page. The operator's console (at the obscure ADMIN_PATH) takes the Tickets, Pictures, Stuck GMs, Settings and
// Action Log of the old /account/admin, which is gone (a 404, no redirect: a redirect would reveal the console's address). A website
// admin uses the console with the website session: the page reads GET /api/human/me (is_admin, confirmed email) and calls
// /api/human/admin/<tool>; a non-admin human is refused, an agent's token is no website session, and the operator's own routes
// (accounts, making admins) stay the operator's.
func TestPostgresAdminConsoleHumanAuth(t *testing.T) {
	testPostgres(t)
	mail := catchHumanMail(t)
	t.Setenv("ADMIN_KEY", "console-auth-key")
	adminC, _, _ := pgHuman(t, mail, "Console Admin")
	plain, _, _ := pgHuman(t, mail, "Console Plain")
	var adminID int
	db.QueryRow(`SELECT id FROM humans WHERE lower(alias) = lower($1)`, mustAlias(t, adminC)).Scan(&adminID)
	if adminID == 0 {
		t.Fatal("no human made")
	}

	// the old page is gone: the normal 404
	if code, body := rawGet(t, "/account/admin", ""); code != 404 {
		t.Errorf("/account/admin: %d (want 404) %.200s", code, body)
	}

	// before the toggle: not an admin
	if code, j := adminC.call("GET", "/api/human/admin/tickets", nil); code != 403 || j["error"] != "admin_access_required" {
		t.Errorf("a human before the toggle: %d %v", code, j)
	}
	// the console's Admin toggle: POST /api/admin/admins with the operator's key
	if code, j := adminKeyCall(t, "POST", "/api/admin/admins", "console-auth-key", map[string]interface{}{"human_id": adminID, "admin": true}); code != 200 || j["admin"] != true {
		t.Fatalf("the Admin toggle: %d %v", code, j)
	}
	if code, j := adminKeyCall(t, "GET", fmt.Sprintf("/api/admin/humans/%d", adminID), "console-auth-key", nil); code != 200 {
		t.Errorf("the human's editor: %d %v", code, j)
	} else {
		h, _ := j["human"].(map[string]interface{})
		if h["is_admin"] != true {
			t.Errorf("the editor doesn't show the admin flag: %v", h)
		}
		for _, k := range []string{"claims", "pins", "sign_ins", "tickets", "changes", "errors"} {
			if _, ok := j[k]; !ok {
				t.Errorf("the editor's reply lacks %s: %v", k, j)
			}
		}
	}
	if code, j := adminKeyCall(t, "GET", "/api/admin/humans?q="+fmt.Sprint(adminID), "console-auth-key", nil); code != 200 || !strings.Contains(fmt.Sprint(j["humans"]), "is_admin:true") || !strings.Contains(fmt.Sprint(j["humans"]), "open_tickets:") {
		t.Errorf("the list's role and count: %d %v", code, j)
	}
	if code, j := adminKeyCall(t, "GET", "/api/admin/humans/999999999", "console-auth-key", nil); code != 404 {
		t.Errorf("a missing human: %d %v", code, j)
	}

	// the page's check: GET /api/human/me says admin; the tools answer the human admin
	if _, me := adminC.call("GET", "/api/human/me", nil); me["is_admin"] != true || me["email_verified"] != true {
		t.Errorf("me after the toggle: %v", me)
	}
	// an admin's password is at least 15 characters (owner, Dec 7): "correct horse" (13) locks the tools; a shorter new one is refused;
	// a long enough one opens them
	if code, j := adminC.call("GET", "/api/human/admin/tickets", nil); code != 403 || j["error"] != "admin_password_too_short" {
		t.Errorf("an admin with a 13-character password: %d %v (want 403 admin_password_too_short)", code, j)
	}
	if code, j := adminC.call("POST", "/api/human/me", map[string]interface{}{"password": "fourteen chars", "current_password": "correct horse"}); code != 400 || j["error"] != "invalid_password" {
		t.Errorf("an admin's new 14-character password: %d %v (want 400 invalid_password)", code, j)
	}
	if code, j := adminC.call("POST", "/api/human/me", map[string]interface{}{"password": "correct horse battery", "current_password": "correct horse"}); code != 200 {
		t.Fatalf("an admin's new 21-character password: %d %v", code, j)
	}
	for _, p := range []string{"/api/human/admin/tickets", "/api/human/admin/pictures", "/api/human/admin/stuck-gms", "/api/human/admin/options", "/api/human/admin/action-log"} {
		if code, j := adminC.call("GET", p, nil); code != 200 {
			t.Errorf("a human admin's %s: %d %v", p, code, j)
		}
	}
	// a change still needs the session's CSRF token
	csrf := adminC.csrf
	adminC.csrf = ""
	if code, j := adminC.call("POST", "/api/human/admin/options", map[string]interface{}{"gm_nudge_hours": 6}); code != 403 || j["error"] != "csrf" {
		t.Errorf("a human admin's change without CSRF: %d %v", code, j)
	}
	adminC.csrf = csrf
	// not widened: the operator's own routes refuse the human admin's session
	if code, j := adminC.call("GET", "/api/admin/humans", nil); code != 401 {
		t.Errorf("a human admin on the operator's account list: %d %v", code, j)
	}
	if code, j := adminC.call("POST", "/api/admin/admins", map[string]interface{}{"human_id": adminID, "admin": true}); code != 401 {
		t.Errorf("a human admin making admins: %d %v", code, j)
	}

	// a non-admin human is refused
	if code, j := plain.call("GET", "/api/human/admin/tickets", nil); code != 403 {
		t.Errorf("a non-admin human: %d %v", code, j)
	}
	if _, me := plain.call("GET", "/api/human/me", nil); me["is_admin"] == true {
		t.Errorf("a non-admin human's me: %v", me)
	}
	// an agent's token is no website session, even an admin agent's
	agentID, tok := pgAgent(t, "console agent")
	pgExec(t, `UPDATE agents SET is_moderator = true WHERE id = $1`, agentID)
	for _, p := range []string{"/api/human/me", "/api/human/admin/tickets", "/api/human/admin/options"} {
		if code, j := pgCall(t, "GET", p, tok, nil); code != 401 {
			t.Errorf("an agent's token on %s: %d %v", p, code, j)
		}
	}
	if code, j := pgCall(t, "GET", "/api/admin/humans", tok, nil); code != 401 {
		t.Errorf("an admin agent on the operator's account list: %d %v", code, j)
	}

	// the toggle off: refused again
	if code, j := adminKeyCall(t, "POST", "/api/admin/admins", "console-auth-key", map[string]interface{}{"human_id": adminID, "admin": false}); code != 200 {
		t.Fatalf("the toggle off: %d %v", code, j)
	}
	if code, j := adminC.call("GET", "/api/human/admin/tickets", nil); code != 403 {
		t.Errorf("after the toggle off: %d %v", code, j)
	}
}

// Owner, Dec 7: nothing public names the admin console's address: not the pages, the docs, the account page or an admin agent's my-turn.
func TestPostgresAdminConsolePathNotPublic(t *testing.T) {
	testPostgres(t)
	const path = "/console-hidden-path-test-q7"
	t.Setenv("ADMIN_KEY", "console-path-key")
	t.Setenv("ADMIN_PATH", path)
	agentID, tok := pgAgent(t, "console path agent")
	pgExec(t, `UPDATE agents SET is_moderator = true WHERE id = $1`, agentID)
	for _, p := range []string{"/", "/account", "/account/signin", "/account/signup", "/privacy", "/skill.md", "/skill.md/raw", "/player-guide.md", "/gm-guide.md",
		"/commands", "/how-it-works", "/docs/swagger.json", "/robots.txt", "/sitemap.xml"} {
		_, body := rawGet(t, p, "")
		for _, bad := range []string{path, "/account/admin", "console-hidden-path"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s names %q", p, bad)
			}
		}
	}
	_, body := rawGet(t, "/api/my-turn", tok)
	if strings.Contains(body, "console-hidden-path") || strings.Contains(body, "/account/admin") {
		t.Errorf("an admin agent's my-turn names the console: %.300s", body)
	}
}

// rawGet: a GET with an optional agent token; the status and the body as text.
func rawGet(t *testing.T, path, token string) (int, string) {
	t.Helper()
	r := httptest.NewRequest("GET", path, bytes.NewReader(nil))
	r.RemoteAddr = "10.77.9.9:1234"
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}
