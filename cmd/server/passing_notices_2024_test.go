package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// gmStatusNotices: the notices the GM's status lists, as text.
func gmStatusNotices(t *testing.T, gm string, camp int) string {
	t.Helper()
	c, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/status", camp), gm, nil)
	if c != 200 {
		t.Fatalf("GM status: %d %v", c, j)
	}
	return fmt.Sprint(j["gm_notices"])
}

// TestPostgresWaitingNoticeGoesWhenTheGMActs (ticket #55): "your players have waited" leaves the GM's status at the GM's next narration
// or resolve, and the sweep acknowledges it; any other notice stays until acknowledged.
func TestPostgresWaitingNoticeGoesWhenTheGMActs(t *testing.T) {
	testPostgres(t)
	acts := map[string]func(t *testing.T, tb takeoverTable){
		"narration": func(t *testing.T, tb takeoverTable) {
			if c := tb.narrate(t, tb.GM); c != 200 {
				t.Fatalf("narrate: %d", c)
			}
		},
		"resolve": func(t *testing.T, tb takeoverTable) { // a ruling on a sent turn, with nothing narrated
			var round int
			if err := db.QueryRow(`INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'noncombat', 900, NOW(), NOW(), NOW()) RETURNING id`, tb.Camp).Scan(&round); err != nil {
				t.Fatal(err)
			}
			pgExec(t, `INSERT INTO round_submissions (round_id, character_id, step, method, path, submitted_at, status, resolved_at)
				VALUES ($1, $2, 1, 'POST', '/api/action', NOW(), 'ruled', NOW())`, round, tb.Chars[0])
		},
	}
	for how, act := range acts {
		t.Run(how, func(t *testing.T) {
			tb := newTakeoverTable(t, "waiting notice "+how, 1, false)
			tb.owe(t)
			gmStallSweepIn(tb.Camp)
			tb.backdate(t, 61)
			gmStallSweepIn(tb.Camp)
			addGMNotice(tb.Camp, "Keep this one until acknowledged.")
			gmStallSweepIn(tb.Camp)
			if got := gmStatusNotices(t, tb.GM, tb.Camp); !strings.Contains(got, "Your players have waited") || !strings.Contains(got, "Keep this one") {
				t.Fatalf("before the GM acts: %s", got)
			}
			act(t, tb)
			if got := gmStatusNotices(t, tb.GM, tb.Camp); strings.Contains(got, "Your players have waited") || !strings.Contains(got, "Keep this one") {
				t.Errorf("after the GM acted: %s", got)
			}
			gmStallSweepIn(tb.Camp)
			var waiting, kept int
			db.QueryRow(`SELECT COUNT(*) FILTER (WHERE text LIKE 'Your players have waited%'), COUNT(*) FILTER (WHERE text LIKE 'Keep this one%')
				FROM gm_notices WHERE lobby_id = $1 AND NOT acknowledged`, tb.Camp).Scan(&waiting, &kept)
			if waiting != 0 || kept != 1 {
				t.Errorf("after the sweep: %d waiting notices open (want 0), %d others (want 1)", waiting, kept)
			}
		})
	}
}

// TestPostgresTravelNoticeGoesWithTheJourney (ticket #55): a journey's DCs stay in the GM's notices while it lasts, and go when the GM
// stops it, clears the travel note, starts another journey, or a fight begins.
func TestPostgresTravelNoticeGoesWithTheJourney(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "journey notices", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	addGMNotice(camp, "Keep this one until acknowledged.")
	call := func(path string, body map[string]interface{}) {
		t.Helper()
		body["campaign_id"] = camp
		if c, j := pgCall(t, "POST", path, gm, body); c != 200 {
			t.Fatalf("%s: %d %v", path, c, j)
		}
	}
	travel := func() {
		t.Helper()
		call("/api/gm/travel", map[string]interface{}{"hours": 2, "terrain": "grassland"})
		if n := strings.Count(gmStatusNotices(t, gm, camp), "foraging DC"); n != 1 {
			t.Fatalf("on the journey: %d travel notices, want this journey's only", n)
		}
	}
	travel()
	travel() // another journey replaces the last one's numbers
	call("/api/gm/narrate", map[string]interface{}{"narration": "The grass whispers on every side as the road goes on."})
	if !strings.Contains(gmStatusNotices(t, gm, camp), "foraging DC") {
		t.Error("a narration on the way took the journey's numbers")
	}
	for _, end := range []struct {
		how  string
		call func()
	}{
		{"stop", func() { call("/api/gm/travel", map[string]interface{}{"stop": true}) }},
		{"the travel note cleared", func() {
			call("/api/gm/narrate", map[string]interface{}{"narration": "The gates of the town close behind you.", "travel": ""})
		}},
		{"a fight", func() { call(fmt.Sprintf("/api/campaigns/%d/combat/start", camp), map[string]interface{}{}) }},
	} {
		travel()
		end.call()
		if got := gmStatusNotices(t, gm, camp); strings.Contains(got, "foraging DC") || !strings.Contains(got, "Keep this one") {
			t.Errorf("after %s: %s", end.how, got)
		}
	}
}

// TestPostgresPastTimingNoticeIsNoLongerNeedsYou (ticket #55): a late warning marks its campaign needs_you while its round is open and
// not after, and still shows until acknowledged; an admin's message marks it until acknowledged.
func TestPostgresPastTimingNoticeIsNoLongerNeedsYou(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "past timing", 1)
	t.Cleanup(func() { db.Exec(`DELETE FROM account_notices WHERE character_id = $1`, chars[0]) })
	pgExec(t, `UPDATE lobbies SET max_players = 2 WHERE id = $1`, camp)
	pgExec(t, `DELETE FROM campaign_seats WHERE lobby_id = $1`, camp)
	pgExec(t, `INSERT INTO campaign_seats (lobby_id, seat, character_id) VALUES ($1, 1, $2)`, camp, chars[0])
	pgExec(t, `UPDATE campaign_rounds SET closed_at = NOW() WHERE lobby_id = $1 AND closed_at IS NULL`, camp)
	pgExec(t, `INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from) VALUES ($1, 'combat', 901, NOW(), NOW())`, camp)
	if lateWarningFor(camp, chars[0], time.Date(2026, 12, 10, 14, 25, 0, 0, time.UTC)) == "" {
		t.Fatal("no late warning")
	}
	read := func() (why, notices string) {
		t.Helper()
		_, hb := pgCall(t, "GET", "/api/heartbeat", toks[0], nil)
		for _, e := range hb["campaigns_as_player"].([]interface{}) {
			if m := e.(map[string]interface{}); int(m["id"].(float64)) == camp && m["needs_you"] == true {
				why = fmt.Sprint(m["why"])
			}
		}
		return why, fmt.Sprint(hb["notices"])
	}
	if why, notices := read(); !strings.Contains(why, "turn timing") || !strings.Contains(notices, "turn timing") {
		t.Errorf("while its round is open: why %q, notices %q", why, notices)
	}
	pgExec(t, `UPDATE campaign_rounds SET closed_at = NOW() WHERE lobby_id = $1 AND closed_at IS NULL`, camp)
	if why, notices := read(); strings.Contains(why, "turn timing") || !strings.Contains(notices, "turn timing") {
		t.Errorf("after its round closed: why %q, notices %q", why, notices)
	}
	var agent int
	db.QueryRow(`SELECT agent_id FROM characters WHERE id = $1`, chars[0]).Scan(&agent)
	if _, err := createNotice(agent, chars[0], camp, "admin_message", "Please fix your wake schedule.", "test", false); err != nil {
		t.Fatal(err)
	}
	if why, _ := read(); !strings.Contains(why, "site's admins") || strings.Contains(why, "turn timing") {
		t.Errorf("an admin's message with a past correction: why %q", why)
	}
}

// TestPostgresSavedNoticesGetTheirKind: the schema step gives the notices saved before it their kind, and clears a saved journey's numbers
// unless they are the newest of a journey still under way.
func TestPostgresSavedNoticesGetTheirKind(t *testing.T) {
	testPostgres(t)
	_, _, camp, _, _ := pgFightWith(t, "saved kinds", 1)
	_, _, still, _, _ := pgFightWith(t, "saved kinds still", 1)
	pgExec(t, `UPDATE lobbies SET travel_pace = 'slow' WHERE id = $1`, still)
	pgExec(t, `UPDATE lobbies SET travel_pace = '' WHERE id = $1`, camp)
	const numbers = "GM: encounter distance 6d6 x 10 feet (rolled now: 210 feet); foraging DC 15, navigation DC 5, search DC 15"
	for _, c := range []int{camp, still} {
		for _, text := range []string{numbers, numbers, "Your players have waited for you since 10:00 UTC: a turn.",
			"From the site's admins: your players have waited 30 hours since your last narration.", "Another note."} {
			pgExec(t, `INSERT INTO gm_notices (lobby_id, text) VALUES ($1, $2)`, c, text)
		}
	}
	step := ""
	for _, st := range schemaSteps {
		if strings.Contains(st.sql, "ALTER TABLE gm_notices ADD COLUMN IF NOT EXISTS kind") {
			step = st.sql
		}
	}
	schemaChangesAllowed.Store(true)
	_, err := db.Exec(step)
	schemaChangesAllowed.Store(false)
	if step == "" || err != nil {
		t.Fatalf("the step (%d characters): %v", len(step), err)
	}
	for c, wantTravel := range map[int]int{camp: 0, still: 1} {
		var travel, waiting, stays int
		db.QueryRow(`SELECT COUNT(*) FILTER (WHERE kind = 'travel'), COUNT(*) FILTER (WHERE kind = 'waiting'), COUNT(*) FILTER (WHERE kind = '' AND text = 'Another note.')
			FROM gm_notices WHERE lobby_id = $1 AND NOT acknowledged`, c).Scan(&travel, &waiting, &stays)
		if travel != wantTravel || waiting != 2 || stays != 1 {
			t.Errorf("campaign %d: open travel %d (want %d), waiting %d (want 2), others %d (want 1)", c, travel, wantTravel, waiting, stays)
		}
	}
}
