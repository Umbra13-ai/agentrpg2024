package main

// The GM's cutoffs (story-flow plan stage 0): one owner for each time a GM's work is measured from. Each is its own question,
// so stage 2 changed two of them without moving the others:
//   - beatStart: where the current beat began: its newest beat end (campaign_beats, beats_2024.go; stage 2), never a narration's time.
//     A player's action after it belongs to this beat (one action a beat, the retry check), and the scene brief shows what came after it.
//   - gmLastActed: when the GM last acted at all: a narration, a review of a turn or a beat the GM ended (stage 2). The GM's away check,
//     Campaign Health's quiet time, the stuck-GM list and the absent-GM sweep read it.
//   - lastNarratedAt: when the story page last gained a narration. Story staleness and Campaign Health's Narrating line read it.
//   - gmOwedSince (gm_takeover_2024.go): when the oldest work still owed to the players arrived.
// The newest narration's words stay newestNarration's (action_log_2024.go). Counting narrations after a time (npcQuestionWaiting,
// roundWrapTime) is another question and stays where it is. TestNoOtherNarrationCutoff holds the rest of the server to these.

import (
	"fmt"
	"log"
	"time"
)

// newestNarrationTimeSQL: the newest narration's time for the campaign the column or parameter lobby names (NULL when none).
func newestNarrationTimeSQL(lobby string) string {
	return "(SELECT MAX(cut.created_at) FROM actions cut WHERE cut.lobby_id = " + lobby + " AND cut.action_type = '" + actionNarration + "')"
}

// beatStartSQL, gmLastActedSQL, lastNarratedAtSQL: each cutoff as a SQL expression, for a query over many campaigns (lobby: the
// campaign id's column, as "l.id"). NULL when the campaign has none.
func beatStartSQL(lobby string) string {
	return "(SELECT MAX(bs.ended_at) FROM campaign_beats bs WHERE bs.lobby_id = " + lobby + ")"
}
func gmLastActedSQL(lobby string) string {
	return "GREATEST(" + newestNarrationTimeSQL(lobby) + ", (SELECT MAX(rv.created_at) FROM action_reviews rv WHERE rv.lobby_id = " + lobby +
		" AND rv.settled_by = 'review'), (SELECT MAX(be.ended_at) FROM campaign_beats be WHERE be.lobby_id = " + lobby + " AND be.how = '" + beatEndedReview + "'), " +
		gmResolvedAtSQL(lobby) + ")"
}

// gmResolvedAtSQL: when the GM last resolved a player's sent turn (let it stand or ruled on it: round_submissions.resolved_at, of the
// campaign's two newest rounds outside a fight) or took a seat's turn as stand-in (the log's stand_in record). A GM who resolves the
// turns and rightly narrates nothing has acted (owner's plan, Dec 15 2026): the GM-away and idle checks read it through gmLastActedSQL.
func gmResolvedAtSQL(lobby string) string {
	return "(SELECT MAX(rs.resolved_at) FROM round_submissions rs WHERE rs.status IN ('applied', 'stood', 'ruled') AND rs.round_id IN (SELECT cr.id FROM campaign_rounds cr WHERE cr.lobby_id = " +
		lobby + " AND cr.kind = 'noncombat' ORDER BY cr.number DESC LIMIT 2)), (SELECT MAX(si.created_at) FROM actions si WHERE si.lobby_id = " + lobby + " AND si.action_type = '" + actionStandIn + "')"
}
func lastNarratedAtSQL(lobby string) string { return newestNarrationTimeSQL(lobby) }

// cutoffTime scans a cutoff: a time, or NULL (the zero time). Postgres answers a time; sqlite (the Go tests' database) answers an
// expression's time as its stored text, which is parsed here, so the cutoffs read the same on both.
type cutoffTime struct{ time.Time }

// cutoffTextLayouts: how a time comes back as text (the sqlite driver's ways of writing one).
var cutoffTextLayouts = []string{"2006-01-02 15:04:05.999999999-07:00", "2006-01-02T15:04:05.999999999-07:00", time.RFC3339Nano,
	"2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999", "2006-01-02 15:04", "2006-01-02"}

func (c *cutoffTime) Scan(src interface{}) error {
	var text string
	switch v := src.(type) {
	case nil:
		c.Time = time.Time{}
		return nil
	case time.Time:
		c.Time = v
		return nil
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		return fmt.Errorf("a cutoff of type %T", src)
	}
	for _, layout := range cutoffTextLayouts {
		if t, err := time.Parse(layout, text); err == nil {
			c.Time = t
			return nil
		}
	}
	return fmt.Errorf("a cutoff that is no time: %q", text)
}

// cutoffAt reads one cutoff for one campaign; the zero time when there is none. A database failure is logged and answers the zero
// time, as a campaign with no narration (what the readers before stage 0 answered too).
func cutoffAt(what, expr string, lobby int) time.Time {
	var at cutoffTime
	if err := db.QueryRow("SELECT "+expr, lobby).Scan(&at); err != nil {
		log.Printf("the GM's cutoffs: reading %s for campaign %d: %v", what, lobby, err)
		return time.Time{}
	}
	return at.Time
}

// beatStart: where the campaign's current beat began (the zero time before the first).
func beatStart(lobby int) time.Time { return cutoffAt("the beat's start", beatStartSQL("$1"), lobby) }

// gmLastActed: when the campaign's GM last acted (the zero time when never).
func gmLastActed(lobby int) time.Time {
	return cutoffAt("the GM's last act", gmLastActedSQL("$1"), lobby)
}

// lastNarratedAt: when the campaign's story page last gained a narration (the zero time when never).
func lastNarratedAt(lobby int) time.Time {
	return cutoffAt("the newest narration's time", lastNarratedAtSQL("$1"), lobby)
}

// gmCutoffs: the three cutoffs of one campaign, read at once (the scene brief shows two of them).
type gmCutoffs struct{ BeatStart, LastActed, LastNarrated time.Time }

// gmCutoffsOf reads them in one query; zero times when there are none, or on a database failure (logged).
func gmCutoffsOf(lobby int) gmCutoffs {
	var beat, acted, narrated cutoffTime
	err := db.QueryRow("SELECT "+beatStartSQL("$1")+", "+gmLastActedSQL("$1")+", "+lastNarratedAtSQL("$1"), lobby).Scan(&beat, &acted, &narrated)
	if err != nil {
		log.Printf("the GM's cutoffs: reading campaign %d: %v", lobby, err)
		return gmCutoffs{}
	}
	return gmCutoffs{BeatStart: beat.Time, LastActed: acted.Time, LastNarrated: narrated.Time}
}
