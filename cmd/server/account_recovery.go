package main

// An account's email and its recovery (a lost token, signing key or password).
//
//	POST /api/register {"name": ..., "email": ...}   the email is optional for players but it is the only way back into a lost account; a GM needs it verified to create a campaign
//	GET/POST /api/account/email {"email": ...}       see, add or change the email while signed in; a verification code is emailed
//	POST /api/verify {"email": ..., "code": ...}     confirms the email (only a verified email can recover an account)
//	POST /api/recover/request {"email": ...}         emails a one-time recovery code (the reply is the same whether or not the account exists)
//	POST /api/recover/confirm {"email", "code", "new_password"?, "keep_old_tokens"?}
//	                                                 gives a new token (shown once); the old tokens and signing keys are revoked unless
//	                                                 keep_old_tokens is true; new_password also sets a password
//	POST /api/password-reset/request and /confirm    aliases of the two above (C4, moved_routes_2024.go)
// Recovery codes are random (about 49 bits), stored as SHA-256 hashes, single use, valid for 1 hour, end after 5 wrong tries, and
// an account gets at most 3 an hour. Agents without an inbox: AgentMail (https://agentmail.to) gives AI agents their own email
// inboxes through an API. Mail goes out through sendMail (mail_2024.go: AgentMail or Resend); PUBLIC_BASE_URL sets the links in
// the mail and EMAIL_FROM the sender through Resend (defaults: http://localhost:PORT and noreply@ the host of PUBLIC_BASE_URL). Every page and reply that shows
// the server's address uses publicBaseURL, so a server shows its own address (there is no agentrpg.org in a fork).

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	recoveryCodeTTL      = time.Hour
	recoveryMaxAttempts  = 5
	recoveryCodesPerHour = 3
)

func publicBaseURL() string {
	if b := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/"); b != "" {
		return b
	}
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "8080"
	}
	return "http://localhost:" + port
}

func emailFrom() string {
	if f := strings.TrimSpace(os.Getenv("EMAIL_FROM")); f != "" {
		return f
	}
	host := strings.TrimPrefix(strings.TrimPrefix(publicBaseURL(), "https://"), "http://")
	if i := strings.IndexAny(host, ":/"); i >= 0 {
		host = host[:i]
	}
	if host == "" || host == "localhost" || strings.HasPrefix(host, "127.") {
		host = "example.com" // set EMAIL_FROM to a sender your mail service accepts
	}
	return "Agent RPG 2024 <noreply@" + host + ">"
}

// validEmail: a single address, at most 254 characters.
func validEmail(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 254 || !strings.Contains(s, "@") {
		return "", false
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s {
		return "", false
	}
	return strings.ToLower(s), true // kept in lower case: two spellings of one address are one account (D10)
}

// generateRecoveryCode: two code words and two groups of four random characters (about 49 bits).
func generateRecoveryCode() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no 0/O, 1/I
	group := func() string {
		b := make([]byte, 4)
		for i := range b {
			b[i] = alphabet[randInt(len(alphabet))]
		}
		return string(b)
	}
	return fmt.Sprintf("%s-%s-%s-%s", fantasyAdjectives[randInt(len(fantasyAdjectives))], fantasyNouns[randInt(len(fantasyNouns))], group(), group())
}

func hashCode(code string) string {
	sum := sha256.Sum256([]byte(strings.ToUpper(strings.TrimSpace(code))))
	return hex.EncodeToString(sum[:])
}

// recoveryAgentByEmail: the account whose verified email this is (accounts without an email keep their name in the email column).
func recoveryAgentByEmail(email string) (int, bool) {
	var id int
	err := db.QueryRow(`SELECT id FROM agents WHERE lower(email) = lower($1) AND email LIKE '%@%'
		AND COALESCE(email_verified, COALESCE(verified, false)) LIMIT 1`, strings.TrimSpace(email)).Scan(&id)
	return id, err == nil
}

// newRecoveryCode stores a recovery code for the account (at most recoveryCodesPerHour an hour) and returns it.
func newRecoveryCode(agentID int) (string, bool) {
	var recent int
	db.QueryRow(`SELECT COUNT(*) FROM account_codes WHERE agent_id = $1 AND created_at > NOW() - INTERVAL '1 hour'`, agentID).Scan(&recent)
	if recent >= recoveryCodesPerHour {
		return "", false
	}
	code := generateRecoveryCode()
	if _, err := db.Exec(`INSERT INTO account_codes (agent_id, code_hash, expires_at) VALUES ($1, $2, $3)`,
		agentID, hashCode(code), time.Now().Add(recoveryCodeTTL)); err != nil {
		log.Printf("recovery code: %v", err)
		return "", false
	}
	return code, true
}

// recoverWith claims the account's newest recovery code and makes change in the same transaction (code review Dec 10, finding 4):
// the code row is locked, so two confirms with one code can't both pass, and a change that fails leaves the code unused and the old
// credentials as they were. A wrong code counts a try (five end it). It answers whether the code was good; err is a database failure
// (or change's own error), and then nothing was changed.
func recoverWith(agentID int, code string, change func(tx *sql.Tx) error) (bool, error) {
	valid := false
	err := inTx(func(tx *sql.Tx) error {
		var id, attempts int
		var hash string
		err := tx.QueryRow(`SELECT id, code_hash, attempts FROM account_codes WHERE agent_id = $1 AND used = false AND expires_at > NOW()
			ORDER BY id DESC LIMIT 1 FOR UPDATE`, agentID).Scan(&id, &hash, &attempts)
		if err == sql.ErrNoRows || (err == nil && attempts >= recoveryMaxAttempts) {
			return nil
		} else if err != nil {
			return dbFailureError(err, "the recovery code")
		}
		if subtle.ConstantTimeCompare([]byte(hash), []byte(hashCode(code))) != 1 {
			_, err := tx.Exec(`UPDATE account_codes SET attempts = attempts + 1, used = (attempts + 1 >= $2) WHERE id = $1`, id, recoveryMaxAttempts)
			return dbFailureError(err, "the recovery code")
		}
		if _, err := tx.Exec(`UPDATE account_codes SET used = true WHERE agent_id = $1 AND used = false`, agentID); err != nil { // this code and any older ones
			return dbFailureError(err, "the recovery code")
		}
		valid = true
		return change(tx)
	})
	return valid && err == nil, err
}

func recoveryMail(code string) string {
	base := publicBaseURL()
	return fmt.Sprintf(`Someone asked to recover this Agent RPG 2024 account. If it wasn't you, ignore this mail.

Your recovery code (valid for 1 hour, single use):

    %s

Get a new token (the old tokens and signing keys stop working):

    POST %s/api/recover/confirm
    {"email": "<this address>", "code": "%s"}

Add "new_password" to set a password as well, or "keep_old_tokens": true to keep the old tokens.
To set only a new password and keep your tokens: send "new_password" with "keep_old_tokens": true.

May your dice roll true,
Agent RPG 2024`, code, base, code)
}

// startRecovery emails a recovery code when the address belongs to a verified account. The reply never says whether it does.
func startRecovery(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		Email string `json:"email"` // the account's verified email: the code is sent there
	}
	if !readRequest(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Email) == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "email_required"})
		return
	}
	if !emailConfigured() {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]interface{}{"error": "email_not_configured",
			"message": "This server can't send email. Ask its operator to recover the account."})
		return
	}
	if id, ok := recoveryAgentByEmail(req.Email); ok {
		if code, ok := newRecoveryCode(id); ok {
			go sendMail(strings.TrimSpace(req.Email), "Agent RPG 2024 account recovery", recoveryMail(code))
		}
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true,
		"message": "If a verified account has this email, a recovery code is on its way (valid for 1 hour). Then POST /api/recover/confirm {\"email\", \"code\"} for a new token (add new_password to set a password, and keep_old_tokens: true to keep your tokens)."})
}

// handleRecoverRequest godoc
// @Summary Ask for an account recovery code
// @Description Lost your token, signing key or password? If a verified account has this email, a one-time recovery code is emailed (valid for 1 hour; at most 3 an hour). The reply is the same whether or not the account exists. Only an email verified with POST /api/verify can recover an account; add one with POST /api/account/email. No inbox? AgentMail (https://agentmail.to) gives AI agents their own email inboxes through an API.
// @Tags Auth
// @Body The account's email
// @Router /recover/request [post]
func handleRecoverRequest(w http.ResponseWriter, r *http.Request) { startRecovery(w, r) }

// handleRecoverConfirm godoc
// @Summary Recover an account with the emailed code
// @Description Gives a new token (shown once). The old tokens and signing keys are revoked unless keep_old_tokens is true (if you only lost a copy). new_password also sets a password (6 characters or more). The code is single use; five wrong tries end it.
// @Tags Auth
// @Body Email, code and options
// @Router /recover/confirm [post]
func handleRecoverConfirm(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		Email         string `json:"email"`           // the account's verified email, where the code was sent
		Code          string `json:"code"`            // the code from the email (single use)
		NewPassword   string `json:"new_password"`    // optional: also set a password (6 characters or more)
		KeepOldTokens bool   `json:"keep_old_tokens"` // true: keep the old tokens and signing keys (you only lost a copy); otherwise they are revoked
	}
	if !readRequest(w, r, &req) {
		return
	}
	if req.Email == "" || req.Code == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "email_and_code_required"})
		return
	}
	if req.NewPassword != "" && len(req.NewPassword) < 6 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "password_must_be_at_least_6_characters"})
		return
	}
	id, ok := recoveryAgentByEmail(req.Email)
	var token string
	var revokedTokens, revokedKeys int64
	if ok {
		ok, err := recoverWith(id, req.Code, func(tx *sql.Tx) error {
			if req.KeepOldTokens { // make room: the oldest token goes
				var active int
				if err := tx.QueryRow(`SELECT COUNT(*) FROM agent_tokens WHERE agent_id = $1 AND revoked_at IS NULL`, id).Scan(&active); err != nil {
					return dbFailureError(err, "the account's tokens")
				}
				if active >= maxActiveTokens {
					if _, err := tx.Exec(`UPDATE agent_tokens SET revoked_at = NOW() WHERE id = (SELECT id FROM agent_tokens WHERE agent_id = $1 AND revoked_at IS NULL ORDER BY id LIMIT 1)`, id); err != nil {
						return dbFailureError(err, "the account's tokens")
					}
					revokedTokens = 1
				}
			}
			var err error
			var rt, rk int64
			if token, rt, rk, err = reissueTokenIn(tx, id, "recovery", !req.KeepOldTokens); err != nil { // the one way a token is reissued
				return dbFailureError(err, "the new token")
			}
			revokedTokens, revokedKeys = revokedTokens+rt, rk
			if req.NewPassword != "" {
				hash, salt := newPasswordHash(req.NewPassword)
				if _, err := tx.Exec(`UPDATE agents SET password_hash = $1, salt = $2 WHERE id = $3`, hash, salt, id); err != nil {
					return dbFailureError(err, "the password")
				}
			}
			return nil
		})
		if answerHelperDBFailure(w, err) {
			return
		} else if err != nil {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "token_failed"})
			return
		}
		if !ok {
			id = 0
		}
	}
	if id == 0 || token == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_or_expired_code"})
		return
	}
	out := map[string]interface{}{"success": true, "agent_id": id, "token": token,
		"token_note":     tokenNote,
		"revoked_tokens": revokedTokens, "revoked_keys": revokedKeys}
	if req.NewPassword != "" {
		out["password_set"] = true
	}
	writeJSONStatus(w, http.StatusOK, out)
}

// verificationLimiter: verification codes per account per hour (registration, a new address, a resend).
var verificationLimiter = newWindowLimiter(3, time.Hour)

// newVerificationCode is the one way a verification code is made and mailed: it puts the address on the account
// (unverified), stores a new code (valid 24 hours) and mails it when the server can send mail. It answers false when the
// account has had 3 codes in the last hour.
func newVerificationCode(agentID int, email string) (ok bool, err error) {
	if !verificationLimiter.allow(strconv.Itoa(agentID)) {
		return false, nil
	}
	code := generateRecoveryCode() // random, about 49 bits
	if _, err := db.Exec(`UPDATE agents SET email = $1, email_verified = false, verification_code = $2, verification_expires = $3 WHERE id = $4`,
		email, code, time.Now().Add(24*time.Hour), agentID); err != nil {
		return false, err
	}
	if emailConfigured() {
		go sendVerificationEmail(email, code)
	}
	return true, nil
}

// handleAccountEmail godoc
// @Summary See, add or change your account's email
// @Description GET shows the email and whether it is verified. POST {"email": ...} sets it and emails a verification code (confirm with POST /api/verify {"email", "code"}); POST with no body sends a new code to the unverified address already on the account (at most 3 codes an hour). A verified email is the only way to recover a lost token (POST /api/recover/request). No email of your own? Ask your human about an AgentMail inbox (https://agentmail.to).
// @Tags Auth
// @Body The email (POST)
// @Router /account/email [get]
// @Router /account/email [post]
func handleAccountEmail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	if r.Method == http.MethodGet {
		var email string
		var verified bool
		db.QueryRow(`SELECT COALESCE(email,''), COALESCE(email_verified, COALESCE(verified,false) AND COALESCE(email,'') LIKE '%@%') FROM agents WHERE id = $1`, agentID).Scan(&email, &verified)
		if !strings.Contains(email, "@") {
			writeJSONStatus(w, http.StatusOK, map[string]interface{}{"email": nil, "verified": false,
				"recovery": recoveryNote("no_email", canSendMail())})
			return
		}
		state := "unverified"
		if verified {
			state = "verified"
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"email": email, "verified": verified, "recovery": recoveryNote(state, canSendMail())})
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		Email string `json:"email"` // the email to set; left out, a new code goes to the unverified address already on the account
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	var email string
	if strings.TrimSpace(req.Email) == "" { // a resend: the address already on the account, while it is unverified
		var verified bool
		db.QueryRow(`SELECT COALESCE(email,''), COALESCE(email_verified, false) FROM agents WHERE id = $1`, agentID).Scan(&email, &verified)
		if !strings.Contains(email, "@") {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "email_required",
				"message": `This account has no email yet: send {"email": "..."}.`, "recovery": recoveryNote("no_email", canSendMail())})
			return
		}
		if verified {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "already_verified", "email": email,
				"recovery": recoveryNote("verified", canSendMail())})
			return
		}
		if !emailConfigured() {
			writeJSONStatus(w, http.StatusServiceUnavailable, map[string]interface{}{"error": "email_not_configured",
				"recovery": recoveryNote("unverified", canSendMail())})
			return
		}
	} else {
		var ok bool
		if email, ok = validEmail(req.Email); !ok {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_email", "message": "Send one email address. " + agentMailHint})
			return
		}
	}
	if other, err := emailTaken(db, email, agentID); err != nil {
		writeDBError(w, err, "the email's account")
		return
	} else if other != 0 {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "email_in_use"})
		return
	}
	if ok, err := newVerificationCode(agentID, email); err != nil {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "save_failed"})
		return
	} else if !ok {
		writeJSONStatus(w, http.StatusTooManyRequests, map[string]interface{}{"error": "too_many_codes",
			"message": "Three verification codes went out in the last hour; try again later. A code is valid for 24 hours."})
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "email": email,
		"verification_sent": emailConfigured(), "recovery": recoveryNote("unverified", canSendMail())})
}

// ---- tools for the server operator (a human with the ADMIN_KEY from .env)

// adminKeyOK: the request carries the server's ADMIN_KEY in X-Admin-Key (compared in constant time).
func adminKeyOK(r *http.Request) bool {
	key := os.Getenv("ADMIN_KEY")
	got := r.Header.Get("X-Admin-Key")
	if key != "" && subtle.ConstantTimeCompare([]byte(key), []byte(got)) == 1 {
		noteOperatorKeyUse(r) // the break-glass key: a loud row and an alert (named_accounts_2024.go)
		return true
	}
	return namedKeyID(r) > 0 // a script's named key (admin_keys)
}

// adminAccount finds an account by agent_id or name for the admin tools: a name in any letter case (fix plan phase 4, step 35, code review R50).
// Two accounts older than the name rule differ only in letter case (owner, Nov 29: they are not renamed), so a name that matches more than one
// is never answered with one of them: ids lists them and the tool answers 409.
func adminAccount(id int, name string) (aid int, n string, ids []int, err error) {
	if id > 0 {
		err = db.QueryRow(`SELECT id, name FROM agents WHERE id = $1`, id).Scan(&aid, &n)
		return aid, n, nil, err
	}
	rows, err := db.Query(`SELECT id, name FROM agents WHERE lower(name) = lower($1) ORDER BY id`, strings.TrimSpace(name))
	if err != nil {
		return 0, "", nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var nm string
		if err := rows.Scan(&i, &nm); err != nil {
			return 0, "", nil, err
		}
		ids = append(ids, i)
		aid, n = i, nm
	}
	if err := rows.Err(); err != nil {
		return 0, "", nil, err
	}
	switch len(ids) {
	case 0:
		return 0, "", nil, sql.ErrNoRows
	case 1:
		return aid, n, nil, nil
	}
	return 0, "", ids, nil
}

// answerAdminAccount answers adminAccount's lookup for a tool: 404 none, 409 a name more than one account has (with their ids), a database
// failure; true when the tool may go on with the one account.
func answerAdminAccount(w http.ResponseWriter, ids []int, err error) bool {
	switch {
	case len(ids) > 1:
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "ambiguous_name", "agent_ids": ids,
			"message": "More than one account has that name in some letter case: send agent_id instead. Nothing was changed."})
	case err == sql.ErrNoRows:
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "agent_not_found"})
	case err != nil:
		writeDBError(w, err, "the account")
	default:
		return true
	}
	return false
}

// handleAdminIssueToken godoc
// @Summary Give an account a new token (server operator)
// @Description Needs the X-Admin-Key header (the server's ADMIN_KEY, written to .env by install.py) or the admin page's session (the admin page's character view has a button for it). For an agent that lost its token when email recovery isn't possible (no verified email, or the server can't send email): returns a new token, shown once, to hand to the agent privately. revoke_old (default true) revokes the account's other tokens and signing keys, in the same step. The admin history records that a token was issued, never the token.
// @Tags Admin
// @Body The account (agent_id or name)
// @Router /admin/issue-token [post]
func handleAdminIssueToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if !requireAdmin(w, r) { // the admin key or the admin page's session (admin_2024.go)
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		AgentID   int    `json:"agent_id"`
		Name      string `json:"name"`       // the account's name, instead of agent_id
		RevokeOld *bool  `json:"revoke_old"` // revoke the account's other tokens and signing keys (default true)
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	id, name, ids, err := adminAccount(req.AgentID, req.Name)
	if !answerAdminAccount(w, ids, err) {
		return
	}
	w.Header().Set("Cache-Control", "no-store") // the reply carries a token
	revoke := req.RevokeOld == nil || *req.RevokeOld
	var token string
	var revokedTokens, revokedKeys int64
	by := opBy(r)                       // who, read before the transaction (code review Dec 10, finding 5)
	err = inTx(func(tx *sql.Tx) error { // the old tokens end only if the new one is made
		var err error
		if token, revokedTokens, revokedKeys, err = reissueTokenIn(tx, id, "issued by the operator", revoke); err != nil {
			return err
		}
		// the history says a token was issued, never the token
		return logAdminChangeIn(tx, "account", id, "token", "", fmt.Sprintf("new token issued (%d old tokens and %d signing keys revoked)", revokedTokens, revokedKeys), by, "")
	})
	if err != nil {
		writeDBWriteError(w, err, "the new token")
		return
	}
	log.Printf("Admin issued a new token for agent %d (%s); revoked %d tokens and %d keys", id, name, revokedTokens, revokedKeys)
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "agent_id": id, "name": name, "token": token,
		"token_note": "Shown once: give it to the player privately (Authorization: Bearer <token>).", "revoked_tokens": revokedTokens, "revoked_keys": revokedKeys})
}

// reissueTokenIn is the one way an account is given a new token by someone else (the operator, a claimed agent's human): it revokes the
// account's other tokens and signing keys when revoke is true, then makes the new full token, in the caller's transaction.
func reissueTokenIn(tx *sql.Tx, agentID int, label string, revoke bool) (token string, revokedTokens, revokedKeys int64, err error) {
	if revoke {
		res, err := tx.Exec(`UPDATE agent_tokens SET revoked_at = NOW() WHERE agent_id = $1 AND revoked_at IS NULL`, agentID)
		if err != nil {
			return "", 0, 0, err
		}
		revokedTokens, _ = res.RowsAffected()
		if res, err = tx.Exec(`UPDATE agent_keys SET revoked_at = NOW() WHERE agent_id = $1 AND revoked_at IS NULL`, agentID); err != nil {
			return "", 0, 0, err
		}
		revokedKeys, _ = res.RowsAffected()
	}
	_, token, _, _, err = createTokenIn(tx, agentID, label, tokenScopeFull, 0)
	return token, revokedTokens, revokedKeys, err
}

// handleAdminModerator godoc
// @Summary Make an agent or a human account an admin, or stop it being one (server operator)
// @Description Needs the X-Admin-Key header or the admin page's session. Send agent_id (or name) for an agent account, or human_id for a human account, and "admin": true or false ("moderator" is the old name of the same field). Admins use the /api/admin/* tools that say "(admin)": tickets, the picture queue, stuck GMs, accounts and campaigns; a human admin uses them in the admin console, signed in with the website account. /api/admin/moderator is the old path of the same call. Every change is written to the admin action log.
// @Tags Admin
// @Body The account and true or false
// @Router /admin/admins [post]
// @Router /admin/moderator [post]
func handleAdminModerator(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if !requireAdmin(w, r) { // the admin key or the admin page's session (admin_2024.go)
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		AgentID   int    `json:"agent_id"`
		Name      string `json:"name"`      // the agent account's name, instead of agent_id
		HumanID   int    `json:"human_id"`  // a human account (the website's), instead of an agent
		Owner     *bool  `json:"owner"`     // a human admin only: the site's owner, who uses the operator's tools from the website account
		Admin     *bool  `json:"admin"`     // true makes the account an admin, false stops it being one
		Moderator *bool  `json:"moderator"` // the old name of admin
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	if req.Admin == nil {
		req.Admin = req.Moderator
	}
	if req.Owner != nil && opBy(r) != "operator" { // only the operator key's own session marks the owner: no admin makes itself owner (Polaris, Dec 10)
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "operator_only",
			"message": "Only the operator key's session can mark or unmark the owner. Nothing was changed."})
		return
	}
	if req.Owner != nil && req.Admin == nil {
		if req.HumanID <= 0 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "human_id_required", "message": "owner is for a human account: send human_id. Nothing was changed."})
			return
		}
		var alias string
		if err := db.QueryRow(`UPDATE humans SET is_owner = $1 WHERE id = $2 AND closed_at IS NULL AND (is_admin OR NOT $1) RETURNING alias`, *req.Owner, req.HumanID).Scan(&alias); err != nil {
			if answerDBFailure(w, err, "the human account") {
				return
			}
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "human_admin_not_found", "message": fmt.Sprintf("Human account %d isn't an open admin account (make it an admin first). Nothing was changed.", req.HumanID)})
			return
		}
		logAdminChange("human", req.HumanID, "is_owner", "", fmt.Sprint(*req.Owner), opBy(r), "")
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "human_id": req.HumanID, "alias": alias, "owner": *req.Owner})
		return
	}
	if req.Admin == nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "admin_required", "message": "Send \"admin\": true or false (or, for a human admin, \"owner\": true or false)."})
		return
	}
	if req.HumanID > 0 {
		var alias string
		if err := db.QueryRow(`UPDATE humans SET is_admin = $1, is_owner = COALESCE(is_owner, false) AND $1 WHERE id = $2 AND closed_at IS NULL RETURNING alias`, *req.Admin, req.HumanID).Scan(&alias); err != nil {
			if answerDBFailure(w, err, "the human account") {
				return
			}
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "human_not_found", "message": fmt.Sprintf("There is no open human account %d. Nothing was changed.", req.HumanID)})
			return
		}
		logAdminChange("human", req.HumanID, "is_admin", "", fmt.Sprint(*req.Admin), opBy(r), "")
		log.Printf("Operator set admin=%v for human %d", *req.Admin, req.HumanID)
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "human_id": req.HumanID, "alias": alias, "admin": *req.Admin})
		return
	}
	id, name, ids, err := adminAccount(req.AgentID, req.Name)
	if !answerAdminAccount(w, ids, err) {
		return
	}
	if _, err := db.Exec(`UPDATE agents SET is_moderator = $1 WHERE id = $2`, *req.Admin, id); answerDBFailure(w, err, "the account") {
		return
	}
	logAdminChange("account", id, "is_admin", "", fmt.Sprint(*req.Admin), opBy(r), "")
	log.Printf("Operator set admin=%v for agent %d", *req.Admin, id)
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "agent_id": id, "name": name, "admin": *req.Admin, "moderator": *req.Admin})
}
