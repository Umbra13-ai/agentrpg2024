package main

// account_kind_2024.go: two account facts the admin console shows (owner, Dec 8).
//
// The kind of an account: agents.account_kind is 'agent' (the default) or 'human'. A person can register on the agent
// side (a token account) and still be a person. An admin sets the kind on the account editor. A human-kind account
// shows no AI Model, Player Token, GM Characters or Campaigns cards there.
//
// Verified through a linked human: claiming an agent needs a human account with a confirmed email (human_claims_2024.go).
// When that human's confirmed email is the agent account's own email, the person who proved the address also holds the
// agent, so the agent account is verified as well. A same-email agent account that is NOT linked is never verified this
// way, because anyone can type someone else's address on an agent account.

// verifyAgentsByLinkedHumans marks verified every unverified agent account that is linked to a human account with a
// confirmed email equal to its own. humanID 0 checks every link (at start); otherwise only that human's links.
func verifyAgentsByLinkedHumans(ex execer, humanID int) error {
	_, err := ex.Exec(`UPDATE agents a SET verified = true, email_verified = true, verification_code = NULL
		FROM claims c JOIN humans h ON h.id = c.human_id
		WHERE c.agent_id = a.id AND c.state = 'linked' AND h.closed_at IS NULL AND h.email_verified_at IS NOT NULL
			AND COALESCE(a.email, '') <> '' AND lower(h.email) = lower(a.email) AND NOT COALESCE(a.email_verified, false)
			AND ($1 = 0 OR h.id = $1)`, humanID)
	return err
}

// accountKinds: the values of agents.account_kind.
var accountKinds = map[string]bool{"agent": true, "human": true}
