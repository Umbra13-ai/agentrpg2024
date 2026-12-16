package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestCastingMinutes(t *testing.T) {
	for ct, want := range map[string]int{"1 minute": 1, "10 minutes": 10, "1 hour": 60, "8 hours": 480, "Action": 0, "Bonus Action": 0, "Reaction, which you take when": 0} {
		if got := castingMinutes(ct); got != want {
			t.Errorf("castingMinutes(%q) = %d, want %d", ct, got, want)
		}
	}
}

// SRD-GL-Magic-2/3: in a fight a spell of 1 minute or longer takes the Magic action on each turn of the casting while the caster keeps
// Concentration; if it breaks the spell fails and no slot is spent; on the last turn the spell is cast and its slot spent.
func TestPostgresLongCastingTakesTurns(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "longcast", 1)
	tok, c := toks[0], chars[0]
	sp, ok := spellNamed("identify")
	if !ok || castingMinutes(sp.CastingTime) != 1 {
		t.Skipf("Identify's casting time: %q", sp.CastingTime)
	}
	pgExec(t, `UPDATE characters SET class = 'wizard', subclass = NULL, level = 5, intl = 16, known_spells = '["identify"]'::jsonb, prepared_spells = '["identify"]'::jsonb,
		concentrating_on = NULL, action_used = false, spell_slots_used = '{}'::jsonb, inventory = '[{"name":"Pearl (100 gp)","quantity":3},{"name":"Component Pouch","quantity":1}]'::jsonb WHERE id = $1`, c)
	pgTurnTo(t, camp, c)
	used := func() int {
		_, _, u := castSlot(c, "wizard", 5, 1)
		return u
	}
	cast := func() (int, map[string]interface{}) {
		pgExec(t, `UPDATE characters SET action_used = false WHERE id = $1`, c)
		return pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"character_id": c, "action": "cast", "spell_slug": "identify", "description": "I cast identify on the amulet"})
	}
	next := func() {
		pgExec(t, `UPDATE combat_state SET round_number = round_number + 1 WHERE lobby_id = $1 AND active = true`, camp)
	}
	code, j := cast()
	if code != 200 || !strings.Contains(fmt.Sprint(j["result"]), "You begin casting Identify") || used() != 0 || characterConcentration(c) != "Casting Identify" {
		t.Fatalf("the first turn: %d %v (slots used %d, concentration %q)", code, j, used(), characterConcentration(c))
	}
	if code, j := cast(); code == 200 && j["success"] != false {
		t.Errorf("a second Magic action for it in the same round: %d %v", code, j)
	}
	next()
	if code, j := cast(); code != 200 || !strings.Contains(fmt.Sprint(j["result"]), "turn 2 of 10") {
		t.Errorf("the second turn: %d %v", code, j)
	}
	// Concentration breaks: the spell fails, no slot spent
	pgExec(t, `UPDATE characters SET concentrating_on = NULL WHERE id = $1`, c)
	next()
	if code, j := cast(); code == 200 && j["success"] != false || !strings.Contains(fmt.Sprint(j), "No spell slot was spent") {
		t.Errorf("continuing after the Concentration broke: %d %v", code, j)
	}
	if used() != 0 {
		t.Errorf("a failed casting spent a slot: %d", used())
	}
	// start over, and finish: the last turn casts it and spends the slot
	next()
	cast()
	pgExec(t, `UPDATE long_castings SET turns_done = 9 WHERE character_id = $1`, c)
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d&view=short", c), tok, nil)
	if !strings.Contains(fmt.Sprint(mt["casting_in_progress"]), "Identify") {
		t.Errorf("my-turn doesn't show the casting: %v", mt["casting_in_progress"])
	}
	next()
	code, j = cast()
	if code != 200 || strings.Contains(fmt.Sprint(j["result"]), "keep casting") || used() != 1 {
		t.Errorf("the last turn casts the spell and spends the slot: %d %v (slots used %d)", code, j, used())
	}
	if l, has := loadLongCasting(c); has {
		t.Errorf("the casting is still recorded after it took effect: %+v", l)
	}
}

// pgLongCastingNearlyDone: a casting of slug by charID with one turn left, so the next cast in the fight is the spell itself (a test of a
// spell's effect, not of the casting's turns).
func pgLongCastingNearlyDone(t *testing.T, camp, charID int, slug string) {
	t.Helper()
	sp, ok := spellNamed(slug)
	if !ok {
		t.Fatalf("no spell %q", slug)
	}
	var round int
	db.QueryRow(`SELECT COALESCE(round_number, 1) FROM combat_state WHERE lobby_id = $1 AND active = true`, camp).Scan(&round)
	pgExec(t, `INSERT INTO long_castings (character_id, lobby_id, spell_slug, turns_needed, turns_done, last_round, concentration) VALUES ($1, $2, $3, 2, 1, $4, $5)
		ON CONFLICT (character_id) DO UPDATE SET lobby_id = $2, spell_slug = $3, turns_needed = 2, turns_done = 1, last_round = $4, concentration = $5`,
		charID, camp, slug, round-1, longCastingName(sp))
	pgExec(t, `UPDATE characters SET concentrating_on = $2 WHERE id = $1`, charID, longCastingName(sp))
}
