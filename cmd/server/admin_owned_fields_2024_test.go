package main

import (
	"fmt"
	"testing"
)

// TestPostgresAdminEditorUsesTheOwners (database review D9): the admin editor writes a character's level through setCharacterLevel and its
// class through setCharacterClass, and a campaign's level range through newLevelRange, its seats with at least 1 and its status as one of
// its own statuses. Written raw before: a lowered level made the next level-up jump, a class change made a second class, and a range
// "10-3", no seats or a deleted campaign marked active were stored.
func TestPostgresAdminEditorUsesTheOwners(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "admin owners", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	char := chars[0]
	pgExec(t, `UPDATE characters SET level = 5, class_levels = '{"rogue":5}', subclass = NULL, xp = 6500 WHERE id = $1`, char)
	read := func() (level int, class, classLevels string) {
		db.QueryRow(`SELECT level, class, class_levels::text FROM characters WHERE id = $1`, char).Scan(&level, &class, &classLevels)
		return
	}
	if _, err := adminSet("characters", "character", char, map[string]interface{}{"level": float64(3)}, "test"); err != nil {
		t.Fatalf("admin lowering the level: %v", err)
	}
	if l, _, cl := read(); l != 3 || cl != `{"rogue": 3}` {
		t.Errorf("after the admin lowered the level: %d %s (want 3, {\"rogue\": 3})", l, cl)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/level-up", char), toks[0], map[string]interface{}{}); c != 200 {
		t.Fatalf("the level-up after it: %d %v", c, j)
	}
	if l, _, _ := read(); l != 4 {
		t.Errorf("the level-up after the admin lowered to 3 gave level %d (want 4)", l)
	}
	for _, bad := range []float64{0, 21, -3} {
		if _, err := adminSet("characters", "character", char, map[string]interface{}{"level": bad}, "test"); err == nil {
			t.Errorf("the admin setting level %v was accepted", bad)
		}
	}
	pgExec(t, `UPDATE characters SET subclass = 'thief' WHERE id = $1`, char)
	if _, err := adminSet("characters", "character", char, map[string]interface{}{"class": "warlock"}, "test"); err == nil {
		t.Errorf("a class change with a subclass set was accepted")
	}
	pgExec(t, `UPDATE characters SET subclass = NULL WHERE id = $1`, char)
	if _, err := adminSet("characters", "character", char, map[string]interface{}{"class": "warlock"}, "test"); err != nil {
		t.Fatalf("a class change: %v", err)
	}
	if l, c, cl := read(); c != "warlock" || cl != fmt.Sprintf(`{"warlock": %d}`, l) {
		t.Errorf("after the admin's class change: class %q, class_levels %s (want warlock at level %d)", c, cl, l)
	}

	// a campaign: its level range, seats (1 to 6 with the schedule off too: fix plan phase 4, step 33) and status
	pgExec(t, `UPDATE lobbies SET schedule_state = 'off' WHERE id = $1`, camp)
	for name, set := range map[string]map[string]interface{}{
		"a range 10-3":     {"min_level": float64(10), "max_level": float64(3)},
		"a level 25":       {"max_level": float64(25)},
		"no seats":         {"max_players": float64(0)},
		"seven seats":      {"max_players": float64(7)},
		"a made-up status": {"status": "paused-forever"},
	} {
		if _, err := adminSet("lobbies", "campaign", camp, set, "test"); err == nil {
			t.Errorf("the admin storing %s was accepted", name)
		}
	}
	if _, err := adminSet("lobbies", "campaign", camp, map[string]interface{}{"min_level": float64(2), "max_level": float64(6)}, "test"); err != nil {
		t.Errorf("a good range: %v", err)
	}
	var lo, hi, party int // the minimum follows the party's lowest level (followPartyLevel; the owner, Dec 14 2026)
	db.QueryRow(`SELECT l.min_level, l.max_level, COALESCE((SELECT MIN(c.level) FROM characters c WHERE c.lobby_id = l.id AND c.deleted_at IS NULL), 0)
		FROM lobbies l WHERE l.id = $1`, camp).Scan(&lo, &hi, &party)
	if want := max(2, party); lo != want || hi != 6 {
		t.Errorf("the range stored: %d-%d (want %d-6: 2, or the party's lowest level %d)", lo, hi, want, party)
	}
	pgExec(t, `UPDATE lobbies SET deleted_at = NOW() WHERE id = $1`, camp)
	if _, err := adminSet("lobbies", "campaign", camp, map[string]interface{}{"status": "active"}, "test"); err == nil {
		t.Errorf("a deleted campaign was set active")
	}
	pgExec(t, `UPDATE lobbies SET deleted_at = NULL WHERE id = $1`, camp)
}

// TestPostgresClassLevelsAreWrittenWithTheClass (fix plan phase 4, step 33, D9): a new character's class levels are written with its row, and
// every later level and class change writes them in the same statement, so the characters_one_class check never refuses the server's own
// writes (a character was created with '{}' and the levels followed in a second statement).
func TestPostgresClassLevelsAreWrittenWithTheClass(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "class levels player")
	_, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Class Levels Rogue %d", testStamp())))
	id := int(j["character_id"].(float64))
	var cl string
	db.QueryRow(`SELECT class_levels::text FROM characters WHERE id = $1`, id).Scan(&cl)
	if cl != `{"rogue": 1}` {
		t.Errorf("a new character's class levels: %s (want {\"rogue\": 1})", cl)
	}
	pgExec(t, `UPDATE characters SET xp = 300 WHERE id = $1`, id)
	pgFinish(t, tok, id)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/level-up", id), tok, map[string]interface{}{}); c != 200 {
		t.Fatalf("level-up: %d %v", c, j)
	}
	db.QueryRow(`SELECT class_levels::text FROM characters WHERE id = $1`, id).Scan(&cl)
	if cl != `{"rogue": 2}` {
		t.Errorf("after the level-up: %s (want {\"rogue\": 2})", cl)
	}
}
