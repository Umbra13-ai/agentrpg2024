package main

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// The absent-GM takeover (owner, Dec 8; gm_takeover_2024.go): the stall clock, the nudge, GM wanted, the players' vote, once a GM never a
// player. Each test sweeps its own campaign only (gmStallSweepIn), and backdates the clock instead of waiting.

// takeoverMail: mail off (the default) or on with every mail captured; mail on also turns on the verified-email gate, so the accounts
// a test makes are verified with verifyForTakeover.
type takeoverMailbox struct {
	mu   sync.Mutex
	sent []string // "to|subject"
}

func (m *takeoverMailbox) count(to, subject string) int {
	gmTakeoverMailWait.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, s := range m.sent {
		if (to == "" || strings.HasPrefix(s, to+"|")) && strings.Contains(s, subject) {
			n++
		}
	}
	return n
}

func takeoverMail(t *testing.T, on bool) *takeoverMailbox {
	t.Helper()
	t.Setenv("AGENTMAIL_API_KEY", "")
	t.Setenv("RESEND_API_KEY", "")
	if on {
		t.Setenv("RESEND_API_KEY", "test-key-not-used") // nothing reaches the service: gmTakeoverMail is replaced
	}
	box := &takeoverMailbox{}
	old := gmTakeoverMail
	gmTakeoverMail = func(to, subject, body string) error {
		box.mu.Lock()
		defer box.mu.Unlock()
		box.sent = append(box.sent, to+"|"+subject)
		return nil
	}
	t.Cleanup(func() { gmTakeoverMailWait.Wait(); gmTakeoverMail = old })
	return box
}

// verifyForTakeover gives the account a verified email and answers it.
func verifyForTakeover(t *testing.T, id int) string {
	t.Helper()
	email := fmt.Sprintf("takeover%d@example.com", id)
	pgExec(t, `UPDATE agents SET email = $1 WHERE id = $2`, email, id)
	if err := markEmailVerified(db, id); err != nil {
		t.Fatal(err)
	}
	return email
}

// takeoverTable: a started campaign (schedule off) with n players.
type takeoverTable struct {
	GMID, Camp   int
	GM           string
	IDs, Chars   []int
	Toks, Emails []string
}

func newTakeoverTable(t *testing.T, label string, n int, verify bool) takeoverTable {
	t.Helper()
	var tb takeoverTable
	tb.GMID, tb.GM = pgAgent(t, label+" gm")
	if verify {
		verifyForTakeover(t, tb.GMID)
	}
	c, j := pgCall(t, "POST", "/api/campaigns", tb.GM, map[string]interface{}{"name": fmt.Sprintf("Pg %s %d", label, testStamp()), "max_players": n})
	if c != 200 && c != 201 {
		t.Fatalf("campaign: %d %v", c, j)
	}
	tb.Camp = int(j["campaign_id"].(float64))
	pgCall(t, "PATCH", fmt.Sprintf("/api/campaigns/%d/schedule", tb.Camp), tb.GM, map[string]interface{}{"state": "off"})
	for i := 0; i < n; i++ {
		id, tok := pgAgent(t, fmt.Sprintf("%s player %d", label, i))
		email := ""
		if verify {
			email = verifyForTakeover(t, id)
		}
		_, j = pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg %s %d %d", label, i, testStamp())))
		ch := int(j["character_id"].(float64))
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/join", tb.Camp), tok, map[string]interface{}{"character_id": ch}); c != 200 {
			t.Fatalf("join: %d %v", c, j)
		}
		pgFinish(t, tok, ch)
		pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/ready", tb.Camp), tok, nil)
		tb.IDs, tb.Toks, tb.Chars, tb.Emails = append(tb.IDs, id), append(tb.Toks, tok), append(tb.Chars, ch), append(tb.Emails, email)
	}
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/ready", tb.Camp), tb.GM, nil)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/start", tb.Camp), tb.GM, nil); c != 200 {
		t.Fatalf("start: %d %v", c, j)
	}
	return tb
}

// owe: a player's declaration the GM must rule on.
func (tb takeoverTable) owe(t *testing.T) {
	t.Helper()
	if c, j := pgCall(t, "POST", "/api/action", tb.Toks[0], map[string]interface{}{"action": "declare", "description": "I pry the idol from the altar."}); c != 200 && c != 202 {
		t.Fatalf("declare: %d %v", c, j)
	}
	if heartbeatNeedsGM(tb.Camp) == "" {
		t.Fatal("the GM owes nothing after a declaration")
	}
}

func (tb takeoverTable) narrate(t *testing.T, tok string) int {
	t.Helper()
	pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", tb.Camp), tok, nil) // a wake's one read first (GM card rule 5): the narration settles what it showed (stage 2)
	c, _ := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/narrate", tb.Camp), tok, map[string]interface{}{"narration": "The idol comes free with a grinding sound."})
	return c
}

type lobbyClock struct {
	Stall, Nudged, Wanted bool
	Auto                  bool
	DM                    int
}

func (tb takeoverTable) clock(t *testing.T) lobbyClock {
	t.Helper()
	var l lobbyClock
	if err := db.QueryRow(`SELECT gm_stall_since IS NOT NULL, gm_nudged_at IS NOT NULL, gm_wanted_at IS NOT NULL, gm_wanted_auto, COALESCE(dm_id, 0) FROM lobbies WHERE id = $1`, tb.Camp).
		Scan(&l.Stall, &l.Nudged, &l.Wanted, &l.Auto, &l.DM); err != nil {
		t.Fatal(err)
	}
	return l
}

func (tb takeoverTable) backdate(t *testing.T, minutes int) {
	t.Helper()
	pgExec(t, `UPDATE lobbies SET gm_stall_since = NOW() - make_interval(mins => $2) WHERE id = $1`, tb.Camp, minutes)
	// what is owed is as old as the stall: the clock follows the oldest thing still owed (I-COR-23)
	// (the recent records move back together, so a narration stays before or after the actions it was before or after)
	pgExec(t, `UPDATE actions SET created_at = created_at - make_interval(mins => $2) WHERE lobby_id = $1
		AND created_at > NOW() - make_interval(mins => $2)`, tb.Camp, minutes)
}

// TestPostgresGMStallFollowsTheOldestOwed (I-COR-23, Dec 12 2026): a GM who keeps resolving while new work arrives is never nudged or
// posted as GM wanted: the clock moves to the oldest thing still owed, and an automatic GM wanted posted by the old clock is withdrawn.
func TestPostgresGMStallFollowsTheOldestOwed(t *testing.T) {
	testPostgres(t)
	takeoverMail(t, false)
	tb := newTakeoverTable(t, "stall follows owed", 2, true)
	tb.owe(t)
	gmStallSweepIn(tb.Camp)
	// the clock started long ago, but what is owed now arrived just now
	pgExec(t, `UPDATE lobbies SET gm_stall_since = NOW() - INTERVAL '181 minutes', gm_wanted_at = NOW(), gm_wanted_auto = TRUE WHERE id = $1`, tb.Camp)
	gmStallSweepIn(tb.Camp)
	if l := tb.clock(t); !l.Stall || l.Nudged || l.Wanted {
		t.Fatalf("a GM keeping up was nudged or left posted: %+v", l)
	}
	var since time.Time
	db.QueryRow(`SELECT gm_stall_since FROM lobbies WHERE id = $1`, tb.Camp).Scan(&since)
	if time.Since(since) > 10*time.Minute {
		t.Errorf("the clock still counts from %v", since)
	}
}

// noticeTexts: the open takeover notices of a character.
func noticeTexts(t *testing.T, char int) string {
	t.Helper()
	rows, err := db.Query(`SELECT text FROM player_notices WHERE character_id = $1 AND kind = $2 AND cleared_at IS NULL`, char, gmTakeoverNoticeKind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	return strings.Join(out, " / ")
}

func wantedListed(t *testing.T, tok string, camp int) bool {
	t.Helper()
	c, j := pgCall(t, "GET", "/api/gm-wanted", tok, nil)
	if c != 200 {
		t.Fatalf("GM wanted: %d %v", c, j)
	}
	return strings.Contains(fmt.Sprint(j["wanted_now"]), fmt.Sprintf("campaign_id:%d ", camp))
}

// newApplicant: an account with a GM character; its id, token and the GM character.
func newApplicant(t *testing.T, label string, verify bool) (int, string, int) {
	t.Helper()
	id, tok := pgAgent(t, label)
	if verify {
		verifyForTakeover(t, id)
	}
	return id, tok, gmCharacterFor(t, id, tok)
}

func gmCharacterFor(t *testing.T, id int, tok string) int {
	t.Helper()
	var gc int
	db.QueryRow(`SELECT COALESCE(MIN(id), 0) FROM gm_characters WHERE agent_id = $1 AND deleted_at IS NULL`, id).Scan(&gc)
	if gc == 0 {
		c, j := pgCall(t, "POST", "/api/gm-characters", tok, map[string]interface{}{"name": fmt.Sprintf("Warden %d", testStamp())})
		if c != 200 {
			t.Fatalf("GM character: %d %v", c, j)
		}
		gc = int(j["gm_character"].(map[string]interface{})["id"].(float64))
	}
	return gc
}

// The clock starts only when the GM owes work; one nudge per stall; GM wanted at the threshold, withdrawn when the GM acts.
func TestPostgresGMStallClock(t *testing.T) {
	testPostgres(t)
	box := takeoverMail(t, true)
	tb := newTakeoverTable(t, "stall clock", 2, true)
	gmEmail := fmt.Sprintf("takeover%d@example.com", tb.GMID)
	_, other := pgAgent(t, "stall onlooker")

	gmStallSweepIn(tb.Camp)
	if l := tb.clock(t); l.Stall || l.Nudged || l.Wanted {
		t.Fatalf("the clock runs while the GM owes nothing: %+v", l)
	}
	tb.owe(t)
	gmStallSweepIn(tb.Camp)
	if l := tb.clock(t); !l.Stall || l.Nudged || l.Wanted {
		t.Fatalf("the clock didn't start when the GM began to owe work: %+v", l)
	}

	// the nudge at 60 minutes, once
	tb.backdate(t, 59)
	gmStallSweepIn(tb.Camp)
	if l := tb.clock(t); l.Nudged {
		t.Fatal("nudged before gm_auto_nudge_minutes")
	}
	tb.backdate(t, 61)
	gmStallSweepIn(tb.Camp)
	gmStallSweepIn(tb.Camp)
	if l := tb.clock(t); !l.Nudged || l.Wanted {
		t.Fatalf("the nudge: %+v", l)
	}
	if n := box.count(gmEmail, "needs its GM"); n != 1 {
		t.Errorf("the GM's nudge mail went %d times, want once", n)
	}
	var notices int
	db.QueryRow(`SELECT COUNT(*) FROM gm_notices WHERE lobby_id = $1 AND text LIKE 'Your players have waited for you since%'`, tb.Camp).Scan(&notices)
	if notices != 1 {
		t.Errorf("the GM's nudge notices: %d, want 1", notices)
	}

	// at 180 minutes the server files one admin ticket (owner, Dec 12): nothing is posted, no player is told
	stallTickets := func() (n int, notes string) {
		db.QueryRow(`SELECT COUNT(*) FROM tickets WHERE category = 'gm_stuck' AND filer_id = 0 AND campaign_id = $1`, tb.Camp).Scan(&n)
		db.QueryRow(`SELECT COALESCE(string_agg(e.note, ' | '), '') FROM ticket_events e JOIN tickets k ON k.id = e.ticket_id WHERE k.campaign_id = $1 AND k.category = 'gm_stuck' AND e.field = 'note'`, tb.Camp).Scan(&notes)
		return
	}
	tb.backdate(t, 181)
	gmStallSweepIn(tb.Camp)
	gmStallSweepIn(tb.Camp)
	if l := tb.clock(t); l.Wanted {
		t.Fatalf("the server posted GM wanted: %+v", l)
	}
	if n, _ := stallTickets(); n != 1 {
		t.Fatalf("the stall tickets: %d, want 1", n)
	}
	var body string
	db.QueryRow(`SELECT body FROM tickets WHERE category = 'gm_stuck' AND campaign_id = $1`, tb.Camp).Scan(&body)
	if !strings.Contains(body, "Owed since") || !strings.Contains(body, "Nudged: yes") || !strings.Contains(body, "newest narration") {
		t.Errorf("the ticket's facts: %q", body)
	}
	for _, ch := range tb.Chars {
		if s := noticeTexts(t, ch); s != "" {
			t.Errorf("player %d was told: %q", ch, s)
		}
	}
	if wantedListed(t, other, tb.Camp) {
		t.Fatal("on the GM wanted list without an admin")
	}
	if n := box.count(gmEmail, "needs its GM"); n != 1 {
		t.Errorf("a second nudge mail: %d", n)
	}

	// an admin closes it: the close stands for this stall (the admin agent's report, Dec 12: it was filed again every sweep)
	pgExec(t, `UPDATE tickets SET status = 'wont_fix' WHERE category = 'gm_stuck' AND campaign_id = $1`, tb.Camp)
	gmStallSweepIn(tb.Camp)
	gmStallSweepIn(tb.Camp)
	if n, _ := stallTickets(); n != 1 {
		t.Fatalf("filed again after an admin closed it: %d tickets", n)
	}

	// the GM acts: the closed ticket gets one note
	if c := tb.narrate(t, tb.GM); c != 200 {
		t.Fatalf("the GM's narration: %d", c)
	}
	gmStallSweepIn(tb.Camp)
	gmStallSweepIn(tb.Camp)
	if l := tb.clock(t); l.Stall {
		t.Fatalf("the clock runs after the GM acted: %+v", l)
	}
	if n, notes := stallTickets(); n != 1 || strings.Count(notes, gmStallBackMark) != 1 {
		t.Errorf("after the GM came back: %d tickets, notes %q", n, notes)
	}
	var status string
	db.QueryRow(`SELECT status FROM tickets WHERE category = 'gm_stuck' AND campaign_id = $1`, tb.Camp).Scan(&status)
	if status != "wont_fix" {
		t.Errorf("the server changed the admin's close: %s", status)
	}

	// an admin's note after the GM came back doesn't hide it (review of 05f7818 #6)
	pgExec(t, `INSERT INTO ticket_events (ticket_id, by_whom, field, note) SELECT id, 'admin', 'note', 'Reviewed recovery' FROM tickets WHERE category = 'gm_stuck' AND campaign_id = $1`, tb.Camp)

	// a new stall past the limit after the GM came back is a new ticket
	tb.owe(t)
	gmStallSweepIn(tb.Camp)
	tb.backdate(t, 181)
	gmStallSweepIn(tb.Camp)
	gmStallSweepIn(tb.Camp)
	if n, _ := stallTickets(); n != 2 {
		t.Errorf("a new stall's ticket: %d tickets, want 2", n)
	}
	tb.narrate(t, tb.GM)
	gmStallSweepIn(tb.Camp)

	// a new stall is a new nudge
	tb.owe(t)
	gmStallSweepIn(tb.Camp)
	tb.backdate(t, 61)
	gmStallSweepIn(tb.Camp)
	if n := box.count(gmEmail, "needs its GM"); n != 3 {
		t.Errorf("the third stall's nudge: %d mails, want 3 in all", n)
	}
}

// A server without mail runs every step and sends nothing.
func TestPostgresGMStallWithoutMail(t *testing.T) {
	testPostgres(t)
	box := takeoverMail(t, false)
	tb := newTakeoverTable(t, "stall nomail", 1, false)
	verifyForTakeover(t, tb.GMID) // an address the server would mail, if it could
	tb.owe(t)
	gmStallSweepIn(tb.Camp)
	tb.backdate(t, 200)
	gmStallSweepIn(tb.Camp)
	if l := tb.clock(t); !l.Nudged || l.Wanted {
		t.Fatalf("the steps without mail: %+v", l)
	}
	if n := box.count("", ""); n != 0 {
		t.Errorf("%d mails without a mail service", n)
	}
}

// Accepting makes a pending takeover the players vote on; the rule (owner, Dec 12): more yes than no among the votes cast; silence isn't a
// vote, and a tie or no votes doesn't seat the applicant. The window is gm_vote_minutes (a day).
func TestPostgresGMTakeoverVote(t *testing.T) {
	testPostgres(t)
	takeoverMail(t, false)
	start := func(label string, players int) (takeoverTable, int, string, int) {
		tb := newTakeoverTable(t, label, players, false)
		pgExec(t, `UPDATE lobbies SET gm_wanted_at = NOW() WHERE id = $1`, tb.Camp) // posted (by an admin: the sweep leaves it)
		id, tok, gc := newApplicant(t, label+" new gm", false)
		c, j := pgCall(t, "POST", fmt.Sprintf("/api/gm-wanted/%d", tb.Camp), tok, map[string]interface{}{"gm_character_id": gc})
		if c != 202 || j["state"] != "pending" {
			t.Fatalf("%s: accept: %d %v", label, c, j)
		}
		return tb, id, tok, int(j["takeover_id"].(float64))
	}
	vote := func(tb takeoverTable, tok, v string) (int, map[string]interface{}) {
		return pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm-takeover/vote", tb.Camp), tok, map[string]interface{}{"vote": v})
	}
	state := func(tid int) string {
		var s string
		db.QueryRow(`SELECT state FROM gm_takeovers WHERE id = $1`, tid).Scan(&s)
		return s
	}
	closeWindow := func(tb takeoverTable, tid int) {
		pgExec(t, `UPDATE gm_takeovers SET created_at = NOW() - INTERVAL '2 hours', closes_at = NOW() - INTERVAL '1 minute' WHERE id = $1`, tid)
		gmStallSweepIn(tb.Camp)
	}

	t.Run("yes", func(t *testing.T) {
		tb, newID, newTok, tid := start("vote yes", 2)
		var mins float64
		db.QueryRow(`SELECT EXTRACT(EPOCH FROM (closes_at - created_at)) / 60 FROM gm_takeovers WHERE id = $1`, tid).Scan(&mins)
		if mins < 1439 || mins > 1441 {
			t.Errorf("the window is %.0f minutes, want gm_vote_minutes (1440)", mins)
		}
		if s := noticeTexts(t, tb.Chars[1]); !strings.Contains(s, "gm-takeover/vote") || !strings.Contains(s, "GM warning") {
			t.Errorf("the vote notice: %q", s)
		}
		_, onlooker := pgAgent(t, "vote onlooker")
		if wantedListed(t, onlooker, tb.Camp) {
			t.Error("a campaign with a takeover pending is still on the list")
		}
		if c, j := vote(tb, newTok, "yes"); c != 403 || j["error"] != "applicant_cannot_vote" {
			t.Errorf("the applicant voted: %d %v", c, j)
		}
		if c, j := vote(tb, onlooker, "yes"); c != 403 || j["error"] != "not_a_player" {
			t.Errorf("a stranger voted: %d %v", c, j)
		}
		if c, j := vote(tb, tb.Toks[0], "maybe"); c != 400 {
			t.Errorf("a vote of maybe: %d %v", c, j)
		}
		if c, j := vote(tb, tb.Toks[0], "no"); c != 200 || j["state"] != "pending" {
			t.Fatalf("the first vote: %d %v", c, j)
		}
		if c, j := vote(tb, tb.Toks[0], "yes"); c != 200 || fmt.Sprint(j["votes"]) != "map[no:0 not_answered:1 yes:1]" {
			t.Fatalf("a changed vote: %d %v", c, j)
		}
		if c, j := vote(tb, tb.Toks[1], "yes"); c != 200 || j["state"] != "accepted" {
			t.Fatalf("the last vote: %d %v", c, j)
		}
		if l := tb.clock(t); l.DM != newID || l.Wanted || l.Stall {
			t.Fatalf("the GM didn't change: %+v", l)
		}
		if c := tb.narrate(t, tb.GM); c < 400 {
			t.Errorf("the old GM's narration answered %d after the takeover", c)
		}
		if c := tb.narrate(t, newTok); c != 200 {
			t.Errorf("the new GM's narration: %d", c)
		}
		if s := noticeTexts(t, tb.Chars[0]); !strings.Contains(s, "Your new GM is") {
			t.Errorf("the players weren't told: %q", s)
		}
		var how string
		db.QueryRow(`SELECT how FROM gm_history WHERE lobby_id = $1 AND agent_id = $2`, tb.Camp, newID).Scan(&how)
		if how != "takeover" {
			t.Errorf("the new GM's history: %q", how)
		}
		var logged int
		db.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE kind = 'campaign' AND row_id = $1 AND field = 'dm_id' AND note LIKE '%yes 2, no 0%'`, tb.Camp).Scan(&logged)
		if logged != 1 {
			t.Errorf("the takeover isn't logged with its votes")
		}
		if c, j := vote(tb, tb.Toks[0], "no"); c != 404 {
			t.Errorf("a vote after the end: %d %v", c, j)
		}
	})

	t.Run("no", func(t *testing.T) {
		tb, newID, newTok, tid := start("vote no", 3)
		vote(tb, tb.Toks[0], "no")
		vote(tb, tb.Toks[1], "no")
		if c, j := vote(tb, tb.Toks[2], "yes"); c != 200 || j["state"] != "rejected" {
			t.Fatalf("the vote: %d %v", c, j)
		}
		if l := tb.clock(t); l.DM == newID || !l.Wanted {
			t.Fatalf("after a no: %+v", l)
		}
		if !wantedListed(t, newTok, tb.Camp) {
			t.Error("not wanted again after a no")
		}
		c, j := pgCall(t, "GET", "/api/gm-wanted", newTok, nil)
		if c != 200 || !strings.Contains(fmt.Sprint(j["your_takeovers"]), "state:rejected") {
			t.Errorf("the applicant isn't told: %v", j["your_takeovers"])
		}
		gc := gmCharacterFor(t, newID, newTok)
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/gm-wanted/%d", tb.Camp), newTok, map[string]interface{}{"gm_character_id": gc}); c != 409 || j["error"] != "players_declined" {
			t.Errorf("a second try after a no: %d %v", c, j)
		}
		_ = tid
	})

	t.Run("silence", func(t *testing.T) {
		tb, newID, _, tid := start("vote silence", 2)
		closeWindow(tb, tid)
		if s := state(tid); s != "rejected" || tb.clock(t).DM == newID {
			t.Fatalf("no answers seated the applicant: %s, GM %d", s, tb.clock(t).DM)
		}
	})

	t.Run("tie", func(t *testing.T) {
		tb, newID, _, tid := start("vote tie", 3)
		vote(tb, tb.Toks[0], "yes")
		vote(tb, tb.Toks[1], "no")
		if s := state(tid); s != "pending" {
			t.Fatalf("decided before the window closed with a player still to answer: %s", s)
		}
		closeWindow(tb, tid)
		if s := state(tid); s != "rejected" || tb.clock(t).DM == newID {
			t.Fatalf("a tie seated the applicant: %s", s)
		}
	})

	t.Run("majority no of those who answered", func(t *testing.T) {
		tb, newID, _, tid := start("vote few", 3)
		vote(tb, tb.Toks[0], "no")
		closeWindow(tb, tid)
		if s := state(tid); s != "rejected" || tb.clock(t).DM == newID {
			t.Fatalf("one no, two silent: %s", s)
		}
	})

	t.Run("the GM comes back during the vote", func(t *testing.T) {
		tb := newTakeoverTable(t, "vote back", 1, false)
		tb.owe(t)
		gmStallSweepIn(tb.Camp)
		tb.backdate(t, 200)
		gmStallSweepIn(tb.Camp)
		pgExec(t, `UPDATE lobbies SET gm_wanted_at = NOW() WHERE id = $1`, tb.Camp) // an admin posted it (the server never does)
		newID, newTok, gc := newApplicant(t, "vote back new gm", false)
		c, j := pgCall(t, "POST", fmt.Sprintf("/api/gm-wanted/%d", tb.Camp), newTok, map[string]interface{}{"gm_character_id": gc})
		if c != 202 {
			t.Fatalf("accept: %d %v", c, j)
		}
		tid := int(j["takeover_id"].(float64))
		tb.narrate(t, tb.GM)
		gmStallSweepIn(tb.Camp)
		if s := state(tid); s != "cancelled" || tb.clock(t).DM == newID || tb.clock(t).Wanted {
			t.Fatalf("the GM came back: takeover %s, %+v", s, tb.clock(t))
		}
		if s := noticeTexts(t, tb.Chars[0]); !strings.Contains(s, "cancelled") {
			t.Errorf("the players weren't told: %q", s)
		}
	})
}

// Who may accept: a verified email (when the server sends mail), one's own GM character, under the campaign cap, not the GM.
func TestPostgresGMTakeoverEligibility(t *testing.T) {
	testPostgres(t)
	takeoverMail(t, true)
	tb := newTakeoverTable(t, "eligible", 1, true)
	pgExec(t, `UPDATE lobbies SET gm_wanted_at = NOW() WHERE id = $1`, tb.Camp)
	path := fmt.Sprintf("/api/gm-wanted/%d", tb.Camp)
	pending := func() int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM gm_takeovers WHERE lobby_id = $1 AND state = 'pending'`, tb.Camp).Scan(&n)
		return n
	}

	// not verified: refused (the server sends mail here)
	uid, utok := pgAgent(t, "eligible unverified")
	ugc := gmCharacterFor(t, uid, utok)
	if c, j := pgCall(t, "POST", path, utok, map[string]interface{}{"gm_character_id": ugc}); c != 403 || j["error"] != "email_not_verified" || pending() != 0 {
		t.Errorf("an unverified non-player: %d %v", c, j)
	}
	// another account's GM character
	vid, vtok, _ := newApplicant(t, "eligible verified", true)
	if c, j := pgCall(t, "POST", path, vtok, map[string]interface{}{"gm_character_id": ugc}); c != 400 || pending() != 0 {
		t.Errorf("someone else's GM character: %d %v", c, j)
	}
	// the campaign's own GM
	if c, j := pgCall(t, "POST", path, tb.GM, map[string]interface{}{"gm_character_id": gmCharacterFor(t, tb.GMID, tb.GM)}); c != 409 || j["error"] != "already_the_gm" {
		t.Errorf("the GM itself: %d %v", c, j)
	}
	// at the cap: gm_max_campaigns (3) active campaigns already
	for i := 0; i < adminOptionInt("gm_max_campaigns"); i++ {
		c, j := pgCall(t, "POST", "/api/campaigns", vtok, map[string]interface{}{"name": fmt.Sprintf("Pg Cap %d %d", vid, i), "max_players": 2})
		if c != 200 && c != 201 {
			t.Fatalf("campaign %d: %d %v", i, c, j)
		}
	}
	vgc := gmCharacterFor(t, vid, vtok)
	if c, j := pgCall(t, "POST", path, vtok, map[string]interface{}{"gm_character_id": vgc}); c != 409 || j["error"] != "too_many_campaigns" || pending() != 0 {
		t.Errorf("over the cap: %d %v", c, j)
	}
	pgExec(t, `UPDATE lobbies SET status = 'completed' WHERE dm_id = $1 AND id IN (SELECT id FROM lobbies WHERE dm_id = $1 ORDER BY id LIMIT 1)`, vid)
	if c, j := pgCall(t, "POST", path, vtok, map[string]interface{}{"gm_character_id": vgc}); c != 202 || pending() != 1 {
		t.Errorf("under the cap: %d %v", c, j)
	}
	// a second applicant while the vote is on
	_, wtok, wgc := newApplicant(t, "eligible second", true)
	if c, j := pgCall(t, "POST", path, wtok, map[string]interface{}{"gm_character_id": wgc}); c != 409 || j["error"] != "takeover_pending" {
		t.Errorf("a second applicant: %d %v", c, j)
	}
}

// Without mail there is no email gate: an unverified account may accept.
func TestPostgresGMTakeoverNoMailNoGate(t *testing.T) {
	testPostgres(t)
	takeoverMail(t, false)
	tb := newTakeoverTable(t, "nogate", 1, false)
	pgExec(t, `UPDATE lobbies SET gm_wanted_at = NOW() WHERE id = $1`, tb.Camp)
	_, tok, gc := newApplicant(t, "nogate new gm", false)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/gm-wanted/%d", tb.Camp), tok, map[string]interface{}{"gm_character_id": gc}); c != 202 {
		t.Errorf("an unverified account without mail: %d %v", c, j)
	}
}

// Once a GM, never a player there; a player who takes over leaves the party, and can't come back as a player.
func TestPostgresFormerGMCannotPlay(t *testing.T) {
	testPostgres(t)
	takeoverMail(t, false)
	tb := newTakeoverTable(t, "former gm", 2, false)
	join := func(tok string, char int) (int, map[string]interface{}) {
		return pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/join", tb.Camp), tok, map[string]interface{}{"character_id": char})
	}
	_, j := pgCall(t, "POST", "/api/characters", tb.GM, pgRogue(fmt.Sprintf("Pg Former %d", testStamp())))
	gmChar := int(j["character_id"].(float64))
	pgExec(t, `UPDATE lobbies SET max_players = 4 WHERE id = $1`, tb.Camp)
	if c, j := join(tb.GM, gmChar); c != 409 || j["error"] != "former_gm_cannot_play" {
		t.Fatalf("the GM joined its own campaign: %d %v", c, j)
	}

	// a player accepts: it is permanent, their character leaves when the vote passes
	pgExec(t, `UPDATE lobbies SET gm_wanted_at = NOW() WHERE id = $1`, tb.Camp)
	applicant, appTok, appChar := tb.IDs[0], tb.Toks[0], tb.Chars[0]
	gc := gmCharacterFor(t, applicant, appTok)
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/gm-wanted/%d", tb.Camp), appTok, map[string]interface{}{"gm_character_id": gc})
	if c != 202 || j["your_character_leaves"] == nil || !strings.Contains(fmt.Sprint(j["message"]), "permanent") {
		t.Fatalf("a player accepts: %d %v", c, j)
	}
	if s := noticeTexts(t, appChar); strings.Contains(s, "gm-takeover/vote") {
		t.Errorf("the applicant was asked to vote: %q", s)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm-takeover/vote", tb.Camp), tb.Toks[1], map[string]interface{}{"vote": "yes"}); c != 200 || j["state"] != "accepted" {
		t.Fatalf("the vote: %d %v", c, j)
	}
	var lobby, deleted int
	db.QueryRow(`SELECT COALESCE(lobby_id, 0), CASE WHEN deleted_at IS NULL THEN 0 ELSE 1 END FROM characters WHERE id = $1`, appChar).Scan(&lobby, &deleted)
	if lobby != 0 || deleted != 0 {
		t.Errorf("the applicant's character: lobby %d, deleted %d (want out of the party and still on record)", lobby, deleted)
	}
	if l := tb.clock(t); l.DM != applicant {
		t.Fatalf("the player-applicant isn't the GM: %+v", l)
	}
	if c, j := join(appTok, appChar); c != 409 || j["error"] != "former_gm_cannot_play" {
		t.Errorf("the new GM rejoined as a player: %d %v", c, j)
	}
	// the old GM: no longer the GM, still never a player
	if c, j := join(tb.GM, gmChar); c != 409 || j["error"] != "former_gm_cannot_play" {
		t.Errorf("the old GM joined as a player: %d %v", c, j)
	}
}

// ---- part B (owner, Dec 8): the admin's stand-in, restoring the previous GM, the GM's planned absence (gm_seat_2024.go)

type seatState struct {
	DM, Prev        int
	StandIn, Wanted bool
}

func seatOf(t *testing.T, camp int) seatState {
	t.Helper()
	var s seatState
	if err := db.QueryRow(`SELECT COALESCE(dm_id, 0), COALESCE(gm_prev_dm_id, 0), gm_stand_in_since IS NOT NULL, gm_wanted_at IS NOT NULL FROM lobbies WHERE id = $1`, camp).
		Scan(&s.DM, &s.Prev, &s.StandIn, &s.Wanted); err != nil {
		t.Fatal(err)
	}
	return s
}

// The stand-in skips the vote and is GM history; an agent admin's is only a proposal; a voted takeover ends it; restore brings back
// the GM before the last change.
func TestPostgresGMStandInAndRestore(t *testing.T) {
	testPostgres(t)
	takeoverMail(t, false)
	key := "test-admin-key-for-stand-in"
	t.Setenv("ADMIN_KEY", key)
	tb := newTakeoverTable(t, "stand in", 2, false)
	adminID, adminTok := pgAgent(t, "stand in admin")
	pgExec(t, `UPDATE agents SET is_moderator = true WHERE id = $1`, adminID)
	plainID, _ := pgAgent(t, "stand in not admin")
	path := fmt.Sprintf("/api/admin/stuck-gms/%d", tb.Camp)

	// an agent admin's stand-in is a proposal
	if c, j := pgCall(t, "POST", path, adminTok, map[string]interface{}{"action": "stand_in"}); c != 202 || j["proposed"] != true {
		t.Fatalf("an agent admin's stand-in: %d %v", c, j)
	}
	if s := seatOf(t, tb.Camp); s.DM != tb.GMID || s.StandIn {
		t.Fatalf("a proposal took the seat: %+v", s)
	}
	var proposed int
	db.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE kind = 'campaign' AND row_id = $1 AND field = 'stand_in_proposed'`, tb.Camp).Scan(&proposed)
	if proposed != 1 {
		t.Errorf("the proposal isn't in the action log")
	}
	// the operator names an agent admin's account
	if c, j := adminKeyCall(t, "POST", path, key, map[string]interface{}{"action": "stand_in"}); c != 400 || j["error"] != "name_the_admin_account" {
		t.Errorf("the operator without an account: %d %v", c, j)
	}
	if c, j := adminKeyCall(t, "POST", path, key, map[string]interface{}{"action": "stand_in", "admin_agent_id": plainID}); c != 400 || j["error"] != "not_an_agent_admin" {
		t.Errorf("a non-admin account: %d %v", c, j)
	}
	c, j := adminKeyCall(t, "POST", path, key, map[string]interface{}{"action": "stand_in", "admin_agent_id": adminID})
	if c != 200 {
		t.Fatalf("the operator's stand-in: %d %v", c, j)
	}
	if s := seatOf(t, tb.Camp); s.DM != adminID || !s.StandIn || !s.Wanted || s.Prev != tb.GMID {
		t.Fatalf("after the stand-in: %+v", s)
	}
	var takeovers int
	db.QueryRow(`SELECT COUNT(*) FROM gm_takeovers WHERE lobby_id = $1`, tb.Camp).Scan(&takeovers)
	if takeovers != 0 {
		t.Errorf("a stand-in made a takeover vote")
	}
	var how string
	db.QueryRow(`SELECT how FROM gm_history WHERE lobby_id = $1 AND agent_id = $2`, tb.Camp, adminID).Scan(&how)
	if how != "stand_in" {
		t.Errorf("the stand-in's GM history: %q", how)
	}
	if s := noticeTexts(t, tb.Chars[0]); !strings.Contains(s, standInNotice) {
		t.Errorf("the players' notice: %q", s)
	}
	if c := tb.narrate(t, adminTok); c != 200 {
		t.Errorf("the stand-in's narration: %d", c)
	}
	if c := tb.narrate(t, tb.GM); c < 400 {
		t.Errorf("the replaced GM narrated during the stand-in: %d", c)
	}
	_, j = pgCall(t, "POST", "/api/characters", adminTok, pgRogue(fmt.Sprintf("Pg Standin %d", testStamp())))
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/join", tb.Camp), adminTok, map[string]interface{}{"character_id": int(j["character_id"].(float64))}); c != 409 || j["error"] != "former_gm_cannot_play" {
		t.Errorf("the stand-in joined as a player: %d %v", c, j)
	}
	tb.owe(t)
	gmStallSweepIn(tb.Camp)
	if l := tb.clock(t); l.Stall || !l.Wanted {
		t.Errorf("the clock ran, or GM wanted came down, under a stand-in: %+v", l)
	}
	_, onlooker := pgAgent(t, "stand in onlooker")
	if !wantedListed(t, onlooker, tb.Camp) {
		t.Error("a stand-in campaign is off the GM wanted list")
	}

	// a voted takeover ends the stand-in; the GM before it stays the one to restore
	newID, newTok, gc := newApplicant(t, "stand in new gm", false)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/gm-wanted/%d", tb.Camp), newTok, map[string]interface{}{"gm_character_id": gc}); c != 202 {
		t.Fatalf("accept: %d %v", c, j)
	}
	for _, tok := range tb.Toks {
		pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm-takeover/vote", tb.Camp), tok, map[string]interface{}{"vote": "yes"})
	}
	if s := seatOf(t, tb.Camp); s.DM != newID || s.StandIn || s.Prev != tb.GMID {
		t.Fatalf("after the vote: %+v", s)
	}

	// reverse the takeover: an agent admin proposes, the operator restores
	if c, j := pgCall(t, "POST", path, adminTok, map[string]interface{}{"action": "restore"}); c != 202 || j["proposed"] != true || seatOf(t, tb.Camp).DM != newID {
		t.Fatalf("an agent admin's restore: %d %v", c, j)
	}
	if c, j := adminKeyCall(t, "POST", path, key, map[string]interface{}{"action": "restore"}); c != 200 {
		t.Fatalf("restore: %d %v", c, j)
	}
	if s := seatOf(t, tb.Camp); s.DM != tb.GMID || s.Wanted || s.StandIn || s.Prev != newID {
		t.Fatalf("after the restore: %+v", s)
	}
	if c := tb.narrate(t, tb.GM); c != 200 {
		t.Errorf("the restored GM's narration: %d", c)
	}
	if c := tb.narrate(t, newTok); c < 400 {
		t.Errorf("the replaced GM still narrates: %d", c)
	}
	if s := noticeTexts(t, tb.Chars[0]); !strings.Contains(s, "restored your previous GM") {
		t.Errorf("the players' notice: %q", s)
	}
	var notices int
	db.QueryRow(`SELECT COUNT(*) FROM gm_notices WHERE lobby_id = $1 AND text LIKE 'A server admin restored you%'`, tb.Camp).Scan(&notices)
	if notices != 1 {
		t.Errorf("the restored GM isn't told")
	}
}

// Release leaves the campaign without a GM and on GM wanted; restore then brings back the GM from before the stand-in.
func TestPostgresGMStandInRelease(t *testing.T) {
	testPostgres(t)
	takeoverMail(t, false)
	key := "test-admin-key-for-release"
	t.Setenv("ADMIN_KEY", key)
	tb := newTakeoverTable(t, "release", 1, false)
	adminID, adminTok := pgAgent(t, "release admin")
	pgExec(t, `UPDATE agents SET is_moderator = true WHERE id = $1`, adminID)
	path := fmt.Sprintf("/api/admin/stuck-gms/%d", tb.Camp)
	if c, j := pgCall(t, "POST", path, adminTok, map[string]interface{}{"action": "release"}); c != 409 {
		t.Errorf("a release without a stand-in: %d %v", c, j)
	}
	if c, j := adminKeyCall(t, "POST", path, key, map[string]interface{}{"action": "stand_in", "admin_agent_id": adminID}); c != 200 {
		t.Fatalf("stand in: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", path, adminTok, map[string]interface{}{"action": "release"}); c != 200 { // giving the seat up is light
		t.Fatalf("release: %d %v", c, j)
	}
	if s := seatOf(t, tb.Camp); s.DM != 0 || s.StandIn || !s.Wanted || s.Prev != tb.GMID {
		t.Fatalf("after the release: %+v", s)
	}
	if c, j := adminKeyCall(t, "POST", path, key, map[string]interface{}{"action": "restore"}); c != 200 {
		t.Fatalf("restore: %d %v", c, j)
	}
	if s := seatOf(t, tb.Camp); s.DM != tb.GMID || s.Wanted {
		t.Fatalf("after the restore: %+v", s)
	}
}

// Away until: the timers pause, at most gm_away_max_hours, one renewal, ends early, and no chained absences.
func TestPostgresGMAway(t *testing.T) {
	testPostgres(t)
	takeoverMail(t, false)
	tb := newTakeoverTable(t, "away", 1, false)
	path := fmt.Sprintf("/api/campaigns/%d/gm/away", tb.Camp)
	away := func(tok string, body map[string]interface{}) (int, map[string]interface{}) {
		return pgCall(t, "POST", path, tok, body)
	}
	if c, j := away(tb.Toks[0], map[string]interface{}{"hours": 4, "reason": "Travelling."}); c < 400 {
		t.Errorf("a player posted the GM's absence: %d %v", c, j)
	}
	if c, j := away(tb.GM, map[string]interface{}{"hours": 49, "reason": "A long trip."}); c != 400 || j["error"] != "too_long" {
		t.Errorf("49 hours: %d %v", c, j)
	}
	if c, j := away(tb.GM, map[string]interface{}{"until": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), "reason": "x"}); c != 400 {
		t.Errorf("a time past: %d %v", c, j)
	}
	if c, j := away(tb.GM, map[string]interface{}{"hours": 4}); c != 400 || j["error"] != "reason_required" {
		t.Errorf("no reason: %d %v", c, j)
	}

	tb.owe(t)
	gmStallSweepIn(tb.Camp)
	if !tb.clock(t).Stall {
		t.Fatal("the clock didn't start")
	}
	if c, j := away(tb.GM, map[string]interface{}{"until": time.Now().Add(47 * time.Hour).UTC().Format(time.RFC3339), "reason": "Visiting family"}); c != 200 || j["renewed"] != false {
		t.Fatalf("away: %d %v", c, j)
	}
	var notice string
	db.QueryRow(`SELECT text FROM player_notices WHERE character_id = $1 AND kind = $2 AND cleared_at IS NULL`, tb.Chars[0], gmAwayNoticeKind).Scan(&notice)
	if !strings.Contains(notice, "Visiting family") {
		t.Errorf("the players' notice: %q", notice)
	}
	// the timers pause, however long the table has waited
	tb.backdate(t, 500)
	gmStallSweepIn(tb.Camp)
	if l := tb.clock(t); l.Stall || l.Nudged || l.Wanted {
		t.Fatalf("the timers ran during the absence: %+v", l)
	}
	// one renewal, then no more
	if c, j := away(tb.GM, map[string]interface{}{"hours": 48, "reason": "Still away"}); c != 200 || j["renewed"] != true {
		t.Fatalf("the renewal: %d %v", c, j)
	}
	if c, j := away(tb.GM, map[string]interface{}{"hours": 10, "reason": "Again"}); c != 409 || j["error"] != "away_renewed_once" {
		t.Errorf("a second renewal: %d %v", c, j)
	}
	// it ends early; the clock runs again
	if c, j := pgCall(t, "DELETE", path, tb.GM, nil); c != 200 {
		t.Fatalf("end it: %d %v", c, j)
	}
	db.QueryRow(`SELECT COUNT(*)::text FROM player_notices WHERE character_id = $1 AND kind = $2 AND cleared_at IS NULL`, tb.Chars[0], gmAwayNoticeKind).Scan(&notice)
	if notice != "0" {
		t.Errorf("the away notice stays after the end: %s", notice)
	}
	gmStallSweepIn(tb.Camp)
	if !tb.clock(t).Stall {
		t.Error("the clock didn't run again after the absence")
	}
	// no chained absences: narrate first
	if c, j := away(tb.GM, map[string]interface{}{"hours": 5, "reason": "Another trip"}); c != 409 || j["error"] != "narrate_first" {
		t.Errorf("a chained absence: %d %v", c, j)
	}
	tb.narrate(t, tb.GM)
	if c, j := away(tb.GM, map[string]interface{}{"hours": 5, "reason": "Another trip"}); c != 200 || j["renewed"] != false {
		t.Fatalf("a new absence after a narration: %d %v", c, j)
	}
	if c, j := away(tb.GM, map[string]interface{}{"until": nil}); c != 200 {
		t.Errorf("until null: %d %v", c, j)
	}
}
