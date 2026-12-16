package main

// Story-flow plan stage 10: a shop is dormant, open or closed, and has a keeper NPC. Players see and buy only at an open shop; they
// see its keeper's name only once the NPC is met; a keeper change keeps the stock; an NPC who keeps a shop that isn't closed can't be
// deleted; a closed shop stays closed and forgets its keeper when the NPC goes.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestPostgresShopStatesAndKeeper(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "shopstates", 1)
	player, char := toks[0], chars[0]
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	addNPC := func(name, state string) string {
		t.Helper()
		c, j := pgCall(t, "POST", base+"/campaign/npcs", gm, map[string]interface{}{"name": name, "state": state})
		if c != 200 && c != 201 {
			t.Fatalf("NPC %s: %d %v", name, c, j)
		}
		npc, _ := j["npc"].(map[string]interface{})
		return fmt.Sprint(npc["id"])
	}
	shops := func(body map[string]interface{}) (int, map[string]interface{}) {
		return pgCall(t, "POST", base+"/gm/shops", gm, body)
	}
	brenna, tomas := addNPC("Brenna", "prepared"), addNPC("Tomas", "met")
	addNPC("Twin", "met")
	addNPC("Twin", "met")

	// a dormant shop: set up with its keeper, invisible to players, sells nothing
	c, j := shops(map[string]interface{}{"open": "blacksmith", "name": "The Anvil", "state": "dormant", "keeper": "Brenna"})
	if c != 200 || !strings.Contains(fmt.Sprint(j["players_see_it_at"]), "nowhere") {
		t.Fatalf("a dormant shop: %d %v", c, j)
	}
	id := asInt(j["shop_id"])
	shopPath := fmt.Sprintf("%s/shops/%d", base, id)
	if _, l := pgCall(t, "GET", base+"/shops", player, nil); strings.Contains(fmt.Sprint(l["open_shops"]), "The Anvil") {
		t.Errorf("players see a dormant shop: %v", l)
	}
	if c, j := pgCall(t, "GET", fmt.Sprintf("%s?character_id=%d", shopPath, char), player, nil); c != 404 || j["error"] != "shop_not_open" {
		t.Errorf("a dormant shop's stock: %d %v", c, j)
	}
	before := walletCP(char)
	if c, j := pgCall(t, "POST", shopPath, player, map[string]interface{}{"character_id": char, "buy": []map[string]interface{}{{"item": "Dagger"}}}); c != 404 {
		t.Errorf("buying at a dormant shop: %d %v", c, j)
	}
	if walletCP(char) != before {
		t.Errorf("a refused purchase spent money")
	}
	_, g := pgCall(t, "GET", base+"/gm/shops", gm, nil)
	if l := fmt.Sprint(g["shops"]); !strings.Contains(l, "dormant") || !strings.Contains(l, brenna) {
		t.Errorf("the GM's list shows the dormant shop and its keeper: %s", l)
	}
	if strings.Contains(fmt.Sprint(g["open_shops"]), "The Anvil") {
		t.Errorf("the GM's open_shops (as before stage 10) lists only open shops: %v", g["open_shops"])
	}

	// opened: players see it, but not the name of a keeper they haven't met
	if c, j := shops(map[string]interface{}{"shop_id": id, "state": "open"}); c != 200 {
		t.Fatalf("open it: %d %v", c, j)
	}
	view := func() map[string]interface{} {
		t.Helper()
		c, v := pgCall(t, "GET", fmt.Sprintf("%s?character_id=%d", shopPath, char), player, nil)
		if c != 200 {
			t.Fatalf("the open shop: %d %v", c, v)
		}
		return v
	}
	v := view()
	if _, ok := v["keeper"]; ok {
		t.Errorf("the keeper is prepared, not met: the player sees %v", v["keeper"])
	}
	if strings.Contains(fmt.Sprint(v), "Brenna") {
		t.Errorf("a prepared keeper's name reached the player: %v", v)
	}
	if c, j := pgCall(t, "PUT", base+"/campaign/npcs/"+brenna, gm, map[string]interface{}{"state": "met"}); c != 200 {
		t.Fatalf("meet Brenna: %d %v", c, j)
	}
	stock := fmt.Sprint(view()["items"])
	if k := view()["keeper"]; k != "Brenna" {
		t.Errorf("a met keeper's name: %v", k)
	}

	// a keeper change keeps the stock
	if c, j := shops(map[string]interface{}{"shop_id": id, "keeper": tomas}); c != 200 {
		t.Fatalf("a new keeper: %d %v", c, j)
	}
	if v := view(); v["keeper"] != "Tomas" || fmt.Sprint(v["items"]) != stock {
		t.Errorf("after the keeper change: keeper %v, the stock changed %v", v["keeper"], fmt.Sprint(v["items"]) != stock)
	}

	// refusals change nothing
	for _, tc := range []struct {
		body map[string]interface{}
		code int
		err  string
	}{
		{map[string]interface{}{"shop_id": id, "state": "sold"}, 400, "invalid_shop_state"},
		{map[string]interface{}{"shop_id": id, "keeper": "Nobody"}, 400, "npc_not_found"},
		{map[string]interface{}{"shop_id": id, "keeper": "Twin"}, 409, "ambiguous_npc"},
		{map[string]interface{}{"shop_id": id}, 400, "nothing_to_change"},
		{map[string]interface{}{"close": id, "state": "open"}, 400, "invalid_shop_change"},
		{map[string]interface{}{"open": "blacksmith", "state": "closed"}, 400, "invalid_shop_state"},
		{map[string]interface{}{"shop_id": id + 100000, "state": "open"}, 404, "shop_not_open"},
	} {
		if c, j := shops(tc.body); c != tc.code || j["error"] != tc.err {
			t.Errorf("%v: %d %v, want %d %s", tc.body, c, j, tc.code, tc.err)
		}
	}
	if v := view(); v["keeper"] != "Tomas" {
		t.Errorf("a refusal changed the keeper: %v", v["keeper"])
	}

	// a keeper can't be deleted; the old keeper can
	if c, j := pgCall(t, "DELETE", base+"/campaign/npcs/"+tomas, gm, nil); c != 409 || j["error"] != "npc_keeps_a_shop" {
		t.Errorf("deleting a keeper: %d %v", c, j)
	}
	if c, j := pgCall(t, "DELETE", base+"/campaign/npcs/"+brenna, gm, nil); c != 200 {
		t.Errorf("deleting the old keeper: %d %v", c, j)
	}

	// closed stays closed; the NPC can go then, and the shop forgets its keeper
	if c, j := shops(map[string]interface{}{"close": id}); c != 200 {
		t.Fatalf("close: %d %v", c, j)
	}
	if c, j := pgCall(t, "GET", fmt.Sprintf("%s?character_id=%d", shopPath, char), player, nil); c != 404 {
		t.Errorf("a closed shop: %d %v", c, j)
	}
	if c, j := shops(map[string]interface{}{"shop_id": id, "state": "open"}); c != 404 || j["error"] != "shop_not_open" {
		t.Errorf("reopening a closed shop: %d %v", c, j)
	}
	if c, j := pgCall(t, "DELETE", base+"/campaign/npcs/"+tomas, gm, nil); c != 200 {
		t.Errorf("deleting the keeper of a closed shop: %d %v", c, j)
	}
	var keeper string
	if err := db.QueryRow(`SELECT COALESCE(keeper_npc_id, '') FROM campaign_shops WHERE id = $1`, id).Scan(&keeper); err != nil || keeper != "" {
		t.Errorf("the closed shop's keeper after the NPC went: %q %v", keeper, err)
	}

	// the database refuses a keeper that isn't one of the campaign's NPCs, and a delete that would orphan a shop
	if _, err := db.Exec(`UPDATE campaign_shops SET keeper_npc_id = 'npc-none' WHERE id = $1`, id); err == nil {
		t.Errorf("the database took a keeper that isn't an NPC")
	}
	other := addNPC("Osk", "met")
	c, j = shops(map[string]interface{}{"open": "general_store", "keeper": other})
	if c != 200 {
		t.Fatalf("a second shop: %d %v", c, j)
	}
	if _, err := db.Exec(`DELETE FROM campaign_npcs WHERE lobby_id = $1 AND id = $2`, camp, other); err == nil {
		t.Errorf("the database deleted the keeper of an open shop")
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM campaign_shops WHERE id = $1`, asInt(j["shop_id"])).Scan(&n)
	if n != 1 {
		t.Errorf("the shop is gone with its keeper")
	}
}

// TestNoOtherShopWriter: the shop table is written by campaign_shops_2024.go alone (and the migration that made its states).
func TestNoOtherShopWriter(t *testing.T) {
	table := regexp.MustCompile(`(?i)(INSERT\s+INTO|UPDATE|DELETE\s+FROM)\s+campaign_shops\b`)
	allowed := map[string]bool{
		"campaign_shops_2024.go": true,
		"database_init.go":       true, // the schema step that gave the shops closed before their closed state
	}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || allowed[f] {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if table.MatchString(l) {
				t.Errorf("%s:%d writes campaign_shops itself: shops are written by campaign_shops_2024.go", f, n+1)
			}
		}
	}
}
