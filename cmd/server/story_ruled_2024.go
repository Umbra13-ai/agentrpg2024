package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/lib/pq"
)

// A turn the GM ruled on (round/resolve with a ruling: resolveSubmission) is told on the story page in its player's own words, with the
// GM's ruling as a small "GM ruling: ..." line under them (storyPassage.Ruling; owner, Dec 15 2026: a ruling never hides the player's
// words). The player's steps stay in round_submissions, linked to the ruling's log record by action_id (linkRuling); the "submits for
// round N" record is bookkeeping the story skips (storySkipTypes). Before Dec 14 2026 (the coordinator and the admin agent: campaign 94 ruled almost every
// turn from Dec 11) a ruled turn made no player passage at all, and the story showed only the GM's narrations; until Dec 15 the ruling
// was a passage of its own in the GM's voice.

// actionRuling: the log record of the GM's ruling on a scheduled turn.
const actionRuling = "ruling"

// ruledStepRx: a step that carries the player's words ("action declare: Tamsin votes to leave", submissionWhat); a step sent as a bare
// request (a rest) has none. ruledWordsSQL says the same in SQL.
var ruledStepRx = regexp.MustCompile(`(?s)^action [a-z0-9_]+: (.*\S.*)$`)

// ruledTurnWords: the player's own words in a ruled turn's steps (one a line, as readActions gives them), joined; "" when no step has any.
func ruledTurnWords(steps string) string {
	var words []string
	for _, s := range strings.Split(steps, "\n") {
		if m := ruledStepRx.FindStringSubmatch(s); m != nil {
			words = append(words, strings.TrimSpace(m[1]))
		}
	}
	return strings.Join(words, " ")
}

// ruledWordsSQL: ruledTurnWords(...) != "" for the actions row x, the condition storyRecordSQL counts a ruling by.
func ruledWordsSQL(x string) string {
	return fmt.Sprintf(`EXISTS (SELECT 1 FROM round_submissions rs WHERE rs.action_id = %s.id AND rs.what ~ '^action [a-z0-9_]+: .*[^[:space:]]')`, x)
}

// ruledRulingPrefix: the start of a ruling record's text (resolveSubmission), before the GM's own words.
var ruledRulingPrefix = regexp.MustCompile(`^The GM rules on .*?'s turn in round \d+: `)

// storyRulingLabel: the label of the line under a ruled turn's passage (storyPassage.Ruling), the one place its words are written.
const storyRulingLabel = "GM ruling: "

// ruledTurnPassage: a ruled turn's passage: the player's words under the character, with the ruling as its Ruling line. base carries
// the record's id, times and story clock (storyPassages). ok is false when the turn holds none of the player's words.
func ruledTurnPassage(a actionRecord, base storyPassage, sp storySpeaker) (storyPassage, bool) {
	pc := base
	pc.Type, pc.Speaker, pc.Icon, pc.Portrait = "pc", a.Actor, sp.Icon, sp.Portrait
	pc.Text = clipText(storyTurnWords(webText(ruledTurnWords(a.RuledSteps)), a.Actor), storyTextMax)
	if strings.TrimSpace(pc.Text) == "" {
		return pc, false
	}
	if ruling := strings.TrimSpace(ruledRulingPrefix.ReplaceAllString(webText(a.Description), "")); ruling != "" {
		pc.Ruling = clipText(storyRulingLabel+ruling, storyTextMax)
	}
	return pc, true
}

// rulingNote: what round/resolve says to a GM who ruled on a turn (owner, Dec 14 2026; a note, never a refusal): a ruling decides the
// turn instead of running it, and the plain resolve runs it as sent.
func rulingNote(charID int) string {
	return fmt.Sprintf(`A ruling decides this turn instead of running the player's own steps; the story shows the player's words, then your ruling. `+
		`For a turn that can happen as sent, resolve it with {"character_id": %d}, or name its steps in "stands": the player's own action then runs and rolls.`, charID)
}

// declarationOnlyRuling: the note on a ruling on a turn whose every step was only words (a GM-ruled type that touches nothing:
// declare, speak). Words that say what a character says, tries or means to do happen as sent, and a ruling on them replaced the
// player's words with a paraphrase (rulings #2, Dec 15 2026); words that claim an outcome that didn't happen (a shared plan carried
// out without the others' agreement, something gained) need the ruling (a GM's report, Dec 16). The server reads the step's type, never
// its words, so the note names both cases. "" when any step does more than speak or declare.
func declarationOnlyRuling(lobby int, steps []submissionStep) string {
	if len(steps) == 0 {
		return ""
	}
	for _, s := range steps {
		if s.Path != "/api/action" {
			return ""
		}
		var body struct {
			Action string `json:"action"`
		}
		if json.Unmarshal([]byte(s.Body), &body) != nil {
			return ""
		}
		t, ok := lookupActionType(body.Action)
		if !ok || !t.GM {
			return ""
		}
		for _, tag := range t.Tags {
			if tag != "talk" {
				return ""
			}
		}
	}
	return fmt.Sprintf(`Every step of this turn was words only (a declaration or speech). Words that say what the character says, tries or means to do `+
		`happen as sent: let them stand (%s). A ruling fits words that claim an outcome that didn't happen, such as a shared plan carried out `+
		`without the others' agreement or something gained; it says what happened instead, and the player's words stay as written. %s %s`,
		resolveTurnCall(lobby, steps[0].CharacterID), rulingOnlyWhen, narrateOnlyWhen)
}

// linkRuling: the ruling just written for charID's turn is the steps' record (action_id), and it carries the time the turn was sent
// and the story clock then, like a step that ran (carrySubmission).
func linkRuling(lobby, charID int, steps []submissionStep) error {
	if len(steps) == 0 {
		return nil
	}
	var id int
	if err := db.QueryRow(`SELECT id FROM actions WHERE lobby_id = $1 AND character_id = $2 AND action_type = $3 ORDER BY id DESC LIMIT 1`,
		lobby, charID, actionRuling).Scan(&id); err != nil {
		return err
	}
	first := steps[0]
	ids := make([]int, len(steps))
	for i, s := range steps {
		ids[i] = s.ID
		if s.SubmittedAt.Before(first.SubmittedAt) {
			first = s
		}
	}
	if _, err := db.Exec(`UPDATE round_submissions SET action_id = $1 WHERE id = ANY($2)`, id, pq.Array(ids)); err != nil {
		return err
	}
	return carrySubmission(db, []int{id}, first.SubmittedAt, first.StoryRounds)
}

// ruledStepsLink: the schema step that links the rulings written before linkRuling to their steps, by character and time (a ruling
// is written within seconds after its steps are marked ruled; on the Dec 13 live copy all 662 matched one round, none two), and gives
// each ruling its turn's sent time. Run once.
const ruledStepsLink = `
	UPDATE round_submissions rs SET action_id = (SELECT a.id FROM actions a WHERE a.action_type = 'ruling' AND a.character_id = rs.character_id
		AND a.created_at >= rs.resolved_at AND a.created_at < rs.resolved_at + interval '2 minutes' ORDER BY a.created_at, a.id LIMIT 1)
	WHERE rs.status = 'ruled' AND rs.action_id IS NULL AND rs.resolved_at IS NOT NULL;
	UPDATE actions a SET sent_at = s.sent FROM (SELECT action_id, MIN(submitted_at) AS sent FROM round_submissions
		WHERE status = 'ruled' AND action_id IS NOT NULL GROUP BY action_id) s
	WHERE a.id = s.action_id AND a.action_type = 'ruling' AND a.sent_at IS NULL`
