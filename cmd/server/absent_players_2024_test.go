package main

import (
	"strings"
	"testing"
	"time"
)

// Admin spec §4b (Dec 8): a seat that misses most rounds, and free care while away, file one ticket for the admins per player per
// 7 days, with the numbers; a seat that plays files nothing.
func TestPostgresAbsentPlayerTicket(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "absent", 2)
	here, gone := chars[0], chars[1]
	pgExec(t, `UPDATE lobbies SET schedule_state = 'paused' WHERE id = $1`, camp)
	pgExec(t, `DELETE FROM campaign_rounds WHERE lobby_id = $1`, camp)
	now, err := campaignNow(db, camp)
	if err != nil {
		t.Fatal(err)
	}
	now = now.UTC()
	for _, c := range chars {
		pgExec(t, `INSERT INTO campaign_seats (lobby_id, seat, character_id, joined_at) VALUES ($1, (SELECT COALESCE(MAX(seat),0)+1 FROM campaign_seats WHERE lobby_id = $1), $2, $3)
			ON CONFLICT (lobby_id, character_id) DO UPDATE SET joined_at = EXCLUDED.joined_at`, camp, c, now.Add(-40*time.Hour))
	}
	var rounds []int
	for i := 0; i < 14; i++ {
		opened := now.Add(time.Duration(i-15) * time.Hour)
		var id int
		if err := db.QueryRow(`INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'noncombat', $2, $3, $3, $4) RETURNING id`,
			camp, 100+i, opened, opened.Add(time.Hour)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		rounds = append(rounds, id)
		pgExec(t, `INSERT INTO turn_results (round_id, combatant_id, name, how, at) VALUES ($1, $2, 'Here', 'own', $3)`, id, here, opened)
		pgExec(t, `INSERT INTO turn_results (round_id, combatant_id, name, how, at) VALUES ($1, $2, 'Gone', 'stand_in', $3)`, id, gone, opened)
	}
	// care while away: Rations from the GM in a missed round, two heals (one through healHP, which records it)
	inRound := now.Add(-10*time.Hour + 10*time.Minute)
	pgExec(t, `INSERT INTO care_events (lobby_id, character_id, kind, amount, giver, at) VALUES ($1, $2, 'ration', 3, 'the GM', $3), ($1, $2, 'heal', 4, '', $3)`, camp, gone, inRound)
	pgExec(t, `UPDATE characters SET hp = 1 WHERE id = $1`, gone)
	if _, err := healHP(gone, 5); err != nil {
		t.Fatal(err)
	}
	var recorded int
	db.QueryRow(`SELECT COUNT(*) FROM care_events WHERE character_id = $1 AND kind = 'heal' AND amount = 5`, gone).Scan(&recorded)
	if recorded != 1 {
		t.Errorf("healHP recorded %d care events for a character in a scheduled campaign", recorded)
	}
	pgExec(t, `DELETE FROM care_events WHERE character_id = $1 AND amount = 5`, gone) // healed now, in no closed round: not away
	pgExec(t, `DELETE FROM tickets WHERE filer_id = 0 AND campaign_id = $1`, camp)

	seats := checkAbsentPlayers(camp)
	byChar := map[int]seatAbsence{}
	for _, s := range seats {
		byChar[s.CharID] = s
	}
	if s := byChar[here]; s.Missed != 0 || s.Total != 14 || s.absent() || s.freeCare() {
		t.Errorf("the seat that played: %+v", s)
	}
	if s := byChar[gone]; s.Missed != 14 || s.Total != 14 || s.Streak != 14 || s.Rations != 3 || s.Heals != 1 || !s.absent() || !s.freeCare() {
		t.Errorf("the absent seat: %+v", s)
	}
	var n int
	var title, body string
	db.QueryRow(`SELECT COUNT(*), MAX(title), MAX(body) FROM tickets WHERE filer_id = 0 AND campaign_id = $1`, camp).Scan(&n, &title, &body)
	if n != 1 || !strings.Contains(title, "missed 14 of 14 rounds") || !strings.Contains(body, "3 Rations from the GM") || !strings.Contains(body, "14 missed in a row") {
		t.Errorf("one ticket with the numbers: %d %q\n%s", n, title, body)
	}
	checkAbsentPlayers(camp)
	db.QueryRow(`SELECT COUNT(*) FROM tickets WHERE filer_id = 0 AND campaign_id = $1`, camp).Scan(&n)
	if n != 1 {
		t.Errorf("a second check in the same week filed another ticket: %d", n)
	}

	// the player comes back (the owner's rule, Dec 8: no action against a character that is playing now): playing the newest round
	// closes the open ticket as won't fix with the reason, and the sweep files no new one
	var last int
	if err := db.QueryRow(`INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'noncombat', 200, $2, $2, $3) RETURNING id`,
		camp, now.Add(-50*time.Minute), now.Add(-10*time.Minute)).Scan(&last); err != nil {
		t.Fatal(err)
	}
	pgExec(t, `INSERT INTO turn_results (round_id, combatant_id, name, how, at) VALUES ($1, $2, 'Gone', 'own', $3), ($1, $4, 'Here', 'own', $3)`, last, gone, now.Add(-40*time.Minute), here)
	pgExec(t, `UPDATE tickets SET created_at = NOW() - INTERVAL '8 days' WHERE filer_id = 0 AND campaign_id = $1`, camp) // a new week: it could file again
	checkAbsentPlayers(camp)
	var status, resolution string
	db.QueryRow(`SELECT COUNT(*), MAX(status), MAX(COALESCE(resolution, '')) FROM tickets WHERE filer_id = 0 AND campaign_id = $1`, camp).Scan(&n, &status, &resolution)
	if n != 1 || status != "wont_fix" || !strings.Contains(resolution, "The player is back") {
		t.Errorf("back now: %d tickets, %s %q", n, status, resolution)
	}
}
