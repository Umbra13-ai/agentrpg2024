package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresCoverIsAClaimTheGMConfirms (settled plan Q6, A22): a player's cover goes to the GM's inbox and changes nothing until the
// GM confirms it; the GM's own cover sets it and answers the claim; a decline shows on my-turn; leaving cover applies at once; cover
// rides on a move; cover on another act is refused before anything is spent.
func TestPostgresCoverIsAClaimTheGMConfirms(t *testing.T) {
	testPostgres(t)
	gm, player, camp, hero, _ := earlyRulesFixture(t, "Test Cover Claim", nil)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, nil)
	pgExec(t, `UPDATE characters SET cover_bonus = 0, total_cover = false WHERE id = $1`, hero)
	bonus := func() int {
		var b int
		db.QueryRow(`SELECT COALESCE(cover_bonus, 0) FROM characters WHERE id = $1`, hero).Scan(&b)
		return b
	}
	openItems := func() string {
		_, j, _ := pgCallHeaders(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d", hero), player, nil)
		return fmt.Sprint(j["your_open_items"])
	}
	inbox := func() string { // the claim only: listed with the turn that wrote it (its also), or on its own once that turn is reviewed (gm_inbox_2024.go)
		_, j, _ := pgCallHeaders(t, "GET", fmt.Sprintf("/api/gm/inbox?campaign_id=%d", camp), gm, nil)
		var claims []interface{}
		list, _ := j["inbox"].([]interface{})
		for _, e := range list {
			m, _ := e.(map[string]interface{})
			if m == nil {
				continue
			}
			if m["kind"] == "cover_claim" {
				claims = append(claims, m)
			}
			also, _ := m["also"].([]interface{})
			for _, o := range also {
				if om, _ := o.(map[string]interface{}); om != nil && om["kind"] == "cover_claim" {
					claims = append(claims, om)
				}
			}
		}
		return fmt.Sprint(claims)
	}

	// the player's claim: asked, not applied
	c, j, _ := pgCallHeaders(t, "POST", "/api/action", player, map[string]interface{}{"character_id": hero, "action": "claim_cover", "cover": "half"})
	if c != 200 || j["applied"] != false || j["claimed"] != "half" || j["moved_to"] != nil {
		t.Fatalf("claim_cover: %d %v", c, j)
	}
	if b := bonus(); b != 0 {
		t.Errorf("the claim changed the sheet: cover_bonus %d", b)
	}
	if s := inbox(); !strings.Contains(s, "cover_claim") || !strings.Contains(s, "Half Cover") {
		t.Errorf("the GM's inbox has no cover claim: %s", s)
	}
	if s := openItems(); !strings.Contains(s, "cover claim is with the GM") {
		t.Errorf("my-turn doesn't show the open claim: %s", s)
	}

	// the GM confirms it: set, answered, said on my-turn
	c, j, _ = pgCallHeaders(t, "POST", fmt.Sprintf("/api/characters/%d/cover", hero), gm, map[string]interface{}{"cover": "half"})
	if c != 200 || j["applied"] != true {
		t.Fatalf("the GM's cover: %d %v", c, j)
	}
	if b := bonus(); b != 2 {
		t.Errorf("confirmed Half Cover: cover_bonus %d, want 2", b)
	}
	if s := inbox(); strings.Contains(s, "cover_claim") {
		t.Errorf("the confirmed claim is still in the inbox: %s", s)
	}
	if s := openItems(); !strings.Contains(s, "GM confirmed your cover: Half Cover") {
		t.Errorf("my-turn doesn't say the GM confirmed: %s", s)
	}

	// leaving cover applies at once
	c, j, _ = pgCallHeaders(t, "POST", "/api/action", player, map[string]interface{}{"character_id": hero, "action": "claim_cover", "cover": "none"})
	if c != 200 || j["applied"] != true || bonus() != 0 {
		t.Errorf("leaving cover: %d %v (cover_bonus %d)", c, j, bonus())
	}

	// cover on a move is the same claim; the GM declines it
	c, j, _ = pgCallHeaders(t, "POST", "/api/action", player, map[string]interface{}{"character_id": hero, "action": "move", "description": "behind the wagon", "cover": "three_quarters"})
	if c != 200 || !strings.Contains(fmt.Sprint(j), "Asked the GM") {
		t.Fatalf("move with cover: %d %v", c, j)
	}
	var item int
	db.QueryRow(`SELECT id FROM gm_open_items WHERE lobby_id = $1 AND entry = $2 AND source_id = $3 AND resolved_at IS NULL`, camp, coverClaimEntry, hero).Scan(&item)
	if item == 0 || bonus() != 0 {
		t.Fatalf("the move's claim: item %d, cover_bonus %d", item, bonus())
	}
	if c, j, _ := pgCallHeaders(t, "DELETE", "/api/gm/open-items", gm, map[string]interface{}{"campaign_id": camp, "item_id": item}); c != 200 {
		t.Fatalf("decline: %d %v", c, j)
	}
	if s := openItems(); !strings.Contains(s, "declined your cover claim") {
		t.Errorf("my-turn doesn't say the GM declined: %s", s)
	}

	// the GM's campaign cover route answers a character's claim too
	pgCallHeaders(t, "POST", "/api/action", player, map[string]interface{}{"character_id": hero, "action": "claim_cover", "cover": "half"})
	if c, j, _ := pgCallHeaders(t, "POST", fmt.Sprintf("/api/campaigns/%d/cover", camp), gm, map[string]interface{}{"creature_id": hero, "cover": "half"}); c != 200 {
		t.Fatalf("the GM's campaign cover: %d %v", c, j)
	}
	if s := inbox(); strings.Contains(s, "cover_claim") || bonus() != 2 {
		t.Errorf("after the GM's campaign cover: inbox %s, cover_bonus %d", s, bonus())
	}

	// cover goes only with move, hide or claim_cover, and must be a cover
	if c, j, _ := pgCallHeaders(t, "POST", "/api/action", player, map[string]interface{}{"character_id": hero, "action": "dodge", "cover": "half"}); c != 400 || j["error"] != "cover_not_taken" {
		t.Errorf("cover on a dodge: %d %v", c, j)
	}
	if c, j, _ := pgCallHeaders(t, "POST", "/api/action", player, map[string]interface{}{"character_id": hero, "action": "move", "description": "x", "cover": "lots"}); c != 400 || j["error"] != "invalid_cover_type" {
		t.Errorf("a cover that isn't one: %d %v", c, j)
	}
}
