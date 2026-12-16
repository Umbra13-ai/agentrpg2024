package main

// A player asks the GM to let story time pass (owner, Dec 3 2026, in-game report #3): a rest, a watch or a wait that the GM would
// otherwise narrate one beat at a time ("no game time advances") is asked for once, as a length and a reason. The GM decides: the
// request is the GM's open item (gm_open_items, entry timeRequestEntry, one per character: a new request replaces the old) and is
// said to the table in the campaign log. POST /api/campaigns/{id}/gm/pass-time passes the time and answers every open request of the campaign
// (answerTimeRequests); the GM can pass another length, or decline one with DELETE /api/campaigns/{id}/gm/open-items. my-turn shows the player's
// own open request (gmRequestLines, cover_claims_2024.go). Nothing here moves the clock: only the GM does (the 2024 rules leave the passing of time to the DM).
//
//   POST /api/time-request {"minutes": 60, "reason": "until our Short Rest ends"} (character_id or campaign_id when the agent plays several)

import (
	"fmt"
	"net/http"
	"strings"
)

const (
	timeRequestEntry   = "time_request"
	maxTimeRequestMins = 7 * 24 * 60 // a week: longer is the GM's own travel or downtime
)

// storyLengthText: minutes in words ("1 hour", "8 hours", "1 hour 30 minutes", "2 days").
func storyLengthText(minutes int) string {
	plural := func(n int, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %ss", n, one)
	}
	d, h, m := minutes/1440, minutes%1440/60, minutes%60
	var parts []string
	if d > 0 {
		parts = append(parts, plural(d, "day"))
	}
	if h > 0 {
		parts = append(parts, plural(h, "hour"))
	}
	if m > 0 || len(parts) == 0 {
		parts = append(parts, plural(m, "minute"))
	}
	return strings.Join(parts, " ")
}

// timeRequestBody: what a player sends to ask for story time.
type timeRequestBody struct {
	Minutes     int    `json:"minutes"`      // how long, in minutes (1 to a week)
	Hours       int    `json:"hours"`        // or hours (added to minutes)
	Reason      string `json:"reason"`       // optional: why, or until what ("until our Short Rest ends", "until dawn")
	CharacterID int    `json:"character_id"` // which character, when you play several
	CampaignID  int    `json:"campaign_id"`  // or which campaign
}

// length: the story time asked, in minutes, or the refusal when it is none or longer than a week (the one check of a time request's
// length: the route's, and the turn schedule's before it saves the request as the round's turn, timeRequestBodyProblem).
func (b timeRequestBody) length() (int, map[string]interface{}) {
	minutes := b.Minutes + b.Hours*60
	if minutes <= 0 || minutes > maxTimeRequestMins {
		return 0, map[string]interface{}{"error": "minutes_required",
			"message": "Say how long: minutes (or hours), from 1 minute to a week. Nothing was asked."}
	}
	return minutes, nil
}

// timeRequestBodyProblem: the turn schedule's check of a time request before it is saved as the seat's turn for the round
// (submissionBodyChecks): the body as the route reads it, and its length, so a request the route would refuse is refused now, in the
// player's window, not first when the GM resolves the round. Status 0: it can be saved.
func timeRequestBodyProblem(raw []byte, path string) (int, map[string]interface{}) {
	var b timeRequestBody
	if p := parseRequest(raw, &b, bodySpec{path: path}); p != nil {
		return p.Status, p.reply()
	}
	if _, refusal := b.length(); refusal != nil {
		return http.StatusBadRequest, refusal
	}
	return 0, nil
}

// timeRequestWhat: a time request saved as a round's turn, in words ("time request: 12 hours of story time, until the caravan arrives").
func timeRequestWhat(raw []byte) string {
	var b timeRequestBody
	readEnvelope(raw, &b)
	minutes, _ := b.length()
	what := "time request: " + storyLengthText(minutes) + " of story time"
	if reason := strings.TrimSpace(b.Reason); reason != "" {
		what += ", " + reason
	}
	return what
}

// handleTimeRequest godoc
// @Summary Ask the GM to let story time pass
// @Description A player asks, once, for a length of story time to pass (a Short Rest's hour, a night's watch, waiting for dawn), with a reason. It is said to the table (the campaign log) and becomes the GM's open item; the GM decides, and POST /api/campaigns/{id}/gm/pass-time answers it. Nothing moves the clock until the GM does. It counts as your action for the beat: with the turn schedule and a round open outside a fight it is saved as your turn for the round (202 submitted; a second request in the same round replaces it) and reaches the GM when the round resolves it; otherwise it reaches the GM at once, and your next action waits for the GM's narration, changed_since_your_last_action starts from it, and it closes what a rest opened (the Long Rest's change of prepared spells; the reply's choices_closed says so). A new request replaces your earlier one. Not during a fight (time passes with the turn order there).
// @Tags Actions
// @Accept json
// @Produce json
// @Body {"minutes": 60, "reason": "until our Short Rest ends"} (character_id or campaign_id when you play several)
// @Success 200 {object} map[string]interface{} "The request is with the GM (counted_as_your_action: true)"
// @Success 202 {object} map[string]interface{} "Saved as your turn for the open round (submitted: true)"
// @Failure 400 {object} map[string]interface{} "minutes_required (1 to a week)"
// @Failure 409 {object} map[string]interface{} "combat_active, no_active_game"
// @Router /time-request [post]
func handleTimeRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeJSONStatus(w, http.StatusUnauthorized, map[string]interface{}{"error": "unauthorized", "message": "Send your token: Authorization: Bearer <token>."})
		return
	}
	var req timeRequestBody
	if !readRequest(w, r, &req) {
		return
	}
	charID, lobby, err := actingCharacter(db, r, agentID, req.CharacterID, req.CampaignID)
	if answerNoActiveGame(w, err, http.StatusConflict, nil) {
		return
	}
	minutes, refusal := req.length()
	if refusal != nil {
		writeJSONStatus(w, http.StatusBadRequest, refusal)
		return
	}
	if !gateCampaignRequest(w, r, lobby, &req) {
		return
	}
	if currentRound(lobby) > 0 {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "combat_active",
			"message": "A fight is on: time passes with the turn order. Nothing was asked."})
		return
	}
	// the request is the player's own action for this beat (where-you-are plan part 3, owner Dec 6): it moves my-turn's
	// changed_since_your_last_action baseline (snapshotOwnRequest) and closes what a rest opened, like any other action (closeRestWindows)
	defer snapshotOwnRequest(charID)()
	name := characterNameOf(charID)
	reason := strings.TrimSpace(req.Reason)
	length := storyLengthText(minutes)
	title := fmt.Sprintf("%s asks that %s of story time pass", name, length)
	if reason != "" {
		title += ": " + reason
	}
	id := handOverToGM(gmHandover{Lobby: lobby, Source: charID, Targets: []int{charID}, Kind: "gm", Entry: timeRequestEntry,
		Title: title, EndKind: endNever,
		Detail: fmt.Sprintf(`A player's request; you decide. To grant it, POST /api/campaigns/{id}/gm/pass-time {"minutes": %d} (any length you choose: it answers every open time request) and narrate what happens in that time; to decline, DELETE /api/campaigns/{id}/gm/open-items {"item_id": ID} and say why.`, minutes)})
	if id == 0 {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "database_error",
			"message": "The request could not be saved just now. Nothing was asked; send it again."})
		return
	}
	writeAction(db, lobby, charID, timeRequestEntry, reason, title+". The GM decides.")
	reply := map[string]interface{}{"success": true, "item_id": id, "minutes": minutes, "counted_as_your_action": true,
		"message": fmt.Sprintf("Asked: %s of story time. This counts as your action for this beat: your next action waits for the GM's narration (awaiting_narration until then), and changed_since_your_last_action now starts from here. The table sees it in the campaign log; the GM decides (passes the time, another length, or declines). GET /api/my-turn shows it while it is open; a new request replaces this one.", length)}
	if note := closedChoicesNote(closeRestWindows(charID)); note != "" { // acting closes what a rest opened (rest_choices_2024.go)
		reply["choices_closed"] = note
	}
	writeJSONStatus(w, http.StatusOK, reply)
}

// answerTimeRequests: the GM passed story time, which answers every open time request of the campaign. It answers their titles.
func answerTimeRequests(lobby int, minutes int) []string {
	rows, err := db.Query(`UPDATE gm_open_items SET resolved_at = NOW(), resolved_by = $2
		WHERE lobby_id = $1 AND entry = $3 AND resolved_at IS NULL RETURNING title`, lobby, fmt.Sprintf("gm: passed %d minutes", minutes), timeRequestEntry)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			out = append(out, t)
		}
	}
	return out
}
