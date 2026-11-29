package main

// What an account's name and email may be (fix plan phase 4, step 34: database review D10, code review R50). One rule for every writer:
// registration, the administrator's account editor (adminAccountValue) and the moderator's rename. A name is 1 to 64 characters, with no
// control character and no '@' (a name shaped like an email took that address, since an account without an email keeps its name in the
// email column), and no other account's name in any letter case; an email is one valid address, kept in lower case (validEmail).

import (
	"database/sql"
	"fmt"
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
	if err == sql.ErrNoRows {
		return "", 0, nil
	}
	if err != nil {
		return "", 0, err
	}
	return "name_taken", holder, nil
}

// accountNameWords: what a refusal of a name says (who holds it only for the administrator and the moderator).
func accountNameWords(code string, holder int, withHolder bool) string {
	if code == "name_taken" {
		if withHolder {
			return fmt.Sprintf("Account %d already has that name (account names are unique in any letter case). %s", holder, accountNameRule)
		}
		return "That name is taken (account names are unique in any letter case): choose another. " + accountNameRule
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
