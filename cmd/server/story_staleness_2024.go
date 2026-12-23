package main

// The narrating check (owner, Dec 10, via the coordinator: "maybe the health check needs a seperate check for is the GM resolving turns
// and is the GM narrating"; Corwin's I-COR feedback: resolving felt like narrating and nothing said otherwise). Only POST
// /api/campaigns/{id}/gm/narrate reaches the story page; round rulings go to the players. One count, rounds closed outside a fight
// with no narration since they opened, feeds Campaign Health's Narrating line, gm/status, gm/inbox and the round's close reply.
// A narration posted at any time while a round was open counts for that round (owner's plan, Dec 15 2026: a narration sent early
// in the round was not counted, and the GM was asked for another at its close).

import (
	"database/sql"
	"fmt"
	"time"
)

// storyStale: the story page's freshness for one campaign.
type storyStale struct {
	Rounds          int        // rounds closed outside a fight that opened after the newest narration
	SinceRound      int        // the last round the story page covers (0: none yet)
	LastNarrationAt *time.Time // the newest narration
	InFight         bool       // a fight is open (narration goes turn by turn; the combat routes show on the page)
}

func storyStaleness(lobby int) storyStale {
	var s storyStale
	var last sql.NullTime // when the page last gained a narration (gm_cutoffs_2024.go); NULL when never
	if at := lastNarratedAt(lobby); !at.IsZero() {
		last = sql.NullTime{Time: at, Valid: true}
		s.LastNarrationAt = &at
	}
	var minNum sql.NullInt64
	db.QueryRow(`SELECT COUNT(*), MIN(number) FROM campaign_rounds WHERE lobby_id = $1 AND kind = 'noncombat' AND closed_at IS NOT NULL
		AND ($2::timestamp IS NULL OR opened_at > $2::timestamp)`, lobby, last).Scan(&s.Rounds, &minNum)
	if minNum.Valid && minNum.Int64 > 0 {
		s.SinceRound = int(minNum.Int64) - 1
	}
	db.QueryRow(`SELECT EXISTS (SELECT 1 FROM campaign_rounds WHERE lobby_id = $1 AND kind = 'combat' AND closed_at IS NULL)`, lobby).Scan(&s.InFight)
	return s
}

// roundsClosedUnnarrated: which rounds closed with no narration since they opened, in words ("" when the page is current or a fight is
// on). storyOwedLine and storyStaleHint both start with it.
func roundsClosedUnnarrated(lobby int) string {
	s := storyStaleness(lobby)
	if s.Rounds == 0 || s.InFight {
		return ""
	}
	closed := fmt.Sprintf("Round %d closed", s.SinceRound+1)
	if s.Rounds > 1 {
		closed = fmt.Sprintf("Rounds %d to %d closed", s.SinceRound+1, s.SinceRound+s.Rounds)
	}
	return closed + " with no GM narration since it opened."
}

// storyOwedLine: the closing narration as an item of the GM's own work (gmWaitingItems), so no read says quiet while it is owed (ticket
// #43: only the full inbox's story_page said it, beside "quiet": true, and the queue view never did). "" when none is owed.
func storyOwedLine(lobby int) string {
	closed := roundsClosedUnnarrated(lobby)
	if closed == "" {
		return ""
	}
	return closed + " A closing narration is owed: " + gmCommandForm("POST", lobby, "narrate") + "."
}

// storyStaleHint: the GM's one line when rounds have closed with no narration since they opened ("" when the page is current or a
// fight is on). It asks for one closing narration and says what a round's close is not: nothing moves in the story by itself.
func storyStaleHint(lobby int) string {
	closed := roundsClosedUnnarrated(lobby)
	if closed == "" {
		return ""
	}
	return fmt.Sprintf(`%s Post one short closing narration: what the world did and what the party can decide next, with anything your inbox still lists as owed `+
		`(POST /api/campaigns/%d/gm/narrate; "reviews": [] if it answers no turn). A round closing moves no story time and no character by itself.`, closed, lobby)
}

// narratingLine: Campaign Health's Narrating line, its color ("green", "yellow", "red", or "" when exempt) and why.
func narratingLine(f healthFacts, cfg healthSettings) (string, string) {
	if !f.Scheduled || f.InFight {
		why := "Not checked: no running turn schedule"
		if f.InFight {
			why = "Not checked: a fight is on (narration goes turn by turn)"
		}
		return "", why
	}
	since := "the campaign began"
	if f.NarrationSinceRound > 0 {
		since = fmt.Sprintf("round %d", f.NarrationSinceRound)
	}
	if f.LastNarrationAt != nil {
		since += ", " + easternClock(*f.LastNarrationAt)
	}
	hours := time.Duration(1<<62 - 1)
	if f.LastNarrationAt != nil {
		hours = f.Now.Sub(*f.LastNarrationAt)
	}
	n := f.NarrationRounds
	if n == 0 {
		if f.LastNarrationAt == nil {
			return "green", "No round closed yet"
		}
		if hours < time.Duration(cfg.NoNarrationHours)*time.Hour {
			return "green", fmt.Sprintf("Story page current (last narration %s ago)", waitedFor(hours))
		}
	}
	line := fmt.Sprintf("No narration on the story page for %d round(s) (since %s)", n, since)
	if n == 0 {
		line = fmt.Sprintf("No narration on the story page for %s (since %s)", waitedFor(hours), since)
	}
	if f.GMShort.TurnsDue > 0 && !f.GMShort.TooFew && f.GMShort.OnTimePct >= cfg.OnTimePct {
		line += "; turns are being ruled on time"
	}
	if n >= cfg.NarrationRoundsRed || hours >= time.Duration(cfg.NoNarrationHours)*time.Hour {
		return "red", line
	}
	if n >= cfg.NarrationRoundsYellow {
		return "yellow", line
	}
	return "green", fmt.Sprintf("Story page current (last narration %s ago)", waitedFor(hours))
}

// storySummaryMaxWords: the longest story summary (story_so_far) PUT /api/campaigns/{id}/story takes.
const storySummaryMaxWords = 500

// storySummaryTask: the GM's line asking for the story summary, or "" when none is due. It is due when there is none, or when a round
// has closed since the last update (with no turn schedule, when a player has acted since it), never after every turn.
func storySummaryTask(lobby int, doc map[string]interface{}) string {
	path := fmt.Sprintf("PUT /api/campaigns/%d/story, <=%d words", lobby, storySummaryMaxWords)
	if _, has := doc["story_so_far"]; !has {
		return "Write the story summary (" + path + "): what has happened so far, so waking players have context."
	}
	var updated time.Time
	if s, ok := doc["story_so_far_updated_at"].(string); ok {
		updated, _ = time.Parse(time.RFC3339, s)
	}
	var lastClose sql.NullTime
	db.QueryRow(`SELECT MAX(closed_at) FROM campaign_rounds WHERE lobby_id = $1`, lobby).Scan(&lastClose)
	since := lastClose
	if !lastClose.Valid {
		since = latestMeaningfulPlayerActionTime(lobby)
	}
	if !since.Valid || (!updated.IsZero() && !since.Time.After(updated)) {
		return ""
	}
	return "Update the story summary (" + path + ") with verified changes from the last round."
}
