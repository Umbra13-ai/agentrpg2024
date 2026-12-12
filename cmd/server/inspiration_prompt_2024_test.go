package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// SRD-GL-HeroicInspiration-1, owner Dec 6: a player whose character holds Heroic Inspiration sees its own d20 and decides at once: keep it, or
// spend the Heroic Inspiration to reroll; no answer keeps it. The question says the reroll costs the Heroic Inspiration.
func TestPostgresHeroicInspirationAsksAtTheRoll(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "inspire", 1)
	tok, hero, m := toks[0], chars[0], mons[0]
	setMonsterHP(camp, m, 500)
	pgArm(t, hero, `[{"name":"Longsword","quantity":1}]`, "Longsword", "")
	held := func() bool {
		var v bool
		db.QueryRow(`SELECT COALESCE(inspiration, false) FROM characters WHERE id = $1`, hero).Scan(&v)
		return v
	}
	attack := func() (int, map[string]interface{}) {
		pgExec(t, `UPDATE characters SET action_used = false, attacks_remaining = NULL WHERE id = $1`, hero)
		pgTurnTo(t, camp, hero)
		return pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"character_id": hero, "action": "attack", "target_id": m, "description": "longsword"})
	}
	answer := func(id interface{}, a string) (int, map[string]interface{}) {
		return pgCall(t, "POST", "/api/heroic-inspiration", tok, map[string]interface{}{"decision_id": id, "answer": a})
	}
	question := func(j map[string]interface{}) map[string]interface{} {
		q, _ := j["heroic_inspiration_decision"].(map[string]interface{})
		return q
	}

	pgExec(t, `UPDATE characters SET inspiration = true WHERE id = $1`, hero)
	c, j := attack()
	q := question(j)
	if c != 202 || q == nil || !strings.Contains(fmt.Sprint(q["question"]), "spend your Heroic Inspiration to reroll") || !strings.Contains(fmt.Sprint(q["against"]), "AC") {
		t.Fatalf("the attack roll doesn't ask: %d %v", c, j)
	}
	c, j = answer(q["decision_id"], "keep")
	if r := fmt.Sprint(j["result"]); c != 200 || !(strings.Contains(r, "HIT") || strings.Contains(r, "MISS")) || !held() {
		t.Fatalf("keep: %d %v (held %v)", c, j, held())
	}
	// a retried or late answer to a roll already decided changes nothing (code review Dec 10, finding 6: each roll has its own id)
	if c, j = answer(q["decision_id"], "spend_inspiration_reroll"); c != 200 || strings.Contains(fmt.Sprint(j["result"]), "Heroic Inspiration spent") || !held() {
		t.Fatalf("a second answer to the kept roll: %d %v (held %v)", c, j, held())
	}

	c, j = attack()
	if q = question(j); c != 202 || q == nil {
		t.Fatalf("the second attack doesn't ask: %d %v", c, j)
	}
	c, j = answer(q["decision_id"], "spend_inspiration_reroll")
	if c != 200 || !strings.Contains(fmt.Sprint(j["result"]), "Heroic Inspiration spent") || held() {
		t.Fatalf("spend: %d %v (held %v)", c, j, held())
	}

	if c, j = attack(); c != 200 || question(j) != nil { // nothing to spend: no question
		t.Errorf("an attack without Heroic Inspiration: %d %v", c, j)
	}

	// no answer: the roll is kept, and the answer request still returns the action's reply
	defer func(w time.Duration) { inspirationWait = w }(inspirationWait)
	inspirationWait = time.Second
	pgExec(t, `UPDATE characters SET inspiration = true WHERE id = $1`, hero)
	c, j = attack()
	if q = question(j); c != 202 || q == nil {
		t.Fatalf("the third attack doesn't ask: %d %v", c, j)
	}
	time.Sleep(1500 * time.Millisecond)
	c, j = answer(q["decision_id"], "spend_inspiration_reroll")
	if c != 200 || strings.Contains(fmt.Sprint(j["result"]), "Heroic Inspiration spent") || !held() {
		t.Errorf("after the wait the roll is kept and nothing spent: %d %v (held %v)", c, j, held())
	}
}
