package main

// The exploration beat and the GM's review of each turn (story-flow plan stage 2, schedule off; the owner, Dec 14 2026: the read receipt).
//
// Before this, every narration ended the beat for every player, whatever the GM had read: a turn posted after the GM read the inbox
// was swept away unruled by a narration about the others (the 10:00/10:01/10:02 case). Now:
//   - A beat ends by its own record (campaign_beats), never by a narration's time. beatStartSQL (gm_cutoffs_2024.go) reads it, so
//     "one action a beat" and every reader of the beat's start move with it.
//   - The GM marks each player turn once (action_reviews): stood (it happened as written), resolved (the GM's narration or ruling
//     settled it), or seen (read; talk or a question that used no action).
//   - The GM's newest read (gm_read_receipts) keeps the ids of the turns an inbox or scene-brief reply showed with their words, for
//     the GM, the campaign and the beat. A narration that names no reviews settles exactly those, and nothing posted after the read.
//   - A beat ends only when no turn that used the beat is still unreviewed (usesBeatSQL); otherwise the narration stands, the beat stays
//     open and the reply names the turns still owed. keep_beat narrates mid-beat on purpose. In a fight, or with the turn schedule on,
//     there is no exploration beat to hold, and a narration ends it as before.
// settleBeat is the one writer of all three tables (TestNoOtherBeatWriter).

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"
)

// the ways a beat ends (campaign_beats.how)
const (
	beatEndedMigrated  = "migrated"  // the beat each campaign had when beat records began (its newest narration)
	beatEndedNarration = "narration" // a narration, every turn of the beat reviewed
	beatEndedReview    = "review"    // gm/review with end_beat
	beatEndedUnheld    = "unheld"    // a narration in a fight or with the turn schedule on: no exploration beat to hold
)

// reviewHows: what the GM can say of a turn.
var reviewHows = []string{"stood", "resolved", "seen"}

// reviewHowRead: the server's own mark for a turn the read receipt settles: the GM read it and narrated without naming it, so it needed
// nothing resolved (owner, Dec 14 2026). The GM never sends it; only the receipt writes it (the table's check ties it to settled_by receipt).
const reviewHowRead = "read"

// reviewHowWords: each how, as the player reads it.
var reviewHowWords = map[string]string{"stood": "stood as written", "resolved": "resolved by the GM", "seen": "seen by the GM",
	reviewHowRead: "read by the GM"}

// reviewWaitingWords: a turn the GM still owes a review, as the player reads it.
const reviewWaitingWords = "waiting for the GM"

// submissionReview: a scheduled step's status (round_submissions, noncombat_round_2024.go) in the words of a reviewed turn, for
// your_last_turn's gm_review (story-flow plan stage 2): waiting for the GM, or how the GM resolved it (submissionResolvedAs: stood as
// written, or ruled by the GM). "" for a step the GM has no part in (refused: its result says why; withdrawn).
func submissionReview(status string) string {
	switch submissionResolvedAs(status) {
	case resolvedStood:
		return reviewHowWords["stood"]
	case resolvedRuled:
		return reviewRuledWords
	}
	switch status {
	case "pending", "unresolved":
		return reviewWaitingWords
	}
	return ""
}

// reviewRuledWords: a scheduled turn the GM decided with a ruling, as the player reads it (gm_review).
const reviewRuledWords = "ruled by the GM"

// How the GM resolved a scheduled turn, in the one word the player reads (your_last_turn.resolved_as; owner, Dec 15 2026).
const (
	resolvedStood = "stood" // its steps ran as the player sent them: the GM let them stand (stands), or applied them (character_id)
	resolvedRuled = "ruled" // the GM decided it with a ruling instead of running the steps
)

// submissionResolvedAs: a scheduled step's status (round_submissions) as how the GM resolved it: resolvedStood or resolvedRuled; "" for a
// step not resolved (pending, unresolved) or one the GM had no part in (refused, withdrawn). submissionReview words the same.
func submissionResolvedAs(status string) string {
	switch status {
	case "stood", "applied":
		return resolvedStood
	case "ruled":
		return resolvedRuled
	}
	return ""
}

// turnReview: one turn the GM marks.
type turnReview struct {
	ActionID int    `json:"action_id"` // the turn's id, as the inbox shows it
	How      string `json:"how"`       // stood, resolved or seen
}

// usesBeatSQL: the condition that a log record (alias a) is a player's turn that uses the exploration beat: its own player wrote it, it
// is play, not table talk, and its type isn't one the beat leaves free (speaking, one object ...). The one rule of "acted this beat"
// (hasCharacterActedSinceLastNarration) and of what holds a beat open.
func usesBeatSQL(a string) string {
	return a + ".character_id IS NOT NULL AND " + byPlayerSQL(a) + " AND " + a + ".action_type NOT IN (" +
		notPlaySQL(append([]string{"drop", "pick_up", "species_ability"}, tableTalkTypes...)...) + beatFreeTypesSQL() + ")"
}

// gmTurnSQL: the condition that a log record (alias a) is a player's turn the GM answers: a GM-ruled type (declare, speak ...), or a
// turn that used the beat. usesBeat is that second part as given (a caller narrows it, outside a fight).
func gmTurnSQL(a, usesBeat string) string {
	ruled := gmRuledTypes()
	quoted := make([]string, len(ruled))
	for i, t := range ruled {
		quoted[i] = "'" + t + "'"
	}
	return a + ".character_id IS NOT NULL AND " + byPlayerSQL(a) + " AND (" + a + ".action_type IN (" + strings.Join(quoted, ", ") + ") OR " + usesBeat + ")"
}

// fightEndSQL: turns before the newest fight's end were the fight's, ruled by its turns: they never hold an exploration beat.
func fightEndSQL(lobby string) string {
	return "(SELECT MAX(f.created_at) FROM actions f WHERE f.lobby_id = " + lobby + " AND f.action_type = '" + actionFightOver + "')"
}

// beatsBeganSQL: the inbox's cutoff, where beat records began for the campaign (its migrated beat end); NULL for a campaign that began
// after them (all of its turns are listed until reviewed).
func beatsBeganSQL(lobby string) string {
	return "(SELECT MIN(m.ended_at) FROM campaign_beats m WHERE m.lobby_id = " + lobby + " AND m.how = '" + beatEndedMigrated + "')"
}

// currentBeat: the id of the beat end that opened the campaign's current beat, and its time (0 and the zero time before the first).
func currentBeat(q rowQuerier, lobby int) (int, time.Time, error) {
	return readCurrentBeat(q, `SELECT COALESCE(cb.id, 0), cb.ended_at FROM lobbies l `+currentBeatJoin+` WHERE l.id = $1`, lobby)
}

// lockCurrentBeat is currentBeat inside a transaction that changes the beat: the campaign's row locked first, in the same read.
func lockCurrentBeat(tx *sql.Tx, lobby int) (int, time.Time, error) {
	return readCurrentBeat(tx, `SELECT COALESCE(cb.id, 0), cb.ended_at FROM lobbies l `+currentBeatJoin+` WHERE l.id = $1 FOR UPDATE OF l`, lobby)
}

// currentBeatJoin: the campaign's (lobbies l) newest beat end, as cb: the one definition of the current beat.
const currentBeatJoin = `LEFT JOIN LATERAL (SELECT b.id, b.ended_at FROM campaign_beats b WHERE b.lobby_id = l.id ORDER BY b.ended_at DESC, b.id DESC LIMIT 1) cb ON true`

func readCurrentBeat(q rowQuerier, query string, lobby int) (int, time.Time, error) {
	var id int
	var at cutoffTime
	err := q.QueryRow(query, lobby).Scan(&id, &at)
	if err == sql.ErrNoRows { // no such campaign
		return 0, time.Time{}, nil
	}
	return id, at.Time, err
}

// beatTurn: a player turn the GM hasn't reviewed (the inbox lists each).
type beatTurn struct {
	ID          int
	CharacterID int
	Who         string
	Type        string
	Description string
	Result      string
	At          time.Time
	UsesBeat    bool // it holds the beat open until reviewed
	NoRuling    bool // the player's hint: it needs no ruling (no_ruling_needed)
	Stood       bool // it ran from a round submission the GM let stand (round/resolve without a ruling): it needs a narration, not a ruling
	ReplyDue    bool // the GM marked a reply due when resolving it (round/resolve's response_due): it is owed until a review names it
	GMNote      string
}

// unreviewedTurns: the campaign's player turns the GM hasn't reviewed since beat records began, oldest first: every GM-ruled turn, and
// every turn that used the beat outside a fight. A turn posted while the GM was reading stays here until reviewed: nothing is hidden by
// a narration's time.
// owedTurnSQL: the one rule of a turn the GM still owes a review: a player's turn the GM answers (gmTurnSQL), posted since beat
// records began, with no review. uses is its "used the beat" part, for a caller to select (false in a fight: the fight's turn order
// rules its turns). lobby is the SQL for the campaign's id; a is the log record's alias. A sent turn's bookkeeping record
// (actionSubmission) is never one: the turn is owed as its submission before the resolve and as what it wrote after (owner, Dec 15 2026:
// one sent turn was listed twice). Nor is a speak that puts a question to another player's character or answers one (notToPlayerSQL,
// party_questions_2024.go: it is that player's, and the GM owes nothing for it). named (settlesOnlyNamed: the turn schedule on, outside a fight) adds sentTurnOwesSQL: what a sent
// turn the GM resolved still owes.
func owedTurnSQL(a, lobby string, inFight, named bool) (uses, where string) {
	uses = "(" + usesBeatSQL(a) + " AND " + a + ".created_at > COALESCE(" + fightEndSQL(lobby) + ", '-infinity'::timestamptz))"
	if inFight {
		uses = "false"
	}
	where = a + ".lobby_id = " + lobby + " AND " + gmTurnSQL(a, uses) + " AND " + a + ".action_type <> '" + actionSubmission + "' AND " + notToPlayerSQL(a) + `
		  AND ` + a + `.created_at > COALESCE(` + beatsBeganSQL(lobby) + `, '-infinity'::timestamptz)
		  AND NOT EXISTS (SELECT 1 FROM action_reviews r WHERE r.action_id = ` + a + `.id)`
	if named && !inFight {
		where += " AND " + sentTurnOwesSQL(a)
	}
	return uses, where
}

// sentTurnOwesSQL: with the turn schedule on, what a log record (alias a) written by a sent turn the GM resolved (actions.sent_at,
// carrySubmission) still owes the GM (owner's plan, Dec 15 2026: a listed turn was narrated 13 times of 13, most of it the player's own
// words again). It is owed only for a check rolled with no DC (the GM sets it and says what the total finds: DCByGM) or a reply the GM
// marked due when resolving it (round_submissions.response_due). A turn that stood with neither owes nothing and is not listed; a
// question it asked keeps its own entry (npc_questions_2024.go). A record no sent turn wrote (speech, sent straight in) is owed as ever.
func sentTurnOwesSQL(a string) string {
	var checks []string
	for _, t := range actionTypes {
		if t.DCByGM {
			checks = append(checks, "'"+t.Name+"'")
		}
	}
	return "(" + a + ".sent_at IS NULL OR " + a + ".action_type IN (" + strings.Join(checks, ", ") + ") OR EXISTS (SELECT 1 FROM round_submissions rd WHERE rd.action_id = " +
		a + ".id AND rd.response_due))"
}

// owedTurnsOf: owedTurnSQL for one campaign as it stands now (alias a, the campaign as $1).
func owedTurnsOf(lobby int) (uses, where string) {
	m := beatModeOf(lobby)
	return owedTurnSQL("a", "$1", m.inFight, m.onlyNamed())
}

func unreviewedTurns(lobby int) ([]beatTurn, error) {
	uses, where := owedTurnsOf(lobby)
	rows, err := db.Query(`SELECT a.id, `+uses+`, a.no_ruling_needed FROM actions a WHERE `+where+` ORDER BY a.id LIMIT 500`, lobby)
	if err != nil {
		return nil, err
	}
	var ids []int
	holds, hinted := map[int]bool{}, map[int]bool{}
	for rows.Next() {
		var id int
		var h, n bool
		if err := rows.Scan(&id, &h, &n); err != nil {
			rows.Close()
			return nil, err
		}
		ids, holds[id], hinted[id] = append(ids, id), h, n
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return nil, err
	}
	recs, err := readActions(actionFilter{lobby: lobby, ids: ids, withPolls: true, limit: len(ids)}) // the log's one reader (action_log_2024.go)
	if err != nil {
		return nil, err
	}
	stood, err := stoodSubmissionActions(ids)
	if err != nil {
		return nil, err
	}
	due, err := replyDueNotes(ids)
	if err != nil {
		return nil, err
	}
	out := make([]beatTurn, 0, len(recs))
	for _, a := range recs {
		out = append(out, beatTurn{ID: a.ID, CharacterID: a.CharacterID, Who: a.Actor, Type: a.Type, Description: a.Description, Result: a.Result, At: a.At, UsesBeat: holds[a.ID],
			NoRuling: hinted[a.ID], Stood: stood[a.ID], ReplyDue: due[a.ID] != nil, GMNote: deref(due[a.ID])})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// stoodSubmissionActions: which of these actions ran from a round submission the GM let stand (round/resolve without a ruling: the
// step's status is applied, or stood when the GM named it in stands). Such a turn already happened as the player sent it: the GM
// narrates what changes and reviews it "stood"; it is never shown as waiting for a ruling (instruction audit F9, Dec 15 2026).
func stoodSubmissionActions(ids []int) (map[int]bool, error) {
	out := map[int]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := db.Query(`SELECT action_id FROM round_submissions WHERE action_id = ANY($1) AND status IN ('applied', 'stood')`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// replyDueNotes: of these log records, the ones whose sent turn the GM resolved with a reply marked due (round/resolve's response_due),
// each with the GM's private note ("" for none).
func replyDueNotes(ids []int) (map[int]*string, error) {
	out := map[int]*string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := db.Query(`SELECT action_id, gm_note FROM round_submissions WHERE action_id = ANY($1) AND response_due`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var note string
		if err := rows.Scan(&id, &note); err != nil {
			return nil, err
		}
		out[id] = &note
	}
	return out, rows.Err()
}

// beatSummary: the beat block of the inbox and the scene brief: the id to send back, and what it holds.
func beatSummary(lobby int) map[string]interface{} {
	id, at, err := currentBeat(db, lobby)
	if err != nil {
		return nil
	}
	how := fmt.Sprintf(`Send "beat_id": %d with gm/narrate and name each turn in reviews ([{"action_id": N, "how": "stood" | "resolved" | "seen"}]): the beat ends once every turn that used it is reviewed. A narration with no reviews settles exactly the turns your newest inbox or scene-brief read showed; a turn posted after that read stays owed.`, id)
	if settlesOnlyNamed(lobby) {
		how = fmt.Sprintf(`Send "beat_id": %d with gm/narrate and name each turn the narration answers in reviews ([{"action_id": N, "how": "stood" | "resolved" | "seen"}]). A narration settles only the turns it names: any other turn, and one posted after your read, stays owed. "reviews": [] says it answers none of them.`, id)
	}
	out := map[string]interface{}{"beat_id": id, "how": how}
	if !at.IsZero() {
		out["began_at"] = at
	}
	var reviewed int
	if db.QueryRow(`SELECT COUNT(*) FROM action_reviews r JOIN actions a ON a.id = r.action_id WHERE r.lobby_id = $1 AND a.created_at > COALESCE(`+beatStartSQL("$1")+`, '-infinity'::timestamptz)`,
		lobby).Scan(&reviewed) == nil && reviewed > 0 {
		out["reviewed_this_beat"] = reviewed
	}
	return out
}

// keepReadReceipt keeps the turns a GM's read showed with their words (the ids of shown), for the GM, the campaign and the current
// beat: the newest read replaces the one before. A failure is logged: the read is still answered, and a narration then settles nothing
// it didn't name.
func keepReadReceipt(lobby, agentID int, shown []int) {
	beat, _, err := currentBeat(db, lobby)
	if err != nil {
		logDBProblem("the GM's read receipt", err)
		return
	}
	if shown == nil {
		shown = []int{}
	}
	ids, _ := json.Marshal(shown)
	if _, err := db.Exec(`INSERT INTO gm_read_receipts (lobby_id, agent_id, beat_id, action_ids, read_at) VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (lobby_id) DO UPDATE SET agent_id = EXCLUDED.agent_id, beat_id = EXCLUDED.beat_id, action_ids = EXCLUDED.action_ids, read_at = NOW()`,
		lobby, agentID, beat, string(ids)); err != nil {
		logDBProblem("the GM's read receipt", err)
	}
}

// shownTurnIDs: the turns an inbox reply shows with their words.
func shownTurnIDs(items []inboxEntry) []int {
	var out []int
	for _, it := range items {
		if it.ActionID > 0 && strings.TrimSpace(it.What) != "" {
			out = append(out, it.ActionID)
		}
	}
	return out
}

// beatRequest: what a narration or gm/review asks of the beat.
type beatRequest struct {
	BeatID   *int         // the beat the GM read (beat_id); nil when not sent (an older client)
	Reviews  []turnReview // the turns named
	Explicit bool         // reviews was sent (even empty): the read receipt is not used
	KeepBeat bool         // narrate mid-beat: the beat stays open
	EndBeat  bool         // gm/review: end the beat if nothing holds it
	Ending   string       // how the beat ends here: beatEndedNarration or beatEndedReview
}

// owedTurn: a turn that still holds the beat open.
type owedTurn struct {
	ActionID    int    `json:"action_id"`
	CharacterID int    `json:"character_id"`
	Who         string `json:"who"`
	What        string `json:"what"` // its action type (the inbox has its words)
}

// beatOutcome: what settleBeat did.
type beatOutcome struct {
	BeatID          int            `json:"beat_id"`                        // the beat this request was in
	Ended           bool           `json:"ended"`                          // the beat ended here
	NextBeatID      int            `json:"next_beat_id,omitempty"`         // the beat that began
	Reviewed        []int          `json:"reviewed,omitempty"`             // turns marked as named
	AlreadyReviewed []int          `json:"already_reviewed,omitempty"`     // named turns marked before (left as they were)
	SettledByRead   map[string]int `json:"settled_by_your_read,omitempty"` // with no reviews: the turns your newest read showed, settled, by character
	Owed            []owedTurn     `json:"still_owed,omitempty"`           // turns that used the beat and aren't reviewed: the beat waits for them
	Note            string         `json:"note"`
}

// beatProblem checks a beat request before anything is recorded: every named turn is a player's turn of this campaign, named once,
// with a known how, and the beat named is the current one. It answers a refusal (status, code, message) or 0.
func beatProblem(lobby int, req beatRequest) (int, string, string, error) {
	seen := map[int]bool{}
	for _, rv := range req.Reviews {
		if !containsStr(reviewHows, rv.How) {
			return http.StatusBadRequest, "invalid_review", fmt.Sprintf("how is stood, resolved or seen, not %q (action %d). Nothing was recorded.", rv.How, rv.ActionID), nil
		}
		if rv.ActionID <= 0 || seen[rv.ActionID] {
			return http.StatusBadRequest, "invalid_review", fmt.Sprintf("each action_id is named once, a turn's id from the inbox (%d). Nothing was recorded.", rv.ActionID), nil
		}
		seen[rv.ActionID] = true
		var ok bool
		err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM actions a WHERE a.id = $1 AND a.lobby_id = $2 AND a.character_id IS NOT NULL AND `+byPlayerSQL("a")+`)`, rv.ActionID, lobby).Scan(&ok)
		if err != nil {
			return 0, "", "", err
		}
		if !ok {
			return http.StatusNotFound, "action_not_in_campaign", fmt.Sprintf("Action %d is not a player's turn in this campaign: send the action_id the inbox shows. Nothing was recorded.", rv.ActionID), nil
		}
	}
	if req.BeatID != nil {
		cur, _, err := currentBeat(db, lobby)
		if err != nil {
			return 0, "", "", err
		}
		if *req.BeatID != cur {
			return http.StatusConflict, "beat_already_ended", fmt.Sprintf("Beat %d is not the current beat (beat %d is): it already ended, or the id is wrong. Read the inbox for the turns of beat %d. Nothing was recorded.", *req.BeatID, cur, cur), nil
		}
	}
	return 0, "", "", nil
}

// settlesOnlyNamed: with the turn schedule on, outside a fight, a narration or a review settles only the turns it names (owner, Dec 15
// 2026; Core Brainstorm: every narration used to answer every waiting turn of the beat, so a line sent after the GM's read was marked
// resolved unseen). The schedule-off beat keeps its read receipt; a fight keeps its turn order.
func settlesOnlyNamed(lobby int) bool { return beatModeOf(lobby).onlyNamed() }

// beatMode: what rules a campaign's turns now: a fight's turn order, the turn schedule's rounds, or the exploration beat. A request
// reads it once (beatModeOf) and hands it on.
type beatMode struct{ inFight, scheduled bool }

func beatModeOf(lobby int) beatMode {
	return beatMode{inFight: campaignInFight(lobby), scheduled: !beatApplies(lobby)}
}

// onlyNamed: the turn schedule on, outside a fight (settlesOnlyNamed). held: the exploration beat is held open by unreviewed turns.
func (m beatMode) onlyNamed() bool { return m.scheduled && !m.inFight }
func (m beatMode) held() bool      { return !m.scheduled && !m.inFight }

// reviewsNeeded checks a narration before anything is recorded: where only named turns are settled (settlesOnlyNamed), a narration that
// sends no reviews while player turns wait is refused with those turns (nil: nothing to refuse). "reviews": [] is an answer: it names
// none. keep_beat is one too: it settles nothing by its own word.
func reviewsNeeded(lobby int, req beatRequest, mode beatMode) (map[string]interface{}, error) {
	if req.Explicit || req.KeepBeat || req.Ending != beatEndedNarration || !mode.onlyNamed() {
		return nil, nil
	}
	turns, err := unreviewedTurns(lobby)
	if err != nil || len(turns) == 0 {
		return nil, err
	}
	waiting := make([]map[string]interface{}, 0, len(turns))
	var who, named []string
	for _, a := range turns {
		what := a.Type + ": " + previewClip(a.Description, 160)
		waiting = append(waiting, map[string]interface{}{"action_id": a.ID, "character_id": a.CharacterID, "who": a.Who, "what": what})
		who = append(who, fmt.Sprintf("%s (action %d, %s)", a.Who, a.ID, a.Type))
		named = append(named, fmt.Sprintf(`{"action_id": %d, "how": "stood" | "resolved" | "seen"}`, a.ID))
	}
	return map[string]interface{}{"error": "reviews_needed", "narration_recorded": false, "waiting_turns": waiting,
		"message": fmt.Sprintf(`This narration names no reviews, and %d player turn(s) wait on you: %s. With the turn schedule on, a narration settles only the turns it names. `+
			`Send it again with "reviews": [%s], keeping only the turns this narration answers. If it answers none of them, send "reviews": []. Nothing was recorded.`,
			len(turns), strings.Join(who, "; "), strings.Join(named, ", "))}, nil
}

// settleBeat records the reviews a request names (or, with none named, what the GM's newest read showed), and ends the beat when
// nothing holds it, in one transaction, the campaign's row locked first. agentID is the GM. A request that ends no beat says why.
func settleBeat(lobby, agentID int, req beatRequest, mode beatMode) (beatOutcome, error) {
	inFight, held := mode.inFight, mode.held() // a fight or the turn schedule: no exploration beat to hold
	var out beatOutcome
	err := inTx(func(tx *sql.Tx) error {
		cur, _, err := lockCurrentBeat(tx, lobby)
		if err != nil {
			return dbFailureError(err, "the campaign's beat")
		}
		out.BeatID = cur
		if req.BeatID != nil && *req.BeatID != cur { // checked before; a request that raced another still changes nothing
			return docRefusal{http.StatusConflict, "beat_already_ended", fmt.Sprintf("Beat %d already ended (beat %d is current). Nothing more was recorded.", *req.BeatID, cur)}
		}
		review := func(id int, how, by string) (bool, error) {
			var got int
			err := tx.QueryRow(`INSERT INTO action_reviews (action_id, lobby_id, how, settled_by, reviewed_by)
				SELECT a.id, a.lobby_id, $3, $4, $5 FROM actions a WHERE a.id = $1 AND a.lobby_id = $2
				ON CONFLICT (action_id) DO NOTHING RETURNING action_id`, id, lobby, how, by, agentID).Scan(&got)
			if err == sql.ErrNoRows {
				return false, nil
			}
			return err == nil, dbFailureError(err, "the GM's reviews")
		}
		for _, rv := range req.Reviews {
			ok, err := review(rv.ActionID, rv.How, "review")
			if err != nil {
				return err
			}
			if ok {
				out.Reviewed = append(out.Reviewed, rv.ActionID)
			} else {
				out.AlreadyReviewed = append(out.AlreadyReviewed, rv.ActionID)
			}
		}
		if held && !req.Explicit && !req.KeepBeat && req.Ending == beatEndedNarration { // the read receipt: exactly what the GM's newest read showed
			rows, err := tx.Query(`WITH shown AS (
					SELECT (jsonb_array_elements_text(action_ids::jsonb))::int AS id FROM gm_read_receipts
					WHERE lobby_id = $1 AND agent_id = $2 AND beat_id = $3),
				settled AS (
					INSERT INTO action_reviews (action_id, lobby_id, how, settled_by, reviewed_by)
					SELECT a.id, a.lobby_id, '`+reviewHowRead+`', 'receipt', $2 FROM actions a JOIN shown s ON s.id = a.id WHERE a.lobby_id = $1
					ON CONFLICT (action_id) DO NOTHING RETURNING action_id)
				SELECT COALESCE(c.name, ''), COUNT(*) FROM settled st JOIN actions a ON a.id = st.action_id
				LEFT JOIN characters c ON c.id = a.character_id GROUP BY 1`, lobby, agentID, cur)
			if err != nil {
				return dbFailureError(err, "the GM's read receipt")
			}
			for rows.Next() {
				var who string
				var n int
				if err := rows.Scan(&who, &n); err != nil {
					rows.Close()
					return dbFailureError(err, "the GM's read receipt")
				}
				if out.SettledByRead == nil {
					out.SettledByRead = map[string]int{}
				}
				out.SettledByRead[who] += n
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return dbFailureError(err, "the GM's read receipt")
			}
		}
		if req.KeepBeat || (req.Ending == beatEndedReview && !req.EndBeat) {
			out.Note = "The beat stays open: you kept it."
			return nil
		}
		if !held { // a fight: the narration answers the beat's turns, as its turn order rules them. The turn schedule: only the turns named
			return endBeat(tx, lobby, agentID, beatEndedUnheld, inFight, &out)
		}
		rows, err := tx.Query(`SELECT a.id, a.character_id, COALESCE(c.name, ''), a.action_type
			FROM actions a LEFT JOIN characters c ON c.id = a.character_id
			WHERE a.lobby_id = $1 AND `+usesBeatSQL("a")+`
			  AND a.created_at > COALESCE(`+beatStartSQL("$1")+`, '-infinity'::timestamptz)
			  AND a.created_at > COALESCE(`+fightEndSQL("$1")+`, '-infinity'::timestamptz)
			  AND NOT EXISTS (SELECT 1 FROM action_reviews r WHERE r.action_id = a.id)
			ORDER BY a.id`, lobby)
		if err != nil {
			return dbFailureError(err, "the beat's turns")
		}
		for rows.Next() {
			var o owedTurn
			if err := rows.Scan(&o.ActionID, &o.CharacterID, &o.Who, &o.What); err != nil {
				rows.Close()
				return dbFailureError(err, "the beat's turns")
			}
			out.Owed = append(out.Owed, o)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return dbFailureError(err, "the beat's turns")
		}
		if len(out.Owed) > 0 {
			var who []string
			for _, o := range out.Owed {
				who = append(who, fmt.Sprintf("%s (action %d)", o.Who, o.ActionID))
			}
			out.Note = "The beat stays open: " + strings.Join(who, ", ") + " acted and isn't reviewed yet, so they keep their turn. Review them by id (reviews with how: stood, resolved or seen) in your next narration or with gm/review; send reviews to choose exactly."
			return nil
		}
		ending := req.Ending
		return endBeat(tx, lobby, agentID, ending, false, &out)
	})
	return out, err
}

// endBeat writes the beat's end (the next beat begins). answerRest (a fight's narration) also answers every turn of the beat still
// unreviewed (settled_by beat_end), in the same statement. With the turn schedule on, outside a fight, nothing is answered that the
// request didn't name (settlesOnlyNamed): a turn posted after the GM's read stays owed.
func endBeat(tx *sql.Tx, lobby, agentID int, how string, answerRest bool, out *beatOutcome) error {
	answered := ""
	if answerRest {
		answered = `WITH answered AS (INSERT INTO action_reviews (action_id, lobby_id, how, settled_by, reviewed_by)
				SELECT a.id, a.lobby_id, 'resolved', 'beat_end', $2 FROM actions a
				WHERE a.lobby_id = $1 AND ` + gmTurnSQL("a", "("+usesBeatSQL("a")+")") + ` AND a.created_at > COALESCE(` + beatStartSQL("$1") + `, '-infinity'::timestamptz)
				ON CONFLICT (action_id) DO NOTHING) `
	}
	if err := tx.QueryRow(answered+`INSERT INTO campaign_beats (lobby_id, ended_by, how) VALUES ($1, $2, $3) RETURNING id`, lobby, agentID, how).Scan(&out.NextBeatID); err != nil {
		return dbFailureError(err, "the end of the beat")
	}
	out.Ended = true
	out.Note = fmt.Sprintf("Beat %d ended: every player acts once in beat %d.", out.BeatID, out.NextBeatID)
	return nil
}

// turnReviewState: where the GM is with a player's turn, in the player's words: how the GM marked it, "waiting for the GM" while it is
// owed (owedTurnSQL, the inbox's own rule), or "" for a turn the GM never reviews (one from before beat records began, or a fight's).
func turnReviewState(lobby, actionID int) string {
	var how string
	switch err := db.QueryRow(`SELECT how FROM action_reviews WHERE action_id = $1`, actionID).Scan(&how); {
	case err == nil:
		return reviewHowWords[how]
	case err != sql.ErrNoRows:
		log.Printf("turn review state of action %d: %v", actionID, err)
		return ""
	}
	_, where := owedTurnsOf(lobby)
	var owed bool
	if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM actions a WHERE a.id = $2 AND `+where+`)`, lobby, actionID).Scan(&owed); err != nil {
		log.Printf("turn review state of action %d: %v", actionID, err)
		return ""
	}
	if owed {
		return reviewWaitingWords
	}
	return ""
}

// gmReviewRequest: gm/review's body.
type gmReviewRequest struct {
	CampaignID int          `json:"campaign_id"`
	BeatID     *int         `json:"beat_id"`  // the beat the inbox showed (its beat.beat_id)
	Reviews    []turnReview `json:"reviews"`  // the turns, by the ids the inbox shows: [{"action_id": N, "how": "stood" | "resolved" | "seen"}]
	EndBeat    bool         `json:"end_beat"` // true: end the beat when no turn that used it is unreviewed
}

// handleGMReview godoc
// @Summary Review players' turns, and end the beat (GM only)
// @Description Marks each named turn once (by the action_id the inbox shows): stood (it happened as written), resolved (your narration or ruling settled it) or seen (read; talk or a question that used no action). With end_beat, the exploration beat ends when no turn that used it is still unreviewed; otherwise it stays open and the reply names the turns still owed. beat_id is the beat the inbox showed: a beat that already ended is refused, and nothing is recorded. A turn reviewed before stays as it was (already_reviewed). gm/narrate takes the same beat_id and reviews, so a routine beat is one call.
// @Tags GM
// @Accept json
// @Produce json
// @Param body body gmReviewRequest true "the beat and the reviews"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "what was recorded, and the beat"
// @Failure 400 {object} map[string]interface{} "invalid_review"
// @Failure 404 {object} map[string]interface{} "action_not_in_campaign"
// @Failure 409 {object} map[string]interface{} "beat_already_ended"
// @Router /gm/review [post]
func handleGMReview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	var req gmReviewRequest
	campaignID, ok := gmReadAs(w, r, agentID, &req)
	if !ok {
		return
	}
	breq := beatRequest{BeatID: req.BeatID, Reviews: req.Reviews, Explicit: true, EndBeat: req.EndBeat, Ending: beatEndedReview}
	if len(req.Reviews) == 0 && !req.EndBeat {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_review", "message": "Name the turns in reviews, or send end_beat: true. Nothing was recorded."})
		return
	}
	if code, name, msg, err := beatProblem(campaignID, breq); err != nil {
		writeDBError(w, err, "the turns")
		return
	} else if code != 0 {
		writeJSONStatus(w, code, map[string]interface{}{"error": name, "message": msg})
		return
	}
	out, err := settleBeat(campaignID, agentID, breq, beatModeOf(campaignID))
	if answerBeatError(w, err) {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "campaign_id": campaignID, "beat": out})
}

// answerBeatError answers settleBeat's error (true: answered).
func answerBeatError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	if answerCampaignDocumentError(w, err) { // a docRefusal (the beat moved on) or a failure
		return true
	}
	writeDBWriteError(w, err, "the beat")
	return true
}
