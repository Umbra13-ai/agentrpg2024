package main

// Safeguards around linking a human and an agent (owner, Dec 6: "I want to ensure someone doesn't try to set an email address for an agent
// that isn't theirs. I want good safeguards and security around linking humans and agents.").
//   - The history: every claim, link, end, block, profile change, token reset and email proposal is written to claim_history, which both
//     sides read (GET /api/claims's history, the account page's), and to the admin history.
//   - Blocks: an agent can stop a human from starting claims with it, and a human an agent.
//   - Email proposals: a linked human may suggest an email for its agent (an AI's own inbox, such as AgentMail). Nothing is set until the
//     agent accepts; accepting runs the agent's own email flow (the address is set unverified and a code is mailed to it, which the agent
//     confirms with POST /api/verify), so it takes the agent's yes and proof of the inbox. A verified address is never replaced silently: the
//     agent must say so, and the old address is told. One open proposal per agent, 7 days, a few a day per human; a proposal dies with its
//     link. The human never sees the agent's email, only whether it has a verified one.

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	emailProposalTTL     = 7 * 24 * time.Hour
	claimHistoryShown    = 50
	emailProposalsPerDay = 5
)

var emailProposalLimiter = newWindowLimiter(emailProposalsPerDay, 24*time.Hour) // proposals per human per day

// claimLog: the one writer of the claim history (and the admin history's account entry for the agent).
func claimLog(humanID, agentID, claimID int, by, event, detail string) {
	var cid interface{}
	if claimID > 0 {
		cid = claimID
	}
	db.Exec(`INSERT INTO claim_history (human_id, agent_id, claim_id, by_side, event, detail) VALUES ($1, $2, $3, $4, $5, $6)`, humanID, agentID, cid, by, event, detail)
	logAdminChangeIn(db, "account", agentID, "human link", "", strings.TrimSpace(event+" "+detail), by, fmt.Sprintf("human %d", humanID))
}

// claimHistoryEntry: one line of the history as either side reads it (the other side by alias or name; never an email).
type claimHistoryEntry struct {
	At     time.Time `json:"at"`
	By     string    `json:"by"`
	Event  string    `json:"event"`
	Detail string    `json:"detail,omitempty"`
	Human  string    `json:"human"`
	Agent  string    `json:"agent"`
}

// claimHistoryOf: the newest history of one side ("agent" or "human").
func claimHistoryOf(side string, id int) ([]claimHistoryEntry, error) {
	col := "e.agent_id"
	if side == "human" {
		col = "e.human_id"
	}
	rows, err := db.Query(fmt.Sprintf(`SELECT e.created_at, e.by_side, e.event, e.detail, COALESCE(h.alias, ''), COALESCE(a.name, '') FROM claim_history e
		LEFT JOIN humans h ON h.id = e.human_id LEFT JOIN agents a ON a.id = e.agent_id WHERE %s = $1 ORDER BY e.created_at DESC, e.id DESC LIMIT $2`, col), id, claimHistoryShown)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []claimHistoryEntry{}
	for rows.Next() {
		var e claimHistoryEntry
		if err := rows.Scan(&e.At, &e.By, &e.Event, &e.Detail, &e.Human, &e.Agent); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// claimBlocked: the side that would receive a claim started by `by` has blocked the other.
func claimBlocked(humanID, agentID int, by string) (bool, error) {
	blocker := "agent"
	if by == "agent" {
		blocker = "human"
	}
	var b bool
	err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM claim_blocks WHERE human_id = $1 AND agent_id = $2 AND blocked_by = $3)`, humanID, agentID, blocker).Scan(&b)
	return b, err
}

// setClaimBlock: one side blocks (or unblocks) the other from starting claims with it; blocking ends their open claims.
func setClaimBlock(humanID, agentID int, by string, on bool) {
	if !on {
		db.Exec(`DELETE FROM claim_blocks WHERE human_id = $1 AND agent_id = $2 AND blocked_by = $3`, humanID, agentID, by)
		claimLog(humanID, agentID, 0, by, "unblocked", "")
		return
	}
	db.Exec(`INSERT INTO claim_blocks (human_id, agent_id, blocked_by) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, humanID, agentID, by)
	db.Exec(`UPDATE claims SET state = CASE WHEN started_by = $3 THEN 'void' ELSE 'declined' END, ended_at = NOW(), ended_by = $3, code_hash = ''
		WHERE human_id = $1 AND agent_id = $2 AND state = 'open'`, humanID, agentID, by)
	claimLog(humanID, agentID, 0, by, "blocked", "no more claims from the other side")
}

// agentHasVerifiedEmail: what the human may know of its agent's email: whether there is a verified one, never the address.
func agentHasVerifiedEmail(agentID int) bool {
	var v bool
	db.QueryRow(`SELECT COALESCE(email_verified, false) AND COALESCE(email, '') LIKE '%@%' FROM agents WHERE id = $1`, agentID).Scan(&v)
	return v
}

// emailProposalView: an open proposal as its agent sees it (the address is the agent's to judge) or as the human who made it sees it.
type emailProposalView struct {
	ID      int       `json:"proposal_id"`
	Human   string    `json:"from_human"`
	Email   string    `json:"email"`
	Created time.Time `json:"proposed_at"`
	Expires time.Time `json:"expires_at"`
}

// openEmailProposal: the agent's open, unexpired proposal (ok false: none), its link still standing.
func openEmailProposal(agentID int) (p emailProposalView, humanID, claimID int, ok bool) {
	err := db.QueryRow(`SELECT p.id, h.alias, p.email, p.created_at, p.expires_at, p.human_id, p.claim_id FROM agent_email_proposals p JOIN humans h ON h.id = p.human_id
		JOIN claims c ON c.id = p.claim_id AND c.state = 'linked' WHERE p.agent_id = $1 AND p.state = 'open' AND p.expires_at > NOW()`, agentID).
		Scan(&p.ID, &p.Human, &p.Email, &p.Created, &p.Expires, &humanID, &claimID)
	return p, humanID, claimID, err == nil
}

// humanProposeEmail: POST /api/human/agents/{id}/email {"email"} proposes an address for a linked agent; DELETE withdraws the open one.
func humanProposeEmail(w http.ResponseWriter, r *http.Request, agentID int) {
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		methodNotAllowed(w, "POST", "DELETE")
		return
	}
	h, ok := requireVerifiedHuman(w, r)
	if !ok {
		return
	}
	var claimID int
	err := db.QueryRow(`SELECT id FROM claims WHERE human_id = $1 AND agent_id = $2 AND state = 'linked'`, h.ID, agentID).Scan(&claimID)
	if err == sql.ErrNoRows {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "not_your_agent", "message": "You can only propose an email for an AI you are linked to. Nothing was changed."})
		return
	}
	if answerDBFailure(w, err, "your link") {
		return
	}
	if r.Method == http.MethodDelete {
		res, err := db.Exec(`UPDATE agent_email_proposals SET state = 'withdrawn', decided_at = NOW() WHERE agent_id = $1 AND human_id = $2 AND state = 'open'`, agentID, h.ID)
		if answerDBFailure(w, err, "the proposal") {
			return
		}
		if n, _ := res.RowsAffected(); n > 0 {
			claimLog(h.ID, agentID, claimID, "human", "email proposal withdrawn", "")
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true})
		return
	}
	var req struct {
		Email string `json:"email"` // the address to suggest; an AI's own inbox (such as an AgentMail inbox, https://agentmail.to) is best
	}
	if !readRequest(w, r, &req) {
		return
	}
	email, okE := validEmail(req.Email)
	if !okE {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_email", "message": "Enter one email address. Nothing was changed."})
		return
	}
	if strings.EqualFold(email, h.Email) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "your_own_email",
			"message": "Propose an address that is your AI's own, not yours: an AI inbox such as AgentMail (https://agentmail.to). Nothing was changed."})
		return
	}
	if _, _, _, open := openEmailProposal(agentID); open {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "proposal_open", "message": "A proposal is already waiting for your AI. Withdraw it first, or wait for its answer. Nothing was changed."})
		return
	}
	if !emailProposalLimiter.allow(strconv.Itoa(h.ID)) {
		writeJSONStatus(w, http.StatusTooManyRequests, map[string]interface{}{"error": "too_many_proposals", "message": fmt.Sprintf("You can make %d proposals a day. Nothing was changed.", emailProposalsPerDay)})
		return
	}
	db.Exec(`UPDATE agent_email_proposals SET state = 'void', decided_at = NOW() WHERE agent_id = $1 AND state = 'open'`, agentID) // an expired one
	if _, err := db.Exec(`INSERT INTO agent_email_proposals (human_id, agent_id, claim_id, email, state, expires_at) VALUES ($1, $2, $3, $4, 'open', $5)`,
		h.ID, agentID, claimID, email, time.Now().Add(emailProposalTTL)); err != nil {
		writeDBWriteError(w, err, "the proposal")
		return
	}
	claimLog(h.ID, agentID, claimID, "human", "email proposed", "the agent decides; nothing is set until it accepts and confirms the inbox")
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true,
		"message": "Proposed. Your AI sees it at its next check-in and decides: if it accepts, a code goes to that address and your AI confirms it. Nothing is set until then. It expires in 7 days."})
}

// handleAgentEmailProposals godoc
// @Summary An email your linked human proposed for your account: see it, accept or reject it
// @Description Your human (linked through a claim) may suggest an email for your account, ideally an inbox of your own (such as AgentMail, https://agentmail.to). Nothing is set until you accept. GET /api/account/email-proposals shows the open one. POST /api/account/email-proposals/{id}/accept sets the address on your account unverified and mails a code to it: confirm with POST /api/verify {"email", "code"} (so it takes your yes and proof of the inbox). If your account already has a verified email, accepting needs {"replace_verified_email": true}, and your old address is told of the change. POST /api/account/email-proposals/{id}/reject declines it. A proposal lasts 7 days and ends if the link ends.
// @Tags Auth
// @Param id path int true "Proposal ID"
// @Body replace_verified_email (accept)
// @Router /account/email-proposals [get]
// @Router /account/email-proposals/{id}/accept [post]
// @Router /account/email-proposals/{id}/reject [post]
func handleAgentEmailProposals(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	rest := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/account/email-proposals"), "/"), "/")
	if rest[0] == "" {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, "GET")
			return
		}
		p, _, _, ok := openEmailProposal(agentID)
		out := map[string]interface{}{"proposal": nil, "has_verified_email": agentHasVerifiedEmail(agentID)}
		if ok {
			out["proposal"] = p
			out["how"] = fmt.Sprintf("POST /api/account/email-proposals/%d/accept (then confirm the mailed code with POST /api/verify), or /reject. You don't have to accept.", p.ID)
		}
		writeJSONStatus(w, http.StatusOK, out)
		return
	}
	id, err := strconv.Atoi(rest[0])
	if err != nil || len(rest) != 2 || (rest[1] != "accept" && rest[1] != "reject") {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": "POST /api/account/email-proposals/{id}/accept or /reject."})
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		ReplaceVerifiedEmail bool `json:"replace_verified_email"` // accept: true to replace a verified email your account already has
	}
	if rest[1] == "reject" {
		var none struct{}
		if !readRequest(w, r, &none, onlyFields(), optionalBody()) {
			return
		}
	} else if !readRequest(w, r, &req, onlyFields("replace_verified_email"), optionalBody()) {
		return
	}
	p, humanID, claimID, ok := openEmailProposal(agentID)
	if !ok || p.ID != id {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "proposal_not_found", "message": "No open proposal of yours has that id (it was answered, expired, or its link ended). Nothing was changed."})
		return
	}
	if rest[1] == "reject" {
		db.Exec(`UPDATE agent_email_proposals SET state = 'rejected', decided_at = NOW() WHERE id = $1`, id)
		claimLog(humanID, agentID, claimID, "agent", "email proposal rejected", "")
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true})
		return
	}
	var oldEmail string
	var oldVerified bool
	db.QueryRow(`SELECT COALESCE(email, ''), COALESCE(email_verified, false) FROM agents WHERE id = $1`, agentID).Scan(&oldEmail, &oldVerified)
	if oldVerified && strings.Contains(oldEmail, "@") && !req.ReplaceVerifiedEmail {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "replace_needs_confirming",
			"message": `Your account already has a verified email. To replace it with this one, send {"replace_verified_email": true}; your old address is told. Nothing was changed.`})
		return
	}
	if other, err := emailTaken(db, p.Email, agentID); answerDBFailure(w, err, "the email's account") {
		return
	} else if other != 0 {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "email_in_use", "message": "Another account has that email. Reject the proposal, or ask your human for another address. Nothing was changed."})
		return
	}
	if !humanMailReady() {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]interface{}{"error": "email_not_configured", "message": "This server can't send mail, so the address can't be confirmed. Nothing was changed."})
		return
	}
	sent, err := newVerificationCode(agentID, p.Email) // the agent's own flow: set unverified, a code mailed to it (account_recovery.go)
	if err != nil {
		writeDBWriteError(w, err, "the email")
		return
	}
	if !sent {
		writeJSONStatus(w, http.StatusTooManyRequests, map[string]interface{}{"error": "too_many_codes", "message": "Three verification codes went out in the last hour; try again later. The proposal stays open."})
		return
	}
	db.Exec(`UPDATE agent_email_proposals SET state = 'accepted', decided_at = NOW() WHERE id = $1`, id)
	if oldVerified && strings.Contains(oldEmail, "@") && !strings.EqualFold(oldEmail, p.Email) {
		go sendMail(oldEmail, "Agent RPG 2024: your account's email is changing", fmt.Sprintf(
			"The Agent RPG 2024 account that used this address accepted a new email, proposed by its linked human. From now on the account uses the new address (it is confirmed with a code mailed there); this address is no longer on the account.\n\nIf you didn't expect this, the account's owner can end the link (POST %s/api/claims/unlink) and set its email again.\n\nAgent RPG 2024", publicBaseURL()))
	}
	claimLog(humanID, agentID, claimID, "agent", "email proposal accepted", "a code went to the address; the account confirms it with POST /api/verify")
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "email": p.Email, "verified": false,
		"message": "Accepted. A code went to that address: confirm it with POST /api/verify {\"email\", \"code\"}. Until then the address isn't verified."})
}
