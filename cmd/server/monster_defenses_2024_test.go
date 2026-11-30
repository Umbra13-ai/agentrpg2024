package main

import (
	"fmt"
	"strings"
	"testing"
)

// R14: every item of the 330 stat blocks' damage defenses is an exact damage type, a rules condition, or a gated clause of the list below;
// a gated clause is never applied to every hit, and a condition misfiled under damage immunities is a condition immunity.
func TestMonsterDefensesReadEverySRDStatBlock(t *testing.T) {
	gated := map[string]bool{
		"damage type chosen for the draconic origin trait below":                              true, // Half-Dragon: the chosen type
		"piercing damage from weapons wielded by creatures under the effect of a bless spell": true, // Rakshasa
	}
	for _, m := range srdMonsters2024() {
		for field, line := range map[string]string{"immunities": m.DmgImmune, "resistances": m.Resistances, "vulnerabilities": m.Vulnerable} {
			types, conds := readDefenses(line)
			for _, e := range types {
				if e.Gate != "" && !gated[e.Gate] {
					t.Errorf("%s %s: an unknown gated clause %q", m.Name, field, e.Gate)
				}
			}
			if len(conds) > 0 && !(m.Name == "Vampire Familiar" && field == "immunities") {
				t.Errorf("%s %s: conditions in a damage field: %v", m.Name, field, conds)
			}
		}
	}
	if defendsAgainst("Piercing damage from weapons wielded by creatures under the effect of a Bless spell", "Piercing") {
		t.Error("the Rakshasa's Bless-gated vulnerability reads as every Piercing hit")
	}
	if !defendsAgainst("Cold, Necrotic", "Cold") || !defendsAgainst("Bludgeoning, Piercing, Slashing", "piercing") {
		t.Error("a plain list or a capitalized type was missed")
	}
}

func TestPostgresMonsterDefensesOnTheRoutes(t *testing.T) {
	testPostgres(t)
	if d, how := adjustMonsterDamage(monsterAt{Key: "rakshasa"}, "Piercing", 9); d != 9 || how != "" {
		t.Errorf("a Piercing hit on a Rakshasa, no Bless: %d %q", d, how)
	}
	if !catalogConditionImmune("vampire-familiar", "charmed") {
		t.Error("the Vampire Familiar's Charmed immunity (filed under damage immunities) isn't read")
	}
}

// R14: damage that may meet a gated defense is dealt as plain damage and the GM is told (a notice, once a round), never the player.
func TestPostgresGatedDefenseToldToTheGM(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "gated defense", 1)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{
		{"name": "Test Rakshasa", "monster_key": "rakshasa", "hp": 500, "ac": 1}}}); c != 200 {
		t.Fatalf("add: %d %v", c, j)
	}
	id := monsterIDsByKeyOrName(camp, "Test Rakshasa")[0]
	pgExec(t, `DELETE FROM gm_notices WHERE lobby_id = $1`, camp)
	if h, ok := hurtMonster(camp, id, 10, "piercing", false); !ok || h.Before-h.After != 10 {
		t.Fatalf("10 Piercing on a Rakshasa: %+v %v", h, ok)
	}
	hurtMonster(camp, id, 10, "piercing", false) // the same round: told once
	var n int
	var text string
	db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(text),'') FROM gm_notices WHERE lobby_id = $1 AND text LIKE '%dealt as plain damage%'`, camp).Scan(&n, &text)
	if n != 1 || !strings.Contains(text, "bless spell") {
		t.Errorf("the GM's notices: %d %q", n, text)
	}
}
