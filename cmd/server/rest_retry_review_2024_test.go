package main

import (
	"fmt"
	"testing"
)

// TestPostgresRestsReview05f7818: the rest problems the outside review of 05f7818 reproduced (Dec 12 2026).
//
//	#9  a Long Rest whose recovery failed can be sent again and finishes (it isn't refused as too soon), with no second 8 hours;
//	#10 a Hit Point Die whose healing failed is not spent;
//	#11 two party members share one Short Rest hour, but the same character resting again (after spending a slot) needs its own hour.
func TestPostgresRestsReview05f7818(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "rest review", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	hero, mate := chars[0], chars[1]
	pgExec(t, `UPDATE characters SET class = 'warlock', level = 3, hp = max_hp, hit_dice_spent = 0, spell_slots_used = '{}'::jsonb,
		class_resources_used = '{}'::jsonb, last_long_rest_story = NULL, short_rest_story = NULL WHERE id = $1`, hero)
	pgExec(t, `UPDATE characters SET hp = max_hp, hit_dice_spent = 0 WHERE id = $1`, mate)
	clock := func() int64 {
		var n int64
		db.QueryRow(`SELECT COALESCE(story_rounds, 0) FROM lobbies WHERE id = $1`, camp).Scan(&n)
		return n
	}
	slotsSpent := func() string {
		var s string
		db.QueryRow(`SELECT COALESCE(spell_slots_used, '{}'::jsonb)::text FROM characters WHERE id = $1`, hero).Scan(&s)
		return s
	}
	shortRest := func(tok string, id int) {
		t.Helper()
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/short-rest", id), tok, map[string]interface{}{"hit_dice": 0}); c != 200 {
			t.Fatalf("Short Rest of %d: %d %v", id, c, j)
		}
	}
	dropHold := func() { db.Exec(`ALTER TABLE characters DROP CONSTRAINT IF EXISTS review_rest_hold`) }
	defer dropHold()

	// #11: the hero rests (one hour), the mate shares that hour, the hero spends a slot and rests again: a second hour
	pgExec(t, `UPDATE characters SET spell_slots_used = '{"2":1}'::jsonb WHERE id = $1`, hero)
	t0 := clock()
	shortRest(toks[0], hero)
	t1 := clock()
	if t1 != t0+600 || slotsSpent() != "{}" {
		t.Fatalf("#11 the first Short Rest: clock %d -> %d, slots %s", t0, t1, slotsSpent())
	}
	shortRest(toks[1], mate)
	if c := clock(); c != t1 {
		t.Errorf("#11 a second party member didn't share the hour: clock %d -> %d", t1, c)
	}
	pgExec(t, `UPDATE characters SET spell_slots_used = '{"2":1}'::jsonb WHERE id = $1`, hero) // a slot spent after the rest
	shortRest(toks[0], hero)
	if c := clock(); c != t1+600 {
		t.Errorf("#11 the same character's second Short Rest cost no time: clock %d -> %d (want %d)", t1, c, t1+600)
	}

	// #10: the healing write fails: the Hit Point Die stays unspent
	pgExec(t, `UPDATE characters SET hp = 1, hit_dice_spent = 0 WHERE id = $1`, hero)
	pgExec(t, fmt.Sprintf(`ALTER TABLE characters ADD CONSTRAINT review_rest_hold CHECK (id <> %d OR hp = 1) NOT VALID`, hero))
	if _, err := rollHitDice(hero, 1); err == nil {
		t.Fatal("#10 the heal should have failed")
	}
	dropHold()
	var spentDice, hp int
	db.QueryRow(`SELECT COALESCE(hit_dice_spent, 0), hp FROM characters WHERE id = $1`, hero).Scan(&spentDice, &hp)
	if spentDice != 0 || hp != 1 {
		t.Errorf("#10 after a failed heal: %d Hit Point Dice spent, %d HP (want 0 and 1)", spentDice, hp)
	}

	// #9: the slot recovery fails part way through a Long Rest; sent again, it finishes, with no second 8 hours
	pgExec(t, `UPDATE characters SET hp = max_hp, spell_slots_used = '{"2":1}'::jsonb, last_long_rest_story = NULL WHERE id = $1`, hero)
	pgExec(t, fmt.Sprintf(`ALTER TABLE characters ADD CONSTRAINT review_rest_hold CHECK (id <> %d OR spell_slots_used <> '{}'::jsonb) NOT VALID`, hero))
	before := clock()
	if c, _ := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", hero), toks[0], map[string]interface{}{}); c < 500 {
		t.Fatalf("#9 the Long Rest should fail on the slot recovery, got %d", c)
	}
	afterFirst := clock()
	dropHold()
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", hero), toks[0], map[string]interface{}{}); c != 200 {
		t.Errorf("#9 the Long Rest sent again: %d %v", c, j)
	}
	if s := slotsSpent(); s != "{}" {
		t.Errorf("#9 after the retried Long Rest the slots spent are %s", s)
	}
	if c := clock(); c != afterFirst {
		t.Errorf("#9 the retry passed time again: clock %d -> %d -> %d", before, afterFirst, c)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", hero), toks[0], map[string]interface{}{}); c != 409 {
		t.Errorf("#9 a third Long Rest right after a finished one: %d %v (want 409, too soon)", c, j)
	}
}
