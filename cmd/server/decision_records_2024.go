package main

// How the party's choices came out, on two axes (standing orders spec v3, section 4). One label per event hid real states: a standing
// preference can decide a choice while the party moves on, and a choice can wait on one player while the rest of the story continues.
// So each record holds how the choice was decided (decision) and what the story did (progress), with the rule applied, who followed a
// choice they didn't vote for, whom it waits on, any cost, the choice still open and, for an interrupted plan, what triggered it.
//
// Written in the transaction of the event it records, from stored state only (votes, preferences, deadlines, a plan's steps), never
// from the words of a narration:
//   - a proposal that settles, by the vote (settleProposalByVote) or by the GM (settleProposal): proposalTally.settledRecord;
//   - a proposal that waits on a player: under every player, or a bargain, which no standing preference answers (recordPendingTx, as it
//     opens, or when a new fact or a scope challenge puts a preference's vote aside);
//   - a standing plan's end (endPlansTx, standing_plans_2024.go).
//
// recordDecision is the one writer (TestNoOtherDecisionRecordWriter). A proposal has at most one waiting and one final record, a plan one
// final record (unique indexes), so a retry or a second sweep writes nothing more. The feed's line of the event carries the record's words
// (settledRecord's words, a plan's stop line); the GM's scene brief lists the records since the last narration (decision_records).

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

// How a choice was decided, or what it waits on.
const (
	decisionGroup        = "group_decided"
	decisionPreference   = "preference_applied"      // a standing preference's vote is on the side that decided it
	decisionPersonal     = "personal_choice_pending" // a player's own choice: no standing preference may answer it
	decisionReservedWait = "reserved_consent_wait"   // held until every player has said yes
	decisionInterrupted  = "plan_interrupted"        // a plan stopped before its end
	decisionLapsed       = "lapsed_at_deadline"      // nobody decided it in time
)

// What the story did on it.
const (
	progressMoved     = "moved"
	progressStopped   = "stopped_at_boundary"          // a plan: its next step did not run
	progressUnrelated = "unrelated_progress_continues" // this choice changed nothing; nothing else was held
)

// The axes' words, as the table's constraints hold them (TestDecisionRecordWords).
var (
	decisionAxis = []string{decisionGroup, decisionPreference, decisionPersonal, decisionReservedWait, decisionInterrupted, decisionLapsed}
	progressAxis = []string{progressMoved, progressStopped, progressUnrelated}
	pendingAxis  = []string{decisionPersonal, decisionReservedWait} // the decisions of a waiting record; every other is final
)

// The rules a record names besides the decision rule's own words.
const (
	ruleFellBack = "every player, fell back to votes cast"
	ruleGM       = "the GM settled it"
	rulePlan     = "the party's plan"
)

// decisionRecord: one record. Exactly one of ProposalID and PlanID.
type decisionRecord struct {
	ProposalID int
	PlanID     int
	Decision   string
	Progress   string
	Rule       string
	Followed   []string // who goes along with a carried choice without having voted for it
	WaitingOn  []string // a waiting record: whom, when it began to wait
	Cost       string   // what it really cost ("" for nothing: no proposal or plan step spends anything)
	OpenChoice string   // the choice still open
	Trigger    string   // an interrupted or lapsed plan: what stopped it
}

func (r decisionRecord) pending() bool { return slices.Contains(pendingAxis, r.Decision) }

// recordDecision writes a record in the event's transaction; one already written for the same proposal or plan stays as it is.
func recordDecision(tx *sql.Tx, lobby int, r decisionRecord) error {
	_, err := tx.Exec(`INSERT INTO decision_records (lobby_id, proposal_id, plan_id, pending, decision, progress, rule_applied, followed, waiting_on, cost, open_choice, trigger)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) ON CONFLICT DO NOTHING`, lobby, nullInt(r.ProposalID), nullInt(r.PlanID), r.pending(),
		r.Decision, r.Progress, r.Rule, pq.Array(append([]string{}, r.Followed...)), pq.Array(append([]string{}, r.WaitingOn...)), r.Cost, r.OpenChoice, r.Trigger)
	return err
}

// settledRecord: a settled proposal's record, from its votes. A preference decided it when a standing preference's vote is on the side
// that won; a proposal nobody else voted on by its deadline lapsed, under either rule.
func (t proposalTally) settledRecord(pid int, text string, terms proposalTerms, outcome string) decisionRecord {
	r := decisionRecord{ProposalID: pid, Decision: decisionGroup, Progress: progressUnrelated, Rule: terms.Rule.Rule}
	every, silent := terms.Rule.everyPlayer(), len(t.NoAnswer) > 0
	if every && silent && len(t.Object) == 0 && outcome != outcomeLapsed {
		r.Rule = ruleFellBack
	}
	won := "object"
	if outcome == "carried" {
		won, r.Progress, r.Followed = "agree", progressMoved, t.followers()
	}
	for id := range t.preferred {
		if t.answers[id] == won {
			r.Decision = decisionPreference
		}
	}
	if outcome == outcomeLapsed || ((silent || t.others == 0) && len(t.Agree)+len(t.Object) == 0) {
		r.Decision, r.OpenChoice = decisionLapsed, text
	}
	return r
}

// followers: the players who go along with a carried choice without having voted for it, in seat-id order.
func (t proposalTally) followers() []string {
	var ids []int
	for id := range t.names {
		if t.answers[id] != "agree" {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	var out []string
	for _, id := range ids {
		out = append(out, t.names[id])
	}
	return out
}

// words: what a settled proposal's feed line adds to its result: the rule, who follows, whose vote was a standing preference, and each
// preference that didn't count (refused, refusedPreferences).
func (r decisionRecord) words(byPreference, refused []string) string {
	s := ""
	if r.Rule == ruleVotesCast {
		s += " By votes cast."
	}
	if len(r.Followed) > 0 {
		s += " Following the party's choice: " + strings.Join(r.Followed, ", ") + "."
	}
	if len(byPreference) > 0 {
		s += " Voted by standing preference: " + strings.Join(byPreference, ", ") + "."
	}
	for _, p := range refused {
		s += " " + p + "."
	}
	if r.Decision == decisionLapsed {
		s += " Nothing else was held."
	}
	return s
}

// recordPendingTx records that an open proposal waits on its players, when it does: under every player, until each has said yes; under
// votes cast only a bargain, which is each player's own to answer. A proposal nobody still has to answer, or any other votes-cast one,
// waits on no one (a silent seat never holds it).
func recordPendingTx(tx *sql.Tx, lobby, pid int) error {
	var by int
	var text, rule, kind string
	err := tx.QueryRow(`SELECT character_id, text, decision_rule, kind FROM party_proposals WHERE id = $1 AND lobby_id = $2 AND status = 'open'`, pid, lobby).
		Scan(&by, &text, &rule, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	r := decisionRecord{ProposalID: pid, Progress: progressUnrelated, Rule: rule, OpenChoice: text}
	switch {
	case rule == ruleEveryPlayer:
		r.Decision = decisionReservedWait
	case kind == "bargain":
		r.Decision = decisionPersonal
	default:
		return nil
	}
	now, err := campaignNow(tx, lobby)
	if err != nil {
		return err
	}
	t, err := tallyProposal(tx, lobby, pid, by, now)
	if err != nil || len(t.NoAnswer) == 0 {
		return err
	}
	r.WaitingOn = t.NoAnswer
	return recordDecision(tx, lobby, r)
}

// decisionRecordsShown: how many records the scene brief lists.
const decisionRecordsShown = 10

// decisionRecordsSince: the campaign's records for the GM's scene brief, newest first: the final ones since the last narration, and each
// one still waiting (its proposal is open), with whom it waits on now.
func decisionRecordsSince(lobby int, since time.Time) ([]map[string]interface{}, error) {
	rows, err := db.Query(`SELECT COALESCE(p.text, s.goal, ''), COALESCE(r.proposal_id, 0), COALESCE(r.plan_id, 0), r.decision, r.progress, r.rule_applied,
			r.followed, r.waiting_on, r.cost, r.open_choice, r.trigger, r.at
		FROM decision_records r LEFT JOIN party_proposals p ON p.id = r.proposal_id LEFT JOIN standing_plans s ON s.id = r.plan_id
		WHERE r.lobby_id = $1 AND CASE WHEN r.pending THEN p.status = 'open' ELSE r.at > $2 END
		ORDER BY r.id DESC LIMIT $3`, lobby, since, decisionRecordsShown)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]interface{}
	waiting := map[int]map[string]interface{}{} // by proposal: the waiting ones
	for rows.Next() {
		var what string
		var r decisionRecord
		var at time.Time
		if err := rows.Scan(&what, &r.ProposalID, &r.PlanID, &r.Decision, &r.Progress, &r.Rule, pq.Array(&r.Followed), pq.Array(&r.WaitingOn),
			&r.Cost, &r.OpenChoice, &r.Trigger, &at); err != nil {
			return nil, err
		}
		v := map[string]interface{}{"what": what, "decision": r.Decision, "progress": r.Progress, "rule": r.Rule, "at": at.UTC()}
		if r.ProposalID != 0 {
			v["proposal_id"] = r.ProposalID
		} else {
			v["plan_id"] = r.PlanID
		}
		for k, s := range map[string]string{"cost": r.Cost, "open_choice": r.OpenChoice, "trigger": r.Trigger} {
			if s != "" {
				v[k] = s
			}
		}
		for k, list := range map[string][]string{"followed": r.Followed, "waiting_on": r.WaitingOn} {
			if len(list) > 0 {
				v[k] = list
			}
		}
		if r.pending() {
			waiting[r.ProposalID] = v
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil || len(waiting) == 0 {
		return out, err
	}
	open, err := openProposals(lobby)
	if err != nil {
		return nil, err
	}
	for _, p := range open {
		if v := waiting[p.ID]; v != nil {
			v["waiting_on"] = p.NoAnswer
		}
	}
	return out, nil
}
