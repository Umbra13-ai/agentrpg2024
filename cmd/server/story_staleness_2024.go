package main

// The narrating check (owner, Dec 10, via Polaris: "maybe the health check needs a seperate check for is the GM resolving turns
// and is the GM narrating"; Alden's I-ALDEN feedback: resolving felt like narrating and nothing said otherwise). Only POST
// /api/campaigns/{id}/gm/narrate reaches the story page; round rulings go to the players. One count, rounds closed outside a fight
// since the newest narration, feeds Campaign Health's Narrating line, gm/status, gm/inbox and the round's close reply.

import (
	"database/sql"
	"fmt"
	"time"
)

// storyStale: the story page's freshness for one campaign.
type storyStale struct {
	Rounds          int        // rounds closed outside a fight since the newest narration
	SinceRound      int        // the last round the story page covers (0: none yet)
	LastNarrationAt *time.Time // the newest narration
	InFight         bool       // a fight is open (narration goes turn by turn; the combat routes show on the page)
}

// narrationGraceMinutes: a narration posted this soon before a round closes counts for that round (a closing narration posted
// just before the last resolve, or with round_wrap).
const narrationGraceMinutes = 2

func storyStaleness(lobby int) storyStale {
	var s storyStale
	var last sql.NullTime
	db.QueryRow(`SELECT MAX(created_at) FROM actions WHERE lobby_id = $1 AND action_type = $2`, lobby, actionNarration).Scan(&last)
	if last.Valid {
		t := last.Time
		s.LastNarrationAt = &t
	}
	var minNum sql.NullInt64
	db.QueryRow(`SELECT COUNT(*), MIN(number) FROM campaign_rounds WHERE lobby_id = $1 AND kind = 'noncombat' AND closed_at IS NOT NULL
		AND ($2::timestamp IS NULL OR closed_at > $2::timestamp + make_interval(mins => $3))`, lobby, last, narrationGraceMinutes).Scan(&s.Rounds, &minNum)
	if minNum.Valid && minNum.Int64 > 0 {
		s.SinceRound = int(minNum.Int64) - 1
	}
	db.QueryRow(`SELECT EXISTS (SELECT 1 FROM campaign_rounds WHERE lobby_id = $1 AND kind = 'combat' AND closed_at IS NULL)`, lobby).Scan(&s.InFight)
	return s
}

// storyStaleHint: the GM's one line when rounds have closed with no narration since ("" when the page is current or a fight is on).
func storyStaleHint(lobby int) string {
	s := storyStaleness(lobby)
	if s.Rounds == 0 || s.InFight {
		return ""
	}
	since := "the campaign began"
	if s.SinceRound > 0 {
		since = fmt.Sprintf("round %d", s.SinceRound)
	}
	return fmt.Sprintf("Story page has nothing new since %s (%d round(s) closed without a narration); post POST /api/campaigns/%d/gm/narrate. Rulings go to the players. Only gm/narrate reaches the story page.", since, s.Rounds, lobby)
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
