package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// healthInfo: a card's information lines, joined.
func healthInfo(card map[string]interface{}) string {
	h, _ := card["health"].(map[string]interface{})
	var lines []string
	if info, ok := h["info"].([]string); ok {
		lines = info
	}
	return strings.Join(lines, "\n")
}

// TestPostgresRulingShareInfoLine (Dec 15 2026): when the GM ruled on more than health_ruling_share_pct (80) of the turns it ruled
// on or let stand in the last 24 hours, the card has an information line saying so, never a colour; under the share, or with fewer
// than health_min_turns (5) such turns, it says nothing. A turn is a character's submission in a round: a turn with a ruled step is
// ruled; a turn applied by the plain resolve stood; turns ruled more than 24 hours ago, or refused, don't count.
func TestPostgresRulingShareInfoLine(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "ruling share", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	var gmName string
	db.QueryRow(`SELECT COALESCE(g.name, '') FROM lobbies l LEFT JOIN gm_characters g ON g.id = l.gm_character_id WHERE l.id = $1`, camp).Scan(&gmName)
	if gmName == "" {
		t.Fatal("the campaign has no GM character")
	}
	number := 500
	// turn: one closed round with one character's steps, each resolved resolvedAgo ago with its status
	turn := func(char int, resolvedAgo time.Duration, statuses ...string) {
		t.Helper()
		number++
		resolved := time.Now().UTC().Add(-resolvedAgo)
		var rid int
		if err := db.QueryRow(`INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'noncombat', $2, $3, $3, $4) RETURNING id`,
			camp, number, resolved.Add(-30*time.Minute), resolved).Scan(&rid); err != nil {
			t.Fatalf("insert round: %v", err)
		}
		for i, st := range statuses {
			pgExec(t, `INSERT INTO round_submissions (round_id, character_id, step, method, path, body, what, story, submitted_at, status, resolved_at)
				VALUES ($1, $2, $3, 'POST', '/api/action', '{}', 'action declare: I look around.', true, $4, $5, $6)`, rid, char, i+1, resolved.Add(-20*time.Minute), st, resolved)
		}
	}
	line := func() string {
		t.Helper()
		card, _ := healthCardOfCampaign(t, camp)
		info := healthInfo(card)
		if strings.Contains(fmt.Sprint(card["health"].(map[string]interface{})["reasons"]), "turns in the last") {
			t.Errorf("the ruling share became a coloured reason: %v", card["health"])
		}
		return info
	}

	// four ruled turns, and turns that don't count: refused, ruled 25 hours ago
	for i := 0; i < 4; i++ {
		turn(chars[i%2], time.Duration(i+1)*time.Hour, "ruled")
	}
	turn(chars[0], 3*time.Hour, "refused")
	turn(chars[1], 25*time.Hour, "ruled")
	if info := line(); strings.Contains(info, "ruled") {
		t.Errorf("4 ruled of 4 counted turns is under health_min_turns (5), yet: %s", info)
	}

	// a turn the plain resolve ran as sent stood: 4 of 5 is 80%, not more than 80%
	turn(chars[0], 30*time.Minute, "applied", "applied")
	if info := line(); strings.Contains(info, "ruled") {
		t.Errorf("4 ruled of 5 (80%%) is not over the 80%% share, yet: %s", info)
	}

	// a turn with a stood step and a ruled one is ruled: 5 of 6 is over 80%
	turn(chars[1], 20*time.Minute, "stood", "ruled")
	want := fmt.Sprintf(`%s ruled 5 of 6 turns in the last 24 hours: a sent turn that can happen as written should stand`, gmName)
	if info := line(); !strings.Contains(info, want) {
		t.Errorf("5 ruled of 6: info %q, want %q", info, want)
	}

	// more turns stood (stands, and the plain resolve): 5 of 8 (62%) is under the share again
	turn(chars[0], 10*time.Minute, "stood")
	turn(chars[1], 10*time.Minute, "applied")
	if info := line(); strings.Contains(info, "ruled") {
		t.Errorf("5 ruled of 8 is under the share, yet: %s", info)
	}
}
