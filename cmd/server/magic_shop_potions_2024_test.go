package main

// The magic shop sells Potions of Healing; the other potions are the alchemist's (campaign_shops_2024.go, stockFor). The rule's
// comment stood over an empty if from Nov 13 to Dec 14 2026, so the magic shop sold every potion (found by the shop audit).

import (
	"fmt"
	"strings"
	"testing"
)

func TestPostgresMagicShopSellsOnlyHealingPotions(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "magicpotions", 1)
	player, char := toks[0], chars[0]
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	potions := func(kind string) []string {
		t.Helper()
		c, j := pgCall(t, "POST", base+"/gm/shops", gm, map[string]interface{}{"open": kind, "name": kind, "level_range": "17-20", "stock_per_rarity": -1})
		if c != 200 {
			t.Fatalf("open %s: %d %v", kind, c, j)
		}
		c, s := pgCall(t, "GET", fmt.Sprintf("%s/shops/%d?character_id=%d", base, asInt(j["shop_id"]), char), player, nil)
		if c != 200 {
			t.Fatalf("%s's stock: %d %v", kind, c, s)
		}
		var out []string
		for _, x := range s["items"].([]interface{}) {
			if it := x.(map[string]interface{}); it["magic_item_type"] == "Potion" {
				out = append(out, fmt.Sprint(it["item"]))
			}
		}
		return out
	}
	magic := potions("magic_shop")
	if len(magic) == 0 {
		t.Fatal("the magic shop sells no Potion of Healing")
	}
	for _, p := range magic {
		if !strings.Contains(p, "Healing") {
			t.Errorf("the magic shop sells %s", p)
		}
	}
	other := false
	for _, p := range potions("alchemist") {
		other = other || !strings.Contains(p, "Healing")
	}
	if !other {
		t.Error("the alchemist sells no potion but Healing")
	}
}
