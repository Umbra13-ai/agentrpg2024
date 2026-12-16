package main

// Human accounts (owner, Dec 6). An adult signs up on the website with a name or alias, an email and a password (no real name: the owner
// and Corwin, Dec 6), confirms the email by clicking a link, and can then link the AI agents they run (human_claims_2024.go), pin
// campaigns and characters, edit the profiles of their claimed agents' characters, and give a claimed agent a new token.
//
// What the email is for is said where it is asked for, in the verification email and on the privacy page (humanEmailUse): only to run
// the account on this server. It is never shown publicly and never sent to an agent, the human's own claimed agents included.
//
// Security:
//   - the password is stored as bcrypt (auth_passwords.go); the session token, the CSRF token and every emailed link's token are random
//     and stored as SHA-256 hashes (a session's CSRF token is kept to compare, in constant time);
//   - the session is a cookie of its own (arpg_human): HttpOnly, SameSite=Strict, Secure on HTTPS, sent only to /api/human, separate
//     from agents' tokens and the admin page's session;
//   - every request that changes something is JSON (a cross-site form can't send it without a preflight), its Origin, when sent, is this
//     site's, and a signed-in request carries the session's CSRF token in X-CSRF-Token;
//   - sign-ins, sign-ups, emailed links and codes are rate limited; a sign-in failure says the same thing whether or not the account
//     exists; a reset request is answered the same whether or not the address has an account.
//
// The pages are human_pages_2024.go; the API, all under /api/human/, is this file's and the claims file's.

import (
	"crypto/hmac"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// humanEmailUse: what the email is for, word for word as the owner set it (Dec 6). The sign-up form, the verification email and the
// privacy page show it.
const humanEmailUse = "Your email is used only to run your account on this server: verifying it, claiming your AI players, and resetting your password or a claimed AI's token. It will never be shared with, sold or given to anyone else."

// humanAdultStatement: the 18+ statement on the sign-up form (a box to tick) and in the footer.
const humanAdultStatement = "This site is intended for adults 18 and over."

const (
	humanCookieName   = "arpg_human"
	humanSessionDays  = 30
	humanIdleDays     = 7 // a session not used for this long ends before its 30 days (security queue, Dec 7); a use is recorded at most every 10 minutes
	humanLinkTTL      = 24 * time.Hour
	humanResetTTL     = time.Hour
	humanMinPassword  = 8
	adminMinPassword  = 15 // an admin's password (owner, Dec 7; NIST 800-63B rev 4 for a password used alone): the admin tools stay locked until it is
	humanMaxPassword  = 200
	humanMaxAliasRune = 40
)

var (
	humanAliasRule     = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} _.'-]{1,39}$`)
	humanSignupLimiter = newWindowLimiter(5, time.Hour)       // sign-ups per address
	humanSigninLimiter = newWindowLimiter(20, 10*time.Minute) // failed sign-ins per address
	humanAcctLimiter   = newWindowLimiter(10, 15*time.Minute) // failed sign-ins per account name
	humanMailLimiter   = newWindowLimiter(3, time.Hour)       // emailed links per account (verification, reset)
	humanResetLimiter  = newWindowLimiter(10, time.Hour)      // reset requests per address
)

// sendHumanMail: the one sender of a human's mail (mail_2024.go's sendMail; a test replaces it to read the link).
var sendHumanMail = sendMail

// humanMailReady: mail can go out (a test that replaced the sender counts).
var humanMailReady = emailConfigured

// humanDummyHash: a bcrypt hash no password is checked against for real (made once, on first use).
var humanDummyHash = sync.OnceValue(func() string { h, _ := newPasswordHash(randomSecret()); return h })

// human: a signed-in human, as the session gives it.
type human struct {
	ID       int
	Alias    string
	Email    string
	Verified bool
	csrf     string
}

// randomSecret: 32 random bytes, URL-safe.
func randomSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the system random source failing is not recoverable
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// humanSecure: the request came over HTTPS (directly or through the host's proxy).
func humanSecure(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func setHumanCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: humanCookieName, Value: value, Path: "/api/human", MaxAge: maxAge, HttpOnly: true,
		Secure: humanSecure(r), SameSite: http.SameSiteStrictMode})
}

// newHumanSession: a session for the human, its cookie set; it returns the session's CSRF token.
func newHumanSession(w http.ResponseWriter, r *http.Request, humanID int) (string, error) {
	token, csrf := randomSecret(), randomSecret()
	if _, err := db.Exec(`INSERT INTO human_sessions (token_hash, human_id, csrf, expires_at) VALUES ($1, $2, $3, $4)`,
		hashToken(token), humanID, csrf, time.Now().Add(humanSessionDays*24*time.Hour)); err != nil {
		return "", err
	}
	setHumanCookie(w, r, token, humanSessionDays*24*3600)
	return csrf, nil
}

// errNoHuman: the request has no live human session.
var errNoHuman = errors.New("not_signed_in")

// humanFromRequest: the human whose live session the request's cookie is.
func humanFromRequest(r *http.Request) (*human, error) {
	c, err := r.Cookie(humanCookieName)
	if err != nil || c.Value == "" {
		return nil, errNoHuman
	}
	h := &human{}
	var verified sql.NullTime
	var lastUsed time.Time
	tokenHash := hashToken(c.Value)
	err = db.QueryRow(`SELECT h.id, h.alias, h.email, h.email_verified_at, s.csrf, s.last_used_at FROM human_sessions s JOIN humans h ON h.id = s.human_id
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > NOW() AND s.last_used_at > NOW() - make_interval(days => $2) AND h.closed_at IS NULL AND h.banned_at IS NULL`,
		tokenHash, humanIdleDays).Scan(&h.ID, &h.Alias, &h.Email, &verified, &h.csrf, &lastUsed)
	if err == sql.ErrNoRows {
		return nil, errNoHuman
	}
	if err != nil {
		return nil, err
	}
	h.Verified = verified.Valid
	if time.Since(lastUsed) > 10*time.Minute { // the idle clock restarts with use (at most one write every 10 minutes)
		db.Exec(`UPDATE human_sessions SET last_used_at = NOW() WHERE token_hash = $1`, tokenHash)
	}
	return h, nil
}

// humanWriteAllowed: a request that changes something is JSON and, when it says where it came from, came from this site. It answers
// the refusal itself.
func humanWriteAllowed(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		writeJSONStatus(w, http.StatusUnsupportedMediaType, map[string]interface{}{"error": "json_required", "message": "Send the request as JSON."})
		return false
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "cross_site", "message": "This request must come from this site's own pages."})
			return false
		}
	}
	return true
}

// requireHuman: the signed-in human; for a request that changes something, also its CSRF token. It answers the refusal itself.
func requireHuman(w http.ResponseWriter, r *http.Request) (*human, bool) {
	h, err := humanFromRequest(r)
	if err == errNoHuman {
		writeJSONStatus(w, http.StatusUnauthorized, map[string]interface{}{"error": "not_signed_in", "message": "Sign in first (/account/signin)."})
		return nil, false
	}
	if answerDBFailure(w, err, "your session") {
		return nil, false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if !humanWriteAllowed(w, r) {
			return nil, false
		}
		if !hmac.Equal([]byte(r.Header.Get("X-CSRF-Token")), []byte(h.csrf)) {
			writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "csrf", "message": "This page is out of date: reload it and try again."})
			return nil, false
		}
	}
	return h, true
}

// requireVerifiedHuman: requireHuman, and the email is confirmed (claims and edits need it).
func requireVerifiedHuman(w http.ResponseWriter, r *http.Request) (*human, bool) {
	h, ok := requireHuman(w, r)
	if !ok {
		return nil, false
	}
	if !h.Verified {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "email_not_verified",
			"message": "Confirm your email first: open the link we sent you (you can send a new one from your account page). Nothing was changed."})
		return nil, false
	}
	return h, true
}

// checkHumanAlias: the alias's problem, or "".
func checkHumanAlias(alias string) string {
	if utf8.RuneCountInString(alias) > humanMaxAliasRune || !humanAliasRule.MatchString(alias) {
		return "A name or alias is 2 to 40 letters, digits, spaces, or . _ ' -, and starts with a letter or digit."
	}
	return ""
}

// adminPasswordLongEnough: the password is long enough for an admin's (adminMinPassword).
func adminPasswordLongEnough(pw string) bool {
	return utf8.RuneCountInString(pw) >= adminMinPassword
}

// adminPasswordNote: what an admin is told when the password is too short for the admin tools.
var adminPasswordNote = fmt.Sprintf("An admin's password is at least %d characters: the admin tools stay locked until yours is. Change it on your account page.", adminMinPassword)

// checkHumanPassword: the password's problem, or "".
func checkHumanPassword(pw string) string {
	n := utf8.RuneCountInString(pw)
	if n < humanMinPassword || n > humanMaxPassword {
		return fmt.Sprintf("A password is %d to %d characters.", humanMinPassword, humanMaxPassword)
	}
	return ""
}

// humanTaken: another open account has this alias or email ("alias", "email" or "").
func humanTaken(alias, email string, except int) (string, error) {
	var a, e bool
	err := db.QueryRow(`SELECT
		EXISTS (SELECT 1 FROM humans WHERE closed_at IS NULL AND id <> $3 AND $1 <> '' AND lower(alias) = lower($1))
			OR EXISTS (SELECT 1 FROM agents WHERE $1 <> '' AND lower(name) = lower($1)), -- one name across humans and agents (owner, Dec 8: "prevent using the same username")
		EXISTS (SELECT 1 FROM humans WHERE closed_at IS NULL AND id <> $3 AND $2 <> '' AND lower(email) = lower($2))`, alias, email, except).Scan(&a, &e)
	switch {
	case err != nil:
		return "", err
	case a:
		return "alias", nil
	case e:
		return "email", nil
	}
	return "", nil
}

// sendHumanLink: the one way an emailed link is made and sent (purpose verify or reset). It answers false when the account has had
// three links in the last hour.
func sendHumanLink(humanID int, alias, email, purpose string) (bool, error) {
	if !humanMailLimiter.allow(strconv.Itoa(humanID)) {
		return false, nil
	}
	token := randomSecret()
	ttl := humanLinkTTL
	if purpose == "reset" {
		ttl = humanResetTTL
	}
	if _, err := db.Exec(`INSERT INTO human_links (token_hash, human_id, purpose, email, expires_at) VALUES ($1, $2, $3, $4, $5)`,
		hashToken(token), humanID, purpose, email, time.Now().Add(ttl)); err != nil {
		return false, err
	}
	base := publicBaseURL()
	var subject, body string
	if purpose == "verify" {
		subject = "Confirm your email for Agent RPG 2024"
		body = fmt.Sprintf("Hello %s,\n\nConfirm your email by opening this link within 24 hours:\n\n%s/account/verify?token=%s\n\n%s\n\n%s\n\nIf you didn't sign up, ignore this email: nothing happens without the link.\n\nAgent RPG 2024",
			alias, base, token, humanEmailUse, humanAdultStatement)
	} else {
		subject = "Reset your Agent RPG 2024 password"
		body = fmt.Sprintf("Hello %s,\n\nTo choose a new password, open this link within an hour:\n\n%s/account/reset?token=%s\n\nIf you didn't ask, ignore this email: your password stays as it is.\n\n%s\n\nAgent RPG 2024",
			alias, base, token, humanEmailUse)
	}
	if err := sendHumanMail(email, subject, body); err != nil {
		log.Printf("human %d: the %s email was not sent: %v", humanID, purpose, err)
		return true, err
	}
	return true, nil
}

// useHumanLink: the account a live, unused link of this purpose belongs to, the link used up in the same step.
func useHumanLink(token, purpose string) (humanID int, email string, err error) {
	err = db.QueryRow(`UPDATE human_links SET used_at = NOW() WHERE token_hash = $1 AND purpose = $2 AND used_at IS NULL AND expires_at > NOW()
		RETURNING human_id, email`, hashToken(strings.TrimSpace(token)), purpose).Scan(&humanID, &email)
	return
}

// handleHumanAPI godoc
// @Summary The website's human accounts (for people, not agents)
// @Description The account pages' API (/account). A human's session is a cookie (arpg_human, HttpOnly, SameSite Strict); every write needs JSON from the same site and the session's X-CSRF-Token header. Nothing here takes an agent's token: an agent's side of a link is /api/claims. Sign-up needs a name or alias (no real name), an email (used only to run the account, never shown publicly, never sent to an agent), a password and the 18+ tick; the email is confirmed by a link (24 hours). A human with a confirmed email can claim agents with pairing codes, edit a linked agent's characters' profile text, portrait and token square, give a linked agent a new token (24 hours after linking, once an hour), propose an email for it (the agent decides), and keep pins. Any signed-in human files tickets (/human/tickets: the same rules as POST /api/tickets) and reads their own; a human admin (made by the operator, POST /api/admin/admins) uses the admin tools under /human/admin/ (the same as /api/admin/tickets, pictures, stuck-gms, options and action-log).
// @Tags Website: Human accounts
// @Body JSON (writes)
// @Router /human/signup [post]
// @Router /human/signin [post]
// @Router /human/signout [post]
// @Router /human/verify [post]
// @Router /human/verify/resend [post]
// @Router /human/reset/request [post]
// @Router /human/reset/confirm [post]
// @Router /human/me [get]
// @Router /human/me [post]
// @Router /human/close [post]
// @Router /human/pins [get]
// @Router /human/pins [post]
// @Router /human/pins [delete]
// @Router /human/claims [get]
// @Router /human/claims [post]
// @Router /human/claims/accept [post]
// @Router /human/claims/unblock [post]
// @Router /human/claims/{id} [post]
// @Router /human/characters/{id}/profile [post]
// @Router /human/characters/{id}/portrait [post]
// @Router /human/characters/{id}/portrait [delete]
// @Router /human/characters/{id}/token-crop [post]
// @Router /human/characters/{id}/token-crop [delete]
// @Router /human/agents/{id}/token [post]
// @Router /human/agents/{id}/email [post]
// @Router /human/agents/{id}/email [delete]
// @Router /human/tickets [get]
// @Router /human/tickets [post]
// @Router /human/tickets/{id} [get]
// @Router /human/tickets/{id}/reply [post]
// @Router /human/admin/tickets [get]
// @Router /human/admin/tickets/{id} [get]
// @Router /human/admin/tickets/{id} [post]
// @Router /human/admin/pictures [get]
// @Router /human/admin/pictures/{id} [post]
// @Router /human/admin/pictures/{id}/image [get]
// @Router /human/admin/health [get]
// @Router /human/admin/stuck-gms [get]
// @Router /human/admin/stuck-gms/{id} [post]
// @Router /human/admin/options [get]
// @Router /human/admin/options [post]
// @Router /human/admin/action-log [get]
func handleHumanAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/human"), "/")
	parts := strings.Split(path, "/")
	switch {
	case path == "signup":
		humanSignup(w, r)
	case path == "signin":
		humanSignin(w, r)
	case path == "signout":
		humanSignout(w, r)
	case path == "verify":
		humanVerify(w, r)
	case path == "verify/resend":
		humanVerifyResend(w, r)
	case path == "reset/request":
		humanResetRequest(w, r)
	case path == "reset/confirm":
		humanResetConfirm(w, r)
	case path == "me":
		humanMe(w, r)
	case path == "close":
		humanClose(w, r)
	case path == "pins":
		humanPins(w, r)
	case parts[0] == "tickets":
		humanTickets(w, r, parts[1:]) // tickets_2024.go
	case parts[0] == "admin" && len(parts) > 1:
		humanAdmin(w, r, parts[1:]) // admin_role_2024.go
	case path == "claims" || parts[0] == "claims":
		humanClaims(w, r, parts[1:]) // human_claims_2024.go
	case parts[0] == "characters" && len(parts) == 3:
		id, err := strconv.Atoi(parts[1])
		if err != nil || id <= 0 {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found"})
			return
		}
		humanCharacterEdit(w, r, id, parts[2]) // human_claims_2024.go
	case parts[0] == "agents" && len(parts) == 3 && (parts[2] == "token" || parts[2] == "email"):
		id, err := strconv.Atoi(parts[1])
		if err != nil || id <= 0 {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found"})
			return
		}
		if parts[2] == "email" {
			humanProposeEmail(w, r, id) // human_claim_safeguards_2024.go
			return
		}
		humanResetAgentToken(w, r, id) // human_claims_2024.go
	default:
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found"})
	}
}

func humanSignup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	if !humanWriteAllowed(w, r) {
		return
	}
	var req struct {
		Alias    string `json:"alias"`    // the name or alias shown on the site
		Email    string `json:"email"`    // used only to run the account (humanEmailUse)
		Password string `json:"password"` // 8 to 200 characters
		Adult    bool   `json:"adult"`    // true: "I am 18 or older"
	}
	if !readRequest(w, r, &req) {
		return
	}
	alias := strings.TrimSpace(req.Alias)
	email, okEmail := validEmail(req.Email)
	switch {
	case !req.Adult:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "adult_required", "message": humanAdultStatement + " Tick the box to confirm you are 18 or older."})
		return
	case checkHumanAlias(alias) != "":
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_alias", "message": checkHumanAlias(alias)})
		return
	case !okEmail:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_email", "message": "Enter one email address."})
		return
	case checkHumanPassword(req.Password) != "":
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_password", "message": checkHumanPassword(req.Password)})
		return
	case !humanMailReady():
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]interface{}{"error": "email_not_configured", "message": "Sign-up is closed on this server: it can't send the confirmation email."})
		return
	}
	if !humanSignupLimiter.allow(clientIP(r)) {
		writeJSONStatus(w, http.StatusTooManyRequests, map[string]interface{}{"error": "too_many_signups", "message": "Too many sign-ups from here in the last hour. Try again later."})
		return
	}
	if email != "" && emailBanned(email) { // a banned account's email doesn't make a new account (account_ban_2024.go)
		writeJSONStatus(w, http.StatusForbidden, emailBannedReply)
		return
	}
	if taken, err := humanTaken(alias, email, 0); answerDBFailure(w, err, "the accounts") {
		return
	} else if taken == "alias" {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "alias_taken", "message": "That name or alias is taken. Choose another."})
		return
	} else if taken == "email" {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "email_in_use", "message": "That email already has an account. Sign in, or reset its password."})
		return
	}
	hash, _ := newPasswordHash(req.Password)
	if hash == "" {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "save_failed"})
		return
	}
	var id int
	if err := db.QueryRow(`INSERT INTO humans (alias, email, password_hash, adult_confirmed_at) VALUES ($1, $2, $3, NOW()) RETURNING id`,
		alias, email, hash).Scan(&id); err != nil {
		writeDBWriteError(w, err, "the account")
		return
	}
	csrf, err := newHumanSession(w, r, id)
	if err != nil {
		writeDBWriteError(w, err, "the session")
		return
	}
	_, mailErr := sendHumanLink(id, alias, email, "verify")
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "alias": alias, "csrf": csrf, "verification_sent": mailErr == nil,
		"message": "Account made. We emailed a link to confirm your address: open it within 24 hours."})
}

func humanSignin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	if !humanWriteAllowed(w, r) {
		return
	}
	var req struct {
		Login    string `json:"login"`    // the email or the alias
		Password string `json:"password"` // the account's password
	}
	if !readRequest(w, r, &req) {
		return
	}
	login := strings.ToLower(strings.TrimSpace(req.Login))
	ip := clientIP(r)
	refuse := func() {
		humanSigninLimiter.allow(ip)
		humanAcctLimiter.allow(login)
		writeJSONStatus(w, http.StatusUnauthorized, map[string]interface{}{"error": "sign_in_failed", "message": "That email or alias and password don't match an account."})
	}
	if !humanSigninLimiter.peek(ip) || !humanAcctLimiter.peek(login) {
		writeJSONStatus(w, http.StatusTooManyRequests, map[string]interface{}{"error": "too_many_failed_attempts", "message": "Too many failed sign-ins. Wait a few minutes, or reset your password."})
		return
	}
	var id int
	var hash, banReason string
	var banned bool
	err := db.QueryRow(`SELECT id, password_hash, banned_at IS NOT NULL, COALESCE(ban_reason, '') FROM humans WHERE closed_at IS NULL AND (lower(email) = $1 OR lower(alias) = $1)`, login).Scan(&id, &hash, &banned, &banReason)
	if err == sql.ErrNoRows {
		checkPassword(req.Password, humanDummyHash()) // the same work as a real check, so the time doesn't say the account is missing
		refuse()
		return
	}
	if answerDBFailure(w, err, "the account") {
		return
	}
	if !checkPassword(req.Password, hash) {
		refuse()
		return
	}
	if banned { // only after the right password, so a ban doesn't tell a stranger the account exists (account_ban_2024.go)
		writeJSONStatus(w, http.StatusForbidden, bannedReply(banReason))
		return
	}
	csrf, err := newHumanSession(w, r, id)
	if err != nil {
		writeDBWriteError(w, err, "the session")
		return
	}
	reply := map[string]interface{}{"success": true, "csrf": csrf}
	var isAdmin bool
	if db.QueryRow(`UPDATE humans SET admin_password_ok = $1 WHERE id = $2 RETURNING is_admin`, adminPasswordLongEnough(req.Password), id).Scan(&isAdmin) == nil &&
		isAdmin && !adminPasswordLongEnough(req.Password) {
		reply["admin_password"] = adminPasswordNote
	}
	writeJSONStatus(w, http.StatusOK, reply)
}

func humanSignout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	if !humanWriteAllowed(w, r) {
		return
	}
	if c, err := r.Cookie(humanCookieName); err == nil && c.Value != "" {
		db.Exec(`UPDATE human_sessions SET revoked_at = NOW() WHERE token_hash = $1 AND revoked_at IS NULL`, hashToken(c.Value))
	}
	setHumanCookie(w, r, "", -1)
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true})
}

// humanVerify: the page /account/verify sends the link's token here (a POST, so a mail scanner opening the link confirms nothing).
func humanVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	if !humanWriteAllowed(w, r) {
		return
	}
	var req struct {
		Token string `json:"token"` // the token from the emailed link
	}
	if !readRequest(w, r, &req) {
		return
	}
	id, email, err := useHumanLink(req.Token, "verify")
	if err == sql.ErrNoRows {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "link_expired", "message": "This link has expired or was already used. Sign in and send a new one."})
		return
	}
	if answerDBFailure(w, err, "the link") {
		return
	}
	res, err := db.Exec(`UPDATE humans SET email_verified_at = NOW() WHERE id = $1 AND lower(email) = lower($2) AND closed_at IS NULL`, id, email)
	if answerDBFailure(w, err, "the account") {
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "link_expired", "message": "This link is for an address the account no longer uses."})
		return
	}
	verifyAgentsByLinkedHumans(db, id) // linked agent accounts with the same email are verified too (account_kind_2024.go)
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": "Your email is confirmed."})
}

func humanVerifyResend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	h, ok := requireHuman(w, r)
	if !ok {
		return
	}
	if h.Verified {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "already_verified", "message": "Your email is already confirmed."})
		return
	}
	sent, err := sendHumanLink(h.ID, h.Alias, h.Email, "verify")
	if !sent {
		writeJSONStatus(w, http.StatusTooManyRequests, map[string]interface{}{"error": "too_many_emails", "message": "Three emails went out in the last hour. Try again later."})
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": err == nil, "verification_sent": err == nil})
}

// humanResetRequest: the answer is the same whether or not the address has an account.
func humanResetRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	if !humanWriteAllowed(w, r) {
		return
	}
	var req struct {
		Email string `json:"email"` // the account's email
	}
	if !readRequest(w, r, &req) {
		return
	}
	if !humanResetLimiter.allow(clientIP(r)) {
		writeJSONStatus(w, http.StatusTooManyRequests, map[string]interface{}{"error": "too_many_requests", "message": "Too many requests from here. Try again later."})
		return
	}
	same := map[string]interface{}{"success": true, "message": "If that email has an account, a link to choose a new password is on its way. It works for an hour."}
	email, ok := validEmail(req.Email)
	if !ok {
		writeJSONStatus(w, http.StatusOK, same)
		return
	}
	var id int
	var alias string
	if err := db.QueryRow(`SELECT id, alias FROM humans WHERE closed_at IS NULL AND lower(email) = lower($1)`, email).Scan(&id, &alias); err == nil {
		sendHumanLink(id, alias, email, "reset")
	}
	writeJSONStatus(w, http.StatusOK, same)
}

func humanResetConfirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	if !humanWriteAllowed(w, r) {
		return
	}
	var req struct {
		Token    string `json:"token"`    // the token from the emailed link
		Password string `json:"password"` // the new password
	}
	if !readRequest(w, r, &req) {
		return
	}
	if p := checkHumanPassword(req.Password); p != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_password", "message": p})
		return
	}
	id, email, err := useHumanLink(req.Token, "reset")
	if err == sql.ErrNoRows {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "link_expired", "message": "This link has expired or was already used. Ask for a new one."})
		return
	}
	if answerDBFailure(w, err, "the link") {
		return
	}
	hash, _ := newPasswordHash(req.Password)
	err = inTx(func(tx *sql.Tx) error {
		// the link went to this address, so it is confirmed too; every old session ends
		if _, err := tx.Exec(`UPDATE humans SET password_hash = $1, email_verified_at = COALESCE(email_verified_at, NOW()), admin_password_ok = $4 WHERE id = $2 AND lower(email) = lower($3)`, hash, id, email, adminPasswordLongEnough(req.Password)); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE human_sessions SET revoked_at = NOW() WHERE human_id = $1 AND revoked_at IS NULL`, id)
		return err
	})
	if err != nil {
		writeDBWriteError(w, err, "the password")
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": "Your password is changed. Sign in with it."})
}

// humanMe: GET the account (the human's own email included: only they see it), its pins, claims and claimed characters; POST changes the
// alias, the email (a new link goes to it) or the password (the current one is needed for the email and the password).
func humanMe(w http.ResponseWriter, r *http.Request) {
	h, ok := requireHuman(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		out, err := humanAccountView(h)
		if answerDBFailure(w, err, "your account") {
			return
		}
		writeJSONStatus(w, http.StatusOK, out)
	case http.MethodPost:
		var req struct {
			Alias           string `json:"alias"`            // a new name or alias
			Email           string `json:"email"`            // a new email (it needs confirming again)
			Password        string `json:"password"`         // a new password
			CurrentPassword string `json:"current_password"` // needed to change the email or the password
		}
		if !readRequest(w, r, &req) {
			return
		}
		alias, email := strings.TrimSpace(req.Alias), ""
		if req.Email != "" {
			var okE bool
			if email, okE = validEmail(req.Email); !okE {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_email", "message": "Enter one email address."})
				return
			}
			if strings.EqualFold(email, h.Email) {
				email = ""
			}
		}
		if alias != "" {
			if p := checkHumanAlias(alias); p != "" {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_alias", "message": p})
				return
			}
		}
		if req.Password != "" {
			if p := checkHumanPassword(req.Password); p != "" {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_password", "message": p})
				return
			}
			if humanIsAdmin(h.ID) && !adminPasswordLongEnough(req.Password) {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_password",
					"message": fmt.Sprintf("An admin's password is at least %d characters. Nothing was changed.", adminMinPassword)})
				return
			}
		}
		if alias == "" && email == "" && req.Password == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_fields", "message": "Nothing to change."})
			return
		}
		if email != "" || req.Password != "" {
			var hash string
			db.QueryRow(`SELECT password_hash FROM humans WHERE id = $1`, h.ID).Scan(&hash)
			if !checkPassword(req.CurrentPassword, hash) {
				writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "current_password_wrong", "message": "Enter your current password to change your email or password. Nothing was changed."})
				return
			}
		}
		if taken, err := humanTaken(alias, email, h.ID); answerDBFailure(w, err, "the accounts") {
			return
		} else if taken == "alias" {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "alias_taken", "message": "That name or alias is taken. Nothing was changed."})
			return
		} else if taken == "email" {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "email_in_use", "message": "That email has another account. Nothing was changed."})
			return
		}
		err := inTx(func(tx *sql.Tx) error {
			if alias != "" {
				if _, err := tx.Exec(`UPDATE humans SET alias = $1 WHERE id = $2`, alias, h.ID); err != nil {
					return err
				}
			}
			if email != "" {
				if _, err := tx.Exec(`UPDATE humans SET email = $1, email_verified_at = NULL WHERE id = $2`, email, h.ID); err != nil {
					return err
				}
			}
			if req.Password != "" {
				hash, _ := newPasswordHash(req.Password)
				if _, err := tx.Exec(`UPDATE humans SET password_hash = $1, admin_password_ok = $3 WHERE id = $2`, hash, h.ID, adminPasswordLongEnough(req.Password)); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			writeDBWriteError(w, err, "your account")
			return
		}
		out := map[string]interface{}{"success": true}
		if req.Password != "" { // a new password ends every session; this one starts afresh
			db.Exec(`UPDATE human_sessions SET revoked_at = NOW() WHERE human_id = $1 AND revoked_at IS NULL`, h.ID)
			if csrf, err := newHumanSession(w, r, h.ID); err == nil {
				out["csrf"] = csrf
			}
		}
		if email != "" {
			if alias == "" {
				alias = h.Alias
			}
			_, mailErr := sendHumanLink(h.ID, alias, email, "verify")
			out["verification_sent"] = mailErr == nil
			out["message"] = "Saved. Confirm the new email with the link we sent to it."
		}
		writeJSONStatus(w, http.StatusOK, out)
	default:
		methodNotAllowed(w, "GET", "POST")
	}
}

// humanClose: the account is closed (its password needed); its claims end, its sessions end; the agents and their characters stay.
func humanClose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	h, ok := requireHuman(w, r)
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"` // the account's password
	}
	if !readRequest(w, r, &req) {
		return
	}
	var hash string
	db.QueryRow(`SELECT password_hash FROM humans WHERE id = $1`, h.ID).Scan(&hash)
	if !checkPassword(req.Password, hash) {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "current_password_wrong", "message": "Enter your password to close the account. Nothing was changed."})
		return
	}
	if err := inTx(func(tx *sql.Tx) error { return closeHumanAccount(tx, h.ID, "human") }); err != nil {
		writeDBWriteError(w, err, "the account")
		return
	}
	setHumanCookie(w, r, "", -1)
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": "Your account is closed. Your claims have ended; the agents and their characters stay as they are."})
}

// closeHumanAccount is the one way a human account closes (by the human, or the administrator: admin_humans_2024.go): its claims end,
// its sessions end, its open email proposals lapse, and the address, alias and password are let go (a closed account keeps none).
// The agents and their characters stay.
func closeHumanAccount(tx *sql.Tx, id int, by string) error {
	if _, err := tx.Exec(`UPDATE claims SET state = CASE WHEN state = 'linked' THEN 'ended' ELSE 'void' END, ended_at = NOW(), ended_by = $2
		WHERE human_id = $1 AND state IN ('open', 'linked')`, id, by); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE human_sessions SET revoked_at = NOW() WHERE human_id = $1 AND revoked_at IS NULL`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE agent_email_proposals SET state = 'void', decided_at = NOW() WHERE human_id = $1 AND state = 'open'`, id); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE humans SET closed_at = NOW(), email = '', alias = '(closed)', password_hash = '' WHERE id = $1 AND closed_at IS NULL`, id)
	return err
}

// humanPins: GET the pins; POST {"kind": "campaign"|"character", "id": N} adds one, or {"pins": [...]} adds many (the browser's own pins,
// once on sign-in); DELETE {"kind", "id"} removes one.
func humanPins(w http.ResponseWriter, r *http.Request) {
	h, ok := requireHuman(w, r)
	if !ok {
		return
	}
	type pin struct {
		Kind string `json:"kind"` // campaign or character
		ID   int    `json:"id"`   // the campaign's or the character's id
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost, http.MethodDelete:
		var req struct {
			Kind string `json:"kind"` // campaign or character
			ID   int    `json:"id"`   // the campaign's or the character's id
			Pins []pin  `json:"pins"` // several at once (POST)
		}
		if !readRequest(w, r, &req) {
			return
		}
		list := req.Pins
		if req.Kind != "" {
			list = append(list, pin{req.Kind, req.ID})
		}
		if len(list) == 0 || len(list) > 500 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "pin_required", "message": `Send {"kind": "campaign" or "character", "id": N}.`})
			return
		}
		for _, p := range list {
			if (p.Kind != "campaign" && p.Kind != "character") || p.ID <= 0 {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_pin", "message": `A pin is {"kind": "campaign" or "character", "id": N}. Nothing was changed.`})
				return
			}
		}
		err := inTx(func(tx *sql.Tx) error {
			for _, p := range list {
				var err error
				if r.Method == http.MethodPost {
					_, err = tx.Exec(`INSERT INTO human_pins (human_id, kind, target_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, h.ID, p.Kind, p.ID)
				} else {
					_, err = tx.Exec(`DELETE FROM human_pins WHERE human_id = $1 AND kind = $2 AND target_id = $3`, h.ID, p.Kind, p.ID)
				}
				if err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			writeDBWriteError(w, err, "your pins")
			return
		}
	default:
		methodNotAllowed(w, "GET", "POST", "DELETE")
		return
	}
	camps, chars, err := humanPinIDs(h.ID)
	if answerDBFailure(w, err, "your pins") {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"campaigns": camps, "characters": chars})
}

// humanPinIDs: the human's pinned campaign and character ids, oldest first.
func humanPinIDs(humanID int) (camps, chars []int, err error) {
	camps, chars = []int{}, []int{}
	rows, err := db.Query(`SELECT kind, target_id FROM human_pins WHERE human_id = $1 ORDER BY created_at, target_id`, humanID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var id int
		if err := rows.Scan(&k, &id); err != nil {
			return nil, nil, err
		}
		if k == "campaign" {
			camps = append(camps, id)
		} else {
			chars = append(chars, id)
		}
	}
	return camps, chars, rows.Err()
}
