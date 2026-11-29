package main

import "testing"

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
	if d, how := adjustMonsterDamage("rakshasa", "Piercing", 9); d != 9 || how != "" {
		t.Errorf("a Piercing hit on a Rakshasa, no Bless: %d %q", d, how)
	}
	if !catalogConditionImmune("vampire-familiar", "charmed") {
		t.Error("the Vampire Familiar's Charmed immunity (filed under damage immunities) isn't read")
	}
}
