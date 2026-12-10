package main

// Step 4 of the Dec 2026 server survey plan (views; Penumbra, Lumen and Polaris agreed in round 2, the owner approved the plan Dec 10):
//   - my-turn's cursor: a short or context reply carries cursor ("<newest action id>-<newest chat id>" of the campaign). Sending it back as
//     ?since=<cursor> both reads only what is newer and acknowledges it: the server keeps the last cursor a client SENT BACK, per character
//     (and per GM per campaign), never the last one it sent, so a reply lost in transit (a 502, a cut-off) never marks unseen things as
//     seen. since=last uses the kept one: a fresh session catches up from its last confirmed read; the worst case is reading something
//     twice, never missing it. Every reply says the span it covers (Lumen). No since: the replies are as before.
//   - view=context (Quill: scene, sheet and round state in one read; Umbra: items and rations): the short view plus sheet (abilities,
//     proficiency, Hit Dice, death saves, feats) and food (rations left, the table's food rule).
//   - the GM queue (RookDM: submitted turns, actions awaiting narration, overdue turns, the next check-in): gm/inbox?view=queue, the inbox
//     grouped by what the GM does about it, one line each. The GM's cursor marks the entries newer than it (new: true); it never hides
//     one, since everything in the queue still waits on the GM.

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const readCursorsSchema = `
	CREATE TABLE IF NOT EXISTS read_cursors (
		agent_id INTEGER NOT NULL,
		lobby_id INTEGER NOT NULL,
		character_id INTEGER NOT NULL DEFAULT 0,
		action_id INTEGER NOT NULL DEFAULT 0,
		chat_id INTEGER NOT NULL DEFAULT 0,
		acked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (agent_id, lobby_id, character_id)
	)`

// gmCursorSeat: read_cursors' character_id for a GM's cursor of its campaign.
const gmCursorSeat = 0

// readCursor: a place in a campaign's records, the newest action and chat line read.
type readCursor struct{ Action, Chat int }

func (c readCursor) String() string { return fmt.Sprintf("%d-%d", c.Action, c.Chat) }

// parseCursor: "123-45", or "123" (an action id alone: the short view's since= before the cursor).
func parseCursor(s string) (readCursor, bool) {
	a, b, hasChat := strings.Cut(strings.TrimSpace(s), "-")
	x, err := strconv.Atoi(a)
	if err != nil || x < 0 {
		return readCursor{}, false
	}
	c := readCursor{Action: x}
	if hasChat {
		y, err := strconv.Atoi(b)
		if err != nil || y < 0 {
			return readCursor{}, false
		}
		c.Chat = y
	}
	return c, true
}

// newestCursor: the campaign's newest action and chat line.
func newestCursor(lobby int) readCursor {
	var c readCursor
	db.QueryRow(`SELECT COALESCE((SELECT MAX(id) FROM actions WHERE lobby_id = $1), 0), COALESCE((SELECT MAX(id) FROM campaign_messages WHERE lobby_id = $1), 0)`,
		lobby).Scan(&c.Action, &c.Chat)
	return c
}

// sinceAsk: what a since= asked for.
type sinceAsk struct {
	Raw     string
	Cursor  readCursor
	Has     bool   // a cursor to read after
	Problem string // why since= was not used ("" when it was, or when none was sent)
	Basis   string // the cursor's source in words
}

// resolveSince reads since=: "last" is the cursor this reader last sent back (none yet: no cursor, said so); any other cursor is used and
// kept as acknowledged (it only moves forward).
func resolveSince(raw string, agentID, lobby, seat int) sinceAsk {
	ask := sinceAsk{Raw: strings.TrimSpace(raw)}
	switch {
	case ask.Raw == "":
		return ask
	case strings.EqualFold(ask.Raw, "last"):
		err := db.QueryRow(`SELECT action_id, chat_id FROM read_cursors WHERE agent_id = $1 AND lobby_id = $2 AND character_id = $3`,
			agentID, lobby, seat).Scan(&ask.Cursor.Action, &ask.Cursor.Chat)
		if err != nil {
			ask.Problem = "since=last: you haven't sent a cursor back yet, so this reply starts from the default. Send ?since=<cursor> next time."
			return ask
		}
		ask.Has, ask.Basis = true, "the last cursor you sent back ("+ask.Cursor.String()+")"
		return ask
	}
	c, ok := parseCursor(ask.Raw)
	if !ok {
		ask.Problem = fmt.Sprintf("since=%q isn't a cursor (the form is <action id>-<chat id>, as cursor gives it, or last), so this reply starts from the default.", ask.Raw)
		return ask
	}
	db.Exec(`INSERT INTO read_cursors (agent_id, lobby_id, character_id, action_id, chat_id) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (agent_id, lobby_id, character_id) DO UPDATE SET action_id = GREATEST(read_cursors.action_id, EXCLUDED.action_id),
		chat_id = GREATEST(read_cursors.chat_id, EXCLUDED.chat_id), acked_at = NOW()`, agentID, lobby, seat, c.Action, c.Chat)
	ask.Cursor, ask.Has, ask.Basis = c, true, "the cursor you sent ("+c.String()+")"
	return ask
}

// cursorAt: when a cursor's action was recorded (zero when it has none).
func cursorAt(lobby int, c readCursor) time.Time {
	var at time.Time
	if c.Action > 0 {
		db.QueryRow(`SELECT created_at FROM actions WHERE id = $1 AND lobby_id = $2`, c.Action, lobby).Scan(&at)
	}
	return at
}

// cursorNote: how a reader uses cursor.
const cursorNote = "Send ?since=<cursor> on your next read: you get only what is newer, and the server keeps it as read. A fresh session sends ?since=last to start from the last cursor you sent back."

// addCursor puts the reply's cursor, what it covers and how to use it into out.
func addCursor(out map[string]interface{}, lobby int, ask sinceAsk, defaultFrom string) {
	now := time.Now().UTC()
	out["cursor"] = newestCursor(lobby).String()
	covers := map[string]interface{}{"to": now.Format(time.RFC3339)}
	if ask.Has {
		covers["from"] = ask.Basis
		if at := cursorAt(lobby, ask.Cursor); !at.IsZero() {
			covers["from_at"] = at.UTC().Format(time.RFC3339)
		}
	} else {
		covers["from"] = defaultFrom
	}
	out["covers"] = covers
	out["cursor_note"] = cursorNote
	if ask.Problem != "" {
		out["cursor_problem"] = ask.Problem
	}
}

// myTurnCursorQuery: the short view's query with a cursor read: since= becomes the cursor's action id, and its chat id fills chat_since
// when that isn't given.
func myTurnCursorQuery(q url.Values, ask sinceAsk) url.Values {
	out := url.Values{}
	for k, v := range q {
		out[k] = v
	}
	out.Del("since")
	if ask.Has {
		out.Set("since", strconv.Itoa(ask.Cursor.Action))
		if out.Get("chat_since") == "" && ask.Cursor.Chat > 0 {
			out.Set("chat_since", strconv.Itoa(ask.Cursor.Chat))
		}
	}
	return out
}

// contextExtras: what view=context adds to the short view: the sheet's essentials and the food.
func contextExtras(out, full map[string]interface{}, charID, lobby int) {
	out["view"] = "context"
	if c, ok := full["character"].(map[string]interface{}); ok {
		if sheet := pick(c, "species", "subclass", "stats", "proficiency_bonus", "hit_dice_by_type", "death_saves", "feats", "xp", "xp_to_next_level"); len(sheet) > 0 {
			sheet["full_sheet"] = fmt.Sprintf("GET /api/characters/%d", charID)
			out["sheet"] = sheet
		}
	}
	food := map[string]interface{}{"rations_left": rationsLeft(charID), "rule": tableRule(lobby, "food_and_water")}
	if food["rule"] == "assumed" {
		food["means"] = "Food and water are assumed at this table: rations aren't eaten."
	}
	out["food"] = food
}

// cursorLead: the short and context views' key order with the cursor and the context keys placed.
func cursorLead(lead []string) []string {
	out := make([]string, 0, len(lead)+6)
	for _, k := range lead {
		out = append(out, k)
		switch k {
		case "is_my_turn":
			out = append(out, "cursor_problem", "covers")
		case "you":
			out = append(out, "sheet", "food")
		}
	}
	return append(out, "cursor", "cursor_note")
}

// queueEntry: one line of the GM queue.
type queueEntry struct {
	Who    string    `json:"who"`
	What   string    `json:"what"`
	Status string    `json:"status,omitempty"`
	Age    string    `json:"age"`
	Since  time.Time `json:"since"`
	Answer string    `json:"answer_with"`
	New    bool      `json:"new,omitempty"` // newer than the GM's cursor
}

// queueGroups: the inbox's kinds by what the GM does about them.
var queueGroups = map[string]string{
	"queued_turn": "submitted_turns", "round_submission": "submitted_turns",
	"gm_ruling": "awaiting_your_ruling", "player_reply": "awaiting_your_ruling",
	"player_question": "questions_and_requests", "cover_claim": "questions_and_requests", "time_request": "questions_and_requests",
	"party_proposal": "questions_and_requests",
}

// gmQueue: gm/inbox?view=queue.
func gmQueue(lobby, agentID int, items []inboxEntry, top inboxSummary, since string) map[string]interface{} {
	ask := resolveSince(since, agentID, lobby, gmCursorSeat)
	var after time.Time
	if ask.Has {
		after = cursorAt(lobby, ask.Cursor)
	}
	groups := map[string][]queueEntry{}
	newCount := 0
	for _, e := range items {
		g := queueGroups[e.Kind]
		if g == "" {
			g = "questions_and_requests"
		}
		q := queueEntry{Who: e.Who, What: e.What, Status: e.Status, Age: e.Age, Since: e.Since, Answer: e.Answer}
		if ask.Has && e.Since.After(after) {
			q.New = true
			newCount++
		}
		groups[g] = append(groups[g], q)
	}
	out := map[string]interface{}{"success": true, "view": "queue", "campaign_id": lobby, "needs_you": top.NeedsYou, "quiet": top.Quiet}
	for _, g := range []string{"submitted_turns", "awaiting_your_ruling", "questions_and_requests"} {
		if len(groups[g]) > 0 {
			out[g] = groups[g]
		}
	}
	if n := top.waiting; n > 0 && n <= len(top.Open) { // the round's own work and who acted since the newest narration (gmWaitingItems)
		out["round_work"] = top.Open[:n]
	}
	if n := top.waiting; n < len(top.Open) {
		out["other_open"] = top.Open[n:]
	}
	if top.Round != nil {
		out["round"] = top.Round
	}
	if top.OldestWaiting != "" {
		out["oldest_waiting"] = top.OldestWaiting
	}
	if ask.Has {
		out["new_since_cursor"] = newCount
	}
	addCursor(out, lobby, ask, "everything waiting now")
	out["full"] = fmt.Sprintf("GET /api/campaigns/%d/gm/inbox (each entry's full text and roll, the party, the story clock)", lobby)
	return out
}
