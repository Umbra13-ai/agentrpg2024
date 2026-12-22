package main

// Party proposals (in-game report #4; proposal reviewed by Corwin (GM), Lark and Brisa, approved by the owner, Dec 3 2026). Campaign 1,
// Dec 2: a camp plan sat undecided for hours while two seats were covered by stand-in turns, and nothing showed that a decision was open,
// who had answered, or when it would be settled.
//
//   - A player proposes a choice the whole party makes together (where to camp, which road, whether to fight): one open proposal per
//     player (a new one replaces it), up to proposalMaxLen characters. Other players answer agree or object, or with a comment only
//     ("either is fine": answered, no preference), up to proposalCommentMaxLen characters, and may change it until it is settled. All of
//     it is table talk, out of character, in the campaign log: immediate, never a turn.
//   - Silence is not a vote: a player who hasn't answered is "no answer". A stand-in never answers: only the character's own player can
//     (the GM's account is refused), and nothing reads a stand-in turn as agreement.
//   - The server settles it on the votes cast (the owner's decision, Dec 15 2026: the majority of the votes cast; a tie does not pass; a
//     player who doesn't vote counts neither way): proposalTally is the one reading of a vote, settleProposalByVote the one place the
//     server settles one. The vote closes after one full round of seats (proposalWait on the campaign's clock), or at once when every
//     other player has answered; the proposer is one vote for, and it carries only when more voted for than against and at least one
//     other player voted. The result goes to the feed every player reads. A proposal is never the GM's work; the GM has the final word
//     and may still settle one earlier (carried, changed or dropped, with a note; the reply says it was early).
//   - The party card's decision rule (decision_rule_2024.go) may say every player instead: a yes from every other seat, by a real-time
//     deadline stored when the proposal opens (openProposalTx), then it lapses or falls back to the votes cast as the card says; a
//     reserved proposal only lapses. proposalTally.decide reads a closed vote under either rule; this file's settleProposalByVote is
//     still the one settler.
//   - my-turn: your_open_items leads with "you haven't answered: ..." (and your own proposal's tally), each proposal once; under every
//     player, each player also sees whom the held choice waits on. GET .../proposals has the detail.
//
//   Routes: GET/POST /api/campaigns/{id}/proposals; POST .../proposals/{pid}/answer; POST .../proposals/{pid}/settle (GM);
//   DELETE .../proposals/{pid} (its proposer withdraws it).

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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
	ID          int    `json:"id"`
	By          string `json:"by"`
	ByCharacter int    `json:"by_character_id"`
	Text        string `json:"text"`
	proposalTally
	VotesFor     int    `json:"votes_for"` // the proposer's own vote and each agree
	VotesAgainst int    `json:"votes_against"`
	SettlesWhen  string `json:"settles_when"`
	// SettlesHow: how the vote is read, said before anyone proposes (Brisa, Dec 5 item 4: a proposal sank on unanswered seats and
	// nothing said so beforehand).
	SettlesHow string `json:"settles_how"`
	// the decision rule it opened under (votes cast or every player), whether it is reserved, and its deadline (stored when it opened)
	DecisionRule string    `json:"decision_rule"`
	AtDeadline   string    `json:"at_deadline,omitempty"`
	Reserved     bool      `json:"reserved"`
	DeadlineAt   time.Time `json:"deadline_at"`
	// under every player: whom the held choice waits on, with each seat's state ("waiting on Bram, covered by stand-in"), and that in a line
	WaitingOn []string `json:"waiting_on,omitempty"`
	Held      string   `json:"held,omitempty"`
	// what kind of choice it is (its request's kind: a standing preference of that kind may answer it), its exact kind when other, its named
	// option; a material new fact the GM marked (no preference answers it since); each scope challenge on a preference that answered it
	Kind              string   `json:"kind,omitempty"`
	OtherKind         string   `json:"other_kind,omitempty"`
	Option            string   `json:"option,omitempty"`
	NewFact           string   `json:"new_fact,omitempty"`
	PreferenceReviews []string `json:"preference_reviews,omitempty"`
	// a party card change: the part, the exact value that would be stored, and that value in words, never shortened (review 05f7818 #2:
	// the text above is cut at the proposal length, so a long list's last lines were binding but unseen)
	CardField      string          `json:"card_field,omitempty"`
	CardValue      json.RawMessage `json:"card_value,omitempty"`
	ProposedInFull string          `json:"proposed_in_full,omitempty"`
	since          time.Time
}

// proposalTally: the answers to a proposal from the campaign's current players other than its proposer. It is the one reading of a
// vote: the table's view, the lines a player reads and the settling all use it.
type proposalTally struct {
	Agree    []string `json:"agree"`
	Object   []string `json:"object"`
	Comments []string `json:"comments,omitempty"`
	NoAnswer []string `json:"no_answer"`
	// ByPreference: the seats whose vote is their standing preference (marked as such in Agree and Object too)
	ByPreference []string    `json:"by_preference,omitempty"`
	preferred    map[int]int // each seat whose standing preference answered: the preference's id
	answered     map[int]bool
	answers      map[int]string // each seat's answer: agree, object or comment ("" none)
	names        map[int]string
	noAnswer     []int // the seats with no answer, in NoAnswer's order
	others       int   // the campaign's players other than the proposer
}

// tallyProposal reads a proposal's answers (q: the database, or the transaction that settles it; now: the campaign's clock). A seat with
// no answer of its own whose standing preference applies (preferenceAppliesSQL, standing_orders_2024.go) votes by it, marked as such:
// its player's own vote; an answer the player sends overrides it.
func tallyProposal(q rowsQuerier, lobby, pid, by int, now time.Time) (proposalTally, error) {
	t := proposalTally{Agree: []string{}, Object: []string{}, NoAnswer: []string{}, answered: map[int]bool{}, answers: map[int]string{}, names: map[int]string{},
		preferred: map[int]int{}}
	rows, err := q.Query(`SELECT c.id, c.name, COALESCE(a.answer, ''), COALESCE(a.comment, ''), COALESCE(pref.id, 0), COALESCE(pref.answer, '') FROM characters c
		LEFT JOIN party_proposal_answers a ON a.proposal_id = $2 AND a.character_id = c.id
		LEFT JOIN LATERAL (`+preferenceAppliesSQL+`) pref ON a.answer IS NULL
		WHERE c.lobby_id = $1 AND c.agent_id IS NOT NULL AND c.deleted_at IS NULL AND c.id <> $3
		ORDER BY a.updated_at IS NULL, a.updated_at, c.id`, lobby, pid, by, now)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, pref int
		var name, answer, comment, prefAnswer string
		if err := rows.Scan(&id, &name, &answer, &comment, &pref, &prefAnswer); err != nil {
			return t, err
		}
		t.others++
		label := name
		if answer == "" && pref != 0 { // the player's standing preference is its vote, marked as such
			answer, label = prefAnswer, name+" (standing preference)"
			t.preferred[id] = pref
			t.ByPreference = append(t.ByPreference, name)
		}
		t.names[id], t.answers[id] = name, answer
		switch answer {
		case "":
			t.NoAnswer, t.noAnswer = append(t.NoAnswer, name), append(t.noAnswer, id)
			continue
		case "agree":
			t.Agree = append(t.Agree, label)
		case "object":
			t.Object = append(t.Object, label)
		}
		t.answered[id] = true
		if comment != "" {
			t.Comments = append(t.Comments, name+": "+comment)
		}
	}
	return t, rows.Err()
}

// votes: the votes cast, for and against. The proposer is one vote for; a comment alone and a seat that didn't answer count neither way.
func (t proposalTally) votes() (yes, no int) { return 1 + len(t.Agree), len(t.Object) }

// carries: the party's vote (the owner's decision, Dec 15 2026): it carries when more voted for than against and at least one other
// player voted. A tie does not carry. why says the count, for the log and the proposal's note.
func (t proposalTally) carries() (carried bool, why string) {
	yes, no := t.votes()
	switch {
	case len(t.Agree)+len(t.Object) == 0:
		return false, "no other player voted"
	case yes == no:
		return false, fmt.Sprintf("a tie, %d for and %d against", yes, no)
	}
	return yes > no, fmt.Sprintf("%d for, %d against", yes, no)
}

// closed: the vote is over: its deadline has passed (due), every other player has answered, or, under every player, one of them has
// said no.
func (t proposalTally) closed(now, due time.Time, rule decisionRule) bool {
	return !now.Before(due) || (t.others > 0 && len(t.NoAnswer) == 0) || (rule.everyPlayer() && t.ownNo())
}

// ownNo: a player answered no themselves (not by their standing preference).
func (t proposalTally) ownNo() bool {
	for id, answer := range t.answers {
		if _, byPreference := t.preferred[id]; answer == "object" && !byPreference {
			return true
		}
	}
	return false
}

// notVoting: who cast no vote (no answer, or a comment alone), for the log line: "; Cid did not vote".
func (t proposalTally) notVoting() string {
	if n := t.others - len(t.Agree) - len(t.Object); n > 0 {
		if len(t.NoAnswer) == n {
			return "; " + strings.Join(t.NoAnswer, ", ") + " did not vote"
		}
		return fmt.Sprintf("; %d did not vote", n)
	}
	return ""
}

// proposalSettlesHow: how a proposal settles, in every proposal's view and in the reply that posts one.
const proposalSettlesHow = "The party's vote settles it, and the server counts it: it carries when more vote for than against, with the proposer as one vote for, and at least one other player voted. A tie does not carry. A seat that doesn't answer, or answers with a comment alone, counts neither way, and a stand-in never votes for anyone. The GM may still settle it earlier. A party vote never gives one player's personal consent: to be sure of your own part, also send your character's own action."

// proposalClosesText: when a proposal's vote closes, for its view and the lines a player reads.
func proposalClosesText(now, due time.Time) string {
	if !now.Before(due) {
		return "its round of seats has passed: the vote is being counted now"
	}
	return fmt.Sprintf("the vote closes at %s (one full round of seats), or as soon as every other player has answered", clockText(due))
}

// openProposals: the campaign's open proposals, oldest first, with who answered what.
func openProposals(lobby int) ([]proposalView, error) {
	rows, err := db.Query(`SELECT p.id, p.character_id, COALESCE(c.name, ''), p.text, p.created_at, p.card_field, COALESCE(p.card_value, 'null'::jsonb),
		p.decision_rule, p.at_deadline, p.reserved, p.deadline_at, p.kind, p.other_kind, p.option_name, p.sent_back_fact FROM party_proposals p
		LEFT JOIN characters c ON c.id = p.character_id WHERE p.lobby_id = $1 AND p.status = 'open' ORDER BY p.id`, lobby)
	if err != nil {
		return nil, err
	}
	type raw struct {
		v        proposalView
		created  time.Time
		deadline sql.NullTime
	}
	var list []raw
	for rows.Next() {
		var x raw
		var cv []byte
		if err := rows.Scan(&x.v.ID, &x.v.ByCharacter, &x.v.By, &x.v.Text, &x.created, &x.v.CardField, &cv,
			&x.v.DecisionRule, &x.v.AtDeadline, &x.v.Reserved, &x.deadline, &x.v.Kind, &x.v.OtherKind, &x.v.Option, &x.v.NewFact); err != nil {
			rows.Close()
			return nil, err
		}
		if x.v.CardField != "" && string(cv) != "null" {
			x.v.CardValue = json.RawMessage(cv)
		}
		list = append(list, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 {
		return nil, err
	}
	var cardChars map[int]string
	for i := range list {
		if list[i].v.CardField == "" {
			continue
		}
		if cardChars == nil {
			if cardChars, err = partyCardChars(db, lobby); err != nil {
				return nil, err
			}
		}
		list[i].v.ProposedInFull = partyCardDescribe(list[i].v.CardField, list[i].v.CardValue, cardChars)
	}
	clock, err := clockOf(db, lobby)
	if err != nil {
		return nil, err
	}
	now := clock.now()
	ids := make([]int, len(list))
	for i, x := range list {
		ids[i] = x.v.ID
	}
	reviews, err := preferenceReviews(ids)
	if err != nil {
		return nil, err
	}
	var out []proposalView
	var seats map[int]roundSeat // read once, only when an every-player proposal waits on someone
	for _, x := range list {
		v := x.v
		v.since = x.created
		v.PreferenceReviews = reviews[v.ID]
		if v.proposalTally, err = tallyProposal(db, lobby, v.ID, v.ByCharacter, now); err != nil {
			return nil, err
		}
		v.VotesFor, v.VotesAgainst = v.votes()
		due := proposalDue(clock, x.created, x.deadline)
		v.DeadlineAt = due
		if v.DecisionRule != ruleEveryPlayer {
			v.SettlesWhen = proposalClosesText(now, due)
			v.SettlesHow = proposalSettlesHow
			out = append(out, v)
			continue
		}
		v.SettlesWhen = everyPlayerClosesText(now, due, v.AtDeadline, v.Reserved)
		v.SettlesHow = everyPlayerSettlesHow
		if len(v.noAnswer) > 0 {
			if seats == nil {
				if seats, err = seatStatesByID(lobby); err != nil {
					return nil, err
				}
			}
			v.WaitingOn = waitingLines(v.noAnswer, v.NoAnswer, seats)
			v.Held = heldLine(v.WaitingOn)
		}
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
		if pref := p.preferred[charID]; pref != 0 {
			own = append(own, fmt.Sprintf(`Your standing preference #%d answered party proposal #%d (%s proposes %q) for you, marked as your preference: %s. Answer it yourself before it closes to override it: POST /api/campaigns/%d/proposals/%d/answer.`,
				pref, p.ID, p.By, p.Text, p.answers[charID], lobby, p.ID))
			continue
		}
		if p.DecisionRule == ruleEveryPlayer {
			switch {
			case p.ByCharacter != charID && !p.answered[charID]:
				unanswered = append(unanswered, fmt.Sprintf(`You haven't answered a party proposal: #%d, %s proposes %q. Every player must agree (the party card's decision rule): answer with POST /api/campaigns/%d/proposals/%d/answer {"answer": "agree" or "object", "comment": "..."} (a comment alone is not a yes). %s`,
					p.ID, p.By, p.Text, lobby, p.ID, p.SettlesWhen))
			case p.Held != "":
				own = append(own, fmt.Sprintf("Held choice #%d (%q, every player must agree): %s. %s", p.ID, p.Text, p.Held, p.SettlesWhen))
			}
			continue
		}
		switch {
		case p.ByCharacter == charID:
			own = append(own, fmt.Sprintf("Your proposal #%d (%q): %d for (yours counts), %d against, no answer yet from %d; %s.", p.ID, p.Text, p.VotesFor, p.VotesAgainst, len(p.NoAnswer), p.SettlesWhen))
		case !p.answered[charID]:
			unanswered = append(unanswered, fmt.Sprintf(`You haven't answered a party proposal: #%d, %s proposes %q. Vote with POST /api/campaigns/%d/proposals/%d/answer {"answer": "agree" or "object", "comment": "..."} (a comment alone votes neither way); %s. The majority of the votes cast decides, and not voting counts neither way.`,
				p.ID, p.By, p.Text, lobby, p.ID, p.SettlesWhen))
		}
	}
	return append(unanswered, own...)
}

func proposalTableLine(text string) string { return "(Table, out of character) " + text }

// handleCampaignProposals: the proposals routes (parts: what follows "proposals" in the path).
// @Summary Party proposals: a choice the whole party makes together
// @Description GET lists the campaign's open proposals (who agreed, objected or hasn't answered, the votes for and against, and when each vote closes). A player POSTs {"text": "...", "reserved": false, "kind": "camp", "option": "the ridge"} to propose (kind is optional: what kind of choice it is, so a player's standing preference of that kind may answer it as their own vote, marked as such, until they answer themselves; one of route, errand, camp, rest, watch, pace, investigate, care, resupply_stop, other (with other_kind: its exact kind), bargain or protocol, the last two never answered by a preference; option names the option it proposes, for a preference that names one) (one open proposal each; a new one replaces it; up to 500 characters; reserved is set only by the request, never read from the words, and changes only the every-player rule's deadline: a reserved decision lapses, never falls back), POSTs .../proposals/{pid}/answer {"answer": "agree" | "object", "comment": "..."} (or a comment alone: answered, no preference; up to 300 characters; changeable until settled), or DELETEs its own proposal. The server settles each proposal by the party card's decision rule, stored on the proposal when it opens. Votes cast (the default): when its round of seats has passed, or as soon as every other player has answered, it carries if more voted for than against (the proposer is one vote for) and at least one other player voted; a tie does not carry unless the card's tie-breaker settles it, and a player who doesn't vote counts neither way. Every player: it carries once every other player has answered yes, and any player's own no drops it at once (a standing preference's no drops it when the vote closes); at its deadline (deadline_at: real time, two rounds of seats unless the card says shorter, never over 24 hours) a seat still silent, when nobody said no, makes it lapse or fall back to the votes cast, as the card says (a reserved one only lapses), recorded as "no answer from <seat>; <outcome>"; meanwhile waiting_on and held name each seat it waits on ("waiting on <character>, covered by stand-in"), and only that choice is held. The GM may settle one earlier: POST .../proposals/{pid}/settle {"outcome": "carried" | "changed" | "dropped", "note": "..."}. All of it is table talk out of character: immediate, never a turn. Only a character's own player answers (never a stand-in).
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
		case "challenge":
			cid := 0
			if len(parts) > 2 {
				if n, err := strconv.Atoi(parts[2]); err == nil && n > 0 {
					cid = n
				} else {
					writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "challenge_not_found", "message": "No such challenge: .../proposals/{pid}/challenge/{challenge_id}."})
					return
				}
			}
			if r.Method != http.MethodPost {
				methodNotAllowed(w, "POST")
				return
			}
			handlePreferenceChallenge(w, r, lobby, pid, cid) // a standing preference outside its scope (standing_orders_2024.go)
			return
		case "new-fact":
			if r.Method != http.MethodPost {
				methodNotAllowed(w, "POST")
				return
			}
			handleProposalNewFact(w, r, lobby, pid) // the choice goes back to the table (standing_orders_2024.go)
			return
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "proposal_not_found", "message": "No such proposal route: .../proposals/{proposal_id}/answer, /settle, /challenge or /new-fact."})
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
			"message": "Proposals are the players' own: the party's vote settles them, and the GM never answers or proposes for a character (a stand-in never answers). Nothing was changed."})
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
		Reserved    bool   `json:"reserved"`     // a reserved decision: under the every-player rule it only lapses at the deadline, never falls back
		Kind        string `json:"kind"`         // optional: what kind of choice (route, errand, camp, rest, watch, pace, investigate, care, resupply_stop, other, bargain, protocol): a standing preference of that kind may answer it (never bargain or protocol)
		OtherKind   string `json:"other_kind"`   // with kind other: its exact kind
		Option      string `json:"option"`       // optional: the named option it proposes (a preference naming it answers yes)
	}
	if !readRequest(w, r, &req) {
		return
	}
	kind := proposalKind{Kind: req.Kind, Other: req.OtherKind, Option: req.Option}
	if problem := proposalKindProblem(&kind); problem != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_kind", "message": problem + ". Nothing was proposed."})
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
	var opened openedProposal
	err := inTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE party_proposals SET status = 'withdrawn', settled_at = NOW(), note = 'replaced by a new proposal' WHERE lobby_id = $1 AND character_id = $2 AND status = 'open' AND card_field = ''`, lobby, charID); err != nil {
			return err
		}
		var err error
		opened, err = openProposalTx(tx, lobby, charID, text, "", nil, req.Reserved, kind)
		return err
	})
	if answerDBFailure(w, err, "the proposal") {
		return
	}
	id, name := opened.ID, characterNameOf(charID)
	if !opened.Rule.everyPlayer() {
		writeAction(db, lobby, charID, "proposal", text, proposalTableLine(fmt.Sprintf("%s proposes: %s. Vote with POST /api/campaigns/%d/proposals/%d/answer; the party's vote settles it after one round of seats, or once every other player has answered.", name, text, lobby, id)))
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "proposal_id": id, "reserved": opened.Reserved,
			"message": "Proposed to the table (out of character, in the campaign log). Each player sees it in my-turn until they answer; the party's vote settles it after one full round of seats, or as soon as every other player has answered. A new proposal replaces this one. It isn't your round's story action.", "settles_how": proposalSettlesHow})
		return
	}
	writeAction(db, lobby, charID, "proposal", text, proposalTableLine(fmt.Sprintf("%s proposes: %s. Every player must agree (the party card's decision rule): answer with POST /api/campaigns/%d/proposals/%d/answer. %s", name, text, lobby, id, opened.closesText())))
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "proposal_id": id, "reserved": opened.Reserved, "deadline_at": opened.Deadline,
		"message": "Proposed to the table (out of character, in the campaign log). Each player sees it in my-turn until they answer. " + opened.closesText() + " A new proposal replaces this one. It isn't your round's story action.", "settles_how": everyPlayerSettlesHow})
}

// answerProposal: a player answers another's proposal.
// @Summary Answer a party proposal
// @Description {"answer": "agree" | "object", "comment": "..."}, or a comment alone (answered, a vote neither way). Up to 300 characters; changeable until the vote closes. The answer that closes the vote (every other player has answered) settles it at once: the reply's settled says "carried" or "dropped". Only a character's own player answers (never the GM's account: a stand-in never answers); the proposer doesn't answer its own (it is one vote for).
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
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "own_proposal", "message": "It is your own proposal: it counts as one vote for already. Withdraw it with DELETE, or propose again to replace it."})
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
	reply := map[string]interface{}{"success": true, "proposal_id": pid, "answer": answer,
		"message": "Answered (out of character, in the campaign log). You can change it until the vote closes."}
	done, err := settleProposalByVote(lobby, pid) // the answer that closes the vote settles it
	if answerDBFailure(w, err, "the party's vote") {
		return
	}
	if done.Outcome != "" {
		reply["settled"] = done.Outcome
		reply["message"] = "Answered, and that closed the vote: " + done.Line
		if done.CardLine != "" {
			reply["party_card_changed"] = done.CardLine
		}
	}
	writeJSONStatus(w, http.StatusOK, reply)
}

// outcomeWords: a settled outcome in the campaign log's words.
var outcomeWords = map[string]string{"carried": "carried", "dropped": "did not carry", outcomeLapsed: "lapsed"}

// voteSettled: what settleProposalByVote did. Outcome is "" when the vote is still open (or someone else settled it).
type voteSettled struct {
	Outcome  string // "carried", "dropped" or "lapsed" (every player, no yes from every seat by the deadline)
	Line     string // the result as the campaign log says it
	CardLine string // a carried party card change, as the card's history says it
}

// settleProposalByVote: the server settles an open proposal by the decision rule it opened under, once its vote has closed
// (proposalTally.closed at its stored deadline; proposalTally.decide reads the outcome). It is the one place the server settles a proposal: an answer calls it, and so does the sweep (settleDueProposals). One transaction with
// the campaign locked, so an answer or a second sweep can't settle it twice. A carried party card change takes effect in the same
// transaction; one that no longer fits is dropped there (settlePartyCardChangeTx, party_card_2024.go).
func settleProposalByVote(lobby, pid int) (voteSettled, error) {
	var done voteSettled
	err := inTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`SELECT id FROM lobbies WHERE id = $1 FOR UPDATE`, lobby); err != nil {
			return err
		}
		var by int
		var text, field string
		var raw []byte
		var created time.Time
		var deadline sql.NullTime
		terms := proposalTerms{}
		err := tx.QueryRow(`SELECT character_id, text, created_at, card_field, card_value, decision_rule, at_deadline, reserved, deadline_at
			FROM party_proposals WHERE id = $1 AND lobby_id = $2 AND status = 'open' FOR UPDATE`,
			pid, lobby).Scan(&by, &text, &created, &field, &raw, &terms.Rule.Rule, &terms.Rule.AtDeadline, &terms.Reserved, &deadline)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		clock, err := clockOf(tx, lobby)
		if err != nil {
			return err
		}
		tally, err := tallyProposal(tx, lobby, pid, by, clock.now())
		if err != nil || !tally.closed(clock.now(), proposalDue(clock, created, deadline), terms.Rule) {
			return err
		}
		var proposer string
		if err := tx.QueryRow(`SELECT name FROM characters WHERE id = $1`, by).Scan(&proposer); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, terms.TieBreaker, err = decisionRuleOf(tx, lobby); err != nil {
			return err
		}
		terms.Proposer = by
		outcome, why := tally.decide(terms)
		every := terms.Rule.everyPlayer()
		refused, err := refusedPreferences(tx, pid)
		if err != nil {
			return err
		}
		record := tally.settledRecord(pid, text, terms, outcome)
		words := record.words(tally.ByPreference, refused)
		if outcome != "carried" {
			done.Outcome = outcome
			note := "not carried by the party's vote: " + why
			done.Line = fmt.Sprintf("The party's vote: %s's proposal (%q) did not carry: %s%s.", proposer, text, why, tally.notVoting()) + words
			if every {
				note = outcome + ": " + why
				done.Line = fmt.Sprintf("The party's decision (every player must agree): %s's proposal (%q) %s: %s.", proposer, text, outcomeWords[outcome], why) + words
			}
			if _, err := tx.Exec(`UPDATE party_proposals SET status = 'settled', outcome = $3, note = $2, settled_at = NOW() WHERE id = $1`, pid, note, outcome); err != nil {
				return err
			}
			if err := recordDecision(tx, lobby, record); err != nil {
				return err
			}
			return writeAction(tx, lobby, 0, "proposal_settled", "", proposalTableLine(done.Line))
		}
		done.Outcome = "carried"
		done.Line = fmt.Sprintf("The party's vote: %s's proposal (%q) carried, %s%s.", proposer, text, why, tally.notVoting()) + words
		note := "carried by the party's vote: " + why
		if every {
			note = "carried: " + why
			done.Line = fmt.Sprintf("The party's decision (every player must agree): %s's proposal (%q) carried: %s.", proposer, text, why) + words
		}
		if field != "" { // a party card change takes effect, or is dropped when it no longer fits
			done.CardLine, err = settlePartyCardChangeTx(tx, lobby, pid, field, raw, by, fmt.Sprintf("proposal #%d, carried by the party's vote", pid), "carried", note)
			if err != nil {
				return err
			}
			if done.CardLine == "" { // the party agreed to it, and it changed nothing
				record.Progress, record.Followed = progressUnrelated, nil
				if err := recordDecision(tx, lobby, record); err != nil {
					return err
				}
				done.Outcome, done.Line = "dropped", "The party card change no longer fits, so it was dropped (the campaign log says why)."
				return nil
			}
		} else if _, err := tx.Exec(`UPDATE party_proposals SET status = 'settled', outcome = 'carried', note = $2, settled_at = NOW() WHERE id = $1`, pid, note); err != nil {
			return err
		}
		if err := recordDecision(tx, lobby, record); err != nil {
			return err
		}
		return writeAction(tx, lobby, 0, "proposal_settled", "", proposalTableLine(done.Line))
	})
	if err != nil {
		return voteSettled{}, err
	}
	return done, nil
}

// settleDueProposals: the server settles every open proposal whose vote has closed (only: one campaign; 0: every campaign). The
// 5-minute sweep runs it, so a proposal never waits on a seat that isn't playing, nor on the GM.
func settleDueProposals(only int) {
	if db == nil {
		return
	}
	rows, err := db.Query(`SELECT id, lobby_id FROM party_proposals WHERE status = 'open' AND ($1 = 0 OR lobby_id = $1) ORDER BY id`, only)
	if err != nil {
		log.Printf("party votes sweep: %v", err)
		return
	}
	var open [][2]int
	for rows.Next() {
		var p [2]int
		if rows.Scan(&p[0], &p[1]) == nil {
			open = append(open, p)
		}
	}
	rows.Close()
	for _, p := range open {
		if _, err := settleProposalByVote(p[1], p[0]); err != nil {
			log.Printf("party votes sweep: proposal %d: %v", p[0], err)
		}
	}
}

// settleProposal: the GM settles a proposal; the outcome goes to the log, out of character.
// @Summary Settle a party proposal (GM)
// @Description {"outcome": "carried" | "changed" | "dropped", "note": "..."}. Never required: the party's vote settles a proposal by itself. The GM has the final word and may settle one before its vote closes; the reply notes who had not answered (early).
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
	if outcome == "carried" { // a party card change must still fit before it is carried (review 05f7818 #4)
		problem, err := partyCardCarryCheck(lobby, pid)
		if answerDBFailure(w, err, "the proposal") {
			return
		}
		if problem != "" {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "card_change_no_longer_valid",
				"message": "This party card change no longer fits: " + problem + " Settle it as \"dropped\" (or \"changed\", saying how in note). Nothing was changed."})
			return
		}
	}
	var applied, words string
	err = inTx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE party_proposals SET status = 'settled', outcome = $2, note = $3, settled_at = NOW() WHERE id = $1 AND status = 'open'`, pid, outcome, note)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errProposalSettled
		}
		record := decisionRecord{ProposalID: pid, Decision: decisionGroup, Progress: progressUnrelated, Rule: ruleGM}
		if outcome != "dropped" { // carried, or carried in a changed form
			record.Progress, record.Followed = progressMoved, p.followers()
		}
		if err := recordDecision(tx, lobby, record); err != nil {
			return err
		}
		refused, err := refusedPreferences(tx, pid)
		if err != nil {
			return err
		}
		words = record.words(p.ByPreference, refused)
		if outcome == "carried" { // a party card change takes effect in the same transaction (party_card_2024.go)
			applied, err = partyCardCarryTx(tx, lobby, pid)
		}
		return err
	})
	if errors.Is(err, errProposalSettled) {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "proposal_settled", "message": "That proposal was settled meanwhile. Nothing was changed."})
		return
	}
	if answerDBFailure(w, err, "the proposal") {
		return
	}
	line := fmt.Sprintf("The party's decision: %s's proposal (%q) is %s (%d agree, %d object, %d no answer)", p.By, p.Text, outcome, len(p.Agree), len(p.Object), len(p.NoAnswer))
	if note != "" {
		line += ": " + note
	}
	recordGMAction(db, lobby, "proposal_settled", note, proposalTableLine(line+"."+words))
	reply := map[string]interface{}{"success": true, "proposal_id": pid, "outcome": outcome,
		"message": "Settled: the campaign log (the feed every player reads) says so. Narrate what follows."}
	if applied != "" {
		reply["party_card_changed"] = applied
	}
	if len(p.NoAnswer) > 0 { // the GM has the final word; the reply notes it was before the vote closed
		reply["early"] = "Settled before the party's vote closed: " + strings.Join(p.NoAnswer, ", ") + " had not answered."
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

// errProposalSettled: the proposal was settled by someone else between the read and the write.
var errProposalSettled = errors.New("proposal settled meanwhile")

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

// proposalVoteWords: words that read like casting a vote in a declaration ("votes yes", "her yes still stands", "aye"), with or
// without an open proposal (Campaign 94, Dec 15 2026: three players voted in story prose on plans no one had proposed).
var proposalVoteWords = regexp.MustCompile(`(?i)\b(votes?|voted|voting|aye|nay|(yes|no) to|(my|her|his|their|own) (yes|no))\b`)

// proposalAnswerHintFor returns a non-blocking hint when a declaration reads like a vote on a party plan.
func proposalAnswerHintFor(lobby, char int, description string) string {
	if lobby == 0 || !(proposalAnswerWords.MatchString(description) || proposalVoteWords.MatchString(description)) {
		return ""
	}
	list, err := openProposals(lobby)
	if err != nil {
		return ""
	}
	return proposalAnswerHint(lobby, char, list, description)
}

// proposalAnswerHint is the pure check. A declaration with an answer word (yes, agree, object ...) that names an open proposal's
// subject words gets that proposal's answer request: the newest that matches, never the proposer's own (char), and never a proposal
// it doesn't name (the hint once fell back to the newest open proposal, and sent three votes on a skiff to a party card change).
// A declaration that reads as a vote and names no open proposal is told how a party plan is proposed. A hint only: the declaration
// is taken as it is.
func proposalAnswerHint(lobby, char int, list []proposalView, description string) string {
	if strings.TrimSpace(description) == "" {
		return ""
	}
	if proposalAnswerWords.MatchString(description) {
		normDesc := " " + normalizeSpellText(description) + " "
		for i := len(list) - 1; i >= 0; i-- {
			if list[i].ByCharacter == char {
				continue
			}
			for _, w := range proposalSubjectWords(list[i].Text) {
				if strings.Contains(normDesc, " "+w+" ") {
					return fmt.Sprintf(`If you meant to answer the open party proposal #%d (%q), send POST /api/campaigns/%d/proposals/%d/answer {"answer": "agree" | "object"} (answering is table talk: free, never a turn). Your declaration was taken as it is.`,
						list[i].ID, firstLine(list[i].Text, 80), lobby, list[i].ID)
				}
			}
		}
	}
	if proposalVoteWords.MatchString(description) {
		return fmt.Sprintf(`This reads as a vote on a party plan. A turn is what your character does now. A plan the whole party decides together is a proposal: POST /api/campaigns/%d/proposals {"text": "..."} (table talk: free, never a turn); the party's vote settles it by the majority of the votes cast. Your declaration was taken as it is.`, lobby)
	}
	return ""
}
