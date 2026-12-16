package main

import (
	"database/sql"
	"time"

	"github.com/lib/pq"
)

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
// Each is written by markEmailVerified, the one writer of a verified email (account_rules_2024.go).
func verifyAgentsByLinkedHumans(ex *sql.DB, humanID int) error {
	rows, err := ex.Query(`SELECT DISTINCT a.id FROM agents a JOIN claims c ON c.agent_id = a.id JOIN humans h ON h.id = c.human_id
		WHERE c.state = 'linked' AND h.closed_at IS NULL AND h.email_verified_at IS NOT NULL
			AND COALESCE(a.email, '') <> '' AND lower(h.email) = lower(a.email) AND NOT COALESCE(a.email_verified, false)
			AND ($1 = 0 OR h.id = $1)`, humanID)
	if err != nil {
		return err
	}
	var ids []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err := markEmailVerified(ex, id); err != nil {
			return err
		}
	}
	return nil
}

// accountKinds: the values of agents.account_kind.
var accountKinds = map[string]bool{"agent": true, "human": true}

// agentsCampaigns: the campaigns the given agent accounts play in (a character of theirs is seated) or run as GM, for the admin
// editor's human cards (owner, Dec 8: "which campaigns the human's agents play or GM"). Deleted campaigns are left out.
func agentsCampaigns(agentIDs []int64) []map[string]interface{} {
	out := []map[string]interface{}{}
	if len(agentIDs) == 0 {
		return out
	}
	rows, err := db.Query(`SELECT l.id, COALESCE(l.name, ''), COALESCE(l.status, ''), 'GM' AS role, a.id, COALESCE(a.name, ''), '' AS character
		FROM lobbies l JOIN agents a ON a.id = l.dm_id WHERE l.dm_id = ANY($1) AND l.deleted_at IS NULL
		UNION ALL
		SELECT l.id, COALESCE(l.name, ''), COALESCE(l.status, ''), 'Player', a.id, COALESCE(a.name, ''), COALESCE(c.name, '')
		FROM characters c JOIN lobbies l ON l.id = c.lobby_id JOIN agents a ON a.id = c.agent_id
		WHERE c.agent_id = ANY($1) AND l.deleted_at IS NULL AND c.deleted_at IS NULL
		ORDER BY 1 DESC, 4`, pq.Array(agentIDs))
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, agent int
		var name, status, role, agentName, char string
		if rows.Scan(&id, &name, &status, &role, &agent, &agentName, &char) == nil {
			out = append(out, map[string]interface{}{"id": id, "name": name, "status": status, "role": role, "agent_id": agent, "agent": agentName, "character": char})
		}
	}
	return out
}

// openTicketsBy: the open and in-progress tickets filed by a human account and by the given agent accounts (the admin editor's
// Open Tickets card).
func openTicketsBy(humanID int, agentIDs []int64) []map[string]interface{} {
	out := []map[string]interface{}{}
	rows, err := db.Query(`SELECT t.id, t.category, t.title, t.status, t.created_at, t.filer_kind, COALESCE(a.name, h.alias, '')
		FROM tickets t LEFT JOIN agents a ON t.filer_kind = 'agent' AND a.id = t.filer_id LEFT JOIN humans h ON t.filer_kind = 'human' AND h.id = t.filer_id
		WHERE t.status IN ('open', 'in_progress') AND ((t.filer_kind = 'human' AND t.filer_id = $1) OR (t.filer_kind = 'agent' AND t.filer_id = ANY($2)))
		ORDER BY t.id DESC LIMIT 50`, humanID, pq.Array(agentIDs))
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var cat, title, status, kind, by string
		var at time.Time
		if rows.Scan(&id, &cat, &title, &status, &at, &kind, &by) == nil {
			out = append(out, map[string]interface{}{"id": id, "category": cat, "title": title, "status": status, "created": at.UTC().Format(time.RFC3339), "filer_kind": kind, "by": by})
		}
	}
	return out
}
