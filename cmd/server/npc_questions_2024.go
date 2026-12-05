package main

// Questions to NPCs that stay open until the GM answers (in-game report #5; proposal reviewed by Alden, Wren and Calla and approved
// by the owner, Dec 3 2026). Campaign 1: Calla asked the caravan master whether he would call a halt; the next narrations covered other
// players, the GM's inbox entry for her speech cleared at the first of them, and the question was lost.
//
//   - A player opens one by naming who is asked: "asks" on speak, declare or influence ("Ulyeltin", or "GM" for the narrator). An
//     influence opens one by itself (the GM always owes the creature's response): asked of "asks", else its target, else the creature
//     urged. The server never reads the words for a question.
//   - It is the GM's open item (gm_open_items, entry npcQuestionEntry + the NPC's key, one per player and NPC: asking the same NPC
//     again replaces it; at most maxOpenQuestions per player, the oldest closed first). The GM's status marks one waiting through two
//     narrations or more (npcQuestionWaiting).
//   - The GM closes it by player and NPC (narrate "answers": [{"character_id": 3, "npc": "Ulyeltin"}], or just {"npc": ...} for
//     everyone's to that NPC), so a rephrased question is still the one answered, or dismisses it (DELETE /api/gm/open-items).
//     "He ignores you" is an answer: the GM has the final word on what the NPC says.
//   - The player sees its open ones in my-turn's your_open_items (playerOpenItems), with its time request.

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	npcQuestionEntry  = "npc_question:"
	maxOpenQuestions  = 3
	npcQuestionMaxLen = 200 // the words shown with the question
)

var npcSpaces = regexp.MustCompile(`\s+`)

// npcKey: who is asked, as one key ("Ulyeltin", " ulyeltin " and "ULYELTIN" are one NPC; "the GM" is the GM).
func npcKey(npc string) string {
	k := strings.ToLower(npcSpaces.ReplaceAllString(strings.TrimSpace(npc), " "))
	if k == "the gm" || k == "dm" || k == "the dm" || k == "narrator" || k == "the narrator" {
		k = "gm"
	}
	return k
}

// askedWhom: the NPC a speak, declare or influence asks, "" when it opens no question.
func askedWhom(lobby int, f actionFields) string {
	if npc := strings.TrimSpace(f.Asks); npc != "" {
		return npc
	}
	if canonicalAction(f.Action) != "influence" {
		return ""
	}
	if f.TargetID != 0 {
		if n := creatureName(lobby, f.TargetID); n != "" {
			return n
		}
	}
	if t := strings.TrimSpace(f.Target); t != "" {
		return t
	}
	return "the creature urged"
}

// openNPCQuestion lists the question for the GM (replacing the player's earlier one to the same NPC) and closes the player's oldest
// beyond maxOpenQuestions. It answers the item's id (0 when it could not be saved).
func openNPCQuestion(lobby, charID int, npc, words string) int {
	key := npcKey(npc)
	if key == "" {
		return 0
	}
	who := npc
	if key == "gm" {
		who = "the GM"
	}
	words = strings.TrimSpace(words)
	if r := []rune(words); len(r) > npcQuestionMaxLen {
		words = string(r[:npcQuestionMaxLen]) + "…"
	}
	title := fmt.Sprintf("%s asked %s: %s", characterNameOf(charID), who, words)
	id := handOverToGM(gmHandover{Lobby: lobby, Source: charID, Targets: []int{charID}, Kind: "gm", Entry: npcQuestionEntry + key,
		Title: title, EndKind: endNever,
		Detail: fmt.Sprintf(`A player's question, waiting on your answer. Answer it in a narration with "answers": [{"character_id": %d, "npc": %q}] (any answer counts, "he ignores you" too), or dismiss it with DELETE /api/gm/open-items {"item_id": ID}.`, charID, npc)})
	if id != 0 {
		db.Exec(`UPDATE gm_open_items SET resolved_at = NOW(), resolved_by = 'server: more than the open questions a player keeps'
			WHERE id IN (SELECT id FROM gm_open_items WHERE lobby_id = $1 AND source_id = $2 AND entry LIKE $3 AND resolved_at IS NULL
				ORDER BY id DESC OFFSET $4)`, lobby, charID, npcQuestionEntry+"%", maxOpenQuestions)
	}
	return id
}

// npcAnswer: one answer a narration gives (narrate's answers).
type npcAnswer struct {
	CharacterID int    `json:"character_id"` // the player who asked; 0: everyone's question to that NPC
	NPC         string `json:"npc"`          // who answers, as the player asked it ("Ulyeltin", or "GM")
}

// answerNPCQuestions closes the questions a narration answers and says which (their titles).
func answerNPCQuestions(lobby int, answers []npcAnswer) []string {
	var out []string
	for _, a := range answers {
		key := npcKey(a.NPC)
		if key == "" {
			continue
		}
		rows, err := db.Query(`UPDATE gm_open_items SET resolved_at = NOW(), resolved_by = 'gm: answered in a narration'
			WHERE lobby_id = $1 AND entry = $2 AND resolved_at IS NULL AND ($3 = 0 OR source_id = $3) RETURNING title`,
			lobby, npcQuestionEntry+key, a.CharacterID)
		if err != nil {
			continue
		}
		for rows.Next() {
			var t string
			if rows.Scan(&t) == nil {
				out = append(out, t)
			}
		}
		rows.Close()
	}
	return out
}

// npcQuestionWaiting: how many of the GM's narrations have passed since the question was asked (the status marks two or more).
func npcQuestionWaiting(lobby int, since time.Time) int {
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'narration' AND created_at > $2`, lobby, since).Scan(&n)
	return n
}

// playerOpenItems: what the player is waiting on the GM for (my-turn's your_open_items): its time request and its open questions.
func playerOpenItems(lobby, charID int) []string {
	out := proposalLines(lobby, charID)                    // proposals it hasn't answered lead (party_proposals_2024.go)
	out = append(out, playerNoticeLines(lobby, charID)...) // the GM's and the server's notices next (player_notices_2024.go, N2)
	if line := gmCharacterChangedLine(lobby); line != "" { // the table's GM character changed today (gm_characters_2024.go)
		out = append(out, line)
	}
	if line := timeRequestOf(lobby, charID); line != "" {
		out = append(out, line)
	}
	out = append(out, coverClaimLines(lobby, charID)...)  // the cover claim, then the GM's answer (cover_claims_2024.go)
	if names := openChoiceNames(charID); len(names) > 0 { // before acting, not after (Calla, Dec 5 item 6)
		out = append(out, "You may change "+strings.Join(names, ", ")+" now; the chance closes when your next action is played (choices_open says how).")
	}
	if line := rationLine(charID); line != "" { // Calla, Dec 5 item 5
		out = append(out, line)
	}
	rows, err := db.Query(`SELECT title FROM gm_open_items WHERE lobby_id = $1 AND source_id = $2 AND entry LIKE $3 AND resolved_at IS NULL
		ORDER BY id`, lobby, charID, npcQuestionEntry+"%")
	if err != nil {
		return out
	}
	defer rows.Close()
	name := characterNameOf(charID)
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			out = append(out, "Waiting for an answer: you "+strings.TrimPrefix(t, name+" ")+". It stays open until the GM answers or dismisses it.")
		}
	}
	return out
}

// withGMQuiet: the open items with the round's word that the GM has gone quiet first (roundNoteFor's gm_quiet), so a player knows the
// silence isn't theirs (Calla, Dec 5 item 8).
func withGMQuiet(items []string, round interface{}) []string {
	if v, ok := round.(map[string]interface{}); ok {
		if q, _ := v["gm_quiet"].(string); q != "" {
			return append([]string{q}, items...)
		}
	}
	return items
}
