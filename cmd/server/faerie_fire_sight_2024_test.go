package main

import (
	"strings"
	"testing"
)

// TestPostgresFaerieFireNeedsAnAttackerWhoSees: "Attack rolls against an affected creature or object have Advantage if the attacker can
// see it" (SRD 5.2.1 Faerie Fire). A Blinded attacker can't see the outlined target, so Faerie Fire gives it nothing and its attack
// keeps the Blinded Disadvantage (before, the two cancelled to a straight roll).
func TestPostgresFaerieFireNeedsAnAttackerWhoSees(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, mons := pgFightWith(t, "faeriesight", 2)
	caster, attacker, monster := chars[0], chars[1], mons[0]
	pgExec(t, `UPDATE characters SET concentrating_on = 'Faerie Fire' WHERE id = $1`, caster)
	addSpellEffect(camp, monster, caster, "Faerie Fire", "faerie_fire", "", 10, "", 0)
	if !outlined(camp, monster) {
		t.Fatal("the monster is not outlined")
	}
	roll := func() (adv, dis string) {
		c := attackCtx{lobby: camp, attacker: attacker, target: monster, name: "Longsword", bonus: 5, melee: true, weapon: true, strength: true}
		a := c.gather()
		return strings.Join(a.Advantage, "; "), strings.Join(a.Disadvantage, "; ")
	}
	if adv, _ := roll(); !strings.Contains(adv, "Faerie Fire") {
		t.Fatalf("an attacker who sees the outlined monster: Advantage %q", adv)
	}
	if r := addCondition(camp, attacker, condAdd{Condition: "blinded", Source: "test"}); r.Err != nil || !r.Added {
		t.Fatalf("Blinded: %+v", r)
	}
	if adv, dis := roll(); strings.Contains(adv, "Faerie Fire") || !strings.Contains(dis, "Blinded") {
		t.Errorf("a Blinded attacker against the outlined monster: Advantage %q, Disadvantage %q", adv, dis)
	}
}
