package main

// A player's cover is the GM's to confirm (command structure review, Dec 5 2026: docs/api/reviews/settled_plan_2026-12-05.md, Q6 and
// A22). The 2024 rules leave cover to the DM, who sees the scene; a player who set its own cover gave itself +2 or +5 to AC with no
// check. So:
//
//   - The player claims it: POST /api/action {"action": "claim_cover", "cover": "half"}, or "cover" on a move or a hide (A22), or the
//     old POST /api/characters/{id}/cover. The claim is the GM's open item (gm_open_items, entry coverClaimEntry, one per character:
//     a new claim replaces the old) and is said to the table in the campaign log. Nothing changes on the sheet yet.
//   - The GM confirms it with POST /api/characters/{id}/cover (any cover the GM rules), which sets the cover and answers the claim, or
//     declines it with DELETE /api/gm/open-items. The GM's inbox lists open claims (cover_claim).
//   - The player's my-turn shows the open claim, then the GM's answer until the player acts again (coverClaimLines).
//   - Leaving cover ("none") never helps the player, so it applies at once and withdraws an open claim.
//   - A claim made in a fight ends with the fight (endFight); one made outside waits for the GM (endNever).
//
// handleSetCover (combat_handlers.go) is the one place cover is claimed or set for a character.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
)

const coverClaimEntry = "cover_claim"

// coverWords: a cover kind as the table reads it.
func coverWords(kind string) string {
	switch kind {
	case "half":
		return "Half Cover (+2 to AC and Dexterity saves)"
	case "three_quarters":
		return "Three-Quarters Cover (+5 to AC and Dexterity saves)"
	case "full":
		return "Total Cover (can't be targeted directly)"
	}
	return "no cover"
}

// claimCover records the character's claim for the GM; it answers the reply's message (id 0: the claim couldn't be saved).
func claimCover(lobby, charID int, kind string) (int, string) {
	name := characterNameOf(charID)
	title := fmt.Sprintf("%s claims %s", name, coverWords(kind))
	end := endNever
	if campaignInFight(lobby) {
		end = endFight
	}
	id := handOverToGM(gmHandover{Lobby: lobby, Source: charID, Targets: []int{charID}, Kind: "gm", Entry: coverClaimEntry,
		Title: title, EndKind: end, EndKey: kind,
		Detail: fmt.Sprintf(`A player's claim; you decide from the scene. To confirm it, POST /api/characters/%d/cover {"cover": "%s"} (or the cover you rule); to decline, DELETE /api/gm/open-items {"item_id": ID} and say why.`, charID, kind)})
	if id == 0 {
		return 0, "The claim could not be saved just now. Nothing was asked; send it again."
	}
	writeAction(db, lobby, charID, coverClaimEntry, "", title+". The GM decides.")
	return id, fmt.Sprintf("Asked the GM: %s. It counts once the GM confirms it; GET /api/my-turn shows the claim and then the GM's answer.", coverWords(kind))
}

// answerCoverClaims: the GM set the character's cover, which answers its open claim ("gm: confirmed <kind>"; no cover declines it).
func answerCoverClaims(lobby, charID int, kind string) int {
	if lobby == 0 {
		return 0
	}
	why := "gm: confirmed " + kind
	if kind == "none" {
		why = "gm" // no cover: the claim is declined
	}
	return resolveGMItemsFor(lobby, coverClaimEntry, []int{charID}, why)
}

// withdrawCoverClaims: the player left cover, which withdraws its open claim.
func withdrawCoverClaims(lobby, charID int) {
	if lobby != 0 {
		resolveGMItemsFor(lobby, coverClaimEntry, []int{charID}, "player: left cover")
	}
}

// coverClaimLines: the character's open claim, or else the GM's answer to its last claim until the character acts again (my-turn's
// your_open_items).
func coverClaimLines(lobby, charID int) []string {
	var title, by string
	var resolved sql.NullTime
	err := db.QueryRow(`SELECT title, resolved_by, resolved_at FROM gm_open_items WHERE lobby_id = $1 AND entry = $2 AND source_id = $3
		AND (resolved_at IS NULL OR resolved_at > COALESCE((SELECT MAX(created_at) FROM actions WHERE character_id = $3 AND lobby_id = $1
			AND action_type <> $2), 'epoch'))
		ORDER BY resolved_at IS NULL DESC, resolved_at DESC LIMIT 1`, lobby, coverClaimEntry, charID).Scan(&title, &by, &resolved)
	if err != nil {
		return nil
	}
	switch {
	case !resolved.Valid:
		return []string{"Your cover claim is with the GM: " + title + ". It doesn't count until the GM confirms it."}
	case strings.HasPrefix(by, "gm: confirmed "):
		return []string{"The GM confirmed your cover: " + coverWords(strings.TrimPrefix(by, "gm: confirmed ")) + "."}
	case by == "gm":
		return []string{"The GM declined your cover claim (" + title + "): you have no cover from it."}
	}
	return nil // withdrawn, or ended with the fight
}

// coverWithAct: the cover a move or a hide names, sent as the cover request itself (so handleSetCover stays the one owner); its reply's
// message is said after the act's.
func coverWithAct(agentID, charID int, cover string) string {
	raw, _ := json.Marshal(map[string]string{"cover": cover})
	rec := serveAs(agentID, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/characters/%d/cover", charID), bytes.NewReader(raw)), nil)
	var out struct {
		Message string `json:"message"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Message
}
