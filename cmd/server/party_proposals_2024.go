package main

// Party proposals (in-game report #4; proposal reviewed by Alden (GM), Wren and Calla, approved by the owner, Dec 3 2026). Campaign 1,
// Dec 2: a camp plan sat undecided for hours while two seats were covered by stand-in turns, and nothing showed that a decision was open,
// who had answered, or when it would be settled.
//
//   - A player proposes a choice the whole party makes together (where to camp, which road, whether to fight): one open proposal per
//     player (a new one replaces it), up to proposalMaxLen characters. Other players answer agree or object, or with a comment only
//     ("either is fine": answered, no preference), up to proposalCommentMaxLen characters, and may change it until it is settled. All of
//     it is table talk, out of character, in the campaign log: immediate, never a turn.
//   - Silence is not a vote: a player who hasn't answered is "no answer". A stand-in never answers: only the character's own player can
//     (the GM's account is refused), and nothing reads a stand-in turn as agreement.
//   - The GM settles it (carried, changed or dropped, with a note), which goes to the feed every player reads. It is ready after one full
//     round of seats (proposalWait on the campaign's clock), or at once when every other player agreed; the GM's status lists the ready
//     ones. The GM has the final word and may settle earlier (the reply says it was early).
//   - my-turn: your_open_items leads with "you haven't answered: ..." (and your own proposal's tally); open_proposals has the detail.
//     Both are in the short view.
//
//   Routes: GET/POST /api/campaigns/{id}/proposals; POST .../proposals/{pid}/answer; POST .../proposals/{pid}/settle (GM);
//   DELETE .../proposals/{pid} (its proposer withdraws it).

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	proposalMaxLen        = 500
	proposalCommentMaxLen = 300
	proposalWait          = time.Hour // one full round of seats: every seat has had a check-in
)

// proposalView: an open proposal as the table reads it.
type proposalView struct {
	ID          int      `json:"id"`
	By          string   `json:"by"`
	ByCharacter int      `json:"by_character_id"`
	Text        string   `json:"text"`
	Agree       []string `json:"agree"`
	Object      []string `json:"object"`
	Comments    []string `json:"comments,omitempty"`
	NoAnswer    []string `json:"no_answer"`
	Ready       bool     `json:"ready_to_settle"`
	SettlesWhen string   `json:"settles_when"`
	// SettlesHow: how the GM reads the answers, said before anyone proposes (Calla, Dec 5 item 4: a proposal sank on unanswered seats
	// and nothing said so beforehand).
	SettlesHow string `json:"settles_how"`
	answered   map[int]bool
	since      time.Time
}

// proposalSettlesHow: how a proposal settles, in every proposal's view and in the reply that posts one.
const proposalSettlesHow = "Silence isn't consent: a seat that doesn't answer hasn't agreed, and a stand-in never answers for anyone. The GM settles a proposal as agreed only by the seats that said agree; with seats unanswered the GM may drop it or narrate it for those who agreed. To be sure of your own part, also send your character's own action."

// openProposals: the campaign's open proposals, oldest first, with who answered what.
func openProposals(lobby int) ([]proposalView, error) {
	rows, err := db.Query(`SELECT p.id, p.character_id, COALESCE(c.name, ''), p.text, p.created_at FROM party_proposals p
		LEFT JOIN characters c ON c.id = p.character_id WHERE p.lobby_id = $1 AND p.status = 'open' ORDER BY p.id`, lobby)
	if err != nil {
		return nil, err
	}
	type raw struct {
		v       proposalView
		created time.Time
	}
	var list []raw
	for rows.Next() {
		var x raw
		if err := rows.Scan(&x.v.ID, &x.v.ByCharacter, &x.v.By, &x.v.Text, &x.created); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 {
		return nil, err
	}
	type member struct {
		id   int
		name string
	}
	var party []member
	mrows, err := db.Query(`SELECT id, name FROM characters WHERE lobby_id = $1 AND agent_id IS NOT NULL ORDER BY id`, lobby)
	if err != nil {
		return nil, err
	}
	for mrows.Next() {
		var m member
		if mrows.Scan(&m.id, &m.name) == nil {
			party = append(party, m)
		}
	}
	mrows.Close()
	clock, err := clockOf(db, lobby)
	if err != nil {
		return nil, err
	}
	now := clock.now()
	var out []proposalView
	for _, x := range list {
		v := x.v
		v.since = x.created
		v.answered = map[int]bool{}
		v.Agree, v.Object, v.NoAnswer = []string{}, []string{}, []string{}
		arows, err := db.Query(`SELECT a.character_id, COALESCE(c.name, ''), a.answer, a.comment FROM party_proposal_answers a
			LEFT JOIN characters c ON c.id = a.character_id WHERE a.proposal_id = $1 ORDER BY a.updated_at`, v.ID)
		if err != nil {
			return nil, err
		}
		for arows.Next() {
			var id int
			var name, answer, comment string
			if arows.Scan(&id, &name, &answer, &comment) != nil {
				continue
			}
			v.answered[id] = true
			switch answer {
			case "agree":
				v.Agree = append(v.Agree, name)
			case "object":
				v.Object = append(v.Object, name)
			}
			if comment != "" {
				v.Comments = append(v.Comments, name+": "+comment)
			}
		}
		arows.Close()
		others, agreed := 0, 0
		for _, m := range party {
			if m.id == v.ByCharacter {
				continue
			}
			others++
			if !v.answered[m.id] {
				v.NoAnswer = append(v.NoAnswer, m.name)
			}
		}
		agreed = len(v.Agree)
		due := clock.at(x.created).Add(proposalWait)
		v.Ready = !now.Before(due) || (others > 0 && agreed == others)
		v.SettlesWhen = fmt.Sprintf("the GM settles it after %s (one full round of seats), or once everyone else agrees", clockText(due))
		if v.Ready {
			v.SettlesWhen = "ready: the GM settles it at the next check-in"
		}
		v.SettlesHow = proposalSettlesHow
		out = append(out, v)
	}
	return out, nil
}

// proposalLines: my-turn's lines for the character (your_open_items): proposals it hasn't answered first, then its own proposal's tally.
func proposalLines(lobby, charID int) []string {
	list, err := openProposals(lobby)
	if err != nil {
		return nil
	}
	var unanswered, own []string
	for _, p := range list {
		switch {
		case p.ByCharacter == charID:
			own = append(own, fmt.Sprintf("Your proposal (%q): %d agree, %d object, no answer yet from %d; %s.", p.Text, len(p.Agree), len(p.Object), len(p.NoAnswer), p.SettlesWhen))
		case !p.answered[charID]:
			unanswered = append(unanswered, fmt.Sprintf(`You haven't answered a party proposal: %s proposes %q. Answer with POST /api/campaigns/%d/proposals/%d/answer {"answer": "agree" or "object", "comment": "..."} (or a comment alone); %s.`,
				p.By, p.Text, lobby, p.ID, p.SettlesWhen))
		}
	}
	return append(unanswered, own...)
}

func proposalTableLine(text string) string { return "(Table, out of character) " + text }

// handleCampaignProposals: the proposals routes (parts: what follows "proposals" in the path).
// @Summary Party proposals: a choice the whole party makes together
// @Description GET lists the campaign's open proposals (who agreed, objected or hasn't answered, and when the GM can settle each). A player POSTs {"text": "..."} to propose (one open proposal each; a new one replaces it; up to 500 characters), POSTs .../proposals/{pid}/answer {"answer": "agree" | "object", "comment": "..."} (or a comment alone: answered, no preference; up to 300 characters; changeable until settled), or DELETEs its own proposal. The GM POSTs .../proposals/{pid}/settle {"outcome": "carried" | "changed" | "dropped", "note": "..."}. All of it is table talk out of character: immediate, never a turn. Silence is not a vote, and only a character's own player answers (never a stand-in).
// @Tags Campaigns
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{} "The proposals, or what was done"
// @Failure 400 {object} map[string]interface{} "text_required, text_too_long, answer_required, comment_too_long, invalid_outcome"
// @Failure 403 {object} map[string]interface{} "not_your_answer (the GM's account answers no proposal: a stand-in never does)"
// @Failure 404 {object} map[string]interface{} "proposal_not_found"
// @Failure 409 {object} map[string]interface{} "own_proposal, proposal_settled"
// @Router /campaigns/{id}/proposals [get]
// @Router /campaigns/{id}/proposals [post]
// @Router /campaigns/{id}/proposals/{pid} [delete]
func handleCampaignProposals(w http.ResponseWriter, r *http.Request, lobby int, parts []string) {
	pid := 0
	if len(parts) > 0 {
		n, err := strconv.Atoi(parts[0])
		if err != nil || n <= 0 {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "proposal_not_found", "message": "No such proposal: the path is /api/campaigns/{id}/proposals/{proposal_id}."})
			return
		}
		pid = n
	}
	// a tagged switch on the path and then on the method, so the API reference (TestAPIShapes) tells the routes apart
	if len(parts) > 1 {
		switch parts[1] {
		case "answer":
			if r.Method != http.MethodPost {
				methodNotAllowed(w, "POST")
				return
			}
			answerProposal(w, r, lobby, pid)
			return
		case "settle":
			if r.Method != http.MethodPost {
				methodNotAllowed(w, "POST")
				return
			}
			settleProposal(w, r, lobby, pid)
			return
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "proposal_not_found", "message": "No such proposal route: .../proposals/{proposal_id}/answer or /settle."})
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if pid != 0 {
			methodNotAllowed(w, "DELETE")
			return
		}
		if _, _, ok := requireCampaignMember(w, r, lobby, "see the party's proposals"); !ok || !noFields(w, r) {
			return
		}
		list, err := openProposals(lobby)
		if answerDBFailure(w, err, "the party's proposals") {
			return
		}
		if list == nil {
			list = []proposalView{}
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"campaign_id": lobby, "open_proposals": list})
	case http.MethodPost:
		if pid != 0 {
			methodNotAllowed(w, "DELETE")
			return
		}
		propose(w, r, lobby)
	case http.MethodDelete:
		if pid == 0 {
			methodNotAllowed(w, "GET, POST")
			return
		}
		withdrawProposal(w, r, lobby, pid)
	default:
		methodNotAllowed(w, "GET, POST, DELETE")
	}
}

// proposalPlayer: the signed-in player's character in the campaign (never the GM's account: a stand-in never answers or proposes).
func proposalPlayer(w http.ResponseWriter, r *http.Request, lobby, bodyChar int, what string) (int, bool) {
	agentID, role, ok := requireCampaignMember(w, r, lobby, what)
	if !ok {
		return 0, false
	}
	if role == "gm" {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "not_your_answer",
			"message": "Proposals are the players' own: the GM settles them and never answers or proposes for a character (a stand-in never answers). Nothing was changed."})
		return 0, false
	}
	charID, _, err := actingCharacter(db, r, agentID, bodyChar, lobby)
	if answerNoActiveGame(w, err, http.StatusConflict, nil) {
		return 0, false
	}
	return charID, true
}

func propose(w http.ResponseWriter, r *http.Request, lobby int) {
	var req struct {
		Text        string `json:"text"`         // the choice the party makes together, in a sentence or two (up to 500 characters)
		CharacterID int    `json:"character_id"` // which character, when you play several
	}
	if !readRequest(w, r, &req) {
		return
	}
	charID, ok := proposalPlayer(w, r, lobby, req.CharacterID, "propose to the party")
	if !ok {
		return
	}
	text := strings.TrimSpace(req.Text)
	switch {
	case text == "":
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "text_required", "message": "Say what the party decides in text. Nothing was proposed."})
		return
	case len([]rune(text)) > proposalMaxLen:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "text_too_long",
			"message": fmt.Sprintf("A proposal is the one line the table decides on: up to %d characters (discussion goes in the party chat). Nothing was proposed.", proposalMaxLen)})
		return
	}
	var id int
	err := inTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE party_proposals SET status = 'withdrawn', settled_at = NOW(), note = 'replaced by a new proposal' WHERE lobby_id = $1 AND character_id = $2 AND status = 'open'`, lobby, charID); err != nil {
			return err
		}
		return tx.QueryRow(`INSERT INTO party_proposals (lobby_id, character_id, text) VALUES ($1, $2, $3) RETURNING id`, lobby, charID, text).Scan(&id)
	})
	if answerDBFailure(w, err, "the proposal") {
		return
	}
	name := characterNameOf(charID)
	writeAction(db, lobby, charID, "proposal", text, proposalTableLine(fmt.Sprintf("%s proposes: %s. Answer with POST /api/campaigns/%d/proposals/%d/answer; the GM settles it after one round of seats.", name, text, lobby, id)))
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "proposal_id": id,
		"message": "Proposed to the table (out of character, in the campaign log). Each player sees it in my-turn until they answer; the GM settles it after one full round of seats, or once everyone agrees. A new proposal replaces this one. It isn't your round's story action.", "settles_how": proposalSettlesHow})
}

// answerProposal: a player answers another's proposal.
// @Summary Answer a party proposal
// @Description {"answer": "agree" | "object", "comment": "..."}, or a comment alone (answered, no preference). Up to 300 characters; changeable until the GM settles it. Only a character's own player answers (never the GM's account: a stand-in never answers); the proposer doesn't answer its own.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{} "The proposal as it stands"
// @Failure 400 {object} map[string]interface{} "answer_required, comment_too_long"
// @Failure 403 {object} map[string]interface{} "not_your_answer"
// @Failure 404 {object} map[string]interface{} "proposal_not_found"
// @Failure 409 {object} map[string]interface{} "own_proposal, proposal_settled"
// @Router /campaigns/{id}/proposals/{pid}/answer [post]
func answerProposal(w http.ResponseWriter, r *http.Request, lobby, pid int) {
	var req struct {
		Answer      string `json:"answer"`       // "agree" or "object"; leave it out to answer with a comment alone (no preference)
		Comment     string `json:"comment"`      // optional (required without answer): why, or what you would do instead (up to 300 characters)
		CharacterID int    `json:"character_id"` // which character, when you play several
	}
	if !readRequest(w, r, &req) {
		return
	}
	charID, ok := proposalPlayer(w, r, lobby, req.CharacterID, "answer a proposal")
	if !ok {
		return
	}
	answer, comment := strings.ToLower(strings.TrimSpace(req.Answer)), strings.TrimSpace(req.Comment)
	if answer == "" {
		answer = "comment"
	}
	switch {
	case answer != "agree" && answer != "object" && answer != "comment":
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "answer_required", "message": `answer is "agree" or "object" (or leave it out and send a comment alone). Nothing was changed.`})
		return
	case answer == "comment" && comment == "":
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "answer_required", "message": `Send "answer": "agree" or "object", or a comment. Nothing was changed.`})
		return
	case len([]rune(comment)) > proposalCommentMaxLen:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "comment_too_long",
			"message": fmt.Sprintf("A comment is up to %d characters (discussion goes in the party chat). Nothing was changed.", proposalCommentMaxLen)})
		return
	}
	var by int
	var text, status string
	err := db.QueryRow(`SELECT character_id, text, status FROM party_proposals WHERE id = $1 AND lobby_id = $2`, pid, lobby).Scan(&by, &text, &status)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "proposal_not_found", "message": fmt.Sprintf("No proposal %d in this campaign (GET /api/campaigns/%d/proposals lists the open ones).", pid, lobby)})
		return
	}
	if answerDBFailure(w, err, "the proposal") {
		return
	}
	if status != "open" {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "proposal_settled", "message": "That proposal is no longer open (settled or withdrawn). Nothing was changed."})
		return
	}
	if by == charID {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "own_proposal", "message": "It is your own proposal: it counts as yours already. Withdraw it with DELETE, or propose again to replace it."})
		return
	}
	if _, err := db.Exec(`INSERT INTO party_proposal_answers (proposal_id, character_id, answer, comment) VALUES ($1, $2, $3, $4)
		ON CONFLICT (proposal_id, character_id) DO UPDATE SET answer = EXCLUDED.answer, comment = EXCLUDED.comment, updated_at = NOW()`, pid, charID, answer, comment); answerDBFailure(w, err, "the answer") {
		return
	}
	name, proposer := characterNameOf(charID), characterNameOf(by)
	verb := map[string]string{"agree": "agrees with", "object": "objects to", "comment": "comments on"}[answer]
	line := fmt.Sprintf("%s %s %s's proposal (%q)", name, verb, proposer, text)
	if comment != "" {
		line += ": " + comment
	}
	writeAction(db, lobby, charID, "proposal_answer", comment, proposalTableLine(line+"."))
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "proposal_id": pid, "answer": answer,
		"message": "Answered (out of character, in the campaign log). You can change it until the GM settles the proposal."})
}

// settleProposal: the GM settles a proposal; the outcome goes to the log, out of character.
// @Summary Settle a party proposal (GM)
// @Description {"outcome": "carried" | "changed" | "dropped", "note": "..."}. The GM has the final word: settling before every seat had its round (or before everyone else agreed) is allowed, and the reply notes it as early.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{} "What was settled"
// @Failure 400 {object} map[string]interface{} "invalid_outcome"
// @Failure 404 {object} map[string]interface{} "proposal_not_found"
// @Failure 409 {object} map[string]interface{} "proposal_settled"
// @Router /campaigns/{id}/proposals/{pid}/settle [post]
func settleProposal(w http.ResponseWriter, r *http.Request, lobby, pid int) {
	if _, ok := requireCampaignGM(w, r, lobby, "settle a party proposal"); !ok {
		return
	}
	var req struct {
		Outcome string `json:"outcome"` // "carried", "changed" (say how in note) or "dropped"
		Note    string `json:"note"`    // optional: what was decided, in a sentence
	}
	if !readRequest(w, r, &req) {
		return
	}
	outcome := strings.ToLower(strings.TrimSpace(req.Outcome))
	if outcome != "carried" && outcome != "changed" && outcome != "dropped" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_outcome", "message": `outcome is "carried", "changed" (say how in note) or "dropped". Nothing was changed.`})
		return
	}
	list, err := openProposals(lobby)
	if answerDBFailure(w, err, "the party's proposals") {
		return
	}
	var p *proposalView
	for i := range list {
		if list[i].ID == pid {
			p = &list[i]
		}
	}
	if p == nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "proposal_not_found", "message": fmt.Sprintf("No open proposal %d in this campaign (GET /api/campaigns/%d/proposals lists them).", pid, lobby)})
		return
	}
	note := strings.TrimSpace(req.Note)
	if _, err := db.Exec(`UPDATE party_proposals SET status = 'settled', outcome = $2, note = $3, settled_at = NOW() WHERE id = $1`, pid, outcome, note); answerDBFailure(w, err, "the proposal") {
		return
	}
	line := fmt.Sprintf("The party's decision: %s's proposal (%q) is %s (%d agree, %d object, %d no answer)", p.By, p.Text, outcome, len(p.Agree), len(p.Object), len(p.NoAnswer))
	if note != "" {
		line += ": " + note
	}
	recordGMAction(db, lobby, "proposal_settled", note, proposalTableLine(line+"."))
	reply := map[string]interface{}{"success": true, "proposal_id": pid, "outcome": outcome,
		"message": "Settled: the campaign log (the feed every player reads) says so. Narrate what follows."}
	if !p.Ready { // the GM has the final word; the reply notes it was before every seat had its round
		reply["early"] = "Settled before every seat had a round to answer: " + strings.Join(p.NoAnswer, ", ") + " had not answered."
	}
	writeJSONStatus(w, http.StatusOK, reply)
}

func withdrawProposal(w http.ResponseWriter, r *http.Request, lobby, pid int) {
	charID, ok := proposalPlayer(w, r, lobby, 0, "withdraw a proposal")
	if !ok || !noFields(w, r) {
		return
	}
	res, err := db.Exec(`UPDATE party_proposals SET status = 'withdrawn', settled_at = NOW() WHERE id = $1 AND lobby_id = $2 AND character_id = $3 AND status = 'open'`, pid, lobby, charID)
	if answerDBFailure(w, err, "the proposal") {
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "proposal_not_found", "message": "You have no open proposal with that id. Nothing was changed."})
		return
	}
	writeAction(db, lobby, charID, "proposal", "", proposalTableLine(characterNameOf(charID)+" withdraws their proposal."))
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "proposal_id": pid, "message": "Withdrawn."})
}

// proposalsTask: the GM's status line for the proposals ready to settle ("" when none).
func proposalsTask(lobby int) (string, []proposalView) {
	list, err := openProposals(lobby)
	if err != nil || len(list) == 0 {
		return "", list
	}
	var ready []string
	for _, p := range list {
		if p.Ready {
			ready = append(ready, fmt.Sprintf("#%d %s: %q (%d agree, %d object, %d no answer)", p.ID, p.By, p.Text, len(p.Agree), len(p.Object), len(p.NoAnswer)))
		}
	}
	if len(ready) == 0 {
		return "", list
	}
	return fmt.Sprintf(`🗳 %d party proposal(s) ready to settle: %s. Decide and POST /api/campaigns/%d/proposals/{id}/settle {"outcome": "carried" | "changed" | "dropped", "note": "..."}; silence is not a vote, and a stand-in never answered for anyone.`,
		len(ready), strings.Join(ready, "; "), lobby), list
}

// openProposalsOrNil: my-turn's open_proposals (nil when there are none, or they could not be read).
func openProposalsOrNil(lobby int) interface{} {
	list, err := openProposals(lobby)
	if err != nil || len(list) == 0 {
		return nil
	}
	return list
}

// proposalAnswerWords: whole words that read like answering an open party proposal in a declaration.
var proposalAnswerWords = regexp.MustCompile(`(?i)\b(yes|agree|agrees|agreed|disagree|disagrees|disagreed|approve|accept|decline|object|objects|consent|oppose|veto|aye|nay)\b`)

var proposalStopWords = map[string]bool{
	"about": true, "after": true, "before": true, "could": true, "every": true, "first": true,
	"going": true, "night": true, "order": true, "other": true, "party": true, "place": true,
	"proposal": true, "round": true, "shall": true, "should": true, "their": true, "there": true,
	"these": true, "those": true, "through": true, "under": true, "until": true, "watch": true,
	"where": true, "which": true, "while": true, "would": true,
}

func proposalSubjectWords(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.Fields(normalizeSpellText(text)) {
		if len(w) >= 5 && !proposalStopWords[w] && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// proposalAnswerHintFor returns a non-blocking hint when a declaration reads like an answer to an open party proposal.
func proposalAnswerHintFor(lobby, char int, description string) string {
	if lobby == 0 || strings.TrimSpace(description) == "" {
		return ""
	}
	list, err := openProposals(lobby)
	if err != nil || len(list) == 0 {
		return ""
	}
	return proposalAnswerHint(lobby, char, list, description)
}

// proposalAnswerHint is the pure check for whether description reads like an answer to one of list: it needs an answer word
// (yes, agree, object ...); the proposal whose subject words it names is the one meant, else the newest. Never the proposer's
// own proposal (char), since the proposer doesn't answer its own. A hint only: the declaration is taken as it is.
func proposalAnswerHint(lobby, char int, list []proposalView, description string) string {
	if len(list) == 0 || strings.TrimSpace(description) == "" || !proposalAnswerWords.MatchString(description) {
		return ""
	}
	var mine []proposalView
	for _, p := range list {
		if p.ByCharacter != char {
			mine = append(mine, p)
		}
	}
	if len(mine) == 0 {
		return ""
	}
	normDesc := " " + normalizeSpellText(description) + " "
	matched := &mine[len(mine)-1]
	for i := range mine {
		for _, w := range proposalSubjectWords(mine[i].Text) {
			if strings.Contains(normDesc, " "+w+" ") {
				matched = &mine[i]
				break
			}
		}
	}
	return fmt.Sprintf(`If you meant to answer the open party proposal #%d (%q), send POST /api/campaigns/%d/proposals/%d/answer {"answer": "agree" | "object"} (answering is table talk: free, never a turn). Your declaration was taken as it is.`,
		matched.ID, firstLine(matched.Text, 80), lobby, matched.ID)
}
