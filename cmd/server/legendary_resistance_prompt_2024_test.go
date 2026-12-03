package main

import (
	"strings"
	"testing"
)

// TestPostgresLegendaryResistanceAutoPromptsTheGM: under the "auto" policy a monster keeps Legendary Resistance back from a failed save
// that only deals damage it survives; the GM is told in a private notice (with the uses left and how to spend one), so the choice the
// policy didn't make is still the GM's. A failure with nothing at stake gives no notice.
func TestPostgresLegendaryResistanceAutoPromptsTheGM(t *testing.T) {
	f := reviewConcentrationSetup(t)
	before := legendaryResistanceLeft(f.camp, f.caster)
	notices := func() (out []string) {
		list, err := pendingGMNotices(f.camp)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range list {
			if strings.Contains(n.Text, "Legendary Resistance") {
				out = append(out, n.Text)
			}
		}
		return
	}
	had := len(notices())
	if legendaryResistance(f.camp, f.caster, saveStakes{Damage: 1}) || legendaryResistanceLeft(f.camp, f.caster) != before {
		t.Fatal("auto spent Legendary Resistance on survivable damage")
	}
	got := notices()
	if len(got) != had+1 || !strings.Contains(got[len(got)-1], "/api/gm/legendary-resistance") {
		t.Errorf("no GM prompt for the damage-only failure: %v", got)
	}
	legendaryResistance(f.camp, f.caster, saveStakes{})
	if len(notices()) != had+1 {
		t.Error("a failure with nothing at stake prompted the GM")
	}
}
