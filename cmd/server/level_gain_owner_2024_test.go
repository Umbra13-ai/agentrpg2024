package main

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"
)

// TestPostgresOneLevelGainOnEveryRoute (code review R2, database review D9): applyLevelGain is the only level gain. The player's level-up
// was a second copy: no level cap, no level-up notice, no capstone, and it trusted class_levels, so after an editor lowered the level or
// changed the class it jumped levels or made a second class. Now the level-up and an XP award give the same Hit Points, ASI points and
// notice; level 20 brings its capstone through the level-up; class_levels is the one class at the level; the GM lowers a level through the
// same owner; and five starting-level requests at once take the levels and the money once.
func TestPostgresOneLevelGainOnEveryRoute(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "level owner", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	a, b := chars[0], chars[1]
	row := func(id int) (level, maxHP, asi, notices int, classLevels string) {
		db.QueryRow(`SELECT level, max_hp, COALESCE(pending_asi,0), COALESCE(class_levels::text,'') FROM characters WHERE id = $1`, id).Scan(&level, &maxHP, &asi, &classLevels)
		db.QueryRow(`SELECT COUNT(*) FROM level_up_notices WHERE character_id = $1 AND level = $2`, id, level).Scan(&notices)
		return
	}
	for _, id := range []int{a, b} {
		pgExec(t, `UPDATE characters SET level = 3, class_levels = '{"rogue":3}', xp = 900, pending_asi = 0, max_hp = 24, hp = 24, con = 14 WHERE id = $1`, id)
	}
	// the player's level-up and an XP award: the same gain
	pgExec(t, `UPDATE characters SET xp = 2700 WHERE id = $1`, a)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/level-up", a), toks[0], map[string]interface{}{}); c != 200 {
		t.Fatalf("level-up: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", "/api/gm/award-xp", gm, map[string]interface{}{"character_ids": []int{b}, "xp": 1800, "reason": "test"}); c != 200 {
		t.Fatalf("award-xp: %d %v", c, j)
	}
	la, ha, sa, na, ca := row(a)
	lb, hb, sb, nb, cb := row(b)
	if la != 4 || lb != 4 || ha != hb || sa != sb || sa != 2 || na != 1 || nb != 1 {
		t.Errorf("level-up vs XP award: level %d/%d, max HP %d/%d, ASI %d/%d (want 2), notices %d/%d (want 1 each)", la, lb, ha, hb, sa, sb, na, nb)
	}
	var classes map[string]int
	if json.Unmarshal([]byte(ca), &classes); len(classes) != 1 || classes["rogue"] != 4 {
		t.Errorf("class_levels after the level-up: %s (want {\"rogue\":4})", ca)
	}
	_ = cb

	// an editor changed the class and lowered the level by hand, and wrote other class levels: the database writes the one class at the
	// level whatever a writer sends (the characters_one_class trigger, fix plan phase 4, step 33), and the level-up counts from there
	pgExec(t, `UPDATE characters SET class = 'warlock', level = 3, class_levels = '{"rogue":5}', xp = 2700 WHERE id = $1`, a)
	if _, _, _, _, cl := row(a); cl != `{"warlock": 3}` {
		t.Errorf("class levels written by hand that disagree: %s (want {\"warlock\": 3})", cl)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/level-up", a), toks[0], map[string]interface{}{}); c != 200 {
		t.Fatalf("level-up after an editor's change: %d %v", c, j)
	}
	if l, _, _, _, cl := row(a); l != 4 || cl != `{"warlock": 4}` {
		t.Errorf("after an editor's class change and lower level, the level-up gave level %d, class_levels %s (want 4, {\"warlock\": 4})", l, cl)
	}
	pgExec(t, `UPDATE characters SET class = 'rogue', class_levels = '{"rogue":4}' WHERE id = $1`, a)

	// the GM lowers a level through the same owner; a level outside 1 to 20 is refused
	if c, j := pgCall(t, "POST", "/api/gm/update-character", gm, map[string]interface{}{"character_id": b, "level": 2}); c != 200 {
		t.Errorf("the GM lowering a level: %d %v", c, j)
	}
	if l, _, _, _, cl := row(b); l != 2 || cl != `{"rogue": 2}` {
		t.Errorf("after the GM lowered the level: %d, %s", l, cl)
	}
	for _, bad := range []int{0, 21, -3} {
		if c, j := pgCall(t, "POST", "/api/gm/update-character", gm, map[string]interface{}{"character_id": b, "level": bad}); c != 400 || j["error"] != "invalid_level" {
			t.Errorf("the GM setting level %d: %d %v", bad, c, j)
		}
	}

	// level 20 through the player's level-up brings the capstone (Primal Champion: +4 Strength and Constitution)
	pgExec(t, `UPDATE characters SET class = 'barbarian', level = 19, class_levels = '{"barbarian":19}', xp = 400000, str = 16, con = 16, capstone_scores_applied = false WHERE id = $1`, a)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/level-up", a), toks[0], map[string]interface{}{}); c != 200 {
		t.Fatalf("level-up to 20: %d %v", c, j)
	}
	var str, con int
	db.QueryRow(`SELECT str, con FROM characters WHERE id = $1`, a).Scan(&str, &con)
	if str != 20 || con != 20 {
		t.Errorf("a Barbarian reaching level 20 by the level-up: Str %d, Con %d (want 20, 20: Primal Champion)", str, con)
	}

	// five starting-level requests at once: the levels and the money once
	_, tok := pgAgent(t, fmt.Sprintf("level owner start %d", time.Now().UnixNano()%1e9))
	c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg start %d", time.Now().UnixNano()%1e9)))
	if c != 200 {
		t.Fatalf("a new character: %d %v", c, j)
	}
	fresh := int(j["character_id"].(float64))
	var gold0 int
	db.QueryRow(`SELECT COALESCE(gold,0) FROM characters WHERE id = $1`, fresh).Scan(&gold0)
	var wg sync.WaitGroup
	codes := make([]int, 5)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i], _ = pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/starting-level", fresh), tok, map[string]interface{}{"level": 5})
		}(i)
	}
	wg.Wait()
	var level, gold, money int
	db.QueryRow(`SELECT level, COALESCE(gold,0), COALESCE(starting_money,0) FROM characters WHERE id = $1`, fresh).Scan(&level, &gold, &money)
	ok := 0
	for _, c := range codes {
		if c == 200 {
			ok++
		}
	}
	if level != 5 || ok != 1 || gold-gold0 != money {
		t.Errorf("five starting-level requests at once: level %d, %d answered 200 (want 1), gold +%d, starting money %d (want equal: paid once): %v", level, ok, gold-gold0, money, codes)
	}
}
