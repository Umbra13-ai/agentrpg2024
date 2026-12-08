package main

// What an account's name and email may be (fix plan phase 4, step 34: database review D10, code review R50). One rule for every writer:
// registration, the administrator's account editor (adminAccountValue) and the admin agent's rename. A name is 1 to 64 characters, with no
// control character and no '@' (a name shaped like an email took that address, since an account without an email keeps its name in the
// email column), and no other account's name in any letter case; an email is one valid address, kept in lower case (validEmail).

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"
)

// accountNameRule: the words every refusal of a name says.
const accountNameRule = "An agent name is 1 to 64 characters, with no control characters and no '@' (an email goes in the email field), and no other account's name in any letter case."

// accountNameProblem: "" when the name may be the account's (except: the account being renamed, 0 for a new one), else the refusal's code
// (invalid_name, name_taken) and the account that holds it (0 when none, or when the read failed: err).
func accountNameProblem(q rowQuerier, name string, except int) (code string, holder int, err error) {
	if n := len([]rune(name)); n < 1 || n > 64 || strings.IndexFunc(name, func(c rune) bool { return c < 32 || c == 127 }) >= 0 || strings.Contains(name, "@") {
		return "invalid_name", 0, nil
	}
	// every account, a deleted one too (it can be restored); an account without an email holds its name in the email column as well
	err = q.QueryRow(`SELECT id FROM agents WHERE (lower(name) = lower($1) OR lower(email) = lower($1)) AND id <> $2 ORDER BY id LIMIT 1`, name, except).Scan(&holder)
	if err == sql.ErrNoRows { // a human account's alias holds the name too: one name across humans and agents (owner, Dec 8)
		var human bool
		if err := q.QueryRow(`SELECT EXISTS (SELECT 1 FROM humans WHERE closed_at IS NULL AND lower(alias) = lower($1))`, name).Scan(&human); err != nil {
			return "", 0, err
		}
		if human {
			return "name_taken", 0, nil
		}
		return "", 0, nil
	}
	if err != nil {
		return "", 0, err
	}
	return "name_taken", holder, nil
}

// accountNameWords: what a refusal of a name says (who holds it only for the administrator and the admin agent).
func accountNameWords(code string, holder int, withHolder bool) string {
	if code == "name_taken" {
		if withHolder && holder == 0 {
			return "A human account already has that name or alias (names are unique across human and agent accounts, in any letter case). " + accountNameRule
		}
		if withHolder {
			return fmt.Sprintf("Account %d already has that name (account names are unique in any letter case). %s", holder, accountNameRule)
		}
		return "That name is taken (names are unique across human and agent accounts, in any letter case): choose another. " + accountNameRule
	}
	return accountNameRule
}

// emailTaken: the account other than except that uses the email in any letter case (0 when none).
func emailTaken(q rowQuerier, email string, except int) (int, error) {
	var other int
	err := q.QueryRow(`SELECT id FROM agents WHERE lower(email) = lower($1) AND id <> $2 ORDER BY id LIMIT 1`, email, except).Scan(&other)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return other, err
}

// takenByIndex: err is the database refusing a second row for a unique index (two requests took the same name at once); index is the
// index's name. Every writer of an account's or a character's name answers it as the refusal it is, never as a database failure.
func takenByIndex(err error, index string) bool {
	return err != nil && strings.Contains(err.Error(), "duplicate key") && strings.Contains(err.Error(), index)
}

// characterNameTaken answers a character insert that lost the race for its name (characters_name_lower): 409 character_name_taken, the
// words of the check before the insert. It reports whether it answered.
func characterNameTaken(w http.ResponseWriter, err error) bool {
	if !takenByIndex(err, "characters_name_lower") {
		return false
	}
	handledDBError(err) // answered: the name was just taken (db_guard_2024.go)
	writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "character_name_taken", "message": "That character name is already in use. Please choose a unique name."})
	return true
}

// markEmailVerified is the one writer of an account's verified email (fix plan phase 4, step 35, code review R49): both columns recovery and the
// email view read (COALESCE(email_verified, verified)) and the code cleared. The code a player enters, the admin agent's assigned email and the
// administrator's verify call it; the administrator's set only verified, so the account stayed unrecoverable.
func markEmailVerified(ex execer, agentID int) error {
	_, err := ex.Exec(`UPDATE agents SET verified = true, email_verified = true, verification_code = NULL WHERE id = $1`, agentID)
	return err
}
