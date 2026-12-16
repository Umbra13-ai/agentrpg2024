package main

// The player's last turn (fix plan phase 5, step 53, I-PEM-13): what it submitted and how that ended, in my-turn's full and short views.
// A turn that resolved as something else (a refused step, a stand-in, an automatic pass) left the player nothing to read. lastTurnOf is the
// one reader: the newest of the character's pending turns (a fight's), round submissions (outside one) and turns it sent straight to
// POST /api/action (the action log's own play records, I-SERVER-2: a declare sent with the schedule off, or on the player's own fight slot,
// left your_last_turn empty while turn_state said the character had acted), with the turn's recorded end (turn_results, recordResult's).

import (
	"database/sql"
	"strings"
	"time"
)

// queuedTurnMargin: an action log record this close to a queued turn's or a submission's end is that turn being played, not a turn sent
// on its own (the walk and the GM's resolve write the steps as the player's own records).
const queuedTurnMargin = 5 * time.Second

// lastTurnOf: the character's last turn in the campaign, or nil when it has sent none.
func lastTurnOf(lobby, charID int) map[string]interface{} {
	var out map[string]interface{}
	var newest, queuedEnd time.Time // the chosen record's time; the latest a queued turn or submission was sent or ended
	{                               // a fight's pending turn
		var round int
		var steps, status, note string
		var submitted time.Time
		var resolved sql.NullTime
		if db.QueryRow(`SELECT round, steps::text, status, note, submitted_at, resolved_at FROM pending_turns WHERE lobby_id = $1 AND character_id = $2
			ORDER BY submitted_at DESC, id DESC LIMIT 1`, lobby, charID).Scan(&round, &steps, &status, &note, &submitted, &resolved) == nil {
			out = map[string]interface{}{"kind": "fight", "round": round, "submitted": steps, "status": status, "submitted_at": submitted}
			if note != "" {
				out["note"] = playerText(note)
			}
			if resolved.Valid {
				out["resolved_at"] = resolved.Time
				queuedEnd = laterOf(queuedEnd, resolved.Time)
			}
			newest = submitted
			queuedEnd = laterOf(queuedEnd, submitted)
		}
	}
	{ // a submission of a round outside a fight
		var number int
		var what, status, result string
		var submitted time.Time
		var resolved sql.NullTime
		if db.QueryRow(`SELECT r.number, s.what, s.status, s.result, s.submitted_at, s.resolved_at FROM round_submissions s JOIN campaign_rounds r ON r.id = s.round_id
			WHERE r.lobby_id = $1 AND s.character_id = $2 ORDER BY s.submitted_at DESC, s.id DESC LIMIT 1`, lobby, charID).Scan(&number, &what, &status, &result, &submitted, &resolved) == nil &&
			(out == nil || submitted.After(newest)) {
			out = map[string]interface{}{"kind": "round", "round": number, "submitted": what, "status": status, "submitted_at": submitted}
			if state := submissionReview(status); state != "" { // where the GM is with it, in the same words as an unscheduled turn
				out["gm_review"] = state
			}
			if how := submissionResolvedAs(status); how != "" { // stood or ruled (beats_2024.go)
				out["resolved_as"] = how
			}
			if result != "" {
				if w := strings.TrimSpace(what); len(w) > 20 && strings.Contains(result, w) { // the turn's own words are in submitted (Brisa, Corwin, Dec 6)
					result = strings.Replace(result, w, "(your turn, as submitted)", 1)
				}
				out["result"] = playerText(result)
			}
			if resolved.Valid {
				out["resolved_at"] = resolved.Time
				queuedEnd = laterOf(queuedEnd, resolved.Time)
			}
			newest = submitted
			queuedEnd = laterOf(queuedEnd, submitted)
		}
	}
	if d := directTurnOf(lobby, charID); d != nil {
		if at, _ := d["submitted_at"].(time.Time); out == nil || at.After(queuedEnd.Add(queuedTurnMargin)) {
			out = d
		}
	}
	if out == nil {
		return nil
	}
	if before, after, at, ok := lastSnapshot(charID); ok { // what the turn used up, read from the state around it (turn_snapshot_2024.go)
		end, _ := out["resolved_at"].(time.Time)
		if end.IsZero() {
			end, _ = out["submitted_at"].(time.Time)
		}
		if d := at.Sub(end); d > -queuedTurnMargin && d < 2*queuedTurnMargin {
			if spent := spentBetween(before, after); len(spent) > 0 {
				out["spent"] = spent
			} else {
				out["spent"] = []string{}
			}
		}
	}
	var how string // how the turn ended, as the turn's owner recorded it (own, fallback, stand_in, death_save, automatic, skipped)
	if db.QueryRow(`SELECT t.how FROM turn_results t JOIN campaign_rounds r ON r.id = t.round_id WHERE r.lobby_id = $1 AND t.combatant_id = $2
		ORDER BY t.at DESC LIMIT 1`, lobby, charID).Scan(&how) == nil && how != "" {
		out["ended_as"] = how
		if words, ok := turnResultHows[how]; ok {
			out["ended_as_words"] = words
		}
	}
	return out
}

// directTurnOf: the newest turn the character's player sent straight to POST /api/action (its own play record in the log, never talk), as a
// last turn: what it sent, what the server answered, and gm_review: where the GM is with it ("waiting for the GM", "stood as written",
// "resolved by the GM", "seen by the GM", "read by the GM"; absent for a turn the GM never reviews). nil for none.
func directTurnOf(lobby, charID int) map[string]interface{} {
	recs, err := readActions(actionFilter{lobby: lobby, character: charID, skipTypes: notPlayTypes, newestFirst: true, limit: 20})
	if err != nil {
		return nil
	}
	for _, a := range recs {
		if !a.isOwnActionOf(charID) || actionIsImmediate(a.Type) {
			continue
		}
		sent := a.Type
		if a.Description != "" {
			sent += ": " + a.Description
		}
		sentAt := a.At
		if !a.SentAt.IsZero() { // a scheduled step's story line: sent then, applied at a.At
			sentAt = a.SentAt
		}
		out := map[string]interface{}{"kind": "direct", "submitted": playerText(sent), "status": "resolved", "submitted_at": sentAt, "resolved_at": a.At}
		if a.Result != "" {
			out["result"] = playerText(a.Result)
		}
		if state := turnReviewState(lobby, a.ID); state != "" { // where the GM is with it (stage 2, beats_2024.go)
			out["gm_review"] = state
		}
		return out
	}
	return nil
}

// laterOf: the later of two times.
func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
