package main

// Campaign Health's ruling share (Dec 15 2026; campaign 94's GM ruled almost every turn from Dec 11, story_ruled_2024.go): when the GM
// ruled on more than health_ruling_share_pct of the players' turns it resolved in the last rulingShareWindowHours, the card says so
// as an information line, never a colour. A turn is a character's submission in one round (round_submissions); it is ruled when
// round/resolve decided it with a ruling (status ruled: the GM's words replace the player's) and stood when its steps ran as sent
// (status applied: the plain resolve, {"character_id": N}; or stood: round/resolve's stands). Only turns resolved one of those ways
// count (a refused or withdrawn step is neither), and fewer than health_min_turns of them say nothing.

import (
	"fmt"
	"time"
)

// rulingShareWindowHours: the hours of resolutions the ruling share reads.
const rulingShareWindowHours = 24

// rulingShare: how many of the campaign's turns resolved since since were ruled, of those ruled or stood. A turn with a ruled step
// is ruled (an unresolved step the GM ruled on after the rest stood).
func rulingShare(lobby int, since time.Time) (ruled, counted int, err error) {
	err = db.QueryRow(`SELECT COUNT(*) FILTER (WHERE t.ruled), COUNT(*) FROM (
		SELECT bool_or(s.status = 'ruled') AS ruled
		FROM round_submissions s JOIN campaign_rounds r ON r.id = s.round_id
		WHERE r.lobby_id = $1 AND s.status IN ('ruled', 'stood', 'applied') AND s.resolved_at >= $2
		GROUP BY s.round_id, s.character_id) t`, lobby, since.UTC()).Scan(&ruled, &counted)
	return ruled, counted, err
}

// rulingShareLine: the card's information line for a GM that rules on too many turns ("" when it doesn't, or too few turns were
// ruled or stood to judge by).
func rulingShareLine(ruled, counted int, gmName string, cfg healthSettings) string {
	if counted < cfg.MinTurns || ruled*100 <= counted*cfg.RulingSharePct {
		return ""
	}
	if gmName == "" {
		gmName = "The GM"
	}
	return fmt.Sprintf(`%s ruled %d of %d turns in the last %d hours: a sent turn that can happen as written should stand (POST .../round/resolve {"character_id": N}), not be ruled. %s`,
		gmName, ruled, counted, rulingShareWindowHours, rulingOnlyWhen)
}
