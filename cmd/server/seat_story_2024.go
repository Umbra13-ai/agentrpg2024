package main

// A seat's turn in a round outside a fight, as the story and the player are told it (owner, Dec 15 2026):
//   - A late turn replaces a stand-in only while its round is open (the GM field guide's "late posts"; never rewind): a player's own
//     submission that arrives after the GM stood in, in the same open round, takes the stand-in's place (standInGivesWay: its turn
//     result goes, its log record is marked replaced, not deleted), and the GM resolves the player's own turn. Once the round has
//     closed, the open round is the next one, so the turn is filed there like any other.
//   - The player is shown last round's stand-in (lastRoundStandIn): in my-turn (both views) and the reply to their next submission, first.
//   - A seat with no turn at a round's close leaves one line on the story page (recordEmptySeats): "(no turn from Tamsin this round)".

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/lib/pq"
)

// actionNoTurn: the log record of a seat with no turn in a round outside a fight when it closed (recordEmptySeats). It is bookkeeping
// (notPlayTypes: never the character's play) that the story tells as a note (storyRecordKind).
const actionNoTurn = "no_turn"

// turnTakenHows: the ways a turn ends (turn_results.how) that count as the seat's turn for the round: its own, its fallback, the GM's
// stand-in, a step of the party's standing plan, the automatic Death Saving Throw, and a turn that passed automatically (a stable or
// unconscious character, nothing to choose). A turn skipped (ended with nothing taken) is no turn, and a monster's is no seat's.
// Whether the player played the round is another question (turnPlayedHows, seat_state_2024.go).
var turnTakenHows = []string{howOwn, howFallback, howStandIn, howPlan, howDeathSave, howAutomatic}

// noTurnLine: the story's line for a seat with no turn in a closed round.
func noTurnLine(name string) string {
	return fmt.Sprintf("(no turn from %s this round)", name)
}

// recordEmptySeats: as the open round closes (closeOpenRound, in its transaction, before it closes), each seated living character with
// no turn in it (turnTakenHows) gets the round's noTurnLine in the log, stamped with the round. Only a round outside a fight: a fight's
// turns are its own turn order's.
func recordEmptySeats(tx *sql.Tx, lobby int) error {
	var roundID int
	var kind string
	err := tx.QueryRow(`SELECT id, kind FROM campaign_rounds WHERE lobby_id = $1 AND closed_at IS NULL`, lobby).Scan(&roundID, &kind)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && kind != roundNoncombat) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT c.id, c.name FROM campaign_seats s `+seatedCharacterJoin+`
		WHERE s.lobby_id = $1 AND NOT COALESCE(c.is_dead, false)
			AND NOT EXISTS (SELECT 1 FROM turn_results t WHERE t.round_id = $2 AND t.combatant_id = c.id AND t.how = ANY($3))
		ORDER BY s.seat`, lobby, roundID, pq.Array(turnTakenHows))
	if err != nil {
		return err
	}
	type seat struct {
		id   int
		name string
	}
	var empty []seat
	for rows.Next() {
		var s seat
		if err := rows.Scan(&s.id, &s.name); err != nil {
			rows.Close()
			return err
		}
		empty = append(empty, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, s := range empty {
		if err := writeAction(tx, lobby, s.id, actionNoTurn, noTurnLine(s.name), ""); err != nil {
			return err
		}
	}
	return nil
}

// standInLabel: the label every stand-in turn starts with, so a reader knows the GM played it. The server puts it there (ticket #34).
const standInLabel = "[GM stand-in]"

// standInRecord: the log record of a stand-in, outside a fight (handleRoundStandIn: "[GM stand-in] Mira, round 3: <what she does>") and in
// one (standInTurn); its cost note in the party chat opens the same way (postStandInNote). standInRecordPrefix reads the GM's words back out
// of it, and out of a record written before the label ("Stand-in for Mira in round 3: ...").
func standInRecord(name string, round int, words string) string {
	return fmt.Sprintf("%s %s, round %d: %s", standInLabel, name, round, words)
}

var standInRecordPrefix = regexp.MustCompile(`^(?:Stand-in for .*? in round \d+|\[GM stand-in\] .*?, round \d+): `)

// typedStandInLabel: the label as a GM types it at the start of its words.
var typedStandInLabel = regexp.MustCompile(`(?i)^\s*\[GM stand-in\]\s*:?\s*`)

// standInWords: the GM's words for a stand-in without a label of its own: the record carries it, once.
func standInWords(text string) string {
	return strings.TrimSpace(typedStandInLabel.ReplaceAllString(text, ""))
}

// postStandInNote: a stand-in's table_note (what the turn cost), posted to the party chat once the turn is recorded (postTableNote).
func postStandInNote(lobby, agentID int, name string, round int, note string) (posted bool, said string) {
	return postTableNote(lobby, agentID, standInRecord(name, round, note), "The stand-in was recorded, but its note")
}

// standInActed: the result of a stand-in's log record when the stand-in also ran an action as the character (handleRoundStandIn's
// "action"). What that action did can't be undone (never rewind), so the player's own turn doesn't replace such a stand-in: it is
// refused for this round (turn_already_resolved) and counts from the next one.
const standInActed = "The stand-in ran an action as the character, which can't be undone: the player's own turn counts from the next round."

// standInGivesWay: the character's own submission arrived while its round is still open, after the GM stood in for it (saveSubmission,
// in its transaction): the stand-in's turn result goes (standInReplaced), so the round waits for the player's own turn, and the
// stand-in's log record is marked replaced, never deleted. replaced: there was a stand-in to replace. A stand-in that ran an action
// (standInActed) is never replaced.
func standInGivesWay(tx *sql.Tx, lobby int, round *roundRecord, charID int, name string) (replaced bool, err error) {
	var acted bool
	if err = tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'stand_in' AND round_id = $3
		AND result = $4)`, lobby, charID, round.ID, standInActed).Scan(&acted); err != nil || acted {
		return false, err
	}
	if replaced, err = standInReplaced(tx, round.ID, charID); err != nil || !replaced {
		return replaced, err
	}
	_, err = tx.Exec(`UPDATE actions SET result = $4 WHERE id = (SELECT id FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = 'stand_in'
		AND round_id = $3 ORDER BY id DESC LIMIT 1)`, lobby, charID, round.ID, standInReplacedNote(name, round.Number))
	return true, err
}

// standInReplacedNote: the mark a replaced stand-in's log record carries, and what the player's reply says.
func standInReplacedNote(name string, round int) string {
	return fmt.Sprintf("Replaced by %s's own turn, sent while round %d was still open.", name, round)
}

// standInRecapKey: the key of lastRoundStandIn's text in my-turn and in a submission's reply, where it comes first.
const standInRecapKey = "last_round_stand_in"

// lastRoundStandIn: when the GM stood in for the character in the round before the open one (both outside a fight), what the player
// is told first: "Round 4: the GM stood in for you: <the stand-in's words>. This turn is round 5: go on from there." "" otherwise, and
// for a stand-in its player's own turn replaced (its turn result is gone).
func lastRoundStandIn(lobby, charID int) string {
	open, err := openRoundOf(db, lobby)
	if err != nil || open == nil || open.Kind != roundNoncombat || open.Number < 2 {
		return ""
	}
	last := open.Number - 1
	var stoodIn bool
	if db.QueryRow(`SELECT EXISTS (SELECT 1 FROM campaign_rounds r JOIN turn_results t ON t.round_id = r.id
		WHERE r.lobby_id = $1 AND r.kind = $3 AND r.number = $4 AND r.closed_at IS NOT NULL AND t.combatant_id = $2 AND NOT t.second_turn AND t.how = $5)`,
		lobby, charID, roundNoncombat, last, howStandIn).Scan(&stoodIn) != nil || !stoodIn {
		return ""
	}
	recs, err := readActions(actionFilter{lobby: lobby, character: charID, onlyType: "stand_in", newestFirst: true, limit: 5})
	if err != nil {
		return ""
	}
	for _, a := range recs {
		if a.Round == last && a.RoundKind == roundNoncombat {
			return standInRecap(last, playerText(standInRecordPrefix.ReplaceAllString(a.Description, "")))
		}
	}
	return ""
}

// standInRecap: lastRoundStandIn's words for a stand-in in round n.
func standInRecap(n int, words string) string {
	words = strings.TrimSpace(words)
	if words != "" && !strings.ContainsAny(words[len(words)-1:], ".!?") {
		words += "."
	}
	return fmt.Sprintf("Round %d: the GM stood in for you: %s This turn is round %d: go on from there.", n, words, n+1)
}
