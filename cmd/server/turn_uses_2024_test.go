package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// pgNewTurnFor starts a new turn for id in the campaign's fight (its own start time, so a once-a-turn use is free again; no hooks run).
func pgNewTurnFor(t *testing.T, camp, id int) {
	t.Helper()
	pgTurnTo(t, camp, id)
	pgExec(t, `UPDATE combat_state SET turn_started_at = clock_timestamp() WHERE lobby_id = $1`, camp)
}

// TestPostgresOncePerTurnIsAnyTurn: Savage Attacker is "once per turn": used on the character's own turn, it is there again on the
// monster's turn (an Opportunity Attack). Before Dec 3 the use was a column reset only at the start of the character's own turn, so
// it was gone until then.
func TestPostgresOncePerTurnIsAnyTurn(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, monsters := pgFightWith(t, "turn uses", 1)
	char, mon := chars[0], monsters[0]
	pgExec(t, `UPDATE characters SET feats = '["savage_attacker"]' WHERE id = $1`, char)
	pgNewTurnFor(t, camp, char)
	if _, note := savageAttackerReroll(char, "1d8", false, 0, -100); note == "" {
		t.Fatal("control: no Savage Attacker on the character's own turn")
	}
	if _, note := savageAttackerReroll(char, "1d8", false, 0, -100); note != "" {
		t.Error("Savage Attacker twice in one turn")
	}
	pgNewTurnFor(t, camp, mon)
	if _, note := savageAttackerReroll(char, "1d8", false, 0, -100); note == "" {
		t.Error("Savage Attacker (once per turn) is refused on the monster's turn after it was used on the character's own turn")
	}
}

// TestPostgresOwnTurnUseOnlyOnYourTurn: a "once on each of your turns" use (takeOwnTurnUse) is refused on another creature's turn,
// taken once on the character's turn, and free again on its next turn. Out of a fight every use is its own turn.
func TestPostgresOwnTurnUseOnlyOnYourTurn(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, monsters := pgFightWith(t, "own turn uses", 1)
	char, mon := chars[0], monsters[0]
	pgNewTurnFor(t, camp, mon)
	if takeOwnTurnUse(char, useHordeBreaker) {
		t.Error("a once-on-your-turn use was taken on the monster's turn")
	}
	pgNewTurnFor(t, camp, char)
	if !takeOwnTurnUse(char, useHordeBreaker) || takeOwnTurnUse(char, useHordeBreaker) {
		t.Error("not exactly one use on the character's turn")
	}
	if !turnUseTaken(char, useHordeBreaker) {
		t.Error("the use taken isn't seen as taken")
	}
	pgNewTurnFor(t, camp, char) // the character's next turn
	if !takeOwnTurnUse(char, useHordeBreaker) {
		t.Error("the use didn't come back on the character's next turn")
	}
	pgExec(t, `UPDATE combat_state SET active = false WHERE lobby_id = $1`, camp)
	if !takeTurnUse(char, useHordeBreaker) || !takeTurnUse(char, useHordeBreaker) {
		t.Error("out of a fight a once-a-turn use was refused")
	}
}

// TestNoOtherTurnUseStore: a character's once-a-turn use is turn_uses (turn_uses_2024.go), kept in the database against the turn it
// was used on. No map in memory (lost on a restart) and no column reset at the turn's start keeps one.
func TestNoOtherTurnUseStore(t *testing.T) {
	memo := regexp.MustCompile(`^var\s+\w*(Turn|Used|First|turn|used)\w*\s+sync\.Map`)
	// in-memory stores that are not a character's once-a-turn use: a monster's or a companion's, or "until the start of its next turn"
	allowed := map[string]bool{"sgSavedTurn": true, "breathRound": true, "companionMoved": true}
	cols := regexp.MustCompile(`(sneak_attack|horde_breaker|savage_attacker|cleave|nick|stun|frenzy|primal_strike)_used\s*=`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if i := strings.Index(l, "//"); i >= 0 {
				l = l[:i]
			}
			if m := memo.FindString(l); m != "" {
				name := strings.Fields(m)[1]
				if !allowed[name] {
					t.Errorf("%s:%d keeps a once-a-turn use in memory (%s): takeTurnUse / takeOwnTurnUse (turn_uses_2024.go)", f, n+1, name)
				}
			}
			if cols.MatchString(l) && f != "database_init.go" {
				t.Errorf("%s:%d writes a once-a-turn column: takeTurnUse / takeOwnTurnUse (turn_uses_2024.go)", f, n+1)
			}
		}
	}
}

// TestPostgresResistanceOncePerTurnPerCreature: "A creature can benefit from this spell only once per turn" (PHB 2024, Resistance):
// two Resistance spells on one creature (Fire, Cold) reduce damage once a turn, not once each.
func TestPostgresResistanceOncePerTurnPerCreature(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "resistance once", 2)
	a, b := chars[0], chars[1]
	pgExec(t, `UPDATE characters SET concentrating_on = 'Resistance' WHERE id IN ($1, $2)`, a, b)
	addSpellEffect(camp, a, a, "Resistance", "resistance", "fire", 10, "", 0)
	addSpellEffect(camp, a, b, "Resistance", "resistance", "cold", 10, "", 0)
	pgNewTurnFor(t, camp, b)
	if d, _ := resistanceSpellReduction(a, "fire"); d == 0 {
		t.Fatal("control: Resistance reduced nothing")
	}
	if d, _ := resistanceSpellReduction(a, "cold"); d != 0 {
		t.Error("a second Resistance (Cold) reduced damage again in the turn the first (Fire) did")
	}
}
