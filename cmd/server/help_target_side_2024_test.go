package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPostgresHelpNeverDistractsAnAlly: Marigold's case (campaign 1, rounds 130 and 131, Dec 14 2026). Outside a fight, a Help that named
// a party ally (by target_id, or by name in "target", which resolves to the same id) was taken as Assist an Attack Roll on the ally
// ("you distract Brisa"), so attacks against the ally had Advantage. The attack form distracts "an enemy within 5 feet of you" (SRD 5.2.1
// Rules Glossary, Help; PHB 2024 p.369): it is refused for a creature on the party's side (a character, a creature the GM recorded
// Friendly) in a fight or out of one, and for any creature outside a fight, spending nothing and recording no effect; the ally form
// still works out of a fight, and a hostile monster in the fight can still be distracted.
func TestPostgresHelpNeverDistractsAnAlly(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "help ally", 2)
	tok, marigold, brisa, foe := toks[0], chars[0], chars[1], mons[0]
	var brisaName string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, brisa).Scan(&brisaName)
	pgExec(t, `UPDATE characters SET skill_proficiencies = 'stealth' WHERE id = $1`, marigold)
	has := func(id int, kind string) bool {
		for _, k := range combatEffectNames(camp, id) {
			if k == kind {
				return true
			}
		}
		return false
	}
	actionUsed := func() bool {
		var b bool
		db.QueryRow(`SELECT COALESCE(action_used, false) FROM characters WHERE id = $1`, marigold).Scan(&b)
		return b
	}
	inFight := true
	act := func(body map[string]interface{}) (int, map[string]interface{}) {
		t.Helper()
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false WHERE id = $1`, marigold)
		if inFight {
			pgTurnTo(t, camp, marigold)
		}
		return pgCall(t, "POST", "/api/action", tok, body)
	}
	refused := func(label string, body map[string]interface{}, want string) {
		t.Helper()
		c, j := act(body)
		if c != 409 || j["error"] != "action_refused" || !strings.Contains(fmt.Sprint(j["result"]), want) || !strings.Contains(fmt.Sprint(j["result"]), "target_character_id") {
			t.Errorf("%s: want 409 action_refused saying %q and how to help an ally, got %d %v", label, want, c, j)
		}
		if has(brisa, "assisted") {
			t.Errorf("%s: attacks against the ally %s now have Advantage", label, brisaName)
		}
		if inFight && actionUsed() {
			t.Errorf("%s: the Action was spent", label)
		}
	}

	refused("in a fight, target_id = the ally", map[string]interface{}{"action": "help", "target_id": brisa}, "is on your side")
	refused("in a fight, target = the ally's name", map[string]interface{}{"action": "help", "target": brisaName}, "is on your side")
	if err := setAttitude(db, camp, attitudeTarget{Key: fmt.Sprintf("id:%d", foe), Name: "foe"}, "friendly"); err != nil {
		t.Fatal(err)
	}
	refused("in a fight, a creature the GM recorded Friendly", map[string]interface{}{"action": "help", "target_id": foe}, "is on your side")
	if has(foe, "assisted") {
		t.Error("a Friendly creature was distracted")
	}
	if err := setAttitude(db, camp, attitudeTarget{Key: fmt.Sprintf("id:%d", foe), Name: "foe"}, "hostile"); err != nil {
		t.Fatal(err)
	}
	if c, j := act(map[string]interface{}{"action": "help", "target_id": foe}); c != 200 || !has(foe, "assisted") {
		t.Errorf("Help against a hostile monster in the fight: %d %v (assisted: %v)", c, j, has(foe, "assisted"))
	}

	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{}); c != 200 {
		t.Fatalf("end the fight: %d %v", c, j)
	}
	inFight = false
	if c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The road is quiet again."}); c != 200 {
		t.Fatalf("narrate a new beat: %d %v", c, j)
	}
	refused("outside a fight, target_id = the ally (Marigold's request)", map[string]interface{}{"action": "help", "target_id": brisa, "description": "I help Brisa"}, "is on your side")
	refused("outside a fight, target = the ally's name", map[string]interface{}{"action": "help", "target": brisaName, "description": "I help Brisa"}, "is on your side")
	if c, j := act(map[string]interface{}{"action": "help", "target_character_id": brisa, "description": "I help her move quietly: Stealth"}); c != 200 || !has(brisa, "assisted_check:stealth") {
		t.Errorf("outside a fight, the ally form: %d %v (effects on the ally: %v)", c, j, combatEffectNames(camp, brisa))
	}
	if has(brisa, "assisted") {
		t.Errorf("the ally form put the attack form's effect on %s", brisaName)
	}
}

// TestNoOtherHelpDistraction: Help's Assist an Attack Roll effect ("assisted") is recorded only where Help resolves, a character's
// (help_2024.go) and a companion's (companions_2024.go), and each of those files checks the creature with helpDistractTarget first: a
// second path that records it would let an ally be distracted again.
func TestNoOtherHelpDistraction(t *testing.T) {
	where := map[string]bool{"help_2024.go": true, "companions_2024.go": true}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		src := string(b)
		for n, l := range strings.Split(src, "\n") {
			if !strings.HasPrefix(strings.TrimSpace(l), "//") && strings.Contains(l, `"assisted")`) && !where[f] {
				t.Errorf("%s:%d records Help's distraction itself: go through helpAction or a companion's Help (helpDistractTarget)", f, n+1)
			}
		}
		if where[f] && !strings.Contains(src, "helpDistractTarget(") {
			t.Errorf("%s records Help's distraction without helpDistractTarget", f)
		}
	}
}
