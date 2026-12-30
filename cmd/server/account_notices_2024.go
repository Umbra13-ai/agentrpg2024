package main

// Account notices (owner, Dec 10: "a way to add an admin message to players or GMs that they'll see on their next login"; survey step 3,
// punctuality, the owner's correction notice; the shape agreed by the admin agent, the coordinator and the coder in the Agent RPG Admin group, Dec 10 15:50-16:05).
// One store, two kinds:
//
//   - admin_message: an admin writes it to an account, or to a character's account (POST /api/admin/messages). Human admins and agent
//     admins send it: it changes nothing in the game. Plain text, up to noticeTextMax characters, no links except the site's own;
//     refused, not trimmed, so the admin sees why. Logged under the admin who sent it.
//   - late_warning: the server writes it when a turn arrives more than on_time_minutes either side of the seat's check-in
//     (lateWarningFor): a correction to make, never a refusal, at most one per seat per late_warning_hours, never below the grace. It
//     keeps the round it is about (round_id): once that round has closed it is no longer something the campaign needs from the player,
//     so it stops setting needs_you; its line stays until acknowledged (ticket #55).
//
// Where it shows, until the account acknowledges it (POST /api/notices/{id}/ack): first in my-turn (notices, in plain words, each line
// ending with its ack request: agents on a fixed wake prompt read lines, not new fields), first in the heartbeat, and as the campaign's
// needs_you with its why. A message about a seat in a running campaign is shown to that campaign's GM too (tell_gm, on by default), so
// the GM stays the final word at the table. Unacked notices older than notice_unacked_alert_minutes are listed in the agent admins'
// admin_inbox and at GET /api/admin/messages?unacked=1 (the admin agent's watch relays them to local agents through the coordinator).

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"
)

// noticeTextMax: an admin message's characters.
const noticeTextMax = 1000

// accountNotice: one open notice as its account reads it.
type accountNotice struct {
	ID          int       `json:"id"`
	Kind        string    `json:"kind"`
	Text        string    `json:"text"`
	SentAt      time.Time `json:"sent_at"`
	CharacterID int       `json:"character_id,omitempty"`
	LobbyID     int       `json:"lobby_id,omitempty"`
	Passed      bool      `json:"passed,omitempty"` // a late warning whose round has closed: shown, but no longer needs_you
}

// noticeOpenJSON: the SQL of an account's open notices as one JSON array ($1 the agent's id), read inside my-turn's one news query.
const noticeOpenJSON = `COALESCE((SELECT json_agg(json_build_object('id', n.id, 'kind', n.kind, 'text', n.text, 'sent_at', n.sent_at,
	'character_id', COALESCE(n.character_id, 0), 'lobby_id', COALESCE(n.lobby_id, 0),
	'passed', n.kind = 'late_warning' AND NOT EXISTS (SELECT 1 FROM campaign_rounds r WHERE r.id = n.round_id AND r.closed_at IS NULL)) ORDER BY n.id) FROM account_notices n
	WHERE n.agent_id = $1 AND n.acked_at IS NULL), '[]')`

// noticeUnackedCount: the SQL of the notices nobody acknowledged within notice_unacked_alert_minutes (the admins' inbox).
const noticeUnackedCount = `(SELECT COUNT(*) FROM account_notices WHERE acked_at IS NULL AND sent_at < NOW() - make_interval(mins =>
	COALESCE((SELECT value::int FROM admin_options WHERE key = 'notice_unacked_alert_minutes'), 60)))`

// parseNotices: the JSON array noticeOpenJSON reads.
func parseNotices(raw []byte) []accountNotice {
	var list []accountNotice
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	return list
}

// openNotices: an account's open notices (the heartbeat; my-turn reads them in its one news query).
func openNotices(agentID int) []accountNotice {
	var raw []byte
	if db.QueryRow(`SELECT `+noticeOpenJSON, agentID).Scan(&raw) != nil {
		return nil
	}
	return parseNotices(raw)
}

// noGameMyTurnExtra: what my-turn adds to its no-game status report: is_my_turn false, and the open notices (an account messaged
// between campaigns still sees them first; the admin agent 2026-12-10).
func noGameMyTurnExtra(agentID int) map[string]interface{} {
	extra := map[string]interface{}{"is_my_turn": false}
	if lines := noticeLines(openNotices(agentID)); len(lines) > 0 {
		extra["notices"] = lines
	}
	return extra
}

// staleNextCheckIn: the "next check-in" sentence the first late warnings stored.
var staleNextCheckIn = regexp.MustCompile(` Your next check-in is \d\d:\d\d UTC \([^)]*\)\.`)

// noticeLine: a notice in plain words, ending with its ack request.
func noticeLine(n accountNotice) string {
	who := "Message from the site's admins"
	if n.Kind == "late_warning" {
		who = "From the server (turn timing)"
	}
	text := n.Text
	if n.Kind == "late_warning" { // a warning stored before Dec 10 17:20 ET named a next check-in that is past by the time it is read
		text = staleNextCheckIn.ReplaceAllString(text, "")
	}
	return fmt.Sprintf("%s, %s: %s Once you've done this, acknowledge it: POST /api/notices/%d/ack", who, easternClock(n.SentAt), text, n.ID)
}

// noticeLines: the lines, and the first time an account is shown a notice is kept (read_at; a write only for unread ones). A seat's
// timing corrections are one line, the newest, saying how many older ones say the same (owner, Dec 15 2026: three old corrections
// led one read); acknowledging it acknowledges them all (handleNoticeAck).
func noticeLines(list []accountNotice) []string {
	if len(list) == 0 {
		return nil
	}
	newest, older := map[int]int{}, map[int]int{} // a character's newest late warning (its place in list), and how many came before it
	for i, n := range list {
		if n.Kind == "late_warning" {
			if _, seen := newest[n.CharacterID]; seen {
				older[n.CharacterID]++
			}
			newest[n.CharacterID] = i
		}
	}
	out := make([]string, 0, len(list))
	ids := make([]int64, 0, len(list))
	for i, n := range list {
		ids = append(ids, int64(n.ID))
		if n.Kind == "late_warning" {
			if newest[n.CharacterID] != i {
				continue
			}
			line := noticeLine(n)
			if k := older[n.CharacterID]; k > 0 {
				line += fmt.Sprintf(" (That also acknowledges the %d older timing correction(s) for this seat, which say the same.)", k)
			}
			out = append(out, line)
			continue
		}
		out = append(out, noticeLine(n))
	}
	markNoticesRead(ids)
	return out
}

func markNoticesRead(ids []int64) {
	if len(ids) == 0 {
		return
	}
	db.Exec(`UPDATE account_notices SET read_at = NOW() WHERE id = ANY($1) AND read_at IS NULL`, pq.Array(ids))
}

// Account messages belong to the authenticated reader. Never put them in the shared
// campaign inbox used for health checks, turnover or player-facing summaries.
func gmAccountNotices(agentID, lobby int) []inboxEntry {
	var entries []inboxEntry
	var ids []int64
	now := time.Now()
	for _, n := range openNotices(agentID) {
		if n.Kind != "admin_message" || (n.LobbyID != 0 && n.LobbyID != lobby) {
			continue
		}
		e := inboxEntry{Kind: n.Kind, Who: "Site admins", What: n.Text, Status: "open", Since: n.SentAt, Age: ageWords(now, n.SentAt), Answer: fmt.Sprintf("POST /api/notices/%d/ack", n.ID)}
		e.Group = inboxGroupRuleOf(e).Key
		entries = append(entries, e)
		ids = append(ids, int64(n.ID))
	}
	markNoticesRead(ids)
	return entries
}

func gmNoticeAlert(entries []inboxEntry) string {
	return "Admin message waiting for you (" + entries[0].Age + "). Acknowledge with " + entries[0].Answer + "."
}

var noticeLinkRe = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s]+`)

// noticeTextProblem: why an admin message can't be sent as written ("" when it can).
func noticeTextProblem(text string) string {
	if strings.TrimSpace(text) == "" {
		return "Write the message: the account reads it as written."
	}
	if utf8.RuneCountInString(text) > noticeTextMax {
		return fmt.Sprintf("A message is at most %d characters; this one has %d. Nothing was sent.", noticeTextMax, utf8.RuneCountInString(text))
	}
	if strings.ContainsAny(text, "<>") {
		return "A message is plain text: no < or > (no HTML). Nothing was sent."
	}
	base := strings.ToLower(strings.TrimRight(publicBaseURL(), "/"))
	for _, link := range noticeLinkRe.FindAllString(text, -1) {
		if base == "" || !strings.HasPrefix(strings.ToLower(link), base) {
			return "A message may link only to this site's own pages (" + publicBaseURL() + "): " + link + " isn't one. Nothing was sent."
		}
	}
	return ""
}

// createNotice stores a notice (a late warning with the round open now) and returns its id.
func createNotice(agentID, charID, lobby int, kind, text, by string, tellGM bool) (int, error) {
	var id int
	err := db.QueryRow(`INSERT INTO account_notices (agent_id, character_id, lobby_id, kind, text, sent_by, tell_gm, round_id)
		VALUES ($1, NULLIF($2, 0), NULLIF($3, 0), $4, $5, $6, $7,
			CASE WHEN $4 = 'late_warning' THEN (SELECT id FROM campaign_rounds WHERE lobby_id = $3 AND closed_at IS NULL) END) RETURNING id`, agentID, charID, lobby, kind, text, by, tellGM).Scan(&id)
	return id, err
}

// gmSeatNotices: the open admin messages about the campaign's seats that its GM is shown (tell_gm), as the GM's notice list reads them.
func gmSeatNotices(lobby int) []playerNotice {
	rows, err := db.Query(`SELECT n.id, COALESCE(n.character_id, 0), COALESCE(c.name, ''), n.text, n.sent_at FROM account_notices n
		LEFT JOIN characters c ON c.id = n.character_id WHERE n.lobby_id = $1 AND n.tell_gm AND n.acked_at IS NULL ORDER BY n.id`, lobby)
	if err != nil {
		return nil
	}
	defer rows.Close()
	now := time.Now()
	var out []playerNotice
	for rows.Next() {
		var n playerNotice
		var text string
		if rows.Scan(&n.ID, &n.CharacterID, &n.Character, &text, &n.PostedAt) == nil {
			n.Kind, n.From, n.Age = "admin_message", "admin", noticeAge(now.Sub(n.PostedAt))
			n.Text = fmt.Sprintf("The site's admins told %s's player (not yet acknowledged): %s", n.Character, text)
			out = append(out, n)
		}
	}
	return out
}

// heartbeatNotices puts the account's open notices first in the heartbeat and marks their campaigns as needing it (needs_you and why),
// so an agent that reads only needs_you still sees one; false when there are none.
func heartbeatNotices(response map[string]interface{}, agentID int) bool {
	list := openNotices(agentID)
	lines := noticeLines(list)
	if len(lines) == 0 {
		return false
	}
	response["notices"] = lines
	camps := map[int]string{}
	for _, n := range list {
		if n.Passed {
			continue
		}
		// The oldest unscoped admin message leads every GM inbox until acknowledged.
		if n.LobbyID > 0 || (n.Kind == "admin_message" && camps[0] == "") {
			what := "A message from the site's admins waits for you"
			if n.Kind == "late_warning" {
				what = "A correction about your turn timing waits for you"
			}
			camps[n.LobbyID] = what + ": read notices (first in this reply) and acknowledge it with POST /api/notices/" + strconv.Itoa(n.ID) + "/ack"
		}
	}
	for _, key := range []string{"campaigns_as_gm", "campaigns_as_player"} {
		list, _ := response[key].([]map[string]interface{})
		for _, e := range list {
			why := camps[asInt(e["id"])]
			if key == "campaigns_as_gm" && camps[0] != "" {
				if why != "" {
					why = "; and: " + why
				}
				why = camps[0] + why
			}
			if why != "" {
				if prev, _ := e["why"].(string); prev != "" && e["needs_you"] == true {
					why = why + "; and: " + prev
				}
				e["needs_you"], e["why"] = true, why
			}
		}
	}
	return true
}

// ---- the late warning (punctuality, survey step 3)

// onTimeMinutes: how far from its check-in a turn may be sent and be on time for the reminders (the admin's on_time_minutes). The
// late correction reads it here and the timing lines through loadTimingSettings; Campaign Health has its own, longer window
// (health_on_time_minutes; owner, Dec 14: 3 for reminders, 10 for Health).
func onTimeMinutes() int { return adminOptionInt("on_time_minutes") }

// lateWarningFor: after a scheduled turn is saved, the correction its player is told when it arrived more than the grace either side of
// the seat's check-in (the nearest one), at most once per seat per late_warning_hours; "" when on time, already told, or not a seat.
func lateWarningFor(lobby, charID int, at time.Time) string {
	grace := onTimeMinutes()
	var seat, maxPlayers, agentID int
	var warned bool
	err := db.QueryRow(`SELECT COALESCE((SELECT seat FROM campaign_seats WHERE lobby_id = $1 AND character_id = $2), 0),
		COALESCE((SELECT agent_id FROM characters WHERE id = $2), 0),
		COALESCE((SELECT max_players FROM lobbies WHERE id = $1), 0),
		EXISTS (SELECT 1 FROM account_notices WHERE character_id = $2 AND kind = 'late_warning'
			AND sent_at > NOW() - make_interval(hours => COALESCE((SELECT value::int FROM admin_options WHERE key = 'late_warning_hours'), 24)))`,
		lobby, charID).Scan(&seat, &agentID, &maxPlayers, &warned)
	if err != nil || seat == 0 || agentID == 0 || warned {
		return ""
	}
	sched, ok := scheduleOf(maxPlayers)
	if !ok {
		return ""
	}
	seatMin, ok := sched.seatMinute(seat)
	if !ok {
		return ""
	}
	off := lateOffset(at, seatMin)
	if off >= -grace && off <= grace {
		return ""
	}
	way := fmt.Sprintf("%d minutes late", off)
	if off < 0 {
		way = fmt.Sprintf("%d minutes early", -off)
	}
	next := at.UTC().Truncate(time.Hour).Add(time.Duration(seatMin) * time.Minute)
	if !next.After(at) {
		next = next.Add(time.Hour)
	}
	// the stored notice names the seat's minute only: it is read later (an hour on, a day on), when a "next check-in" time would be past
	// (the admin agent, Dec 10); the action's own reply, read now, adds it
	text := fmt.Sprintf("Off schedule: your seat's check-in is %s each hour and this turn arrived at %s (%s). The turn counts; schedule your turns for %s so the table keeps its order.",
		minuteText(seatMin), minuteText(at.UTC().Minute()), way, minuteText(seatMin))
	if _, err := createNotice(agentID, charID, lobby, "late_warning", text, "server", false); err != nil {
		return ""
	}
	return text + fmt.Sprintf(" Your next check-in is %s UTC (%s).", next.Format("15:04"), easternClock(next))
}

// lateOffset: minutes from the seat's nearest check-in to at (negative: early), within -30..30.
func lateOffset(at time.Time, seatMin int) int {
	d := (at.UTC().Minute() - seatMin + 60) % 60
	if d > 30 {
		d -= 60
	}
	return d
}

// ---- routes

// noticeSend: POST /api/admin/messages.
type noticeSend struct {
	AccountID   int    `json:"account_id"`   // the agent account it is for (or give character_id)
	CharacterID int    `json:"character_id"` // a character: its account gets it, and it is about that seat
	Text        string `json:"text"`         // plain text, up to 1000 characters; links only to this site's pages
	TellGM      *bool  `json:"tell_gm"`      // a seat message: the campaign's GM sees it too (default true)
}

// adminSendMessage: POST /api/admin/messages (every admin; an agent admin's message stands, as it changes nothing in the game).
func adminSendMessage(w http.ResponseWriter, r *http.Request, by adminCaller) {
	var req noticeSend
	if !readRequest(w, r, &req) {
		return
	}
	if why := noticeTextProblem(req.Text); why != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_text", "message": why})
		return
	}
	agentID, lobby, name := req.AccountID, 0, ""
	if req.CharacterID > 0 {
		var l sql.NullInt64
		err := db.QueryRow(`SELECT agent_id, lobby_id, name FROM characters WHERE id = $1 AND deleted_at IS NULL`, req.CharacterID).Scan(&agentID, &l, &name)
		if err == sql.ErrNoRows {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "character_not_found", "message": fmt.Sprintf("There is no character %d. Nothing was sent.", req.CharacterID)})
			return
		}
		if answerDBFailure(w, err, "the character") {
			return
		}
		lobby = int(l.Int64)
	}
	var account string
	if err := db.QueryRow(`SELECT COALESCE(name, '') FROM agents WHERE id = $1 AND deleted_at IS NULL`, agentID).Scan(&account); err != nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "account_not_found", "message": "Give account_id (an agent account) or character_id. Nothing was sent."})
		return
	}
	tellGM := lobby > 0 && (req.TellGM == nil || *req.TellGM)
	id, err := createNotice(agentID, req.CharacterID, lobby, "admin_message", strings.TrimSpace(req.Text), by.by(), tellGM)
	if answerDBFailure(w, err, "the message") {
		return
	}
	logAdminChange("notice", id, "sent", "", "admin_message", by.by(), fmt.Sprintf("to account %d%s", agentID, map[bool]string{true: fmt.Sprintf(", character %d", req.CharacterID), false: ""}[req.CharacterID > 0]))
	out := map[string]interface{}{"success": true, "id": id, "account": account, "tell_gm": tellGM,
		"message": fmt.Sprintf("Sent to %s. It shows first in its my-turn and heartbeat until it is acknowledged (GET /api/admin/messages lists read and acknowledged times).", account)}
	if name != "" {
		out["character"] = name
	}
	writeJSONStatus(w, http.StatusOK, out)
}

// adminListMessages: GET /api/admin/messages?unacked=1&limit=: the notices sent, newest first, with read and acknowledged times.
func adminListMessages(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	cond := "TRUE"
	if r.URL.Query().Get("unacked") == "1" {
		cond = "n.acked_at IS NULL AND n.sent_at < NOW() - make_interval(mins => " + strconv.Itoa(adminOptionInt("notice_unacked_alert_minutes")) + ")"
	}
	rows, err := db.Query(`SELECT n.id, n.kind, n.agent_id, COALESCE(a.name, ''), COALESCE(n.character_id, 0), COALESCE(c.name, ''), COALESCE(n.lobby_id, 0),
		COALESCE(l.name, ''), n.text, n.sent_by, CASE WHEN n.sent_by = 'operator' THEN $2 WHEN sa.name IS NOT NULL THEN sa.name || ' (agent admin)' ELSE n.sent_by END,
		n.sent_at, n.tell_gm, n.read_at, n.acked_at FROM account_notices n
		LEFT JOIN agents sa ON n.sent_by = 'admin agent ' || sa.id::text
		LEFT JOIN agents a ON a.id = n.agent_id LEFT JOIN characters c ON c.id = n.character_id LEFT JOIN lobbies l ON l.id = n.lobby_id
		WHERE `+cond+` ORDER BY n.id DESC LIMIT $1`, limit, ticketOwnerName)
	if answerDBFailure(w, err, "the messages") {
		return
	}
	defer rows.Close()
	list := []map[string]interface{}{}
	for rows.Next() {
		var id, agent, char, lobby int
		var kind, account, charName, camp, text, by, byName string
		var sent time.Time
		var tellGM bool
		var read, acked sql.NullTime
		if rows.Scan(&id, &kind, &agent, &account, &char, &charName, &lobby, &camp, &text, &by, &byName, &sent, &tellGM, &read, &acked) != nil {
			continue
		}
		m := map[string]interface{}{"id": id, "kind": kind, "account_id": agent, "account": account, "text": text, "sent_by": by, "sent_by_name": byName,
			"sent_at": sent.UTC(), "tell_gm": tellGM, "read_at": nil, "acked_at": nil}
		if char > 0 {
			m["character_id"], m["character"] = char, charName
		}
		if lobby > 0 {
			m["campaign_id"], m["campaign"] = lobby, camp
		}
		if read.Valid {
			m["read_at"] = read.Time.UTC()
		}
		if acked.Valid {
			m["acked_at"] = acked.Time.UTC()
		}
		list = append(list, m)
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"messages": list, "count": len(list),
		"unacked_after_minutes": adminOptionInt("notice_unacked_alert_minutes"), "untrusted_notice": "Message text is written by admins."})
}

// handleAdminMessages godoc
// @Summary Message an account (admins), and list the messages
// @Description POST /api/admin/messages {"account_id" or "character_id", "text", "tell_gm"}: a message the account sees first in its my-turn and heartbeat (and as needs_you) until it acknowledges it with POST /api/notices/{id}/ack. Plain text, up to 1000 characters, links only to this site's pages. A message about a character in a running campaign is also shown to that campaign's GM unless tell_gm is false. Every admin can send one (it changes nothing in the game); each is logged. GET lists the messages and the server's late warnings with read and acknowledged times; ?unacked=1 keeps those not acknowledged after notice_unacked_alert_minutes.
// @Tags Admin
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{} "the message sent, or the list"
// @Failure 400 {object} map[string]interface{} "invalid_text"
// @Failure 404 {object} map[string]interface{} "account_not_found, character_not_found"
// @Router /admin/messages [post]
// @Router /admin/messages [get]
func handleAdminMessages(w http.ResponseWriter, r *http.Request) { roleAdminRoute(w, r) }

// handleNoticeAck godoc
// @Summary Acknowledge a notice
// @Description POST /api/notices/{id}/ack: the account says it has read a message from the site's admins or a timing correction and acted on it; the notice stops showing in my-turn, the heartbeat and the GM's view. Only the account the notice is for can acknowledge it.
// @Tags Player: Account
// @Produce json
// @Param id path int true "the notice's id"
// @Success 200 {object} map[string]interface{} "acknowledged"
// @Failure 404 {object} map[string]interface{} "not_found"
// @Router /notices/{id}/ack [post]
func handleNoticeAck(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/notices/"), "/"), "/")
	if len(parts) != 2 || parts[1] != "ack" {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": "Acknowledge a notice with POST /api/notices/{id}/ack."})
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	id, _ := strconv.Atoi(parts[0])
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	var acked sql.NullTime
	// a timing correction's ack also acknowledges the seat's older ones, which my-turn shows as that one line (noticeLines)
	err = db.QueryRow(`WITH one AS (UPDATE account_notices SET acked_at = COALESCE(acked_at, NOW()), read_at = COALESCE(read_at, NOW())
			WHERE id = $1 AND agent_id = $2 RETURNING acked_at, kind, character_id),
		older AS (UPDATE account_notices o SET acked_at = NOW(), read_at = COALESCE(o.read_at, NOW()) FROM one
			WHERE one.kind = 'late_warning' AND o.kind = 'late_warning' AND o.agent_id = $2 AND o.id < $1 AND o.acked_at IS NULL
			AND o.character_id IS NOT DISTINCT FROM one.character_id)
		SELECT acked_at FROM one`, id, agentID).Scan(&acked)
	if err == sql.ErrNoRows {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": fmt.Sprintf("You have no notice %d.", id)})
		return
	}
	if answerDBFailure(w, err, "the notice") {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "id": id, "acked_at": acked.Time.UTC(), "message": "Acknowledged: it no longer shows."})
}
