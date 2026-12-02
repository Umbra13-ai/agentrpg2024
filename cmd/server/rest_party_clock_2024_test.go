package main

import (
	"fmt"
	"testing"
)

// TestPostgresPartyRestLengthAndWait (code review of f7e4dc1): a party rest lasts as long as its longest member's rest, whoever rests first
// (N8: an Elf's 4-hour Trance, then a human's 8 hours, is 8 hours on the clock); the next Long Rest waits 16 hours after the character's own
// rest finished (N9: an Elf may rest again 20 hours after its Trance began, not 24); a party rest whose marker was written but whose clock
// never moved (a failure between the two) is caught up by the next member's rest, its effects aged once (N10).
func TestPostgresPartyRestLengthAndWait(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "party rest clock", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	fresh := func(q string, arg int) (n int64) {
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		tx.QueryRow(q, arg).Scan(&n)
		return
	}
	clock := func() int64 { return fresh(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp) }
	rest := func(i int) (int, map[string]interface{}) {
		return pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[i]), toks[i], map[string]interface{}{"type": "long"})
	}
	passHours := func(rounds int64) {
		pgExec(t, `UPDATE lobbies SET story_rounds = story_rounds + $2 WHERE id = $1`, camp, rounds)
	}
	species := func(a, b string) {
		pgExec(t, `UPDATE characters SET species = $2, last_long_rest_story = NULL WHERE id = $1`, chars[0], a)
		pgExec(t, `UPDATE characters SET species = $2, last_long_rest_story = NULL WHERE id = $1`, chars[1], b)
	}

	// N8: the Elf rests first, then the human: 8 hours on the clock, not 4; and the other way round
	for _, order := range [][2]string{{"elf", "human"}, {"human", "elf"}} {
		species(order[0], order[1])
		passHours(30 * 600) // a new day: neither member's last rest stands in the way
		start := clock()
		if c, j := rest(0); c != 200 {
			t.Fatalf("%s rests: %d %v", order[0], c, j)
		}
		if c, j := rest(1); c != 200 {
			t.Fatalf("%s rests: %d %v", order[1], c, j)
		}
		if got := clock() - start; got != 4800 {
			t.Errorf("%s then %s: the party rest moved the clock %d rounds, want 4800 (the longer rest)", order[0], order[1], got)
		}
	}

	// N9: an Elf's next Long Rest waits 16 hours after its 4-hour Trance finished (20 hours from its start), not 24
	species("elf", "human")
	passHours(30 * 600)
	if c, j := rest(0); c != 200 {
		t.Fatalf("the Elf's Trance: %d %v", c, j)
	}
	passHours(16*600 - 1) // one round short of 16 hours after the Trance finished
	if c, j := rest(0); c != 409 || j["error"] != "long_rest_too_soon" {
		t.Errorf("a Long Rest one round before 16 hours after the Trance: %d %v", c, j)
	}
	passHours(1)
	if c, j := rest(0); c != 200 {
		t.Errorf("a Long Rest 16 hours after the Trance finished: %d %v", c, j)
	}

	// N10: a marker written while the clock never moved (and its effects never aged): the next member's rest moves the clock and ages them once
	species("human", "human")
	passHours(30 * 600)
	now := clock()
	pgExec(t, `UPDATE lobbies SET party_rest_kind = 'long', party_rest_from = $2, party_rest_to = $3, party_rest_aged = NULL WHERE id = $1`, camp, now, now+4800)
	var effect int
	// an effect of the campaign that no member's own rest ends (no caster or target among them): only the clock ages it
	if err := db.QueryRow(`INSERT INTO spell_effects (lobby_id, target_id, caster_id, spell, kind, rounds_left) VALUES ($1, 0, 0, 'Test Ward', 'test_ward', 10000) RETURNING id`,
		camp).Scan(&effect); err != nil {
		t.Fatal(err)
	}
	if c, j := rest(1); c != 200 {
		t.Fatalf("the member resting after the failed marker: %d %v", c, j)
	}
	if got := clock() - now; got != 4800 {
		t.Errorf("a party rest caught up after its clock never moved: %d rounds, want 4800", got)
	}
	if left := fresh(`SELECT COALESCE((SELECT rounds_left FROM spell_effects WHERE id = $1), -1)`, effect); left != 10000-4800 {
		t.Errorf("the effect aged to %d rounds left, want %d (once, by the rest)", left, 10000-4800)
	}
	if c, j := rest(0); c != 200 {
		t.Fatalf("a third rest in the same party rest: %d %v", c, j)
	}
	if left := fresh(`SELECT COALESCE((SELECT rounds_left FROM spell_effects WHERE id = $1), -1)`, effect); left != 10000-4800 {
		t.Errorf("another member of the same party rest aged the effect again: %d rounds left", left)
	}
}
