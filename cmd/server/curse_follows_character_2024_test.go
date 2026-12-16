package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresCurseFollowsItsCharacter: a curse put on a character outside a campaign (attuning to a cursed item) follows it into the
// campaign it joins: the GM lists it, Remove Curse there ends it, and attuning again makes no second row; a monster's curse ends with its
// fight (fix plan phase 4, step 38: D12).
func TestPostgresCurseFollowsItsCharacter(t *testing.T) {
	testPostgres(t)
	gm, _, camp, hero, mid := earlyRulesFixture(t, "Test Curse Ogre", nil)
	// the curse goes on while the character is in no campaign
	pgExec(t, `UPDATE characters SET lobby_id = NULL WHERE id = $1`, hero)
	attuneCurse(hero, "Shield of Missile Attraction")
	attuneCurse(hero, "Shield of Missile Attraction") // attuning again
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM curses WHERE target_id = $1`, hero).Scan(&n)
	if n != 1 {
		t.Fatalf("%d curse rows after attuning twice, want 1", n)
	}
	pgExec(t, `UPDATE characters SET lobby_id = $1 WHERE id = $2`, camp, hero)
	if got := cursesOf(camp, hero); len(got) != 1 {
		t.Fatalf("the campaign doesn't see the character's curse: %v", got)
	}
	c, j := pgCall(t, "GET", fmt.Sprintf("/api/gm/curse?campaign_id=%d", camp), gm, nil)
	if c != 200 || !strings.Contains(fmt.Sprint(j["curses"]), missileAttractionSource) {
		t.Errorf("the GM's list: %d %v", c, j)
	}
	if out := endCursesBySpell(camp, "remove-curse", []int{hero}); !strings.Contains(out, "end") {
		t.Errorf("Remove Curse: %q", out)
	}
	db.QueryRow(`SELECT COUNT(*) FROM curses WHERE target_id = $1`, hero).Scan(&n)
	if n != 0 {
		t.Errorf("%d curse rows after Remove Curse", n)
	}
	// a monster's curse: the campaign's while its fight lasts, gone with the fight
	if c, j := pgCall(t, "POST", "/api/gm/curse", gm, map[string]interface{}{"campaign_id": camp, "target_id": mid, "description": "test hex", "source": "test"}); c != 200 {
		t.Fatalf("curse the monster: %d %v", c, j)
	}
	if got := cursesOf(camp, mid); len(got) != 1 {
		t.Fatalf("the monster's curse: %v", got)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{}); c != 200 {
		t.Fatalf("combat/end: %d %v", c, j)
	}
	if got := cursesOf(camp, mid); len(got) != 0 {
		t.Errorf("a monster's curse outlived its fight: %v", got)
	}
	// a curse id of another campaign's creature isn't this GM's to lift
	if c, _ := pgCall(t, "POST", "/api/gm/curse", gm, map[string]interface{}{"campaign_id": camp, "curse_id": 987654321, "remove": true}); c != 404 {
		t.Errorf("lifting an unknown curse: %d", c)
	}
}
