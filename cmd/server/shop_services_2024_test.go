package main

// Inns, taverns and peddlers (owner, Dec 14 2026), and the SRD's food, drink, lodging and hirelings they sell
// (srd_services_2024.go): a service is paid for and puts nothing in the pack; bread, cheese and wine are carried away; every
// name a shop type lists is a real SRD item or service; a peddler's extras change with the story day, an inn's stay its own.

import (
	"fmt"
	"strings"
	"testing"
)

// TestSRDFoodLodgingAndHirelings: the SRD 5.2.1's prices (Equipment, Food, Drink, and Lodging; Hirelings; Tack), split into goods
// to carry and services had on the spot.
func TestSRDFoodLodgingAndHirelings(t *testing.T) {
	goods, services := loadSRDServices()
	price := map[string]float64{}
	for _, r := range goods {
		price["goods "+r.Name] = r.CostGP
	}
	for _, r := range services {
		price["service "+r.Name] = r.CostGP
	}
	want := map[string]float64{
		"goods Bread (loaf)": 0.02, "goods Cheese (wedge)": 0.1, "goods Wine, Common (bottle)": 0.2, "goods Wine, Fine (bottle)": 10,
		"service Ale (mug)":                   0.04,
		"service Inn Stay, Squalid (per day)": 0.07, "service Inn Stay, Poor (per day)": 0.1, "service Inn Stay, Modest (per day)": 0.5,
		"service Inn Stay, Comfortable (per day)": 0.8, "service Inn Stay, Wealthy (per day)": 2, "service Inn Stay, Aristocratic (per day)": 4,
		"service Meal, Squalid": 0.01, "service Meal, Poor": 0.02, "service Meal, Modest": 0.1, "service Meal, Comfortable": 0.2,
		"service Meal, Wealthy": 0.3, "service Meal, Aristocratic": 0.6,
		"service Skilled Hireling (per day)": 2, "service Untrained Hireling (per day)": 0.2, "service Messenger (per mile)": 0.02,
		"service Stabling (per day)": 0.5,
	}
	if len(price) != len(want) {
		t.Errorf("%d goods and services, want %d: %v", len(price), len(want), price)
	}
	for k, gp := range want {
		if got, ok := price[k]; !ok || fmt.Sprintf("%.2f", got) != fmt.Sprintf("%.2f", gp) {
			t.Errorf("%s: %v (found %v), want %v GP", k, got, ok, gp)
		}
	}
	// goods are shop items (carried; the starting shop sells them too); services never are
	if _, ok := findShopItem("Bread (loaf)"); !ok {
		t.Error("Bread (loaf) is not a shop item")
	}
	for _, r := range services {
		if it, ok := findShopItem(r.Name); ok && it.category != "services" {
			t.Errorf("the service %s is a shop item to carry (%s)", r.Name, it.category)
		}
		if !isShopService(r.Name) {
			t.Errorf("%s isn't a service", r.Name)
		}
	}
	for _, it := range shopCatalog() {
		if isShopService(it.row.Name) {
			t.Errorf("shopCatalog holds the service %s", it.row.Name)
		}
	}
}

// TestShopTypeListsNameRealThings: every name a shop type lists (always or sometimes) is an SRD item or service, so a misspelled
// name can't drop out of the stock unseen; the inn, tavern and peddlers sell no armor, magic or scrolls; a peddler's always-stock
// fits its price cap.
func TestShopTypeListsNameRealThings(t *testing.T) {
	known := map[string]shopItem{}
	for _, it := range append(shopCatalog(), shopServices()...) {
		known[itemKey(it.row.Name)] = it
	}
	for _, def := range shopTypes {
		for _, n := range append(append([]string(nil), def.core...), def.sometimes...) {
			it, ok := known[itemKey(n)]
			if !ok {
				t.Errorf("%s lists %q, which is no SRD item or service", def.Key, n)
				continue
			}
			if def.maxGP > 0 && containsKey(def.core, n) && it.row.CostGP > def.maxGP {
				t.Errorf("%s always stocks %s (%s), over its %v GP cap", def.Key, n, it.row.CostText, def.maxGP)
			}
		}
		if def.pick > len(def.sometimes) {
			t.Errorf("%s picks %d of %d", def.Key, def.pick, len(def.sometimes))
		}
	}
	for _, k := range []string{"inn", "tavern", "peddler", "peddler_wagon"} {
		def, ok := shopTypeByKey(k)
		if !ok {
			t.Fatalf("no shop type %s", k)
		}
		if def.potions || def.magic || def.scrolls != "" {
			t.Errorf("%s sells magic or scrolls", k)
		}
		for _, it := range known {
			if def.dealsIn(it) && (it.category == "armor" || (it.category == "weapons" && strings.Contains(fmt.Sprint(it.row.Data["weapon_category"]), "Martial"))) {
				t.Errorf("%s deals in %s (%s)", k, it.row.Name, it.category)
			}
		}
	}
}

// TestShopSometimesPick: a shop has pick of its type's sometimes goods; an inn's are its own every day, a peddler's change with the
// story day (on some day of the first ten) and are the same when asked again on the same day.
func TestShopSometimesPick(t *testing.T) {
	inn, _ := shopTypeByKey("inn")
	peddler, _ := shopTypeByKey("peddler")
	key := func(m map[string]bool) string {
		var out []string
		for _, n := range peddler.sometimes {
			if m[itemKey(n)] {
				out = append(out, n)
			}
		}
		for _, n := range inn.sometimes {
			if m[itemKey(n)] {
				out = append(out, n)
			}
		}
		return strings.Join(out, "|")
	}
	if got := shopSometimes(inn, 7, 1); len(got) != inn.pick {
		t.Errorf("the inn has %d extras, want %d", len(got), inn.pick)
	}
	if key(shopSometimes(inn, 7, 1)) != key(shopSometimes(inn, 7, 9)) {
		t.Error("an inn's extras changed with the day")
	}
	if key(shopSometimes(peddler, 7, 3)) != key(shopSometimes(peddler, 7, 3)) {
		t.Error("a peddler's extras changed within one day")
	}
	changed := false
	for d := 2; d <= 10; d++ {
		if key(shopSometimes(peddler, 7, d)) != key(shopSometimes(peddler, 7, 1)) {
			changed = true
		}
	}
	if !changed {
		t.Error("a peddler's extras were the same on ten days")
	}
}

// TestPostgresInnServicesAndPeddlerStock: through the routes. An inn lists its lodging as a service; buying two nights and a
// loaf takes 1 GP 2 CP and adds only the loaf to the pack; the GM's record names the stay; the inn buys the loaf back. A peddler's
// stock fits its 5 GP cap and its extras are the story day's.
func TestPostgresInnServicesAndPeddlerStock(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "innshop", 1)
	player, char := toks[0], chars[0]
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgExec(t, `UPDATE characters SET gold = 10, silver = 0, copper = 0, electrum = 0, platinum = 0 WHERE id = $1`, char)
	open := func(kind, name string) (string, int) {
		t.Helper()
		c, j := pgCall(t, "POST", base+"/gm/shops", gm, map[string]interface{}{"open": kind, "name": name})
		if c != 200 {
			t.Fatalf("open %s: %d %v", kind, c, j)
		}
		return fmt.Sprintf("%s/shops/%d", base, asInt(j["shop_id"])), asInt(j["shop_id"])
	}
	stock := func(path string) []map[string]interface{} {
		t.Helper()
		c, j := pgCall(t, "GET", fmt.Sprintf("%s?character_id=%d", path, char), player, nil)
		if c != 200 {
			t.Fatalf("stock %s: %d %v", path, c, j)
		}
		var out []map[string]interface{}
		for _, x := range j["items"].([]interface{}) {
			out = append(out, x.(map[string]interface{}))
		}
		return out
	}

	inn, _ := open("inn", "The Wayside")
	var stay, bread map[string]interface{}
	for _, it := range stock(inn) {
		switch it["item"] {
		case "Inn Stay, Modest (per day)":
			stay = it
		case "Bread (loaf)":
			bread = it
		}
	}
	if stay == nil || stay["service"] == nil || stay["price"] != "5 SP" || bread == nil || bread["service"] != nil {
		t.Fatalf("the inn's stay %v and bread %v", stay, bread)
	}
	before := len(inventoryOf(char))
	c, j := pgCall(t, "POST", inn, player, map[string]interface{}{"character_id": char,
		"buy": []map[string]interface{}{{"item": "Inn Stay, Modest (per day)", "quantity": 2}, {"item": "Bread (loaf)"}}})
	if c != 200 || j["paid"] != "1 GP, 2 CP" {
		t.Fatalf("two nights and a loaf: %d %v", c, j)
	}
	if got := walletCP(char); got != 1000-102 {
		t.Errorf("money after paying 1 GP 2 CP from 10 GP: %d CP", got)
	}
	inv := inventoryOf(char)
	if len(inv) != before+1 || !strings.Contains(fmt.Sprint(inv), "Bread (loaf)") || strings.Contains(fmt.Sprint(inv), "Inn Stay") {
		t.Errorf("the pack after buying lodging and bread: %v", inv)
	}
	var rec string
	db.QueryRow(`SELECT description FROM actions WHERE lobby_id = $1 AND action_type = 'shop_purchase' ORDER BY id DESC LIMIT 1`, camp).Scan(&rec)
	if !strings.Contains(rec, "2 x Inn Stay, Modest (per day)") {
		t.Errorf("the GM's record of the purchase: %q", rec)
	}
	var loaf string
	for _, it := range inv {
		if itemStr(it, "name") == "Bread (loaf)" {
			loaf = itemStr(it, "id")
		}
	}
	if c, j := pgCall(t, "POST", inn, player, map[string]interface{}{"character_id": char, "sell": []map[string]interface{}{{"item_id": loaf}}}); c != 200 {
		t.Errorf("the inn buys back its bread: %d %v", c, j)
	}

	ped, id := open("peddler", "Old Hesk")
	def, _ := shopTypeByKey("peddler")
	extras := shopSometimes(def, id, storyDayOf(camp))
	got := map[string]bool{}
	for _, it := range stock(ped) {
		got[itemKey(fmt.Sprint(it["item"]))] = true
		if si, ok := findShopItem(fmt.Sprint(it["item"])); ok && si.row.CostGP > 5 {
			t.Errorf("the peddler sells %s at %s, over 5 GP", it["item"], it["price"])
		}
	}
	for _, n := range def.sometimes {
		if si, ok := findShopItem(n); ok && si.row.CostGP <= 5 && extras[itemKey(n)] != got[itemKey(n)] {
			t.Errorf("%s: today's extra %v, in stock %v", n, extras[itemKey(n)], got[itemKey(n)])
		}
	}
	for _, n := range def.core {
		if !got[itemKey(n)] {
			t.Errorf("the peddler lacks its always-stock %s", n)
		}
	}
}
