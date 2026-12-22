package main

// The party's decision rule (standing orders spec, section 1; the owner's decisions: each table picks when it adopts the rule, and the
// default deadline is two rounds of seats). A binding part of the party card (party_card_2024.go), changed like the other binding parts:
// by a carried proposal, at once in a party of one player, or by the GM directly (logged).
//
//   - votes cast: the default and the rule of every proposal before the card held one: the majority of the votes cast
//     (proposalTally.carries), its vote closing after one round of seats (proposalWait) or once every other player has answered.
//   - every player: a yes from every other player's seat (the proposer is one yes). The deadline is real time, never story time: the
//     table's shorter one from the card, else two rounds of seats (everyPlayerRounds x proposalWait), never over 24 hours; the exact
//     time is stored on the proposal when it opens (openProposalTx). The card can't hold every player without the at-deadline choice
//     (lapse, or fall back to votes cast): there is no server default (at_deadline_required).
//     A no from any other player drops the proposal, whoever is still silent: silence never outvotes it. The player's own no drops it at
//     once (proposalTally.ownNo); a standing preference's no waits for the vote to close, so its player can still answer for themselves
//     or its scope be challenged.
//   - A reserved proposal (reserved: true, set by its request, never read from its words) changes only the every-player outcome at
//     the deadline: it lapses, never falls back. Under votes cast it settles as any other.
//   - The tie-breaker (a named character, or none: the status quo stands; never the GM) settles only a tie of the votes cast, and
//     never fills a missing yes under every player.
//   - A lapsed or fallen-back proposal records "no answer from <seat(s)>; <outcome>", never "every player agreed".
//   - While a proposal waits under every player, each seat it waits on is named, with its seat state (seat_state_2024.go): "waiting on
//     Bram, covered by stand-in". Only that choice is held: nothing else reads it.
//
// proposalTally.decide is the one reading of a closed vote under either rule; settleProposalByVote (party_proposals_2024.go) is still
// the one place the server settles a proposal.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	ruleVotesCast   = "votes cast"
	ruleEveryPlayer = "every player"

	atDeadlineLapse    = "lapse"
	atDeadlineFallBack = "fall back to votes cast"

	everyPlayerRounds      = 2              // the default deadline under every player: two full rounds of seats (the owner, Dec 22 2026)
	everyPlayerDeadlineCap = 24 * time.Hour // never longer, whatever else says so

	outcomeLapsed = "lapsed" // a party_proposals outcome: under every player, no yes from every seat by the deadline
)

// decisionRuleAbout: the decision rule part's description (the card's field list and its route's documentation).
const decisionRuleAbout = `how the party decides together: {"rule": "votes cast"} (the default: the majority of the votes cast) or {"rule": "every player", "at_deadline": "lapse" | "fall back to votes cast", "deadline_minutes": N} (a yes from every player's seat, and any player's no drops it at once; at_deadline is what happens when a seat stays silent: it is required, with no default; the deadline is real time, two rounds of seats unless deadline_minutes shortens it, never over 24 hours)`

// decisionRule: the card's decision rule, as stored on the card and copied onto each proposal when it opens.
type decisionRule struct {
	Rule            string `json:"rule"`                       // votes cast or every player
	AtDeadline      string `json:"at_deadline,omitempty"`      // every player: lapse, or fall back to votes cast
	DeadlineMinutes int    `json:"deadline_minutes,omitempty"` // every player: the table's shorter deadline (0: the default)
}

func (d decisionRule) everyPlayer() bool { return d.Rule == ruleEveryPlayer }

// everyPlayerDefaultWait: two rounds of seats, never over the cap.
func everyPlayerDefaultWait() time.Duration {
	if w := everyPlayerRounds * proposalWait; w < everyPlayerDeadlineCap {
		return w
	}
	return everyPlayerDeadlineCap
}

// wait: how long a proposal opened under this rule waits for its answers. Votes cast: one round of seats. Every player: the card's
// shorter deadline, else two rounds of seats; never over 24 hours.
func (d decisionRule) wait() time.Duration {
	if !d.everyPlayer() {
		return proposalWait
	}
	w := everyPlayerDefaultWait()
	if c := time.Duration(d.DeadlineMinutes) * time.Minute; c > 0 && c < w {
		w = c
	}
	return w
}

// decisionRuleWords: a rule's words, for a reader.
var decisionRuleWords = map[string]string{
	"votes": ruleVotesCast, "votes cast": ruleVotesCast, "votes_cast": ruleVotesCast, "majority": ruleVotesCast,
	"every player": ruleEveryPlayer, "every_player": ruleEveryPlayer,
	"lapse": atDeadlineLapse, "lapses": atDeadlineLapse,
	"fall back": atDeadlineFallBack, "fall_back": atDeadlineFallBack, "fallback": atDeadlineFallBack, "fall back to votes cast": atDeadlineFallBack,
	"fall_back_to_votes_cast": atDeadlineFallBack,
}

func decisionWord(s string) string {
	return decisionRuleWords[strings.ToLower(strings.TrimSpace(s))]
}

// decisionRuleValue is the one check of a decision rule value: the rule to store, or a refusal's code and message.
func decisionRuleValue(raw json.RawMessage) (decisionRule, string, string) {
	var in struct {
		Rule            string `json:"rule"`
		AtDeadline      string `json:"at_deadline"`
		DeadlineMinutes *int   `json:"deadline_minutes"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil {
		var word string
		if json.Unmarshal(raw, &word) != nil {
			return decisionRule{}, "invalid_decision_rule", `decision_rule is {"rule": "votes cast"} or {"rule": "every player", "at_deadline": "lapse" | "fall back to votes cast", "deadline_minutes": N (optional)}.`
		}
		in.Rule = word
	}
	defMinutes := int(everyPlayerDefaultWait() / time.Minute)
	d := decisionRule{Rule: decisionWord(in.Rule)}
	switch d.Rule {
	case ruleVotesCast:
		if in.AtDeadline != "" || in.DeadlineMinutes != nil {
			return decisionRule{}, "invalid_decision_rule", "votes cast has no deadline choice: at_deadline and deadline_minutes go only with every player."
		}
		return d, "", ""
	case ruleEveryPlayer:
	default:
		return decisionRule{}, "invalid_decision_rule", `rule is "votes cast" or "every player".`
	}
	switch at := decisionWord(in.AtDeadline); at {
	case atDeadlineLapse, atDeadlineFallBack:
		d.AtDeadline = at
	case "":
		if strings.TrimSpace(in.AtDeadline) == "" {
			return decisionRule{}, "at_deadline_required", `every player needs the table's choice of what happens at the deadline, in the same change: "at_deadline": "lapse" or "fall back to votes cast". There is no default.`
		}
		fallthrough
	default:
		return decisionRule{}, "invalid_decision_rule", `at_deadline is "lapse" or "fall back to votes cast".`
	}
	if in.DeadlineMinutes != nil {
		if m := *in.DeadlineMinutes; m < 1 || m > defMinutes {
			return decisionRule{}, "invalid_decision_rule", fmt.Sprintf("deadline_minutes may only shorten the default deadline (two rounds of seats, %d minutes): 1 to %d, or leave it out.", defMinutes, defMinutes)
		}
		if *in.DeadlineMinutes < defMinutes {
			d.DeadlineMinutes = *in.DeadlineMinutes
		}
	}
	return d, "", ""
}

// decisionRuleUnset: the decision rule part when the table hasn't chosen one: what the server does meanwhile, never as the party's choice.
// The server doesn't read the laws' words, so a law about how the party decides needs this part set to match it.
const decisionRuleUnset = "Not chosen by the table yet. The server settles proposals by votes cast until the party sets a rule. If one of your laws says how you decide, set this to match it."

// decisionRuleUnsetBrief: the same in the card's brief (my-turn, the scene brief), when the card holds laws.
const decisionRuleUnsetBrief = "not chosen yet: the server counts votes cast; a law about deciding needs this set to match"

// decisionRuleDescribe: the stored rule in words.
func decisionRuleDescribe(v json.RawMessage) string {
	var d decisionRule
	if len(v) == 0 || json.Unmarshal(v, &d) != nil || d.Rule == "" {
		return decisionRuleUnset
	}
	if !d.everyPlayer() {
		return ruleVotesCast
	}
	return fmt.Sprintf("every player (a yes from every player's seat within %s; at the deadline: %s)", durationWords(d.wait()), d.AtDeadline)
}

// durationWords: "2 hours", "90 minutes".
func durationWords(d time.Duration) string {
	if d%time.Hour == 0 {
		if d == time.Hour {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", int(d/time.Hour))
	}
	return fmt.Sprintf("%d minutes", int(d/time.Minute))
}

// decisionRuleOf: the card's rule and tie-breaker (votes cast and none when the card holds none). q: the database, or the
// transaction that opens or settles a proposal.
func decisionRuleOf(q rowQuerier, lobby int) (decisionRule, int, error) {
	card, err := partyCardRead(q, lobby)
	if err != nil {
		return decisionRule{}, 0, err
	}
	d := decisionRule{Rule: ruleVotesCast}
	if raw := card["decision_rule"]; len(raw) > 0 {
		var stored decisionRule
		if json.Unmarshal(raw, &stored) == nil && stored.Rule != "" {
			d = stored
		}
	}
	var tie int
	if raw := card["tie_breaker"]; len(raw) > 0 {
		json.Unmarshal(raw, &tie)
	}
	return d, tie, nil
}

// openedProposal: a proposal as openProposalTx stored it.
type openedProposal struct {
	ID       int
	Rule     decisionRule
	Reserved bool
	Deadline time.Time // campaign clock (real time, or a test server's test clock)
}

// openProposalTx is the one way a proposal opens (a player's proposal and a binding party card change): the card's decision rule, its
// at-deadline choice and, under every player, the exact deadline are stored on the proposal now, so a later change of the card never
// moves an open vote. Under votes cast the vote closes one round of seats after the opening (proposalDue), as it always has. kind is what
// kind of choice it is (proposalKindProblem checked it; a party card change is protocol), which a standing preference reads.
func openProposalTx(tx *sql.Tx, lobby, charID int, text, field string, cardValue []byte, reserved bool, kind proposalKind) (openedProposal, error) {
	rule, _, err := decisionRuleOf(tx, lobby)
	if err != nil {
		return openedProposal{}, err
	}
	now, err := campaignNow(tx, lobby)
	if err != nil {
		return openedProposal{}, err
	}
	o := openedProposal{Rule: rule, Reserved: reserved, Deadline: now.Add(rule.wait()).UTC()}
	var value, deadline interface{}
	if field != "" {
		value = cardValue
	}
	if rule.everyPlayer() { // votes cast keeps its one round of seats from the opening (proposalDue), exactly as before the rule existed
		deadline = o.Deadline
	}
	if field != "" {
		kind = proposalKind{Kind: "protocol"} // a party card change never takes a standing preference
	}
	err = tx.QueryRow(`INSERT INTO party_proposals (lobby_id, character_id, text, card_field, card_value, reserved, decision_rule, at_deadline, deadline_at,
		kind, other_kind, option_name)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`, lobby, charID, text, field, value, reserved, rule.Rule, rule.AtDeadline, deadline,
		kind.Kind, kind.Other, kind.Option).Scan(&o.ID)
	if err != nil {
		return o, err
	}
	return o, recordPendingTx(tx, lobby, o.ID) // what it waits on, when it waits on someone (decision_records_2024.go)
}

// closesText: when an every-player proposal settles, said when it opens.
func (o openedProposal) closesText() string {
	return everyPlayerClosesText(time.Time{}, o.Deadline, o.Rule.AtDeadline, o.Reserved)
}

// everyPlayerClosesText: when an every-player proposal settles and what happens at its deadline (now zero: said as it opens).
func everyPlayerClosesText(now, due time.Time, atDeadline string, reserved bool) string {
	if !now.IsZero() && !now.Before(due) {
		return "its deadline has passed: it is being settled now."
	}
	then := "it lapses"
	switch {
	case reserved:
		then = "it lapses (a reserved decision never falls back)"
	case atDeadline == atDeadlineFallBack:
		then = "the votes cast decide it"
	}
	return fmt.Sprintf("It carries as soon as every other player has answered yes, and one player's no drops it at once; if a seat is still silent at the deadline, %s, %s. Only this choice is held: play goes on.", clockText(due), then)
}

// everyPlayerSettlesHow: how a proposal settles under every player, in its view and the reply that opens one.
const everyPlayerSettlesHow = "The party card's decision rule is every player: a proposal carries only with a yes from every other player's seat (the proposer is one yes), and any player's own no drops it at once (a standing preference's no drops it when the vote closes). A comment alone is not a yes. If a seat is still silent at the deadline (real time, stored when it opened) and nobody said no, it lapses or the votes cast decide it, as the card says; a reserved decision only lapses. A stand-in never answers for anyone, and the tie-breaker never fills a missing yes. The GM may still settle it earlier."

// proposalTerms: what a closed vote is read with, besides its answers.
type proposalTerms struct {
	Rule       decisionRule // as stored on the proposal when it opened
	Reserved   bool
	TieBreaker int // the card's tie-breaker now (0: none)
	Proposer   int
}

// decide is the one reading of a closed vote (proposalTally.closed): its outcome (carried, dropped or lapsed) and why, for the
// proposal's note and the campaign log. Under every player a no drops it, reserved or not, whoever is silent: the at-deadline choice
// reads only a vote nobody said no to. A lapsed or fallen-back result says who gave no answer, never that every player agreed.
func (t proposalTally) decide(terms proposalTerms) (outcome, why string) {
	if !terms.Rule.everyPlayer() {
		return t.votesCast(terms)
	}
	if len(t.Agree) == t.others {
		return "carried", "every player agreed"
	}
	if len(t.Object) > 0 {
		return "dropped", "not every player said yes: " + strings.Join(t.Object, ", ") + " objected"
	}
	if len(t.NoAnswer) == 0 { // every seat answered, and not every one said yes
		return "dropped", fmt.Sprintf("not every player said yes: %d answered with a comment alone", t.others-len(t.Agree))
	}
	missing := "no answer from " + strings.Join(t.NoAnswer, ", ")
	switch {
	case terms.Reserved:
		return outcomeLapsed, missing + "; lapsed at the deadline (a reserved decision never falls back)"
	case terms.Rule.AtDeadline == atDeadlineFallBack:
		outcome, why := t.votesCast(terms)
		return outcome, missing + "; fell back to votes cast: " + outcome + ", " + why
	}
	return outcomeLapsed, missing + "; lapsed at the deadline"
}

// votesCast: the votes-cast reading (carries), with the tie-breaker's vote settling a tie: its agree carries (the proposer's own
// proposal is its yes), its objection drops; a tie-breaker who didn't vote leaves things as they are.
func (t proposalTally) votesCast(terms proposalTerms) (string, string) {
	carried, why := t.carries()
	yes, no := t.votes()
	if terms.TieBreaker != 0 && yes == no && len(t.Agree)+len(t.Object) > 0 {
		vote, name := t.answers[terms.TieBreaker], t.names[terms.TieBreaker]
		if terms.TieBreaker == terms.Proposer {
			vote = "agree"
		}
		if name == "" {
			name = "the tie-breaker"
		}
		switch vote {
		case "agree":
			return "carried", why + ", settled by the tie-breaker, " + name + ", for"
		case "object":
			return "dropped", why + ", settled by the tie-breaker, " + name + ", against"
		}
		return "dropped", why + "; the tie-breaker, " + name + ", did not vote, so things stay as they are"
	}
	if carried {
		return "carried", why
	}
	return "dropped", why
}

// proposalDue: when a proposal's wait ends, on the campaign clock: the deadline stored when it opened (every player); a votes-cast
// proposal waits one round of seats from its opening.
func proposalDue(clock campaignClock, created time.Time, deadline sql.NullTime) time.Time {
	if deadline.Valid {
		return deadline.Time.UTC()
	}
	return clock.at(created).Add(proposalWait)
}

// waitingLines: under every player, each seat a proposal still waits on, with its seat state ("waiting on Bram, covered by stand-in",
// "waiting on Cleo, away until 2026-12-30").
func waitingLines(ids []int, names []string, seats map[int]roundSeat) []string {
	out := make([]string, 0, len(ids))
	for i, id := range ids {
		line := "waiting on " + names[i]
		if s, ok := seats[id]; ok {
			if s.State == seatCovered {
				line += ", covered by stand-in"
			}
			if s.Away {
				line += ", " + s.awayWords()
			}
		}
		out = append(out, line)
	}
	return out
}

// heldLine: an every-player proposal's held choice, one line ("held: waiting on Bram, covered by stand-in; waiting on Cleo").
func heldLine(waiting []string) string {
	if len(waiting) == 0 {
		return ""
	}
	return "held: " + strings.Join(waiting, "; ")
}

// heldKey: Campaign Health's name for a proposal held under every player: the word its decision record holds.
const heldKey = decisionReservedWait

// heldChoices: Campaign Health's lines for the proposals held under every player (the GM inbox's entries, inboxEntry.Held): shown as
// held choices, never as a wait on the GM or a stall (campaignHealthReasons never sees them).
func heldChoices(items []inboxEntry) []string {
	out := []string{}
	for _, e := range items {
		if e.Kind == "party_proposal" && e.Held != "" {
			out = append(out, fmt.Sprintf("Held choice (%s): %s's proposal %q, %s", heldKey, e.Who, e.What, e.Held))
		}
	}
	return out
}
