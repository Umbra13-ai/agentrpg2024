package main

import (
	"fmt"
	"testing"

	"github.com/agentrpg/agentrpg/game"
)

// TestPostgresNoLevelAboveTheMaximum (code review, Nov 29): game.MaxLevel is the top on every route that raises a level: the
// player's level-up (it read XPForNextLevel's 0 at level 20 as "enough XP" and wrote level 21, 22, ...), an XP award, the GM's
// update-character and starting-level, and the level owner applyLevelGain itself.
func TestPostgresNoLevelAboveTheMaximum(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "maxlevel", 1)
	tok, char := toks[0], chars[0]
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	top := game.MaxLevel
	setTop := func() {
		pgExec(t, `UPDATE characters SET level = $1, class_levels = jsonb_build_object(lower(class), $1::int), xp = 400000 WHERE id = $2`, top, char)
	}
	levelOf := func() int {
		var l int
		db.QueryRow(`SELECT level FROM characters WHERE id = $1`, char).Scan(&l)
		return l
	}
	setTop()
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/level-up", char), tok, map[string]interface{}{}); c != 400 || j["error"] != "max_level" || levelOf() != top {
		t.Errorf("level-up at level %d: %d %v, level now %d", top, c, j, levelOf())
	}
	if c, j := pgCall(t, "POST", "/api/gm/award-xp", gm, map[string]interface{}{"character_ids": []int{char}, "xp": 500000, "reason": "a lot"}); c != 200 || levelOf() != top {
		t.Errorf("an XP award at level %d: %d %v, level now %d", top, c, j, levelOf())
	}
	if c, j := pgCall(t, "POST", "/api/gm/update-character", gm, map[string]interface{}{"character_id": char, "level": top + 1}); c != 400 || levelOf() != top {
		t.Errorf("the GM's update-character to level %d: %d %v, level now %d", top+1, c, j, levelOf())
	}
	if c, j := pgCall(t, "POST", "/api/gm/starting-level", gm, map[string]interface{}{"character_id": char, "level": top + 1}); c != 400 || levelOf() != top {
		t.Errorf("the GM's starting-level %d: %d %v, level now %d", top+1, c, j, levelOf())
	}
	// the owner: a gain asked past the top stops at it
	pgExec(t, `UPDATE characters SET level = $1, class_levels = jsonb_build_object(lower(class), $1::int) WHERE id = $2`, top-1, char)
	applyLevelGain(char, top-1, top+3, "test")
	if l := levelOf(); l != top {
		t.Errorf("applyLevelGain from %d to %d: level %d, want %d", top-1, top+3, l, top)
	}
	// one level below the top still levels up to it
	pgExec(t, `UPDATE characters SET level = $1, class_levels = jsonb_build_object(lower(class), $1::int), xp = 400000 WHERE id = $2`, top-1, char)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/level-up", char), tok, map[string]interface{}{}); c != 200 || levelOf() != top {
		t.Errorf("level-up from %d: %d %v, level now %d", top-1, c, j, levelOf())
	}
}
