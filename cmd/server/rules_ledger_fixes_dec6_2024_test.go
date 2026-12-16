package main

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

// SRD-GL-Vulnerability-1 (PHB p.28: Resistance first, then Vulnerability): a Petrified monster with Vulnerability to the damage halves
// it (rounded down) before doubling it (7 becomes 6, not 7); one already resistant isn't halved again (Resistance doesn't stack).
func TestPostgresPetrifiedResistanceBeforeVulnerability(t *testing.T) {
	testPostgres(t)
	_, _, camp, _, mons := pgFightWith(t, "petvuln", 1)
	m := mons[0]
	addCondition(camp, m, condAdd{Condition: "petrified", Source: "test", Force: true})
	if !monsterPetrified(camp, m) {
		t.Fatal("the monster isn't Petrified: the scenario cannot run")
	}
	if d, how := petrifiedDamage(camp, m, 14, "vulnerable"); d != 6 || how != resistantVulnerable { // 7 doubled to 14 by adjustMonsterDamage
		t.Errorf("Petrified and Vulnerable, 7 damage: %d (%s), want 6", d, how)
	}
	if d, how := petrifiedDamage(camp, m, 6, resistantVulnerable); d != 6 || how != resistantVulnerable {
		t.Errorf("Petrified, already resistant and vulnerable: %d (%s), want 6 unchanged", d, how)
	}
	if d, _ := petrifiedDamage(camp, m, 7, ""); d != 3 {
		t.Errorf("Petrified alone, 7 damage: %d, want 3", d)
	}
}

// SRD-GL-Dodge-1 (PHB p.366: the same): a Dodge gives Disadvantage only to an attacker the dodger can see; an Invisible attacker it
// can't see suffers none.
func TestPostgresDodgeOnlyAgainstASeenAttacker(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, mons := pgFightWith(t, "dodgesee", 1)
	hero, m := chars[0], mons[0]
	addCharacterCondition(hero, "dodging")
	dodged := func() bool {
		a := (&attackCtx{lobby: camp, attacker: m, target: hero, bonus: 5, melee: true, weapon: true}).gather()
		return strings.Contains(strings.Join(a.Disadvantage, ";"), "the target is Dodging")
	}
	if !dodged() {
		t.Fatal("a seen attacker against a Dodge: no Disadvantage")
	}
	addCondition(camp, m, condAdd{Condition: "invisible", Source: "test", Force: true})
	if dodged() {
		t.Errorf("an Invisible attacker the dodger can't see still has Disadvantage from the Dodge")
	}
}

// SRD-GL-OpportunityAttacks-2 (PHB p.25: the same): an Opportunity Attack is one melee attack with a weapon or an Unarmed Strike. A
// ranged weapon is refused, and the Reaction and the window stay for a melee attack.
func TestPostgresOpportunityAttackIsMelee(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "oamelee", 1)
	tok, hero, target := toks[0], chars[0], mons[0]
	pgArm(t, hero, `[{"name":"Shortbow","quantity":1},{"name":"Arrows","quantity":20},{"name":"Handaxe","quantity":1}]`, "Shortbow", "")
	pgTurnTo(t, camp, target)
	v, _ := oaWindows.LoadOrStore(oaKey(camp, hero), &sync.Map{})
	v.(*sync.Map).Store(target, true)
	c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "opportunity_attack", "target_id": target, "description": "shortbow"})
	if !strings.Contains(fmt.Sprint(j), "melee attack") {
		t.Fatalf("a shortbow Opportunity Attack: %d %v", c, j)
	}
	var used bool
	db.QueryRow(`SELECT COALESCE(reaction_used, false) FROM characters WHERE id = $1`, hero).Scan(&used)
	if used || !hasOAWindow(camp, hero, target) {
		t.Fatalf("the refused Opportunity Attack spent the Reaction (%v) or the window (%v)", used, hasOAWindow(camp, hero, target))
	}
	pgArm(t, hero, `[{"name":"Shortbow","quantity":1},{"name":"Handaxe","quantity":1}]`, "Handaxe", "")
	c, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "opportunity_attack", "target_id": target, "description": "handaxe"})
	if c != 200 || strings.Contains(fmt.Sprint(j["result"]), "is a ranged attack") {
		t.Errorf("a handaxe Opportunity Attack: %d %v", c, j)
	}
}

// SRD-GL-KnockingOutACreature-3 (PHB p.369: the same): a knocked-out creature stays Unconscious until it regains any Hit Points; other
// Unconscious records (a Sleep spell) are not ended by healing.
func TestPostgresKnockedOutWakesOnHealing(t *testing.T) {
	testPostgres(t)
	_, _, camp, _, mons := pgFightWith(t, "kowake", 1)
	m, other := mons[0], 0
	if len(mons) > 1 {
		other = mons[1]
	}
	unconscious := func(id int) bool {
		for _, r := range loadConditionRecords(camp, id) {
			if r.Condition == "unconscious" {
				return true
			}
		}
		return false
	}
	setMonsterHP(camp, m, 1)
	applyCondition(camp, m, "unconscious", knockedOutSource, 600, "", 0)
	if !unconscious(m) {
		t.Fatal("the knock-out record wasn't set: the scenario cannot run")
	}
	if _, _, err := healMonster(camp, m, 4); err != nil || unconscious(m) {
		t.Errorf("a knocked-out monster that regained Hit Points is still Unconscious (err %v)", err)
	}
	if other != 0 {
		setMonsterHP(camp, other, 1)
		applyCondition(camp, other, "unconscious", "Sleep", 10, "", 0)
		healMonster(camp, other, 4)
		if !unconscious(other) {
			t.Errorf("healing ended an Unconscious that isn't a knock-out")
		}
	}
}

// SRD-GL-Flying-2, FlySpeed-2 (PHB p.367: the same): a flier that becomes Prone or Incapacitated falls (its token lands and it takes the
// fall's damage) unless it can hover (Flying-3: Gaseous Form); on the ground nothing happens.
func TestPostgresFlierFallsWhenProneOrIncapacitated(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, mons := pgFightWith(t, "flyfall", 1)
	hero, m := chars[0], mons[0]
	pgLineMap(t, gm, camp, mapToken{ID: hero, Name: "hero", Position: mapSquare{0, 0}, Size: 1}, mapToken{ID: m, Name: "foe", Position: mapSquare{4, 0}, Size: 1})
	lift := func(feet int) {
		changeBattleMap(camp, func(mp *encounterMap) bool {
			for i := range mp.Tokens {
				if mp.Tokens[i].ID == hero {
					mp.Tokens[i].Altitude = feet
				}
			}
			return true
		})
	}
	altitude := func() int {
		h := -1
		changeBattleMap(camp, func(mp *encounterMap) bool {
			for _, tk := range mp.Tokens {
				if tk.ID == hero {
					h = tk.Altitude
				}
			}
			return false
		})
		return h
	}
	pgExec(t, `UPDATE characters SET hp = 200, max_hp = 200 WHERE id = $1`, hero)
	lift(40)
	r := addCondition(camp, hero, condAdd{Condition: "prone", Source: "test", Force: true})
	var hp int
	db.QueryRow(`SELECT hp FROM characters WHERE id = $1`, hero).Scan(&hp)
	if altitude() != 0 || hp >= 200 || !strings.Contains(fmt.Sprint(r.Notes["fell"]), "falls 40 feet") {
		t.Fatalf("a flier knocked Prone at 40 feet: altitude %d, hp %d, notes %v", altitude(), hp, r.Notes)
	}
	removeConditionsWhere(camp, hero, func(conditionRecord) bool { return true })
	if r := addCondition(camp, hero, condAdd{Condition: "prone", Source: "test", Force: true}); r.Notes["fell"] != nil {
		t.Errorf("Prone on the ground: a fall %v", r.Notes["fell"])
	}
}
