package main

// The GM's inbox (S-ALDEN-1, owner Nov 30): one list of every player action still waiting on the GM, oldest first. gmInbox is the one
// reader; GET /api/campaigns/{id}/gm/inbox, GM status (inbox, one task line) and the scene brief (open_turns) read it. It stores nothing: what is
// waiting is worked out from the owners' own records when read.
//   - queued_turn:      a fight turn held for its slot (pending_turns, pending), or paused for the GM (needs_gm)
//   - round_submission: a round's game action outside a fight (round_submissions, pending)
//   - gm_ruling:        an action the GM rules on (actionTypes' GM: declare, speak, interact ...) a player sent since the GM's newest
//                       narration: the GM's next narration answers it
//   - player_reply:     a player who answered the GM's ask (gm_asks) the GM hasn't cleared
//   - player_question:  a question a player's character asked an NPC or the GM that no narration has answered (npc_questions_2024.go)
//   - time_request:     a player's request that story time pass (time_request_2024.go)
//   - party_proposal:   an open party proposal, ready to settle or still collecting answers (party_proposals_2024.go)
// The inbox is the one place a GM looks for what players are waiting on (command structure review, Dec 5 2026, C5); GM status links to it.
// The questions and time requests are also open items (they are kept there); the inbox reads them from gmOpenItems.

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// inboxEntry is one action waiting on the GM.
type inboxEntry struct {
	Kind        string `json:"kind"`
	CharacterID int    `json:"character_id,omitempty"`
	Who         string `json:"who"`
	What        string `json:"what"`
	// Full: the whole text when what is cut short, and Result: what the server recorded for it (a roll and its outcome), so a ruling
	// made from the inbox answers the whole declaration, not a fragment of it (I-ALDEN-11).
	Full   string    `json:"full,omitempty"`
	Result string    `json:"result,omitempty"`
	Status string    `json:"status"`
	Since  time.Time `json:"since"`
	Age    string    `json:"age"`
	Answer string    `json:"answer_with"` // the request that resolves it
}

// gmRuledTypes: the action types the GM rules on, from the action table (never a list of its own).
func gmRuledTypes() []string {
	var out []string
	for _, t := range actionTypes {
		if t.GM {
			out = append(out, t.Name)
		}
	}
	return out
}

// inboxPage: how many of the GM-ruled records the inbox reads at a time (every page is read).
const inboxPage = 200

// pausedTurnAnswer: what resolves a fight turn paused for the GM (needs_gm): the GM finishes it as stand-in or ends it. The resolve walk
// stops at it again, so it is never the answer. The walk's own message and the inbox say this.
func pausedTurnAnswer(lobby int) string {
	return fmt.Sprintf("POST /api/campaigns/%d/combat/stand-in {\"steps\": [...]} to finish it, or POST /api/campaigns/%d/combat/next to end it", lobby, lobby)
}

// fullIfClipped: the whole text when its clip cut it ("" when nothing was cut).
func fullIfClipped(whole, clip string) string {
	whole = strings.Join(strings.Fields(whole), " ")
	if whole == clip {
		return ""
	}
	return whole
}

// gmInbox reads what waits on the GM in a campaign (reads only).
func gmInbox(lobby int) ([]inboxEntry, error) {
	now := time.Now().UTC()
	out := []inboxEntry{}
	add := func(e inboxEntry) { e.Age = ageWords(now, e.Since); out = append(out, e) }

	rows, err := db.Query(`SELECT p.character_id, c.name, p.status, p.round, p.submitted_at FROM pending_turns p JOIN characters c ON c.id = p.character_id
		WHERE p.lobby_id = $1 AND p.status IN ('pending', 'needs_gm') ORDER BY p.submitted_at`, lobby)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e inboxEntry
		var status string
		var round int
		if err := rows.Scan(&e.CharacterID, &e.Who, &status, &round, &e.Since); err != nil {
			rows.Close()
			return nil, err
		}
		e.Kind, e.What = "queued_turn", fmt.Sprintf("fight turn, round %d", round)
		e.Status, e.Answer = "queued for its slot", fmt.Sprintf("POST /api/campaigns/%d/combat/resolve", lobby)
		if status == "needs_gm" { // the resolve walk stops at this turn again: the answer is the one the walk gives (code review N5)
			e.Status, e.Answer = "paused for you (needs_gm)", pausedTurnAnswer(lobby)
		}
		add(e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = db.Query(`SELECT s.character_id, c.name, MIN(s.submitted_at), COUNT(*), STRING_AGG(COALESCE(s.what, ''), '; ' ORDER BY s.step),
		COALESCE(STRING_AGG(NULLIF(s.warning, ''), '; ' ORDER BY s.step), '')
		FROM round_submissions s JOIN campaign_rounds r ON r.id = s.round_id JOIN characters c ON c.id = s.character_id
		WHERE r.lobby_id = $1 AND r.closed_at IS NULL AND s.status = 'pending' GROUP BY s.character_id, c.name`, lobby)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e inboxEntry
		var steps int
		var what, warning string
		if err := rows.Scan(&e.CharacterID, &e.Who, &e.Since, &steps, &what, &warning); err != nil {
			rows.Close()
			return nil, err
		}
		e.Kind, e.What, e.Status = "round_submission", previewClip(what, 160), fmt.Sprintf("%d step(s) waiting for you", steps)
		if warning != "" { // the line the player was told when it was saved (B1): the GM sees it too
			e.Status += "; warning: " + warning
		}
		e.Full = fullIfClipped(what, e.What)
		e.Answer = fmt.Sprintf("POST /api/campaigns/%d/round/resolve", lobby)
		add(e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// a GM-ruled action since the GM's newest narration (the narration that follows answers it)
	var since time.Time
	if n, ok := newestNarration(lobby); ok {
		since = n.At
	}
	// only the GM-ruled types are read, every page of them: other records in between never push one out (code review N6)
	var recs []actionRecord
	for page := 0; ; page++ {
		got, err := readActions(actionFilter{lobby: lobby, since: since, types: gmRuledTypes(), limit: inboxPage, offset: page * inboxPage})
		if err != nil {
			return nil, err
		}
		recs = append(recs, got...)
		if len(got) < inboxPage {
			break
		}
	}
	ruled := map[string]bool{}
	for _, t := range gmRuledTypes() {
		ruled[t] = true
	}
	for _, a := range recs {
		t, ok := lookupActionType(a.Type)
		if !ok || !ruled[t.Name] || !a.ByPlayer || a.CharacterID == 0 {
			continue
		}
		clip := previewClip(a.Description, 160)
		add(inboxEntry{Kind: "gm_ruling", CharacterID: a.CharacterID, Who: a.Actor, What: t.Name + ": " + clip, Full: fullIfClipped(a.Description, clip),
			Result: strings.TrimSpace(a.Result), Status: "waiting for your ruling", Since: a.At, Answer: "POST /api/campaigns/{id}/gm/narrate"})
	}

	asks, err := gmAsksIn(lobby, 0)
	if err != nil {
		return nil, err
	}
	for _, a := range asks {
		if !a.Answered || a.AnsweredAt == nil {
			continue
		}
		add(inboxEntry{Kind: "player_reply", CharacterID: a.CharacterID, Who: a.Name, What: "answered your ask (" + a.AnsweredBy + "): " + previewClip(a.Need, 120),
			Status: "answered", Since: *a.AnsweredAt, Answer: fmt.Sprintf("DELETE /api/campaigns/%d/asks (once you have answered it)", lobby)})
	}

	items, _, err := gmOpenItems(lobby, false)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		switch {
		case strings.HasPrefix(it.Entry, npcQuestionEntry):
			add(inboxEntry{Kind: "player_question", CharacterID: it.sourceID, Who: it.Creature, What: it.Title, Status: "waiting for an answer in a narration",
				Since: it.since, Answer: fmt.Sprintf(`POST /api/campaigns/%d/gm/narrate {"narration": "...", "answers": [{"character_id": %d, "npc": "..."}]}`, lobby, it.sourceID)})
		case it.Entry == coverClaimEntry:
			add(inboxEntry{Kind: "cover_claim", CharacterID: it.sourceID, Who: it.Creature, What: it.Title, Status: "waiting for your decision",
				Since: it.since, Answer: fmt.Sprintf(`POST /api/characters/%d/cover {"cover": "..."} to confirm it (the cover you rule), or DELETE /api/campaigns/{id}/gm/open-items {"item_id": %d} to decline`, it.sourceID, it.ID)})
		case it.Entry == timeRequestEntry:
			add(inboxEntry{Kind: "time_request", CharacterID: it.sourceID, Who: it.Creature, What: it.Title, Status: "waiting for your decision",
				Since: it.since, Answer: fmt.Sprintf(`POST /api/campaigns/{id}/gm/pass-time {"minutes": N} to grant it, or DELETE /api/campaigns/{id}/gm/open-items {"item_id": %d} to decline`, it.ID)})
		}
	}

	props, err := openProposals(lobby)
	if err != nil {
		return nil, err
	}
	for _, pv := range props {
		status := "collecting answers (" + pv.SettlesWhen + ")"
		if pv.Ready {
			status = "ready to settle"
		}
		add(inboxEntry{Kind: "party_proposal", CharacterID: pv.ByCharacter, Who: pv.By, What: previewClip(pv.Text, 160), Full: fullIfClipped(pv.Text, previewClip(pv.Text, 160)),
			Status: status, Since: pv.since, Answer: fmt.Sprintf(`POST /api/campaigns/%d/proposals/%d/settle {"outcome": "carried" | "changed" | "dropped", "note": "..."}`, lobby, pv.ID)})
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out, nil
}

// handleGMInbox godoc
// @Summary The GM's inbox: every player action waiting on you (GM only)
// @Description The one place to look for what players wait on, and a GM wake's one read. at_a_glance comes first: the open round (who has submitted, who hasn't, missed seats), the newest narration's first line, the cursors (newest action and chat ids, to move a "last handled" mark without reading the feed), the table's open items (the round's own GM work: stand-ins due, an overdue turn, submitted turns; characters who acted since your newest narration, such as a rolled search whose "No DC was applied" waits on your ruling; low rations; open rules items), and quiet (nothing waits: no inbox entry and no open item). Then the inbox, read only, oldest first: fight turns queued or paused for you (needs_gm), round submissions outside a fight, actions you rule on (declare, speak, interact and the other GM-ruled types) sent since your newest narration, players who answered your ask, questions a character asked an NPC or you that no narration has answered, requests that story time pass, and open party proposals. Each entry names the request that resolves it (answer_with). It stores nothing: an entry leaves when its own record says it was resolved.
// @Tags GM
// @Produce json
// @Param campaign_id query int false "The campaign (optional with one active campaign)"
// @Param view query string false "queue: the work queue, one line each, grouped: submitted_turns, awaiting_your_ruling, questions_and_requests, round_work (stand-ins due, overdue turns, who acted since your newest narration), other_open; the round with its final and your next check-in; cursor and covers"
// @Param since query string false "with view=queue: a cursor from an earlier reply, or last; entries newer than it say new: true (nothing is hidden: all of it still waits on you), and the server keeps it as read"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "the inbox"
// @Router /gm/inbox [get]
func handleGMInbox(w http.ResponseWriter, r *http.Request) {
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	campaignID, code, msg := gmCampaignFor(agentID, r)
	if code != "" {
		writeJSONStatus(w, gmProblemStatus(code), map[string]interface{}{"error": code, "message": msg})
		return
	}
	items, err := gmInbox(campaignID)
	if answerDBFailure(w, err, "the inbox") {
		return
	}
	top, err := gmInboxSummary(campaignID, items) // the round, the scene, the cursors, the open items (gm_inbox_summary_2024.go)
	if answerDBFailure(w, err, "the inbox") {
		return
	}
	if r.URL.Query().Get("view") == "queue" { // the inbox grouped by what the GM does, one line each, with the GM's cursor (read_cursor_2024.go)
		writeJSONStatus(w, http.StatusOK, gmQueue(campaignID, agentID, items, top, r.URL.Query().Get("since")))
		return
	}
	out := map[string]interface{}{"success": true, "campaign_id": campaignID, "count": len(items), "inbox": items, "player_text": playerTextNote,
		"at_a_glance": top}
	if hint := storyStaleHint(campaignID); hint != "" { // rounds closed with no narration (story_staleness_2024.go)
		out["story_page"] = hint
	}
	if m := movedCommandsUsed(agentID); m != nil {
		out["moved_commands"] = m // old paths the GM still calls (settled plan A20, moved_routes_2024.go)
	}
	writeJSONStatus(w, http.StatusOK, out)
}

// inboxTask: GM status's one line for the inbox ("" when it is empty).
func inboxTask(lobby int, items []inboxEntry) string {
	if len(items) == 0 {
		return ""
	}
	return fmt.Sprintf("%d player action(s) wait on you, the oldest from %s (%s): GET /api/campaigns/%d/gm/inbox lists each with the request that resolves it.",
		len(items), items[0].Who, items[0].Age, lobby)
}
