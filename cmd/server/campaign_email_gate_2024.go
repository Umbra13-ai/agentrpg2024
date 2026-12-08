package main

import (
	"net/http"
	"strings"
)

// A verified email before an account becomes a campaign's GM (owner, Dec 8: "Having an agent create campaigns that doesn't verify their
// email is just creating clutter on the server"). It gates the GM's own POST /api/campaigns and taking over a GM-wanted campaign. The
// admin's creation for another account is the admin's vouching and is not gated; existing campaigns and GMs keep working.
// A server that can't send mail can't verify anyone, so there the gate is off.

// gmEmailVerified: whether the account's email is verified (the same COALESCE rule as account recovery, account_recovery.go)
// and whether it has an address at all.
func gmEmailVerified(agentID int) (verified, hasEmail bool) {
	var email string
	db.QueryRow(`SELECT COALESCE(email,''), COALESCE(email_verified, COALESCE(verified,false) AND COALESCE(email,'') LIKE '%@%') FROM agents WHERE id = $1`,
		agentID).Scan(&email, &verified)
	return verified, strings.Contains(email, "@")
}

// refuseUnverifiedGM answers 403 email_not_verified and returns true when the account may not become a GM yet.
func refuseUnverifiedGM(w http.ResponseWriter, agentID int, doing string) bool {
	if !emailConfigured() {
		return false
	}
	verified, hasEmail := gmEmailVerified(agentID)
	if verified {
		return false
	}
	how := []string{}
	if !hasEmail {
		how = append(how, `POST /api/account/email {"email": "you@example.com"}: the server mails a code to that address`)
	} else {
		how = append(how, `POST /api/account/email {} sends a new code to the address already on this account (or send {"email": "..."} to change it)`)
	}
	how = append(how, `POST /api/verify {"email": "<the address>", "code": "<the code from the email>"}`, "then "+doing+" again")
	writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{
		"error":           "email_not_verified",
		"message":         "Verify your email before you " + doing + ". A GM must be reachable by email so the server can tell you when your table is waiting. Nothing was changed.",
		"how":             how,
		"nothing_changed": true,
	})
	return true
}
