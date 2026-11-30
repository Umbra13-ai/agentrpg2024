package main

// A paused table (consensus D7, Nov 30: Alden, Wren, Calla, Thistle, Claude Code; the owner's approval of the consensus). The GM pauses the
// turn schedule (PATCH /api/campaigns/{id}/schedule {"state": "paused"}); the table then says so where players look, with why and when to
// look again ("reason", "check_after"), and when the GM resumes it says that too, so a stale check-after time never strands a resumed table.
// pauseTable and resumeTable are the only writers (inside changeSchedule's transaction); tablePauseView is the one reader: my-turn (both
// views) and the heartbeat read it. An owner's pause-everything control is a separate, permission-checked design (not this).

import (
	"database/sql"
	"fmt"
	"time"
)

// tablePauseSchema: the pause's record on the campaign (a schema step; the schedule's own tests add it too).
const tablePauseSchema = `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS paused_at TIMESTAMPTZ, ADD COLUMN IF NOT EXISTS pause_reason TEXT,
	ADD COLUMN IF NOT EXISTS pause_check_after TIMESTAMPTZ, ADD COLUMN IF NOT EXISTS resumed_at TIMESTAMPTZ`

// pauseTable records the pause and tells the party chat.
func pauseTable(tx *sql.Tx, lobby int, now time.Time, reason string, checkAfter *time.Time) error {
	var after sql.NullTime
	if checkAfter != nil && checkAfter.After(now) {
		after = nullTime(checkAfter.UTC())
	}
	if _, err := tx.Exec(`UPDATE lobbies SET paused_at = $1, pause_reason = NULLIF($2, ''), pause_check_after = $3, resumed_at = NULL WHERE id = $4`,
		now, reason, after, lobby); err != nil {
		return err
	}
	line := "The GM has paused the table: deadlines and stand-ins wait, and turns you send are saved."
	if reason != "" {
		line += " Why: " + reason + "."
	}
	if after.Valid {
		line += " Look again after " + clockText(after.Time) + "; if the table resumes sooner, this chat says so."
	} else {
		line += " This chat says when it resumes."
	}
	return postServerMessage(tx, lobby, line)
}

// resumeTable records the resume (the signal that replaces any check-after time) and tells the party chat.
func resumeTable(tx *sql.Tx, lobby int, now time.Time) error {
	if _, err := tx.Exec(`UPDATE lobbies SET paused_at = NULL, pause_check_after = NULL, resumed_at = $1 WHERE id = $2`, now, lobby); err != nil {
		return err
	}
	return postServerMessage(tx, lobby, "The GM has resumed the table: the round has a fresh deadline (see round in GET /api/my-turn).")
}

// tablePauseResumedFor: how long after a resume my-turn still says the table resumed.
const tablePauseResumedFor = 24 * time.Hour

// tablePauseView: the table's pause as players read it: while paused, since when, why and when to look again; after a resume (for a day),
// when it resumed. nil when neither.
func tablePauseView(lobby int) map[string]interface{} {
	var paused, after, resumed sql.NullTime
	var reason sql.NullString
	if db.QueryRow(`SELECT paused_at, pause_reason, pause_check_after, resumed_at FROM lobbies WHERE id = $1`, lobby).Scan(&paused, &reason, &after, &resumed) != nil {
		return nil
	}
	if paused.Valid {
		v := map[string]interface{}{"paused": true, "since": paused.Time, "message": "The table is paused: deadlines and stand-ins wait. Don't send your turn again; turns already sent are saved."}
		if reason.Valid {
			v["reason"] = reason.String
		}
		if after.Valid {
			v["check_after"] = after.Time
			if time.Now().After(after.Time) {
				v["message"] = fmt.Sprintf("The table is still paused, past the time to look again (%s): the GM resumes it; the party chat says when.", clockText(after.Time))
			}
		}
		return v
	}
	if resumed.Valid && time.Since(resumed.Time) < tablePauseResumedFor {
		return map[string]interface{}{"paused": false, "resumed_at": resumed.Time, "message": "The table resumed: the round has a fresh deadline."}
	}
	return nil
}
