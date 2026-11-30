package main

// The player's last turn (fix plan phase 5, step 53, I-THISTLE-13): what it submitted and how that ended, in my-turn's full and short views.
// A turn that resolved as something else (a refused step, a stand-in, an automatic pass) left the player nothing to read. lastTurnOf is the
// one reader: the newest of the character's pending turns (a fight's) and round submissions (outside one), with the turn's recorded end
// (turn_results, recordResult's) when there is one.

import (
	"database/sql"
	"time"
)

// lastTurnOf: the character's last turn in the campaign, or nil when it has submitted none.
func lastTurnOf(lobby, charID int) map[string]interface{} {
	var out map[string]interface{}
	var newest time.Time
	{ // a fight's pending turn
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
			}
			newest = submitted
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
			if result != "" {
				out["result"] = playerText(result)
			}
			if resolved.Valid {
				out["resolved_at"] = resolved.Time
			}
		}
	}
	if out == nil {
		return nil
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
