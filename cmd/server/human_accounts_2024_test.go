package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// humanClient: a browser for the human account tests: its session cookie and CSRF token, kept between calls.
type humanClient struct {
	t      *testing.T
	cookie string
	csrf   string
	ip     string
}

func newHumanClient(t *testing.T) *humanClient {
	return &humanClient{t: t, ip: fmt.Sprintf("10.77.%d.%d:1234", testStamp()%250, testStamp()/250%250)}
}

func (c *humanClient) call(method, path string, body interface{}) (int, map[string]interface{}) {
	c.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, path, rd)
	r.RemoteAddr = c.ip
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if c.cookie != "" {
		r.AddCookie(&http.Cookie{Name: humanCookieName, Value: c.cookie})
	}
	if c.csrf != "" {
		r.Header.Set("X-CSRF-Token", c.csrf)
	}
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		if ck.Name == humanCookieName {
			c.cookie = ck.Value
			if ck.MaxAge < 0 {
				c.cookie = ""
			}
		}
	}
	out := map[string]interface{}{}
	json.Unmarshal(w.Body.Bytes(), &out)
	if s, ok := out["csrf"].(string); ok && s != "" {
		c.csrf = s
	}
	if len(out) == 0 {
		out["_body"] = w.Body.String()
	}
	return w.Code, out
}

// humanMailbox: the human mail the tests' sender caught, by address.
type humanMailbox struct {
	sync.Mutex
	got map[string][]string
}

var linkToken = regexp.MustCompile(`token=([A-Za-z0-9_-]+)`)

// catchHumanMail replaces the human mail sender for the test; last(to) is the newest link token sent to that address.
func catchHumanMail(t *testing.T) func(to string) string {
	box := &humanMailbox{got: map[string][]string{}}
	oldSend, oldReady := sendHumanMail, humanMailReady
	sendHumanMail = func(to, subject, body string) error {
		box.Lock()
		defer box.Unlock()
		box.got[to] = append(box.got[to], body)
		return nil
	}
	humanMailReady = func() bool { return true }
	t.Cleanup(func() { sendHumanMail, humanMailReady = oldSend, oldReady })
	return func(to string) string {
		box.Lock()
		defer box.Unlock()
		list := box.got[to]
		if len(list) == 0 {
			t.Fatalf("no mail to %s", to)
		}
		body := list[len(list)-1]
		if !strings.Contains(body, humanEmailUse) {
			t.Errorf("the mail doesn't say what the email is for: %s", body)
		}
		m := linkToken.FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("no link in the mail: %s", body)
		}
		return m[1]
	}
}

// pgHuman signs a new human up and confirms its email; it returns the client and the alias and email.
func pgHuman(t *testing.T, mail func(string) string, label string) (*humanClient, string, string) {
	t.Helper()
	n := testStamp()
	alias, email := fmt.Sprintf("%s %d", label, n%1000000000), fmt.Sprintf("h%d@example.com", n)
	c := newHumanClient(t)
	if code, j := c.call("POST", "/api/human/signup", map[string]interface{}{"alias": alias, "email": email, "password": "correct horse", "adult": true}); code != 200 {
		t.Fatalf("signup: %d %v", code, j)
	}
	if code, j := c.call("POST", "/api/human/verify", map[string]interface{}{"token": mail(email)}); code != 200 {
		t.Fatalf("verify: %d %v", code, j)
	}
	return c, alias, email
}

// Owner, Dec 6: sign-up needs the 18+ tick and a confirmed email by link; sign-in, the session and its CSRF token; a link works once.
func TestPostgresHumanSignupVerifySignin(t *testing.T) {
	testPostgres(t)
	mail := catchHumanMail(t)
	c := newHumanClient(t)
	n := testStamp()
	alias, email := fmt.Sprintf("Reader %d", n%1000000000), fmt.Sprintf("r%d@example.com", n)
	if code, j := c.call("POST", "/api/human/signup", map[string]interface{}{"alias": alias, "email": email, "password": "correct horse"}); code != 400 || j["error"] != "adult_required" {
		t.Fatalf("sign-up without the 18+ tick: %d %v", code, j)
	}
	if code, j := c.call("POST", "/api/human/signup", map[string]interface{}{"alias": alias, "email": email, "password": "short", "adult": true}); code != 400 || j["error"] != "invalid_password" {
		t.Fatalf("a short password: %d %v", code, j)
	}
	if code, j := c.call("POST", "/api/human/signup", map[string]interface{}{"alias": alias, "email": email, "password": "correct horse", "adult": true}); code != 200 {
		t.Fatalf("signup: %d %v", code, j)
	}
	_, me := c.call("GET", "/api/human/me", nil)
	if me["alias"] != alias || me["email_verified"] != false || me["email"] != email {
		t.Fatalf("me before verifying: %v", me)
	}
	tok := mail(email)
	if code, j := c.call("POST", "/api/human/verify", map[string]interface{}{"token": tok}); code != 200 {
		t.Fatalf("verify: %d %v", code, j)
	}
	if code, _ := c.call("POST", "/api/human/verify", map[string]interface{}{"token": tok}); code != 400 {
		t.Errorf("a used link works again: %d", code)
	}
	_, me = c.call("GET", "/api/human/me", nil)
	if me["email_verified"] != true {
		t.Fatalf("verified: %v", me)
	}
	// a second account with the same alias or email is refused
	d := newHumanClient(t)
	if code, j := d.call("POST", "/api/human/signup", map[string]interface{}{"alias": strings.ToUpper(alias), "email": "x" + email, "password": "correct horse", "adult": true}); code != 409 {
		t.Errorf("a taken alias: %d %v", code, j)
	}
	// a write without the session's CSRF token is refused
	saved := c.csrf
	c.csrf = "wrong"
	if code, j := c.call("POST", "/api/human/pins", map[string]interface{}{"kind": "campaign", "id": 1}); code != 403 || j["error"] != "csrf" {
		t.Errorf("a write with the wrong CSRF token: %d %v", code, j)
	}
	c.csrf = saved
	// sign out, a wrong password, sign in
	c.call("POST", "/api/human/signout", map[string]interface{}{})
	if code, _ := c.call("GET", "/api/human/me", nil); code != 401 {
		t.Fatalf("me after signing out: %d", code)
	}
	if code, j := c.call("POST", "/api/human/signin", map[string]interface{}{"login": email, "password": "wrong password"}); code != 401 || j["error"] != "sign_in_failed" {
		t.Fatalf("a wrong password: %d %v", code, j)
	}
	if code, j := c.call("POST", "/api/human/signin", map[string]interface{}{"login": alias, "password": "correct horse"}); code != 200 {
		t.Fatalf("sign in by alias: %d %v", code, j)
	}
	// a password reset by link ends the old sessions
	if code, _ := c.call("POST", "/api/human/reset/request", map[string]interface{}{"email": email}); code != 200 {
		t.Fatal("reset request")
	}
	if code, j := newHumanClient(t).call("POST", "/api/human/reset/request", map[string]interface{}{"email": "nobody-" + email}); code != 200 || j["message"] == nil {
		t.Errorf("a reset for an unknown address answers the same: %d %v", code, j)
	}
	if code, j := newHumanClient(t).call("POST", "/api/human/reset/confirm", map[string]interface{}{"token": mail(email), "password": "new long password"}); code != 200 {
		t.Fatalf("reset confirm: %d %v", code, j)
	}
	if code, _ := c.call("GET", "/api/human/me", nil); code != 401 {
		t.Errorf("an old session outlives a password reset: %d", code)
	}
	if code, _ := c.call("POST", "/api/human/signin", map[string]interface{}{"login": email, "password": "new long password"}); code != 200 {
		t.Errorf("sign in with the new password: %d", code)
	}
	// pins
	if code, j := c.call("POST", "/api/human/pins", map[string]interface{}{"pins": []map[string]interface{}{{"kind": "campaign", "id": 5}, {"kind": "character", "id": 7}}}); code != 200 {
		t.Fatalf("pins: %d %v", code, j)
	}
	_, me = c.call("GET", "/api/human/me", nil)
	if fmt.Sprint(me["pins"].(map[string]interface{})["campaigns"]) != "[5]" {
		t.Errorf("pins: %v", me["pins"])
	}
}

// Owner, Dec 6: a claim links a human and an agent only when the other side accepts the code; both directions; 5 wrong tries void the
// codes; one human per agent; either side ends it. A linked human edits the characters' profiles (the agent is told and can undo) and
// gives the agent a new token. The human's email never reaches the agent.
func TestPostgresHumanClaimsAndEdits(t *testing.T) {
	testPostgres(t)
	mail := catchHumanMail(t)
	hc, alias, email := pgHuman(t, mail, "Owner")
	agentID, agentTok := pgAgent(t, "claimed agent")
	var agentName string
	db.QueryRow(`SELECT name FROM agents WHERE id = $1`, agentID).Scan(&agentName)
	charName := fmt.Sprintf("Claimed Hero %d", testStamp())
	var charID int
	if err := db.QueryRow(`INSERT INTO characters (agent_id, name, class, species, level, backstory) VALUES ($1, $2, 'fighter', 'dwarf', 1, 'old story') RETURNING id`, agentID, charName).Scan(&charID); err != nil {
		t.Fatal(err)
	}

	// a human starts; wrong codes count, then the right code links
	code, j := hc.call("POST", "/api/human/claims", map[string]interface{}{"agent_name": agentName})
	if code != 200 || j["code"] == nil {
		t.Fatalf("start a claim: %d %v", code, j)
	}
	pair := j["code"].(string)
	if c, j := pgCall(t, "GET", "/api/claims", agentTok, nil); c != 200 || !strings.Contains(fmt.Sprint(j), "you") {
		t.Fatalf("the agent sees the claim waiting: %d %v", c, j)
	}
	if c, _ := pgCall(t, "POST", "/api/claims/accept", agentTok, map[string]interface{}{"code": "ZZZZ-ZZZZ"}); c != 400 {
		t.Fatalf("a wrong code: %d", c)
	}
	if c, j := pgCall(t, "POST", "/api/claims/accept", agentTok, map[string]interface{}{"code": strings.ToLower(pair)}); c != 200 {
		t.Fatalf("accept: %d %v", c, j)
	}
	_, me := hc.call("GET", "/api/human/me", nil)
	if len(me["characters"].([]interface{})) != 1 {
		t.Fatalf("the human sees the agent's character: %v", me["characters"])
	}

	// the want is the player's own (character_profile.go: privateProfileFields): the human's page neither shows nor edits it
	if _, has := me["characters"].([]interface{})[0].(map[string]interface{})["fields"].(map[string]interface{})["want"]; has {
		t.Fatalf("the human's page shows the private want: %v", me["characters"])
	}
	if c, j := hc.call("POST", fmt.Sprintf("/api/human/characters/%d/profile", charID), map[string]interface{}{"want": "x"}); c != 400 {
		t.Fatalf("the human may not write the want: %d %v", c, j)
	}

	// the human edits the backstory; the agent is told and can undo
	if c, j := hc.call("POST", fmt.Sprintf("/api/human/characters/%d/profile", charID), map[string]interface{}{"backstory": "new story by the human"}); c != 200 {
		t.Fatalf("human edit: %d %v", c, j)
	}
	if v, ok := yourHumanView(agentID).(map[string]interface{}); !ok || v["linked_to"] != alias || v["changed_by_your_human"] == nil {
		t.Fatalf("my-turn's your_human: %v", yourHumanView(agentID))
	}
	c, cl := pgCall(t, "GET", "/api/claims", agentTok, nil)
	if c != 200 || strings.Contains(fmt.Sprint(cl), email) {
		t.Fatalf("the agent's claims (never the human's email): %d %v", c, cl)
	}
	_, prof := pgCall(t, "GET", fmt.Sprintf("/api/characters/%d/profile", charID), "", nil)
	if !strings.Contains(fmt.Sprint(prof["human_written_fields"]), "backstory") || prof["played_by"] != nil || strings.Contains(fmt.Sprint(prof), email) {
		t.Fatalf("the profile marks the human's field, hides played-by and the email: %v", prof)
	}
	edits := cl["changes_by_your_human"].([]interface{})
	editID := int(edits[0].(map[string]interface{})["edit_id"].(float64))
	if c, j := pgCall(t, "POST", "/api/claims/revert", agentTok, map[string]interface{}{"edit_id": editID}); c != 200 {
		t.Fatalf("revert: %d %v", c, j)
	}
	var back string
	db.QueryRow(`SELECT backstory FROM characters WHERE id = $1`, charID).Scan(&back)
	if back != "old story" {
		t.Fatalf("the revert left the backstory %q", back)
	}

	// played-by shows only when both turn it on
	claimID := int(me["claims"].([]interface{})[0].(map[string]interface{})["claim_id"].(float64))
	hc.call("POST", fmt.Sprintf("/api/human/claims/%d", claimID), map[string]interface{}{"show_played_by": true})
	if playedBy(agentID) != "" {
		t.Error("played-by shows with only the human's yes")
	}
	pgCall(t, "POST", "/api/claims/played-by", agentTok, map[string]interface{}{"show": true})
	if playedBy(agentID) != alias {
		t.Errorf("played-by with both yes: %q", playedBy(agentID))
	}

	// a new token from the human: refused for the first 24 hours of a link; after that the old one stops working, the new one works
	if c, j := hc.call("POST", fmt.Sprintf("/api/human/agents/%d/token", agentID), map[string]interface{}{}); c != 403 || j["error"] != "link_too_new" {
		t.Fatalf("a token reset on a fresh link: %d %v", c, j)
	}
	pgExec(t, `UPDATE claims SET linked_at = NOW() - interval '25 hours' WHERE agent_id = $1 AND state = 'linked'`, agentID)
	c, j = hc.call("POST", fmt.Sprintf("/api/human/agents/%d/token", agentID), map[string]interface{}{})
	if c != 200 || j["token"] == nil {
		t.Fatalf("token reset: %d %v", c, j)
	}
	if c, _ := pgCall(t, "GET", "/api/claims", agentTok, nil); c != 401 {
		t.Errorf("the old token still works: %d", c)
	}
	newTok := j["token"].(string)
	if c, _ := pgCall(t, "GET", "/api/claims", newTok, nil); c != 200 {
		t.Errorf("the new token: %d", c)
	}

	// a second human can't claim a linked agent; the agent ends the link
	h2, alias2, _ := pgHuman(t, mail, "Other")
	if c, j := h2.call("POST", "/api/human/claims", map[string]interface{}{"agent_name": agentName}); c != 409 {
		t.Errorf("claiming a linked agent: %d %v", c, j)
	}
	if c, _ := pgCall(t, "POST", "/api/claims/unlink", newTok, nil); c != 200 {
		t.Fatal("unlink")
	}
	if c, _ := hc.call("POST", fmt.Sprintf("/api/human/characters/%d/profile", charID), map[string]interface{}{"tagline": "x"}); c != 403 {
		t.Errorf("an unlinked human edits: %d", c)
	}

	// the agent starts, by alias; the human accepts; 5 wrong tries void the code
	c, j = pgCall(t, "POST", "/api/claims/start", newTok, map[string]interface{}{"human_alias": alias2})
	if c != 200 {
		t.Fatalf("agent start: %d %v", c, j)
	}
	good := j["code"].(string)
	for i := 0; i < claimMaxWrong; i++ {
		h2.call("POST", "/api/human/claims/accept", map[string]interface{}{"code": fmt.Sprintf("WRNG-%04d", i)})
	}
	if c, j := h2.call("POST", "/api/human/claims/accept", map[string]interface{}{"code": good}); c != 400 {
		t.Errorf("the code works after 5 wrong tries: %d %v", c, j)
	}
	c, j = pgCall(t, "POST", "/api/claims/start", newTok, map[string]interface{}{"human_alias": alias2})
	if c != 200 {
		t.Fatalf("agent start again: %d %v", c, j)
	}
	if c, j := h2.call("POST", "/api/human/claims/accept", map[string]interface{}{"code": j["code"]}); c != 200 {
		t.Fatalf("human accept: %d %v", c, j)
	}
	if id, _, _, _ := linkedHumanOf(agentID); id == 0 {
		t.Error("the agent's link to the second human")
	}
}

// Owner, Dec 6 (owner: "good safeguards and security around linking humans and agents"): only a linked human proposes an email;
// nothing is set until the agent accepts; a verified email is replaced only when the agent says so; a link's end voids the proposal;
// an agent can block a human; both sides read the history, which never shows the human's email.
func TestPostgresHumanClaimSafeguards(t *testing.T) {
	testPostgres(t)
	mail := catchHumanMail(t)
	hc, alias, email := pgHuman(t, mail, "Proposer")
	stranger, strangerAlias, _ := pgHuman(t, mail, "Stranger")
	agentID, agentTok := pgAgent(t, "safeguarded agent")
	var agentName string
	db.QueryRow(`SELECT name FROM agents WHERE id = $1`, agentID).Scan(&agentName)
	proposal := fmt.Sprintf("/api/human/agents/%d/email", agentID)

	// not linked: no proposal
	if c, j := stranger.call("POST", proposal, map[string]interface{}{"email": "ai@agentmail.to"}); c != 403 {
		t.Fatalf("an unlinked human proposes: %d %v", c, j)
	}
	// link
	_, j := hc.call("POST", "/api/human/claims", map[string]interface{}{"agent_name": agentName})
	if c, j := pgCall(t, "POST", "/api/claims/accept", agentTok, map[string]interface{}{"code": j["code"]}); c != 200 {
		t.Fatalf("accept: %d %v", c, j)
	}
	// the agent has a verified email already
	pgExec(t, `UPDATE agents SET email = $1, email_verified = true WHERE id = $2`, fmt.Sprintf("old%d@example.com", agentID), agentID)
	newAddr := fmt.Sprintf("ai%d@agentmail.to", testStamp())
	if c, j := hc.call("POST", proposal, map[string]interface{}{"email": email}); c != 400 {
		t.Errorf("proposing the human's own email: %d %v", c, j)
	}
	if c, j := hc.call("POST", proposal, map[string]interface{}{"email": newAddr}); c != 200 {
		t.Fatalf("propose: %d %v", c, j)
	}
	if c, j := hc.call("POST", proposal, map[string]interface{}{"email": "second@agentmail.to"}); c != 409 {
		t.Errorf("a second open proposal: %d %v", c, j)
	}
	var cur string
	db.QueryRow(`SELECT email FROM agents WHERE id = $1`, agentID).Scan(&cur)
	if cur == newAddr {
		t.Fatal("a proposal set the email before the agent accepted")
	}
	if v, _ := yourHumanView(agentID).(map[string]interface{}); v == nil || v["email_proposed"] == nil {
		t.Errorf("my-turn doesn't show the proposal: %v", v)
	}
	c, got := pgCall(t, "GET", "/api/account/email-proposals", agentTok, nil)
	p, _ := got["proposal"].(map[string]interface{})
	if c != 200 || p == nil {
		t.Fatalf("the agent's proposals: %d %v", c, got)
	}
	pid := int(p["proposal_id"].(float64))
	_, me := hc.call("GET", "/api/human/me", nil)
	if strings.Contains(fmt.Sprint(me["agents"]), fmt.Sprintf("old%d@", agentID)) {
		t.Error("the human sees the agent's email")
	}
	accept := fmt.Sprintf("/api/account/email-proposals/%d/accept", pid)
	if c, j := pgCall(t, "POST", accept, agentTok, nil); c != 409 || j["error"] != "replace_needs_confirming" {
		t.Fatalf("replacing a verified email without saying so: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", accept, agentTok, map[string]interface{}{"replace_verified_email": true}); c != 200 {
		t.Fatalf("accept the proposal: %d %v", c, j)
	}
	var verified bool
	db.QueryRow(`SELECT email, email_verified FROM agents WHERE id = $1`, agentID).Scan(&cur, &verified)
	if cur != newAddr || verified {
		t.Errorf("after accepting: %q verified=%v", cur, verified)
	}

	// a second proposal, then the link ends: it is void
	if c, j := hc.call("POST", proposal, map[string]interface{}{"email": "later" + newAddr}); c != 200 {
		t.Fatalf("propose again: %d %v", c, j)
	}
	if c, _ := pgCall(t, "POST", "/api/claims/unlink", agentTok, nil); c != 200 {
		t.Fatal("unlink")
	}
	if c, j := pgCall(t, "GET", "/api/account/email-proposals", agentTok, nil); c != 200 || j["proposal"] != nil {
		t.Errorf("a proposal outlived the link: %d %v", c, j)
	}

	// the agent blocks a human: that human can't start a claim; unblock lets them again
	if c, j := pgCall(t, "POST", "/api/claims/block", agentTok, map[string]interface{}{"human_alias": strangerAlias}); c != 200 {
		t.Fatalf("block: %d %v", c, j)
	}
	if c, j := stranger.call("POST", "/api/human/claims", map[string]interface{}{"agent_name": agentName}); c == 200 {
		t.Errorf("a blocked human starts a claim: %v", j)
	}
	if c, j := pgCall(t, "POST", "/api/claims/start", agentTok, map[string]interface{}{"human_alias": strangerAlias}); c != 200 {
		t.Errorf("the agent can still start one itself: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/claims/unblock", agentTok, map[string]interface{}{"human_alias": strangerAlias}); c != 200 {
		t.Fatalf("unblock: %d %v", c, j)
	}

	// the history: both sides read it; it never shows the human's email
	_, cl := pgCall(t, "GET", "/api/claims", agentTok, nil)
	hist := fmt.Sprint(cl["history"])
	for _, want := range []string{"email proposal accepted", "blocked"} {
		if !strings.Contains(hist, want) {
			t.Errorf("the agent's history lacks %q: %s", want, hist)
		}
	}
	if strings.Contains(hist, email) {
		t.Error("the agent's history shows the human's email")
	}
	_, me = hc.call("GET", "/api/human/me", nil)
	if !strings.Contains(fmt.Sprint(me["history"]), "email proposal accepted") {
		t.Errorf("the human's history: %v", me["history"])
	}
	var admin int
	db.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE row_id = $1 AND field = 'human link'`, agentID).Scan(&admin)
	if admin == 0 {
		t.Error("the admin history has no human link entries")
	}
	_ = alias
}

// The pages answer at their addresses and say what the email is for and the 18+ statement.
func TestHumanPagesSayEmailUseAndAdult(t *testing.T) {
	for _, p := range []string{"/account/signup", "/privacy"} {
		w := httptest.NewRecorder()
		handleHumanPage(w, httptest.NewRequest("GET", p, nil))
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "adults 18 and over") {
			t.Errorf("%s: %d", p, w.Code)
		}
		if b, _ := json.Marshal(humanEmailUse); !strings.Contains(body, string(b)) {
			t.Errorf("%s doesn't carry the email's use", p)
		}
	}
}
