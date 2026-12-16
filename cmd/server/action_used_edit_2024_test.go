package main

import "testing"

// TestPostgresEditorsGiveBackTheAction: the GM's update-character and the admin editor write action_used through the action's
// owner (setActionUsedIn), so "action_used": false after an Attack action begun gives the whole action back (the next attack is
// not refused as the action already taken); true marks it spent; an attacks_remaining in the same edit stands; a value that
// isn't true or false changes nothing.
func TestPostgresEditorsGiveBackTheAction(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "actback", 1)
	id := chars[0]
	beginAttack := func() {
		t.Helper()
		if _, err := db.Exec(`UPDATE characters SET action_used = true, attacks_remaining = 1 WHERE id = $1`, id); err != nil {
			t.Fatalf("begin an Attack action: %v", err)
		}
		if use, err := turnSpent(db, id); err != nil || !use.actionTaken() {
			t.Fatalf("the Attack action begun isn't the action taken: %+v %v", use, err)
		}
	}
	taken := func(who string, want bool) {
		t.Helper()
		use, err := turnSpent(db, id)
		if err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		if use.actionTaken() != want {
			t.Errorf("%s: action taken = %v (%+v), want %v", who, use.actionTaken(), use, want)
		}
	}
	gmSet := func(set map[string]interface{}) (int, map[string]interface{}) {
		return pgCall(t, "POST", "/api/gm/update-character", gm, map[string]interface{}{"campaign_id": camp, "character_id": id, "set": set})
	}

	beginAttack()
	if c, j := gmSet(map[string]interface{}{"action_used": false}); c != 200 {
		t.Fatalf("GM gives the action back: %d %v", c, j)
	}
	taken("after the GM gave the action back", false)

	beginAttack()
	if _, err := adminSet("characters", "character", id, map[string]interface{}{"action_used": false}, "test: give the action back"); err != nil {
		t.Fatalf("admin gives the action back: %v", err)
	}
	taken("after the admin gave the action back", false)

	// true marks it spent; an attacks_remaining in the same edit stands, on both editors
	if c, j := gmSet(map[string]interface{}{"action_used": false, "attacks_remaining": 2}); c != 200 {
		t.Fatalf("GM gives the action back with attacks left: %d %v", c, j)
	}
	var left int
	if err := db.QueryRow(`SELECT COALESCE(attacks_remaining, -1) FROM characters WHERE id = $1`, id).Scan(&left); err != nil || left != 2 {
		t.Errorf("GM's attacks_remaining in the same edit: %d %v", left, err)
	}
	if _, err := adminSet("characters", "character", id, map[string]interface{}{"action_used": false, "attacks_remaining": 3}, "test"); err != nil {
		t.Fatalf("admin: %v", err)
	}
	if err := db.QueryRow(`SELECT COALESCE(attacks_remaining, -1) FROM characters WHERE id = $1`, id).Scan(&left); err != nil || left != 3 {
		t.Errorf("admin's attacks_remaining in the same edit: %d %v", left, err)
	}
	if _, err := db.Exec(`UPDATE characters SET attacks_remaining = NULL WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if c, j := gmSet(map[string]interface{}{"action_used": true}); c != 200 {
		t.Fatalf("GM marks the action spent: %d %v", c, j)
	}
	taken("after the GM marked it spent", true)

	// a value that isn't true or false changes nothing
	beginAttack()
	if c, j := gmSet(map[string]interface{}{"action_used": "maybe"}); c != 400 {
		t.Errorf("GM writes action_used \"maybe\": %d %v", c, j)
	}
	if _, err := adminSet("characters", "character", id, map[string]interface{}{"action_used": "maybe"}, "test"); err == nil {
		t.Errorf("admin writes action_used \"maybe\": accepted")
	}
	taken("after the refused writes", true)
	if err := db.QueryRow(`SELECT COALESCE(attacks_remaining, -1) FROM characters WHERE id = $1`, id).Scan(&left); err != nil || left != 1 {
		t.Errorf("a refused write changed attacks_remaining: %d %v", left, err)
	}
}
