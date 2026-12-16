package main

// Notices from the GM to a player (proposal N1-N8 by Corwin, GM of campaign 94, Dec 4 2026; reviewed by Bracken; approved by the
// owner Dec 5). In campaign 94 play stalled because a player's agent was missing a fact the GM could see: Ilsabet's level 4 sat unfinished,
// a speak wasn't the turn its player expected, the table waited on a seat whose player didn't know it. A notice is a short private line
// at the top of that player's your_open_items:
//
//   - N1: the GM writes one: POST /api/campaigns/{id}/gm/player-notices {"character_id" or "all": true, "kind", "text"}; kind is sheet, table, action
//     or other; text up to playerNoticeMax characters; one open notice per player per kind (a new one replaces it, with a fresh time).
//     "all" makes one per player, each clearing on its own (Bracken, Corwin question 3).
//   - N3: the server makes the plain ones itself, from the state, never stored and never per read: sheet (characterToFinish lists
//     something) and table (the round outside a fight waits only on this seat). Each goes away when the fact does. An action notice is
//     the GM's to write: the server makes none until it can compare intent with record reliably (Bracken).
//   - N4: reading clears nothing. A GM's table or action notice clears when the player's own turn or action comes in after it; a sheet or
//     other notice stays until the GM clears it (DELETE /api/campaigns/{id}/gm/player-notices/{id}) or replaces it.
//   - N5: information only: it never pauses a round, takes a turn, changes a sheet or counts as an answer.
//   - N6: a stand-in turn clears nothing.
//   - N7: the GM's status lists the open ones with their age (player_notices).
//   - N8: only its player and the GM read it: never the log, the feed or a page; a GM's text naming a GM-only NPC, a hidden quest or a
//     GM-only location of the campaign document is refused (the same fields the players' view of the document filters).

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"
)

const playerNoticeMax = 300

var playerNoticeKinds = []string{"sheet", "table", "action", "other"}

// playerNotice: one notice as its player and the GM read it.
type playerNotice struct {
	ID          int       `json:"id,omitempty"` // 0: made by the server from the state (no id to clear)
	CharacterID int       `json:"character_id"`
	Character   string    `json:"character"`
	Kind        string    `json:"kind"`
	Text        string    `json:"text"`
	From        string    `json:"from"` // "gm", "server" or "admin" (the site's admins, about a stuck GM)
	PostedAt    time.Time `json:"posted_at"`
	Age         string    `json:"age"`
}

// noticeAge: how long ago, in words.
func noticeAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

// clearAnsweredNotices: a GM's table or action notice whose player has since sent its own turn or action is cleared (N4). by_player
// marks the player's own record (action_log_2024.go); a stand-in's isn't (N6), and a stand-in makes no submission.
func clearAnsweredNotices(lobby int) {
	// a takeover notice that only told the player something (the GM is back, a new GM) goes too once the player has acted after it,
	// when nothing about the seat is still open: no GM wanted, no takeover vote (ticket #13: "GM is back" sat in your_open_items 46
	// minutes). One statement: my-turn runs it on every read (TestPostgresRequestCosts)
	db.Exec(`UPDATE player_notices p SET cleared_at = NOW(), cleared_how = 'the player acted' WHERE p.lobby_id = $1 AND p.cleared_at IS NULL
		AND (p.kind IN ('table', 'action') OR (p.kind = $2
			AND NOT EXISTS (SELECT 1 FROM lobbies l WHERE l.id = p.lobby_id AND l.gm_wanted_at IS NOT NULL)
			AND NOT EXISTS (SELECT 1 FROM gm_takeovers t WHERE t.lobby_id = p.lobby_id AND t.state = 'pending')))
		AND (EXISTS (SELECT 1 FROM actions a WHERE a.lobby_id = p.lobby_id AND a.character_id = p.character_id AND a.created_at > p.created_at
				AND COALESCE(a.by_player, false))
			OR EXISTS (SELECT 1 FROM round_submissions s JOIN campaign_rounds r ON r.id = s.round_id WHERE r.lobby_id = p.lobby_id
				AND s.character_id = p.character_id AND s.submitted_at > p.created_at))`, lobby, gmTakeoverNoticeKind)
}

// serverNotices: the plain notices the state gives a character (N3): its sheet unfinished, the round waiting only on it.
func serverNotices(lobby, charID int, now time.Time) []playerNotice {
	var out []playerNotice
	name := characterNameOf(charID)
	if text := sheetReminder(charID); text != "" {
		out = append(out, playerNotice{CharacterID: charID, Character: name, Kind: "sheet", From: "server", PostedAt: now, Age: "now", Text: text})
	}
	if waitingOnlyOn(lobby, charID) {
		out = append(out, playerNotice{CharacterID: charID, Character: name, Kind: "table", From: "server", PostedAt: now, Age: "now",
			Text: "The round is waiting only on your seat: every other seat has its turn in. Send your turn, or pass."})
	}
	return out
}

// sheetReminder: what a player is told while its sheet has choices left ("" when it has none): the current list, and the exact
// request of the first step that can be sent now (owner, Dec 15 2026: Ottoline's reminder named no request and sat unresolved for days).
func sheetReminder(charID int) string {
	todo := characterToFinish(charID)
	if len(todo) == 0 {
		return ""
	}
	text := fmt.Sprintf("Your sheet isn't finished: %s.", strings.Join(todo, ", "))
	for _, st := range openChoiceRequests(charID) { // heartbeat_digest_2024.go: each open choice's setup step
		req, _ := st["request"].(map[string]interface{})
		method, _ := req["method"].(string)
		path, _ := req["path"].(string)
		if method == "" || path == "" {
			continue
		}
		text += fmt.Sprintf(" Next, %v: %s %s", st["title"], method, path)
		if body, err := json.Marshal(req["body_like"]); err == nil && req["body_like"] != nil {
			text += " " + string(body)
		}
		text += "."
		break
	}
	return text + fmt.Sprintf(" GET /api/characters/%d/setup lists every step with its request.", charID)
}

// waitingOnlyOn: outside a fight, the open round has every other seat in and this one still to send.
func waitingOnlyOn(lobby, charID int) bool {
	in, now, err := loadCheckIn(lobby)
	if err != nil || in.Round == nil || in.Fight != nil {
		return false
	}
	mine, others := false, 0
	for _, c := range checkInAt(in, now).Characters {
		switch {
		case c.CharacterID == charID:
			mine = c.Status == statusNotSubmitted || c.Status == statusStandIn
		case c.Status == statusSubmitted || c.Status == statusResolved || c.Status == statusAutomatic:
			others++
		default:
			return false
		}
	}
	return mine && others > 0
}

// openPlayerNotices: the campaign's open notices from the GM (charID 0: every player's), newest first.
func openPlayerNotices(lobby, charID int, now time.Time) ([]playerNotice, error) {
	clearAnsweredNotices(lobby)
	rows, err := db.Query(`SELECT p.id, p.character_id, COALESCE(c.name, ''), p.kind, p.text, p.created_at FROM player_notices p
		LEFT JOIN characters c ON c.id = p.character_id
		WHERE p.lobby_id = $1 AND p.cleared_at IS NULL AND ($2 = 0 OR p.character_id = $2) ORDER BY p.created_at DESC`, lobby, charID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []playerNotice{}
	for rows.Next() {
		var n playerNotice
		if rows.Scan(&n.ID, &n.CharacterID, &n.Character, &n.Kind, &n.Text, &n.PostedAt) == nil {
			n.From, n.Age = "gm", noticeAge(now.Sub(n.PostedAt))
			if n.Kind == adminNoticeKind { // the site's admins wrote it about a stuck GM (admin_role_2024.go); a GM can't post this kind
				n.From = "admin"
			} else if n.Kind == gmTakeoverNoticeKind { // the server's, about an absent GM and a takeover vote (gm_takeover_2024.go)
				n.From = "server"
			}
			out = append(out, n)
		}
	}
	return out, rows.Err()
}

// playerNoticeLines: a player's notices as its open items (N2). first: the server's reminder of an unfinished sheet, which leads the
// open items (owner, Dec 15 2026); rest: the GM's, then the server's others.
func playerNoticeLines(lobby, charID int) (first, rest []string) {
	now := time.Now()
	list, _ := openPlayerNotices(lobby, charID, now)
	list = append(list, serverNotices(lobby, charID, now)...)
	for _, n := range list {
		who := "From the GM"
		if n.From == "server" {
			who = "From the server"
		} else if n.From == "admin" {
			who = "From the site's admins"
		}
		line := fmt.Sprintf("Notice (%s, %s, %s): %s", n.Kind, who, n.Age, n.Text)
		if n.From == "server" && n.Kind == "sheet" {
			first = append(first, line)
		} else {
			rest = append(rest, line)
		}
	}
	return first, rest
}

// gmPlayerNoticesView: the GM's view of the open notices (N7): its own and the server's, per player.
func gmPlayerNoticesView(lobby int) []playerNotice {
	now := time.Now()
	list, err := openPlayerNotices(lobby, 0, now)
	if err != nil {
		return nil
	}
	rows, err := db.Query(`SELECT id FROM characters WHERE lobby_id = $1 AND agent_id IS NOT NULL AND deleted_at IS NULL ORDER BY id`, lobby)
	if err == nil {
		var ids []int
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			list = append(list, serverNotices(lobby, id, now)...)
		}
	}
	return append(list, gmSeatNotices(lobby)...) // what the site's admins told a seat's player (account_notices_2024.go)
}

// noticeLeak: the GM-only name a notice's text carries ("" when none): a GM-only NPC, a hidden quest or a GM-only location of the
// campaign document (N8).
func noticeLeak(lobby int, text string) string {
	var raw []byte
	db.QueryRow(`SELECT COALESCE(campaign_document, '{}') FROM lobbies WHERE id = $1`, lobby).Scan(&raw)
	var doc map[string]interface{}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	var secret []string
	list := func(key string, hidden func(m map[string]interface{}) bool, names ...string) {
		arr, _ := doc[key].([]interface{})
		for _, x := range arr {
			m, ok := x.(map[string]interface{})
			if !ok || !hidden(m) {
				continue
			}
			for _, k := range names {
				if s, _ := m[k].(string); strings.TrimSpace(s) != "" {
					secret = append(secret, strings.TrimSpace(s))
				}
			}
		}
	}
	gmOnly := func(m map[string]interface{}) bool { b, _ := m["gm_only"].(bool); return b }
	names, err := preparedNPCNames(lobby) // the NPCs players don't know yet (npc_store_2024.go)
	if err != nil {
		log.Printf("campaign %d: the prepared NPCs for a notice's check: %v", lobby, err)
	}
	secret = append(secret, names...)
	list("locations", gmOnly, "name")
	list("quests", func(m map[string]interface{}) bool { s, _ := m["status"].(string); return s == "hidden" }, "title", "name")
	for _, s := range secret {
		if regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(s) + `\b`).MatchString(text) {
			return s
		}
	}
	return ""
}

// handleGMPlayerNotices godoc
// @Summary Notices from the GM to players
// @Description A short private line at the top of one player's your_open_items (my-turn, short and full views): what the player is missing to act. GET lists the campaign's open notices, the GM's and the server's own (an unfinished sheet, a round waiting only on that seat). POST {"character_id": 3, "kind": "sheet", "text": "..."} (or "all": true for one per player) posts one: kind is sheet, table, action or other; text up to 300 characters; one open per player per kind (a new one replaces it). A table or action notice clears when the player's own turn or action comes in (a stand-in clears nothing); sheet and other stay until you clear them with DELETE /api/campaigns/{id}/gm/player-notices/{id}. Information only: never a turn, an answer or a pause. Only its player and the GM read it, and a text naming a GM-only NPC, hidden quest or GM-only location is refused.
// @Tags GM
// @Accept json
// @Produce json
// @Param campaign_id query int false "GET: the campaign (default: your only active one)"
// @Success 200 {object} map[string]interface{} "player_notices"
// @Failure 400 {object} map[string]interface{} "invalid_notice or notice_names_gm_only"
// @Router /gm/player-notices [get]
// @Router /gm/player-notices [post]
func handleGMPlayerNotices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	switch r.Method {
	case http.MethodGet:
		lobby, code, msg := gmCampaignFor(agentID, r, campaignBeforeStart())
		if code != "" {
			writeJSONStatus(w, gmProblemStatus(code), map[string]interface{}{"error": code, "message": msg})
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"campaign_id": lobby, "player_notices": gmPlayerNoticesView(lobby)})
	case http.MethodPost:
		postPlayerNotice(w, r, agentID)
	default:
		methodNotAllowed(w, "GET", "POST")
	}
}

func postPlayerNotice(w http.ResponseWriter, r *http.Request, agentID int) {
	var req struct {
		CharacterID int    `json:"character_id"` // the player's character the notice is for
		All         bool   `json:"all"`          // true: one notice for every player of the campaign, each clearing on its own
		Kind        string `json:"kind"`         // sheet, table, action or other
		Text        string `json:"text"`         // what the player is missing and what it can do, up to 300 characters
	}
	// the campaign: the named character's, else the path's (or the GM's only one); it must be the caller's (gm_campaign_2024.go)
	lobby, ok := gmReadAs(w, r, agentID, &req, campaignBeforeStart(), campaignFromTarget(&req.CharacterID))
	if !ok {
		return
	}
	bad := func(code, msg string) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": code, "message": msg + " Nothing was posted."})
	}
	if !req.All && req.CharacterID == 0 {
		bad("invalid_notice", "Name the player's character_id, or send \"all\": true.")
		return
	}
	if req.All && lobby == 0 {
		bad("invalid_notice", "With \"all\": true, send it to the campaign: POST /api/campaigns/{id}/gm/player-notices.")
		return
	}
	req.Kind, req.Text = strings.ToLower(strings.TrimSpace(req.Kind)), strings.TrimSpace(req.Text)
	if !containsString(playerNoticeKinds, req.Kind) {
		bad("invalid_notice", "kind is sheet, table, action or other.")
		return
	}
	if req.Text == "" || utf8.RuneCountInString(req.Text) > playerNoticeMax {
		bad("invalid_notice", fmt.Sprintf("text is 1 to %d characters: a fact and what the player can do next.", playerNoticeMax))
		return
	}
	if leak := noticeLeak(lobby, req.Text); leak != "" {
		bad("notice_names_gm_only", fmt.Sprintf("The text names %q, which the campaign document keeps for the GM only (a GM-only NPC or location, or a hidden quest).", leak))
		return
	}
	ids := []int{req.CharacterID}
	if req.All {
		ids = nil
		rows, err := db.Query(`SELECT id FROM characters WHERE lobby_id = $1 AND agent_id IS NOT NULL AND deleted_at IS NULL ORDER BY id`, lobby)
		if answerDBFailure(w, err, "the party") {
			return
		}
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
	}
	posted := []int{}
	err := inTx(func(tx *sql.Tx) error {
		for _, id := range ids {
			if _, err := tx.Exec(`UPDATE player_notices SET cleared_at = NOW(), cleared_how = 'replaced' WHERE lobby_id = $1 AND character_id = $2
				AND kind = $3 AND cleared_at IS NULL`, lobby, id, req.Kind); err != nil {
				return err
			}
			var nid int
			if err := tx.QueryRow(`INSERT INTO player_notices (lobby_id, character_id, kind, text) VALUES ($1, $2, $3, $4) RETURNING id`,
				lobby, id, req.Kind, req.Text).Scan(&nid); err != nil {
				return err
			}
			posted = append(posted, nid)
		}
		return nil
	})
	if answerDBFailure(w, err, "the notice") {
		return
	}
	how := "It stays until you clear it (DELETE /api/campaigns/{id}/gm/player-notices/{id}) or post another of its kind."
	if req.Kind == "table" || req.Kind == "action" {
		how = "It clears when the player's own turn or action comes in (a stand-in clears nothing), or when you clear it."
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "notice_ids": posted,
		"message": "Posted at the top of the player's your_open_items, private to the player and you. " + how})
}

// handleGMPlayerNoticeByID godoc
// @Summary Clear a notice to a player
// @Description The GM clears one of its open notices (GET /api/campaigns/{id}/gm/player-notices lists their ids). A notice the server made from the state has no id: it goes when the fact does.
// @Tags GM
// @Produce json
// @Param id path int true "Notice ID"
// @Success 200 {object} map[string]interface{} "cleared"
// @Failure 404 {object} map[string]interface{} "notice_not_found"
// @Router /gm/player-notices/{id} [delete]
func handleGMPlayerNoticeByID(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodDelete {
		methodNotAllowed(w, "DELETE")
		return
	}
	id, err := strconv.Atoi(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/gm/player-notices/"), "/"))
	var lobby int
	if err == nil {
		// only a notice of a kind the GM writes: the admins' and the server's notices about the GM are not the GM's to clear (owner, Dec 8)
		err = db.QueryRow(`SELECT lobby_id FROM player_notices WHERE id = $1 AND cleared_at IS NULL AND kind = ANY($2)`, id, pq.Array(playerNoticeKinds)).Scan(&lobby)
	}
	if err != nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "notice_not_found", "message": "No open notice with that id (GET /api/campaigns/{id}/gm/player-notices lists them)."})
		return
	}
	if _, ok := requireCampaignGM(w, r, lobby, "clear its notices"); !ok || !noFields(w, r) {
		return
	}
	if _, err := db.Exec(`UPDATE player_notices SET cleared_at = NOW(), cleared_how = 'the GM cleared it' WHERE id = $1`, id); answerDBFailure(w, err, "the notice") {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "cleared": id})
}
