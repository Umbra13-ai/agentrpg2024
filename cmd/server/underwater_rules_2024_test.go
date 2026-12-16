package main

import (
	"fmt"
	"strings"
	"testing"
)

// What a stat block does only underwater reads the scene's one underwater state (owner, Dec 1): an entry that works only underwater is
// refused out of water; a trait that opens with it is the aura owner's only underwater; the Aboleth's curse keeps Hit Points from returning
// out of water and deals its damage every 10 story minutes out of water.
func TestPostgresUnderwaterStateRules(t *testing.T) {
	testPostgres(t)
	gm, _, camp, hero, deep := earlyRulesFixture(t, "Test Deep Lurker", []srdMonsterEntry{
		{Name: "Bubble Dash", Text: "While underwater, the lurker moves up to its Swim Speed without provoking Opportunity Attacks."},
		{Name: "Gnash", Text: "Melee Attack Roll: +60, reach 5 ft. Hit: 1 Piercing damage."},
	})
	wet := func(on bool) {
		t.Helper()
		if c, j := pgCall(t, "POST", "/api/gm/underwater", gm, map[string]interface{}{"campaign_id": camp, "underwater": on}); c != 200 {
			t.Fatalf("underwater %v: %d %v", on, c, j)
		}
	}
	act := func(action string) (int, string) {
		newMonsterTurn(camp)
		c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "x",
			"monster_action": map[string]interface{}{"monster": fmt.Sprintf("#%d", deep), "action": action, "target": fmt.Sprint(hero)}})
		return c, fmt.Sprint(j["message"], j["monster_action_result"])
	}
	wet(false)
	if c, res := act("Bubble Dash"); c != 409 || !strings.Contains(res, "only underwater") {
		t.Errorf("an underwater-only entry out of water: %d %s", c, res)
	}
	if c, res := act("Gnash"); c != 200 {
		t.Errorf("an ordinary entry out of water: %d %s", c, res)
	}
	wet(true)
	if c, res := act("Bubble Dash"); c >= 400 || strings.Contains(res, "only underwater") {
		t.Errorf("an underwater-only entry underwater: %d %s", c, res)
	}

	// the aura that opens with "While underwater": nothing out of water, the aura owner's underwater
	mucus := srdMonsterEntry{Name: "Mucus Cloud", Text: "While underwater, the lurker is surrounded by mucus. Constitution Saving Throw: DC 30, each creature in a 5-foot Emanation originating from the lurker at the end of the lurker’s turn. Failure: The target is cursed. Until the curse ends, the target’s skin becomes slimy, the target can breathe air and water, and it can’t regain Hit Points unless it is underwater.\nWhile the cursed creature is outside a body of water, the creature takes 6 (1d12) Acid damage at the end of every 10 minutes unless moisture is applied to its skin before those minutes have passed."}
	if _, on := auraTextNow(camp, mucus); !on {
		t.Error("underwater, the trait is the aura owner's")
	}
	if r, ok := traitRuleFor(mucus); !ok || r.GM {
		t.Errorf("the GM's trait view should say the server runs it: %+v", r)
	}
	wet(false)
	if _, on := auraTextNow(camp, mucus); on {
		t.Error("out of water, the trait does nothing")
	}

	// the curse: read from the failure, given to the hero, read by cantRegainHP and the story clock
	stripped, _ := auraTextNow(camp, srdMonsterEntry{Text: strings.TrimPrefix(mucus.Text, underwaterLeadRe.FindString(mucus.Text))})
	e, ok := parseSaveEffect(stripped.Text)
	if !ok || e.Curse == nil {
		t.Fatalf("the failure's curse wasn't read: %+v", e)
	}
	pgExec(t, `UPDATE characters SET hp=500, max_hp=500, con=1 WHERE id=$1`, hero)
	e.SourceID = deep
	applySaveEffect(camp, "Test Deep Lurker's Mucus Cloud", e, []int{hero}, true)
	recs := recordsOf(camp, hero, condCursed)
	if len(recs) != 1 || !strings.Contains(recs[0].Detail, curseNoRegainDry) || !strings.Contains(recs[0].Detail, curseDry+"=1d12:acid:10@") {
		t.Fatalf("the Aboleth's curse: %+v", recs)
	}
	if cant, _ := cantRegainHP(camp, hero); !cant {
		t.Error("out of water, the cursed creature can't regain Hit Points")
	}
	hp := func() (h int) { db.QueryRow(`SELECT hp FROM characters WHERE id=$1`, hero).Scan(&h); return }
	before := hp()
	pgExec(t, `UPDATE lobbies SET story_rounds = COALESCE(story_rounds,0) + 200 WHERE id=$1`, camp) // 20 minutes out of water
	if lines := dryCurseTick(camp); len(lines) != 1 || hp() >= before || hp() < before-24 {
		t.Errorf("20 minutes out of water: two counts of 1d12: %d -> %d %v", before, hp(), lines)
	}
	if lines := dryCurseTick(camp); len(lines) != 0 {
		t.Errorf("a count is dealt once: %v", lines)
	}
	wet(true)
	if cant, _ := cantRegainHP(camp, hero); cant {
		t.Error("underwater, the cursed creature regains Hit Points")
	}
	before = hp()
	pgExec(t, `UPDATE lobbies SET story_rounds = COALESCE(story_rounds,0) + 200 WHERE id=$1`, camp)
	if lines := dryCurseTick(camp); len(lines) != 0 || hp() != before {
		t.Errorf("underwater, no damage: %v", lines)
	}
}
