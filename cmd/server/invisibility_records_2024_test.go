package main

import (
	"testing"
)

// TestPostgresGMEndingInvisibilityEndsInvisible: Invisibility keeps two records, the spell effect and the Invisible condition it gives;
// ending the effect (endSpellEffects, the GM's DELETE among its routes) ends the condition too (spellEffectEnds). Before Dec 2 the GM
// ended the spell and the creature stayed Invisible.
func TestPostgresGMEndingInvisibilityEndsInvisible(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "invis end", 1)
	char := chars[0]
	pgExec(t, `UPDATE characters SET concentrating_on = 'Invisibility' WHERE id = $1`, char) // the effect lasts while its caster concentrates
	addSpellEffect(camp, char, char, "Invisibility", "invisibility", "", 600, "", 0)
	addCondition(camp, char, condAdd{Condition: "invisible", Source: "Invisibility", Rounds: 600, Notes: "concentration", CreatedBy: char, Magical: true})
	if !hasCondition(char, "invisible") {
		t.Fatal("control: not Invisible after the cast's two records")
	}
	c, j := pgCall(t, "DELETE", "/api/gm/spell-effect", gm, map[string]interface{}{"campaign_id": camp, "spell": "Invisibility", "target_id": char})
	if c != 200 {
		t.Fatalf("the GM's removal: %d %v", c, j)
	}
	if hasCondition(char, "invisible") {
		t.Error("the GM ended Invisibility and the character is still Invisible")
	}
}

// TestInvisibilityEndsBothRecords: the guard for this owner is spellEffectEnds itself: every end of a spell effect runs it
// (TestNoOtherSpellEffectEnd), and it ends the Invisible condition of castInvisibleKinds.
func TestInvisibilityEndsBothRecords(t *testing.T) {
	for _, k := range []string{"invisibility", "greater_invisibility"} {
		if !castInvisibleKinds[k] {
			t.Errorf("%s is not one of the Invisibility kinds spellEffectEnds ends the condition for", k)
		}
	}
}
