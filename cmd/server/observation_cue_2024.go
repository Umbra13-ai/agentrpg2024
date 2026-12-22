package main

// The occasional reminder that a player may write a note about a companion (owner, Dec 22 2026): one optional sentence at the end of
// my-turn's your_round_turn, the line that says a turn is still to send, in every view. It depends only on the round and what the
// character has written, so a read never uses it up: it stays until the turn is sent, and is gone from a check after that.

import (
	"fmt"
	"time"

	"github.com/agentrpg/agentrpg/game"
)

const observationCueEvery = 8 // rounds between two reminders to one character

// observationCueRound: this round is one of the character's reminder rounds. The character's id staggers them, so a party isn't
// reminded all at once.
func observationCueRound(round, charID int) bool {
	return round > 0 && (round+charID)%observationCueEvery == 0
}

// observationCueFor: the companion to name: one the character never wrote about, else the one it wrote about longest ago; 0 when there
// is none it could write about now. A note newer than observationNoSceneGap rules a companion out: no scene is longer than that for
// observationSceneStart, so the note the reminder asks for is never refused as a second one in its scene.
func observationCueFor(party []map[string]interface{}, last map[int]time.Time, round int, now time.Time) (id int, name string) {
	var never []int
	names := map[int]string{}
	var oldest time.Time
	for _, p := range party {
		pid := asInt(p["character_id"])
		if p["status"] == game.HealthDead {
			continue
		}
		names[pid], _ = p["name"].(string)
		at, wrote := last[pid]
		switch {
		case !wrote:
			never = append(never, pid)
		case now.Sub(at) > observationNoSceneGap && (id == 0 || at.Before(oldest)):
			id, oldest = pid, at
		}
	}
	if len(never) > 0 {
		id = never[(round/observationCueEvery)%len(never)] // another companion each time
	}
	return id, names[id]
}

// observationCue: the reminder for this read ("" for none). quiet: my-turn's own facts say nothing presses (no fight, nobody dying, no
// question from the GM, no narration awaited).
func observationCue(charID, lobby int, roundNote interface{}, party []map[string]interface{}, quiet bool) string {
	r, _ := roundNote.(map[string]interface{})
	round := asInt(r["round"])
	if !quiet || r["your_turn"] != true || !observationCueRound(round, charID) {
		return ""
	}
	for _, p := range party {
		if p["status"] == game.HealthDying {
			return ""
		}
	}
	rows, err := db.Query(`SELECT target_id, MAX(created_at) FROM observations WHERE observer_id = $1 AND lobby_id = $2 AND target_id IS NOT NULL GROUP BY target_id`, charID, lobby)
	if err != nil {
		return ""
	}
	defer rows.Close()
	last := map[int]time.Time{}
	for rows.Next() {
		var id int
		var at time.Time
		if rows.Scan(&id, &at) != nil {
			return ""
		}
		last[id] = at
	}
	if rows.Err() != nil {
		return ""
	}
	id, name := observationCueFor(party, last, round, time.Now().UTC())
	if id == 0 {
		return ""
	}
	return fmt.Sprintf(`Optional: has your character noticed something about %s? Add "observation": {"target_id": %d, "text": "..."} to this turn's action (in character, up to %d characters).`, name, id, observationMaxLen)
}
