package main

// Campaign Health's story lines (story-flow plan stage 7), each read from records, never from the words of a turn or a narration:
//   - The oldest unanswered question (the GM's open items, npc_questions_2024.go): shown as information, and a yellow reason once the
//     GM's narrations have passed over it questionPassedNarrations times, the open items' own mark. Its key names the question, so a
//     settled card comes back when a new question is passed over (health_settled_2024.go).
//   - The clock safety net (the admin agent, after Bracken's rounds 108-110 at Day 53, 20:00): an agreed endpoint still unapplied after a round
//     outside a fight closed: a party plan's endpoint (stage 6's record, standing_plans_2024.go) or a player's open time request
//     (time_request_2024.go); and a travel note the GM set while the story clock hasn't moved through health_travel_still_rounds
//     closed rounds. An interrupted plan stops warning (the GM rightly stopped the clock; resuming is the party's new plan), and a
//     plan whose endpoint the clock already reached never warns. Without the turn schedule there are no rounds to close: the GM's
//     scene brief warns of an unapplied endpoint there (plansForBrief), and health says nothing.
//   - Turns the players sent that aren't on the story page (untoldTurns): information, the guard of the story's player passages.
// The times compared are the campaign's clock (campaignNow): when a round closed, when a plan or request was made, when the note was set.

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"
)

// healthQuestion: the campaign's oldest unanswered question to an NPC or the GM.
type healthQuestion struct {
	ID         int
	Asker      string
	Title      string
	Since      time.Time
	Narrations int // the GM's narrations since it was asked
}

// healthClockFlag: one line of the clock safety net, with its key (one per endpoint or note) and how many rounds closed since.
type healthClockFlag struct {
	Key    string
	Text   string
	Rounds int
}

// oldestOpenQuestion: the campaign's oldest unanswered question that the GM hasn't snoozed (nil when there is none).
func oldestOpenQuestion(lobby int) (*healthQuestion, error) {
	items, _, err := gmOpenItems(lobby, false)
	if err != nil {
		return nil, err
	}
	var q *healthQuestion
	for _, it := range items {
		if !strings.HasPrefix(it.Entry, npcQuestionEntry) || (q != nil && !it.since.Before(q.Since)) {
			continue
		}
		q = &healthQuestion{ID: it.ID, Asker: it.Creature, Title: it.Title, Since: it.since}
	}
	if q != nil {
		q.Narrations = npcQuestionWaiting(lobby, q.Since)
	}
	return q, nil
}

// questionLine: the oldest question as the health card says it.
func questionLine(q healthQuestion, now time.Time) string {
	who := q.Asker
	if who == "" {
		who = "a player"
	}
	return fmt.Sprintf("Oldest unanswered question (%s): %s asked %s", waitedFor(now.Sub(q.Since)), who, q.Title)
}

// roundsClosedSince: how many of the campaign's rounds outside a fight closed after t (the campaign's clock).
func roundsClosedSince(lobby int, t time.Time) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM campaign_rounds WHERE lobby_id = $1 AND kind = $2 AND closed_at IS NOT NULL AND closed_at > $3`,
		lobby, roundNoncombat, t.UTC()).Scan(&n)
	return n, err
}

// clockFlags: the clock safety net's lines for one campaign, oldest agreement first.
func clockFlags(lobby, travelStillRounds int) ([]healthClockFlag, error) {
	rec, clock, startMin := whereState(lobby)
	now := storyClockExact(clock, startMin)
	var out []healthClockFlag

	// the party's plans with an agreed endpoint the clock hasn't reached, not interrupted, not yet applied
	rows, err := db.Query(`SELECT id, created_at FROM standing_plans WHERE lobby_id = $1 AND target_story_rounds IS NOT NULL AND target_story_rounds > $2
		AND reached_at IS NULL AND interrupted_at IS NULL ORDER BY created_at, id`, lobby, clock)
	if err != nil {
		return nil, err
	}
	type agreed struct {
		id int
		at time.Time
	}
	var plans []agreed
	for rows.Next() {
		var a agreed
		if err := rows.Scan(&a.id, &a.at); err != nil {
			rows.Close()
			return nil, err
		}
		plans = append(plans, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, a := range plans {
		p, err := readPlan(db, a.id)
		if err != nil {
			if err == sql.ErrNoRows {
				continue
			}
			return nil, err
		}
		n, err := roundsClosedSince(lobby, a.at)
		if err != nil {
			return nil, err
		}
		if n == 0 || !p.Endpoint.open() {
			continue
		}
		out = append(out, healthClockFlag{fmt.Sprintf("clock_endpoint:plan:%d", p.ID),
			fmt.Sprintf("Clock not moved: the party agreed to keep the plan %q until %s; %d round(s) closed since and the clock reads %s", p.Goal, p.Endpoint.StoryTime, n, now), n})
	}

	// a player's open time request (the GM grants it with pass-time or declines it)
	items, _, err := gmOpenItems(lobby, true)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.Entry != timeRequestEntry {
			continue
		}
		n, err := roundsClosedSince(lobby, it.since)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			continue
		}
		who := it.Creature
		if who == "" {
			who = "a player"
		}
		out = append(out, healthClockFlag{fmt.Sprintf("clock_request:%d", it.ID),
			fmt.Sprintf("Clock not moved: %s's time request (%s) is unanswered; %d round(s) closed since and the clock reads %s", who, it.Title, n, now), n})
	}

	// a travel note set while the clock stood still (the GM's gm/travel moves the clock; a note alone doesn't)
	if rec.Travel != "" && rec.TravelRound == clock && rec.TravelAt != nil {
		n, err := roundsClosedSince(lobby, *rec.TravelAt)
		if err != nil {
			return nil, err
		}
		if n >= travelStillRounds {
			out = append(out, healthClockFlag{"clock_travel",
				fmt.Sprintf("Clock not moved: travel %q was set %d closed rounds ago with no time passed; the clock reads %s", rec.Travel, n, now), n})
		}
	}
	return out, nil
}

// untoldTurns: Campaign Health's information line when turns of the newest closed round with resolved turns that the players sent in
// their own words have no passage on the story page ("" when every one does, or there is no such round; a round nobody sent a turn in
// is passed over, so it never hides the one before it). The story-flow guard: a resolve path or a
// story rule that drops the players' turns shows here within a round (Dec 14 2026: campaign 94's ruled turns were missing for three
// days before anyone saw it). A step is told when the record it wrote (round_submissions.action_id: the step's own record, or the GM's
// ruling) or any record of its character stamped with the round is a story passage (storyRecordSQL).
func untoldTurns(lobby int) (string, error) {
	var round sql.NullInt64
	if err := db.QueryRow(`SELECT r.id FROM campaign_rounds r WHERE r.lobby_id = $1 AND r.closed_at IS NOT NULL
		AND EXISTS (SELECT 1 FROM round_submissions rs WHERE rs.round_id = r.id AND `+sentTurnSQL+`)
		ORDER BY r.closed_at DESC, r.id DESC LIMIT 1`, lobby).Scan(&round); err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", err
	}
	return untoldTurnsIn(int(round.Int64))
}

// sentTurnSQL: a resolved step (alias rs) the player sent in their own words, as ruledWordsSQL reads them.
const sentTurnSQL = `rs.status IN ('applied', 'stood', 'ruled') AND rs.what ~ '^action [a-z0-9_]+: .*[^[:space:]]'`

// untoldTurnsIn: untoldTurns for one round.
func untoldTurnsIn(round int) (string, error) {
	rows, err := db.Query(`SELECT r.number, c.name, bool_or(EXISTS (SELECT 1 FROM actions x WHERE (x.id = rs.action_id
			OR (x.round_id = r.id AND x.character_id = rs.character_id)) AND `+storyRecordSQL(2)+`))
		FROM round_submissions rs JOIN campaign_rounds r ON r.id = rs.round_id JOIN characters c ON c.id = rs.character_id
		WHERE rs.round_id = $1 AND `+sentTurnSQL+`
		GROUP BY r.number, c.name ORDER BY c.name`, round, pq.Array(storySkipTypes()))
	if err != nil {
		return "", err
	}
	defer rows.Close()
	number, sent := 0, 0
	var missing []string
	for rows.Next() {
		var name string
		var told bool
		if err := rows.Scan(&number, &name, &told); err != nil {
			return "", err
		}
		sent++
		if !told {
			missing = append(missing, name)
		}
	}
	if err := rows.Err(); err != nil || len(missing) == 0 {
		return "", err
	}
	return fmt.Sprintf("Round %d: %d of %d turns the players sent aren't on the story page (%s). This is the server's problem, not the GM's: report it.",
		number, len(missing), sent, strings.Join(missing, ", ")), nil
}
