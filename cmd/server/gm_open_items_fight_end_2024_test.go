package main

import (
	"fmt"
	"testing"
)

// TestPostgresFightEndKeepsOneOfTheSameOpenItem (code review R6): two monsters hand over the same lasting entry on one character, and an
// item of that entry already sits at source 0; the fight's end keeps one open item, answers 200, and the next fight's end answers 200 too.
// The remap collided on gm_open_items_open_once: combat/end answered 500 and every later fight's end in the campaign did as well.
func TestPostgresFightEndKeepsOneOfTheSameOpenItem(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, mons := pgFightWith(t, "open items end", 1)
	char := chars[0]
	item := func(src int) gmHandover {
		return gmHandover{Lobby: camp, Source: src, Targets: []int{char}, Kind: "entry", Entry: "Test Lasting Curse", Title: "Test Lasting Curse on the rogue", Detail: "for 24 hours", EndKind: endNever}
	}
	for _, src := range mons {
		handOverToGM(item(src))
	}
	handOverToGM(item(0)) // one already at source 0, from an earlier fight
	open := func() (n, negative int) {
		db.QueryRow(`SELECT COUNT(*), COUNT(*) FILTER (WHERE source_id < 0) FROM gm_open_items WHERE lobby_id = $1 AND resolved_at IS NULL AND entry = 'Test Lasting Curse'`, camp).Scan(&n, &negative)
		return
	}
	if n, _ := open(); n != 3 {
		t.Fatalf("setup: %d open items (want 3)", n)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{}); c != 200 {
		t.Fatalf("combat/end: %d %v", c, j)
	}
	if n, neg := open(); n != 1 || neg != 0 {
		t.Errorf("after the fight's end: %d open items, %d with the old fight's ids (want 1, 0)", n, neg)
	}
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/start", camp), gm, map[string]interface{}{})
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{{"name": "Second Goblin", "monster_key": "goblin-warrior", "hp": 10}}})
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{}); c != 200 {
		t.Errorf("the second fight's end: %d %v", c, j)
	}
}
