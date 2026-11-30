package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestPostgresStepFortyNine (fix plan phase 5, step 49): my-turn's Speed is the one Speed (code review R25), a weapon corrosion destroys
// leaves the hand in the same save (R28), and the GM toolbox's dice are read strictly (R26).
func TestPostgresStepFortyNine(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "step 49", 1)
	hero := chars[0]
	pgTurnTo(t, camp, hero)

	// R25: a Grappled character's Speed is 0 in my-turn, as the movement owner says
	applyCondition(camp, hero, "grappled", "test", 0, "", 0)
	_, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d", hero), toks[0], nil)
	b, _ := json.Marshal(j)
	var species string
	db.QueryRow(`SELECT COALESCE(species, '') FROM characters WHERE id = $1`, hero).Scan(&species)
	want := characterSpeed(hero, species)
	if !strings.Contains(string(b), fmt.Sprintf(`"movement_speed_ft":%d`, want)) || want != 0 {
		t.Errorf("my-turn's movement_speed_ft is not the one Speed (%d, Grappled): %s", want, string(b)[:min(400, len(b))])
	}

	// R28: a held weapon corrosion destroys leaves the hand
	pgExec(t, `UPDATE characters SET equipped_main_hand = 'Longsword', inventory = '[{"id":"ls1","name":"Longsword","quantity":1,"location":"held","corrosion":4}]'::jsonb WHERE id = $1`, hero)
	if _, destroyed, err := corrodeItem(hero, "Longsword", "weapon"); err != nil || !destroyed {
		t.Fatalf("corrosion from 4 to 5: destroyed %v, %v", destroyed, err)
	}
	var hand string
	db.QueryRow(`SELECT COALESCE(equipped_main_hand, '') FROM characters WHERE id = $1`, hero).Scan(&hand)
	if hand != "" {
		t.Errorf("the destroyed Longsword stays in the hand: %q", hand)
	}

	// R26: the toolbox's psychic damage refuses dice it can't read
	if c, j := pgCall(t, "POST", "/api/gm/mental-stress", gm, map[string]interface{}{"campaign_id": camp, "target_id": hero, "dc": 12, "damage": "2d10x"}); c != 400 || j["error"] != "invalid_dice" {
		t.Errorf("mental stress with dice it can't read: %d %v (want 400 invalid_dice)", c, j)
	}
}
