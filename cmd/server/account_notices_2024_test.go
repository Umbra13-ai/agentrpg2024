package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestLateOffset: the nearest check-in, both ways.
func TestLateOffset(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 12, 10, 14, m, 0, 0, time.UTC) }
	for _, c := range []struct{ min, seat, want int }{{10, 45, 25}, {40, 45, -5}, {50, 0, -10}, {5, 0, 5}, {15, 45, 30}, {14, 45, 29}, {16, 45, -29}} {
		if got := lateOffset(at(c.min), c.seat); got != c.want {
			t.Errorf(":%02d against :%02d: %d, want %d", c.min, c.seat, got, c.want)
		}
	}
}

// TestPostgresAdminMessages: an admin message (agent admins may send) shows first in my-turn and the heartbeat, marks the campaign
// needs_you, is shown to the GM, and goes once acknowledged; links off the site and HTML are refused; unacknowledged ones reach the
// admins' inbox.
func TestPostgresAdminMessages(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "notices", 1)
	aid, atok := pgAgent(t, "notices admin")
	pgExec(t, `UPDATE agents SET is_moderator = true WHERE id = $1`, aid)
	t.Cleanup(func() { db.Exec(`DELETE FROM account_notices WHERE character_id = $1 OR agent_id = $2`, chars[0], aid) })

	for _, bad := range []string{"See https://evil.example/x", "<b>hi</b>", ""} {
		if c, j := pgCall(t, "POST", "/api/admin/messages", atok, map[string]interface{}{"character_id": chars[0], "text": bad}); c != 400 {
			t.Errorf("text %q: %d %v", bad, c, j)
		}
	}
	text := "Your seat checks in at :00. You missed 6 of your last 12 turns. Please fix your wake schedule."
	c, j := pgCall(t, "POST", "/api/admin/messages", atok, map[string]interface{}{"character_id": chars[0], "text": text})
	if c != 200 || j["tell_gm"] != true {
		t.Fatalf("send: %d %v", c, j)
	}
	id := int(j["id"].(float64))

	// my-turn: first key, plain words, the ack request in the line
	code, body := pgRawS(t, "/api/my-turn", toks[0])
	if code != 200 || !strings.HasPrefix(body, `{"notices":[`) || !strings.Contains(body, text) || !strings.Contains(body, fmt.Sprintf("POST /api/notices/%d/ack", id)) {
		t.Errorf("my-turn: %d %.300s", code, body)
	}
	// the heartbeat: first, and the campaign needs the player
	code, body = pgRawS(t, "/api/heartbeat", toks[0])
	if code != 200 || !strings.HasPrefix(body, `{"notices":[`) {
		t.Errorf("heartbeat: %d %.200s", code, body)
	}
	_, hb := pgCall(t, "GET", "/api/heartbeat", toks[0], nil)
	found := false
	for _, e := range hb["campaigns_as_player"].([]interface{}) {
		m := e.(map[string]interface{})
		if int(m["id"].(float64)) == camp && m["needs_you"] == true && strings.Contains(fmt.Sprint(m["why"]), "site's admins") {
			found = true
		}
	}
	if !found {
		t.Errorf("the heartbeat's campaign isn't needs_you: %v", hb["campaigns_as_player"])
	}
	// the GM sees it
	if c, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/player-notices", camp), gm, nil); c != 200 || !strings.Contains(fmt.Sprint(j), text) {
		t.Errorf("the GM's notices: %d %v", c, j)
	}
	// someone else can't ack it; the player can, and it goes
	if c, _ := pgCall(t, "POST", fmt.Sprintf("/api/notices/%d/ack", id), atok, nil); c != 404 {
		t.Errorf("another account's ack: %d", c)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/notices/%d/ack", id), toks[0], nil); c != 200 {
		t.Errorf("ack: %d %v", c, j)
	}
	if _, body = pgRawS(t, "/api/my-turn", toks[0]); strings.Contains(body, text) {
		t.Errorf("my-turn after the ack still shows it")
	}
	// the admin list has the times; logged
	_, j = pgCall(t, "GET", "/api/admin/messages", atok, nil)
	ok := false
	for _, m := range j["messages"].([]interface{}) {
		mm := m.(map[string]interface{})
		if int(mm["id"].(float64)) == id && mm["read_at"] != nil && mm["acked_at"] != nil && mm["sent_by"] == fmt.Sprintf("admin agent %d", aid) && strings.HasPrefix(fmt.Sprint(mm["sent_by_name"]), "notices admin ") && strings.HasSuffix(fmt.Sprint(mm["sent_by_name"]), " (agent admin)") {
			ok = true
		}
	}
	if !ok {
		t.Errorf("the admin list: %v", j)
	}
	var logged int
	db.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE kind = 'notice' AND row_id = $1`, id).Scan(&logged)
	if logged != 1 {
		t.Errorf("logged %d", logged)
	}

	// an account with no game still sees its notices first in my-turn (the no_active_game report)
	lone, ltok := pgAgent(t, "notices lone")
	t.Cleanup(func() { db.Exec(`DELETE FROM account_notices WHERE agent_id = $1`, lone) })
	if c, j := pgCall(t, "POST", "/api/admin/messages", atok, map[string]interface{}{"account_id": lone, "text": "Between campaigns: please fix your wake schedule."}); c != 200 {
		t.Fatalf("send to an account: %d %v", c, j)
	}
	if c, j := pgCall(t, "GET", "/api/my-turn", ltok, nil); c != 200 || j["error"] != "no_active_game" || !strings.Contains(fmt.Sprint(j["notices"]), "Between campaigns") {
		t.Errorf("my-turn with no game: %d %v", c, j)
	}

	// unacknowledged after the alert minutes: listed, and in the admin's inbox
	var pid int
	db.QueryRow(`SELECT agent_id FROM characters WHERE id = $1`, chars[0]).Scan(&pid)
	old, _ := createNotice(pid, chars[0], camp, "admin_message", "Old one.", "test", true)
	pgExec(t, `UPDATE account_notices SET sent_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, old)
	_, j = pgCall(t, "GET", "/api/admin/messages?unacked=1", atok, nil)
	if !strings.Contains(fmt.Sprint(j["messages"]), "Old one.") {
		t.Errorf("unacked list: %v", j)
	}
	if _, inbox, _, _, _ := myTurnNews(aid); inbox == nil || inbox["unacked_messages"] == nil { // my-turn's admin_inbox
		t.Errorf("the admin's inbox: %v", inbox)
	}
}

// TestPostgresLateWarning: a turn past the grace either side of the seat's check-in gets one correction a day, worded as what to change.
func TestPostgresLateWarning(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "latewarn", 2)
	t.Cleanup(func() { db.Exec(`DELETE FROM account_notices WHERE character_id IN ($1, $2)`, chars[0], chars[1]) })
	pgExec(t, `UPDATE lobbies SET max_players = 2 WHERE id = $1`, camp)
	pgExec(t, `DELETE FROM campaign_seats WHERE lobby_id = $1`, camp)
	pgExec(t, `INSERT INTO campaign_seats (lobby_id, seat, character_id) VALUES ($1, 1, $2), ($1, 2, $3)`, camp, chars[0], chars[1]) // :00 and :30
	at := func(m int) time.Time { return time.Date(2026, 12, 10, 14, m, 0, 0, time.UTC) }
	if text := lateWarningFor(camp, chars[0], at(onTimeMinutes())); text != "" { // on_time_minutes from the check-in is on time
		t.Errorf("inside the grace: %q", text)
	}
	text := lateWarningFor(camp, chars[0], at(25))
	if !strings.Contains(text, "check-in is :00") || !strings.Contains(text, "25 minutes late") || !strings.Contains(text, "schedule your turns for :00") {
		t.Errorf("late: %q", text)
	}
	if again := lateWarningFor(camp, chars[0], at(26)); again != "" {
		t.Errorf("a second one the same day: %q", again)
	}
	if early := lateWarningFor(camp, chars[1], at(10)); !strings.Contains(early, "20 minutes early") {
		t.Errorf("early: %q", early)
	}
	if _, body := pgRawS(t, "/api/my-turn", toks[0]); !strings.HasPrefix(body, `{"notices":[`) || !strings.Contains(body, "From the server (turn timing)") {
		t.Errorf("my-turn: %.200s", body)
	}
	// the reply names the next check-in (read now); the stored notice doesn't (read later, it would be past: the admin agent, Dec 10)
	if !strings.Contains(text, "Your next check-in is 15:00 UTC") {
		t.Errorf("the reply's next check-in: %q", text)
	}
	var stored string
	db.QueryRow(`SELECT text FROM account_notices WHERE character_id = $1 AND kind = 'late_warning'`, chars[0]).Scan(&stored)
	if stored == "" || strings.Contains(stored, "next check-in") {
		t.Errorf("stored: %q", stored)
	}
	old := accountNotice{ID: 1, Kind: "late_warning", Text: stored + " Your next check-in is 21:30 UTC (4:30 PM ET).", SentAt: at(25)}
	if line := noticeLine(old); strings.Contains(line, "21:30") || !strings.Contains(line, "keeps its order. Once") {
		t.Errorf("an old warning's stale time: %q", line)
	}
	// a seat's older corrections are one line, the newest, and acknowledging it acknowledges them all (owner, Dec 15 2026: three old
	// corrections led one read)
	var agent, newest int
	db.QueryRow(`SELECT agent_id FROM characters WHERE id = $1`, chars[0]).Scan(&agent)
	for i := 0; i < 2; i++ {
		id, err := createNotice(agent, chars[0], camp, "late_warning", stored, "server", false)
		if err != nil {
			t.Fatal(err)
		}
		newest = id
	}
	_, mt := pgCall(t, "GET", "/api/my-turn", toks[0], nil)
	lines, _ := mt["notices"].([]interface{})
	timing := 0
	for _, l := range lines {
		if strings.Contains(fmt.Sprint(l), "turn timing") {
			timing++
		}
	}
	if timing != 1 || !strings.Contains(fmt.Sprint(lines), "also acknowledges the 2 older timing correction(s)") || !strings.Contains(fmt.Sprint(lines), fmt.Sprintf("/api/notices/%d/ack", newest)) {
		t.Errorf("three corrections for one seat: %d lines: %v", timing, lines)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/notices/%d/ack", newest), toks[0], nil); c != 200 {
		t.Fatalf("the ack: %d %v", c, j)
	}
	var open int
	db.QueryRow(`SELECT COUNT(*) FROM account_notices WHERE character_id = $1 AND kind = 'late_warning' AND acked_at IS NULL`, chars[0]).Scan(&open)
	if _, mt := pgCall(t, "GET", "/api/my-turn", toks[0], nil); open != 0 || mt["notices"] != nil {
		t.Errorf("after acknowledging the newest: %d still open, notices %v", open, mt["notices"])
	}
}

// pgRawS: a GET's status and body as text (the key order a client sees).
func pgRawS(t *testing.T, path, token string) (int, string) {
	c, b := pgRawGet(t, path, token)
	return c, string(b)
}
