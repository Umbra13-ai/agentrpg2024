package main

// The GM's inbox (S-COR-1, owner Nov 30): one list of every player action still waiting on the GM, oldest first. gmInbox is the one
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
	"encoding/json"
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
	// made from the inbox answers the whole declaration, not a fragment of it (I-COR-11).
	Full   string    `json:"full,omitempty"`
	Result string    `json:"result,omitempty"`
	Status string    `json:"status"`
	Since  time.Time `json:"since"`
	Age    string    `json:"age"`
	Answer string    `json:"answer_with"` // the request that resolves it
	// ActionID: a player's turn's id, for a review (gm/narrate or gm/review: reviews [{"action_id": N, "how": ...}]; beats_2024.go)
	ActionID int `json:"action_id,omitempty"`
	// WaitingOn: "players" for a party proposal still collecting the players' answers: listed so the GM sees it, never counted as the
	// GM's work (I-COR-23, Dec 12): gmWork leaves it out of every count, oldest-item line, alert and the health clock.
	WaitingOn string `json:"waiting_on,omitempty"`
	// Held: a proposal held under the every-player rule, and whom it waits on ("held: waiting on Bram, covered by stand-in"): a held
	// choice, never the GM's work or a stall (decision_rule_2024.go)
	Held string `json:"held,omitempty"`
	// Group: what the GM does about it, from inboxGroupOf (the one owner): questions_and_requests, awaiting_your_ruling,
	// submitted_turns, seen_and_routine or waiting_on_players.
	Group string `json:"group"`
	// Also: what a player's turn holds open besides its review (a question it asked, a cover claim, a check's DC), each with the request
	// that answers it. The turn is listed once, under the most urgent of them (story-flow plan stage 3).
	Also     []inboxObligation `json:"also,omitempty"`
	noRuling bool              // the player's hint: no ruling needed (no_ruling_needed)
	stood    bool              // it ran from a round submission the GM let stand: it needs a narration, never a ruling
}

// inboxObligation: one thing a turn holds open for the GM besides its review. Each keeps its own age and its own answer: answering a
// question leaves a check open, and reviewing the turn leaves its question open (the inbox then lists the question on its own).
type inboxObligation struct {
	Kind   string    `json:"kind"`         // question, cover_claim, check or reply (a reply the GM marked due when resolving the turn)
	ID     int       `json:"id,omitempty"` // the open item's id (a question, a cover claim)
	What   string    `json:"what"`
	Since  time.Time `json:"since"`
	Age    string    `json:"age"`
	Answer string    `json:"answer_with"`
}

// The inbox's groups (story-flow plan stage 3), most urgent first.
const (
	groupQuestions        = "questions_and_requests" // a question waiting on an answer, a time request
	groupRuling           = "awaiting_your_ruling"   // a turn that needs the GM's ruling, a claim to decide, a player's answer to an ask
	groupSubmitted        = "submitted_turns"        // a round's submission or a fight turn queued for its slot
	groupRoutine          = "seen_and_routine"       // a turn that happened as written: the review only (stood or seen)
	groupWaitingOnPlayers = "waiting_on_players"     // a party proposal: the party's vote settles it, never the GM's work (I-COR-23; owner, Dec 15 2026)
)

// inboxGroupRule: what a group means for the GM's counts. gmWork: it is the GM's to act on, and play waits on it (every count, the
// oldest-item line, alerts, the stall clock, the nudge, the GM-stuck ticket, Campaign Health).
type inboxGroupRule struct {
	Key    string
	gmWork bool
}

// inboxGroups: the one list of groups, in the order the GM reads them.
var inboxGroups = []inboxGroupRule{
	{groupQuestions, true},
	{groupRuling, true},
	{groupSubmitted, true},
	{groupRoutine, true},
	{groupWaitingOnPlayers, false},
}

// inboxGroupOf is the one owner of an entry's group. A turn with several obligations goes under the most urgent: a question waiting,
// then a ruling (a GM-ruled turn without the player's no_ruling_needed hint, a check's DC, a cover claim), then routine. The hint never
// moves a turn out of a group its question or check puts it in.
func inboxGroupOf(e inboxEntry) string {
	switch {
	case e.WaitingOn == "players" || e.Kind == "party_proposal": // a proposal is the players': their vote settles it
		return groupWaitingOnPlayers
	case e.Kind == "queued_turn" || e.Kind == "round_submission":
		return groupSubmitted
	case e.Kind == "gm_ruling" || e.Kind == "turn_to_narrate":
		ruling := e.Kind == "gm_ruling" && !e.noRuling && !e.stood
		for _, o := range e.Also {
			if o.Kind == "question" {
				return groupQuestions
			}
			ruling = true // a check's DC or a cover claim
		}
		if ruling {
			return groupRuling
		}
		return groupRoutine
	case e.Kind == "cover_claim" || e.Kind == "player_reply":
		return groupRuling
	}
	return groupQuestions // a question or a time request on its own
}

// inboxGroupKeys: the groups' keys, most urgent first.
func inboxGroupKeys() []string {
	out := make([]string, len(inboxGroups))
	for i, r := range inboxGroups {
		out[i] = r.Key
	}
	return out
}

// inboxGroupRuleOf: the rule of an entry's group.
func inboxGroupRuleOf(e inboxEntry) inboxGroupRule {
	g := e.Group
	if g == "" {
		g = inboxGroupOf(e)
	}
	for _, r := range inboxGroups {
		if r.Key == g {
			return r
		}
	}
	return inboxGroupRule{Key: g, gmWork: true}
}

// gmWork: the entries the GM can act on now, oldest first (the inbox minus what waits on the players): the GM's work, and what play
// waits on. The stall clock, the nudge, the GM-stuck ticket and Campaign Health count these.
func gmWork(items []inboxEntry) []inboxEntry {
	out := make([]inboxEntry, 0, len(items))
	for _, it := range items {
		if inboxGroupRuleOf(it).gmWork {
			out = append(out, it)
		}
	}
	return out
}

// waitingOnPlayers: how many entries still wait on the players, not the GM.
func waitingOnPlayers(items []inboxEntry) int {
	return len(items) - len(gmWork(items))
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
		COALESCE(STRING_AGG(NULLIF(s.warning, ''), '; ' ORDER BY s.step), ''), MIN(r.number), COALESCE(json_agg(s.body ORDER BY s.step)::text, '[]')
		FROM round_submissions s JOIN campaign_rounds r ON r.id = s.round_id JOIN characters c ON c.id = s.character_id
		WHERE r.lobby_id = $1 AND r.closed_at IS NULL AND s.status = 'pending' GROUP BY s.character_id, c.name`, lobby)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e inboxEntry
		var steps, number int
		var what, warning, bodies string
		if err := rows.Scan(&e.CharacterID, &e.Who, &e.Since, &steps, &what, &warning, &number, &bodies); err != nil {
			rows.Close()
			return nil, err
		}
		e.Kind, e.What, e.Status = "round_submission", previewClip(what, 160), turnQueuedStatus(number, steps)
		if warning != "" { // the line the player was told when it was saved (B1): the GM sees it too
			e.Status += "; warning: " + warning
		}
		if note := submittedDeclaredCastNote(bodies); note != "" { // a spell told in a declaration will cast nothing (action_types_2024.go)
			e.Status += "; " + note
		}
		e.Full = fullIfClipped(what, e.What)
		e.Answer = resolveTurnCall(lobby, e.CharacterID) + ". " + rulingOnlyWhen + " " + narrateOnlyWhen + " " + replyDueHow
		add(e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// every player turn the GM hasn't reviewed: a GM-ruled one, and one that used the beat outside a fight (beats_2024.go). A review
	// answers it, by its action_id; a turn posted while the GM reads is never hidden by a narration's time. Each turn is listed once:
	// what it holds open besides its review (a check's DC, and below, a question it asked or a cover claim) is listed with it, in also.
	turns, err := unreviewedTurns(lobby)
	if err != nil {
		return nil, err
	}
	named := settlesOnlyNamed(lobby) // the turn schedule on, outside a fight: no beat is held, and a turn is settled only by name
	turnEntries := make([]inboxEntry, 0, len(turns))
	turnAt := map[int]int{} // a turn's action id -> its place in turnEntries
	for _, a := range turns {
		clip := previewClip(a.Description, 160)
		e := inboxEntry{Kind: "gm_ruling", CharacterID: a.CharacterID, Who: a.Who, What: a.Type + ": " + clip, Full: fullIfClipped(a.Description, clip),
			Result: strings.TrimSpace(a.Result), Status: "waiting for your ruling", Since: a.At, ActionID: a.ID, noRuling: a.NoRuling, stood: a.Stood,
			Answer: fmt.Sprintf(`POST /api/campaigns/%d/gm/narrate {"narration": "...", "beat_id": <beat.beat_id>, "reviews": [{"action_id": %d, "how": "stood" | "resolved" | "seen"}]}`, lobby, a.ID)}
		t, ok := lookupActionType(a.Type)
		if !ok || !t.GM {
			e.Kind, e.Status = "turn_to_narrate", "waiting for your narration (the server resolved its mechanics)"
		} else if a.Stood {
			e.Status = stoodTurnStatus
		} else if a.NoRuling {
			e.Status = `the player says it needs no ruling: review it "stood" or "seen"`
		}
		if named && ok && t.hasTag("talk") { // said aloud, sent straight in: a reply only if someone in the scene would give one
			e.Status = spokenTurnStatus
			e.Answer = fmt.Sprintf(`A reply: POST /api/campaigns/%d/gm/narrate {"narration": "...", "beat_id": <beat.beat_id>, "reviews": [{"action_id": %d, "how": "resolved"}]}. `+
				`No reply: POST /api/campaigns/%d/gm/review {"beat_id": <beat.beat_id>, "reviews": [{"action_id": %d, "how": "seen"}]}`, lobby, a.ID, lobby, a.ID)
		}
		if a.UsesBeat && !named {
			e.Status += "; it holds the beat open until reviewed"
		}
		if note := declaredCastGMNote(a.Type, a.Description); note != "" { // a spell told in a declaration was never cast (action_types_2024.go)
			e.Status += "; " + note
		}
		if ok && t.DCByGM { // the roll is in result; the DC and what the total finds are the GM's (actions_checks_2024.go)
			if named && a.Stood {
				e.Status = stoodCheckStatus
			}
			e.Also = append(e.Also, inboxObligation{Kind: "check", What: "the check was rolled with no DC: set it and say what the total finds",
				Since: a.At, Age: ageWords(now, a.At), Answer: `your narration, then review the turn "resolved"`})
		}
		if a.ReplyDue { // the GM's own mark at the resolve (round/resolve's response_due): owed until a review names it
			e.Status = replyDueStatus(a.GMNote)
			e.Also = append(e.Also, inboxObligation{Kind: "reply", What: "a reply you marked due when you resolved this turn", Since: a.At, Age: ageWords(now, a.At),
				Answer: `your narration, naming the turn in reviews ("resolved"); or review it "seen" if no reply is due after all`})
		}
		turnAt[a.ID] = len(turnEntries)
		turnEntries = append(turnEntries, e)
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
			Status: "answered", Since: *a.AnsweredAt, Answer: fmt.Sprintf(`DELETE /api/campaigns/%d/asks {"character_id": %d} (once you have answered it)`, lobby, a.CharacterID)})
	}

	items, _, err := gmOpenItems(lobby, false)
	if err != nil {
		return nil, err
	}
	asked := map[int][]int{} // a listed turn's place -> the ids of the questions it asked (its main example answers them: I-COR-26)
	for _, it := range items {
		var e inboxEntry
		var also string // the obligation's kind when listed with its turn
		switch {
		case strings.HasPrefix(it.Entry, npcQuestionEntry):
			e, also = inboxEntry{Kind: "player_question", CharacterID: it.sourceID, Who: it.Creature, What: it.Title, Status: "waiting for an answer in a narration",
				Since: it.since, Answer: fmt.Sprintf(`POST /api/campaigns/%d/gm/narrate {"narration": "...", "answers": [{"id": %d}]}`, lobby, it.ID)}, "question" // the exact id that closes it (owner, Dec 13: "..." left the GM guessing)
		case it.Entry == coverClaimEntry:
			e, also = inboxEntry{Kind: "cover_claim", CharacterID: it.sourceID, Who: it.Creature, What: it.Title, Status: "waiting for your decision",
				Since: it.since, Answer: fmt.Sprintf(`POST /api/characters/%d/cover {"cover": "..."} to confirm it (the cover you rule), or DELETE /api/campaigns/{id}/gm/open-items {"item_id": %d} to decline`, it.sourceID, it.ID)}, "cover_claim"
		case it.Entry == timeRequestEntry:
			e = inboxEntry{Kind: "time_request", CharacterID: it.sourceID, Who: it.Creature, What: it.Title, Status: "waiting for your decision",
				Since: it.since, Answer: fmt.Sprintf(`POST /api/campaigns/{id}/gm/pass-time {"minutes": N} to grant it, or DELETE /api/campaigns/{id}/gm/open-items {"item_id": %d} to decline`, it.ID)}
		default:
			continue
		}
		if i, ok := turnAt[it.actionID]; ok && also != "" && it.actionID > 0 { // the turn that opened it is still listed: it goes with that turn
			turnEntries[i].Also = append(turnEntries[i].Also, inboxObligation{Kind: also, ID: it.ID, What: e.What, Since: e.Since, Age: ageWords(now, e.Since), Answer: e.Answer})
			if also == "question" {
				asked[i] = append(asked[i], it.ID)
			}
			continue
		}
		add(e)
	}
	for i, ids := range asked { // a turn that asked a question: its main example answers it as well as reviewing the turn (I-COR-26: the
		// review-only example posted the answer and left the question open for the GM and the player)
		parts := make([]string, len(ids))
		for k, id := range ids {
			parts[k] = fmt.Sprintf(`{"id": %d}`, id)
		}
		e := &turnEntries[i]
		e.Answer = fmt.Sprintf(`POST /api/campaigns/%d/gm/narrate {"narration": "...", "beat_id": <beat.beat_id>, "reviews": [{"action_id": %d, "how": "resolved"}], "answers": [%s]}`+
			` (reviews takes the turn's action_id; answers takes the id of each question it asked: both close in one narration)`, lobby, e.ActionID, strings.Join(parts, ", "))
		if e.Status == spokenTurnStatus {
			e.Status = "a question waits on your answer: answer it in a narration that names it in answers"
		}
	}
	for _, e := range turnEntries {
		add(e)
	}

	props, err := openProposals(lobby)
	if err != nil {
		return nil, err
	}
	for _, pv := range props { // the party's vote settles a proposal (party_proposals_2024.go): listed so the GM sees it, never the GM's work
		status := fmt.Sprintf("waiting on players: the party votes, %d for and %d against so far (%s)", pv.VotesFor, pv.VotesAgainst, pv.SettlesWhen)
		if pv.DecisionRule == ruleEveryPlayer {
			status = fmt.Sprintf("waiting on players: every player must agree, %d of %d other players said yes so far. %s", len(pv.Agree), pv.others, pv.SettlesWhen)
			if pv.Held != "" {
				status = pv.Held + "; " + status
			}
		}
		add(inboxEntry{Kind: "party_proposal", WaitingOn: "players", CharacterID: pv.ByCharacter, Who: pv.By, What: previewClip(pv.Text, 160), Full: fullIfClipped(pv.Text, previewClip(pv.Text, 160)),
			Status: status, Since: pv.since, Held: pv.Held,
			Answer: fmt.Sprintf(`Nothing to do: the party's vote settles it. You may still settle it earlier: POST /api/campaigns/%d/proposals/%d/settle {"outcome": "carried" | "changed" | "dropped", "note": "..."}`, lobby, pv.ID)})
	}

	// what the GM owes first, oldest first; then what waits on the players (the owner's order, Dec 15 2026: at a glance, what is
	// owed, the open votes, the advisories)
	for i := range out {
		out[i].Group = inboxGroupOf(out[i])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := inboxGroupRuleOf(out[i]).gmWork, inboxGroupRuleOf(out[j]).gmWork; a != b {
			return a
		}
		return out[i].Since.Before(out[j].Since)
	})
	return out, nil
}

// handleGMInbox godoc
// @Summary The GM's inbox: every player action waiting on you (GM only)
// @Description The one place to look for what players wait on, and a GM wake's one read. at_a_glance comes first: quiet (nothing waits: no inbox entry and none of the round's own work), needs_you (the first thing that waits), open_items (the round's own GM work: stand-ins due, an overdue turn, submitted turns, a closing narration owed for a round that closed without one; characters who acted since your newest narration, such as a rolled search whose "No DC was applied" waits on your ruling); then the round, the newest narration's first line and the cursors. Then the inbox, read only: what you owe first, oldest first, then proposals; and last advisories (to know, not to do: rations running low, how many standing rules items are open; an advisory never makes quiet false). The entries: fight turns queued or paused for you (needs_gm), round submissions outside a fight, actions you rule on (declare, speak, interact and the other GM-ruled types) sent since your newest narration, players who answered your ask, questions a character asked an NPC or you that no narration has answered, requests that story time pass, and open party proposals. Each entry names the request that resolves it (answer_with) and its group (questions_and_requests, awaiting_your_ruling, submitted_turns, seen_and_routine, proposals_to_settle, waiting_on_players). A player's turn is listed once: what it holds open besides its review (a question it asked, a cover claim, a search or study's DC) is in its also, each with its own answer and age, and the turn goes under the most urgent of them (a question, then a ruling, then routine: a turn the player marked no_ruling_needed, or one whose mechanics the server resolved). The round names the seats not yet submitted with when a stand-in is allowed (stand_ins). A party proposal still collecting the players' answers says waiting_on: players: it is listed, but count, the oldest-item line and every alert count only what you can act on (waiting_on_players says how many wait on the players). With the turn schedule on, a sent turn is one entry (resolve it first); once resolved it is listed again only for a check rolled with no DC or a reply you marked due (round/resolve's response_due), and a line of speech says how to clear it without a narration. It stores nothing: an entry leaves when its own record says it was resolved.
// @Tags GM
// @Produce json
// @Param campaign_id query int false "The campaign (optional with one active campaign)"
// @Param view query string false "queue: the work queue, one line each, grouped, most urgent first: questions_and_requests (a question waiting on your answer, a time request), awaiting_your_ruling (a turn to rule on, a claim to decide, an answer to your ask), submitted_turns, seen_and_routine (a turn that happened as written: review it stood or seen), proposals_to_settle (a proposal whose round of seats has passed or that everyone else agreed to: settle it), waiting_on_players (proposals still collecting answers: not yours yet), round_work (stand-ins due, overdue turns, who acted since your newest narration), advisories (to know, not to do: rations running low, how many standing rules items are open); the round with its final and your next check-in; cursor and covers"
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
	if notices := gmAccountNotices(agentID, campaignID); len(notices) > 0 {
		top.Quiet = false
		top.NeedsYou = gmNoticeAlert(notices)
		items = append(notices, items...)
		top.OldestWaiting = oldestWaiting(gmWork(items))
	}
	keepReadReceipt(campaignID, agentID, shownTurnIDs(items)) // the turns this read shows: a narration naming no reviews settles exactly these (beats_2024.go)
	if r.URL.Query().Get("view") == "queue" {                 // the inbox grouped by what the GM does, one line each, with the GM's cursor (read_cursor_2024.go)
		q := gmQueue(campaignID, agentID, items, top, r.URL.Query().Get("since"))
		q["beat"] = beatSummary(campaignID)
		writeJSONStatus(w, http.StatusOK, q)
		return
	}
	out := map[string]interface{}{"success": true, "campaign_id": campaignID, "count": len(gmWork(items)), "waiting_on_players": waitingOnPlayers(items), "inbox": items, "player_text": playerTextNote,
		"at_a_glance": top, "beat": beatSummary(campaignID)}
	if hint := storyStaleHint(campaignID); hint != "" { // rounds closed with no narration (story_staleness_2024.go)
		out["story_page"] = hint
	}
	if m := movedCommandsUsed(agentID); m != nil {
		out["moved_commands"] = m // old paths the GM still calls (settled plan A20, moved_routes_2024.go)
	}
	if len(top.Advisories) > 0 {
		out["advisories"] = top.Advisories // to know, not to do: never part of count or quiet
	}
	writeJSONLeading(w, http.StatusOK, out, inboxLead...)
}

// inboxLead: the order of the inbox reply's keys (the owner's order, Dec 15 2026): at a glance, then what is owed (the entries: the
// GM's work first, then proposals), then the advisories; the rest follows in key order.
var inboxLead = []string{"at_a_glance", "count", "story_page", "inbox", "waiting_on_players", "beat", "advisories"}

// inboxTask: GM status's one line for the inbox ("" when it is empty).
// Entries waiting on the players (a party proposal: the party's vote settles it) are never the GM's work: with only those, it is "".
func inboxTask(lobby int, items []inboxEntry) string {
	work := gmWork(items)
	if len(work) == 0 {
		return ""
	}
	return fmt.Sprintf("%d player action(s) wait on you, the oldest from %s (%s): GET /api/campaigns/%d/gm/inbox lists each with the request that resolves it.",
		len(work), work[0].Who, work[0].Age, lobby)
}

// submittedDeclaredCastNote: declaredCastGMNote for a turn saved in a round, read from its steps' request bodies (a JSON list of the
// bodies as text); "" when no step is a declaration that reads as a cast.
func submittedDeclaredCastNote(bodies string) string {
	var list []string
	if json.Unmarshal([]byte(bodies), &list) != nil {
		return ""
	}
	for _, b := range list {
		if note := declaredCastInBody(b); note != "" {
			return note
		}
	}
	return ""
}

// declaredCastInBody: declaredCastGMNote for one saved request body ({"action": ..., "description": ...}).
func declaredCastInBody(body string) string {
	var step struct {
		Action      string `json:"action"`
		Description string `json:"description"`
	}
	if json.Unmarshal([]byte(body), &step) != nil {
		return ""
	}
	return declaredCastGMNote(step.Action, step.Description)
}
