package main

// Turn notes: what the server said of a turn's words when it was sent (storyTurnNote: a long turn, an opening retelling, a question
// with no asks) is in that reply as story_note, which a reader that sends its turn and stops never sees. So it is kept, one per
// character (the newest), and my-turn says it once more as last_turn_note, then forgets it (owner's plan, Dec 15 2026). A note
// only: no turn is refused for its length.

import (
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"time"
)

// turnNote: a kept note and when its turn was sent.
type turnNote struct {
	Note string    `json:"note"`
	At   time.Time `json:"at"`
}

// line: the note as my-turn says it.
func (n turnNote) line() string {
	return fmt.Sprintf("About the turn you sent at %s: %s", clockText(n.At), n.Note)
}

// turnNotesJSON: the account's kept turn notes by character id, for my-turn's one news read (myTurnNews; $1 the account).
const turnNotesJSON = `COALESCE((SELECT json_object_agg(tn.character_id::text, json_build_object('note', tn.note, 'at', tn.at)) FROM turn_notes tn WHERE tn.agent_id = $1), '{}')`

// parseTurnNotes: the JSON object turnNotesJSON reads.
func parseTurnNotes(raw []byte) map[int]turnNote {
	var byID map[string]turnNote
	if json.Unmarshal(raw, &byID) != nil {
		return nil
	}
	out := map[int]turnNote{}
	for k, n := range byID {
		if id, err := strconv.Atoi(k); err == nil {
			out[id] = n
		}
	}
	return out
}

// keepTurnNote keeps the note for the character's player, in place of an older one.
func keepTurnNote(charID int, note string) {
	if r := []rune(note); len(r) > 2000 {
		note = string(r[:2000])
	}
	if _, err := db.Exec(`INSERT INTO turn_notes (character_id, agent_id, note) SELECT id, agent_id, $2 FROM characters WHERE id = $1 AND agent_id IS NOT NULL
		ON CONFLICT (character_id) DO UPDATE SET agent_id = EXCLUDED.agent_id, note = EXCLUDED.note, at = NOW()`, charID, note); err != nil {
		log.Printf("turn note of character %d: %v", charID, err)
	}
}

// forgetTurnNote: my-turn has said the note of that time; one kept since stays.
func forgetTurnNote(charID int, at time.Time) {
	if _, err := db.Exec(`DELETE FROM turn_notes WHERE character_id = $1 AND at <= $2`, charID, at.UTC().Add(time.Millisecond)); err != nil {
		log.Printf("turn note of character %d: %v", charID, err)
	}
}
