package main

// Shops the DM opens in a campaign (Nov 13). The owner: the DM makes shops available when the characters are in a town: a blacksmith,
// an alchemist, a magic shop, a leatherworker ... and a level 10 character doesn't see the same stock as a level 1.
//
// DM:      GET  /api/gm/shops?campaign_id=N                       the shop types and the campaign's open shops
//          POST /api/campaigns/{id}/gm/shops {"open": "blacksmith", "name": "Hammer and Tongs", "level_range": "auto"}
//               options: price_percent (100 = SRD prices), firearms (true: muskets and pistols), legendary (magic shop),
//               stock_per_rarity (magic shop: how many items of each rarity it has; 0 = all)
//          POST /api/campaigns/{id}/gm/shops {"close": shop_id}
//          POST /api/campaigns/{id}/gm/shops {"shop_id": N, "state": "dormant" | "open" | "closed", "keeper": "<NPC id or name>"}
// A shop is dormant, open or closed (story-flow plan stage 10). Players see only the open ones: a dormant shop (set up, not trading
// yet, or shut for the night) shows no stock and sells nothing; a closed one is gone. Its keeper is one of the campaign's NPCs
// (npc_store_2024.go): players see the keeper's name once the NPC is met. A keeper change keeps the stock (made from the shop's id)
// and leaves the old keeper's promises with the old keeper (world facts). An NPC who keeps a shop that isn't closed can't be deleted.
// The writers of campaign_shops are here (TestNoOtherShopWriter).
// Players: GET  /api/campaigns/{id}/shops                           the open shops
//          GET  /api/campaigns/{id}/shops/{shop_id}?character_id=C  what it sells to this character, with prices
//          POST /api/campaigns/{id}/shops/{shop_id} {"character_id": C, "buy": [{"item": ..., "quantity": 1, "base": ..., "variant": ..., "spell": ...}]}
//
// Stock by level (the SRD's tiers of play, 1-4, 5-10, 11-16, 17-20): the shop shows each character the stock of that character's
// tier, unless the DM fixes a level_range. Ordinary goods: up to 75 GP an item at tier 1 (a village or town), everything from
// tier 2. Magic items by rarity (SRD: common items in towns, uncommon and rare in cities, rarer ones in wondrous places): tier 1
// Common, tier 2 up to Uncommon, tier 3 up to Rare, tier 4 up to Very Rare; Legendary only when the DM allows it. Spell Scrolls:
// cantrip and level 1 at tier 1, up to level 3 at tier 2, 5 at tier 3, 7 at tier 4.
// Prices: the SRD's equipment costs; magic items by the SRD's Magic Item Rarities and Values table (Common 100 GP, Uncommon 400,
// Rare 4,000, Very Rare 40,000, Legendary 200,000), half for a consumable, plus the cost of the armor or weapon it is made from;
// a Spell Scroll at twice its scribing cost.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// ---------------------------------------------------------------- the SRD's "Varies" items, by variant

func shopVariantRows() []catalogRow {
	mk := func(cat, name, cost string, gp float64) catalogRow {
		return catalogRow{Category: cat, Slug: itemSlug(name), Name: name, Source: "SRD 5.2.1", CostText: cost, CostGP: gp, Data: map[string]interface{}{}}
	}
	return []catalogRow{
		mk("gear", "Arcane Focus, Crystal", "10 GP", 10), mk("gear", "Arcane Focus, Orb", "20 GP", 20), mk("gear", "Arcane Focus, Rod", "10 GP", 10),
		mk("gear", "Arcane Focus, Staff", "5 GP", 5), mk("gear", "Arcane Focus, Wand", "10 GP", 10),
		mk("gear", "Druidic Focus, Sprig of Mistletoe", "1 GP", 1), mk("gear", "Druidic Focus, Wooden Staff", "5 GP", 5), mk("gear", "Druidic Focus, Yew Wand", "10 GP", 10),
		mk("gear", "Holy Symbol, Amulet", "5 GP", 5), mk("gear", "Holy Symbol, Emblem", "5 GP", 5), mk("gear", "Holy Symbol, Reliquary", "5 GP", 5),
		mk("tool", "Bagpipes", "30 GP", 30), mk("tool", "Drum", "6 GP", 6), mk("tool", "Dulcimer", "25 GP", 25), mk("tool", "Flute", "2 GP", 2),
		mk("tool", "Horn", "3 GP", 3), mk("tool", "Lute", "35 GP", 35), mk("tool", "Lyre", "30 GP", 30), mk("tool", "Pan Flute", "12 GP", 12),
		mk("tool", "Shawm", "2 GP", 2), mk("tool", "Viol", "30 GP", 30),
		mk("tool", "Dice Set", "1 SP", 0.1), mk("tool", "Dragonchess Set", "1 GP", 1), mk("tool", "Playing Card Set", "5 SP", 0.5), mk("tool", "Three-Dragon Ante Set", "1 GP", 1),
		mk("gear", "Spellbook", "50 GP", 50), // Adventuring Gear (SRD 5.2.1): missing from the equipment data, so a Wizard couldn't buy one (Nov 14 review)
	}
}

// focusKindOf: the kind of focus a bought kit's item is, as an inventory item is read (itemFocusKinds, spell_focus.go): one kind, or ""
// when it is no focus or works for any class.
func focusKindOf(name string) string {
	kinds := itemFocusKinds(map[string]interface{}{"name": name})
	if len(kinds) == 0 || kinds[0] == "any" {
		return ""
	}
	return kinds[0]
}

// ---------------------------------------------------------------- shop types

type shopTypeDef struct {
	Key, Name, Sells string
	ordinary         func(it shopItem) bool // which ordinary goods it stocks, always, by a rule
	core             []string               // goods and services (shopServices) it stocks always, by name
	potions, magic   bool                   // magic potions; all magic items
	scrolls          string                 // "" or the class list its Spell Scrolls come from
	// sometimes: goods and services some shops of the type stock: each shop has pick of them (the inn by the road and the
	// one in town differ). With daily, the pick changes every story day (a peddler's pack); without, it is the shop's own.
	sometimes []string
	pick      int
	daily     bool
	maxGP     float64 // 0, or the dearest item it carries (a peddler's pack holds cheap, light things)
}

// stocksAlways: the type has the item in every shop of it (its rule or its core list), whatever its price cap.
func (d shopTypeDef) stocksAlways(it shopItem) bool {
	return (d.ordinary != nil && d.ordinary(it)) || containsKey(d.core, it.row.Name)
}

// dealsIn: the type trades in the item: it stocks it always or sometimes, under its price cap. A shop buys what its type deals
// in (shop_selling_2024.go).
func (d shopTypeDef) dealsIn(it shopItem) bool {
	return (d.stocksAlways(it) || containsKey(d.sometimes, it.row.Name)) && (d.maxGP == 0 || it.row.CostGP <= d.maxGP)
}

// containsKey: names holds the name, as itemKey reads names.
func containsKey(names []string, name string) bool {
	for _, n := range names {
		if itemKey(n) == itemKey(name) {
			return true
		}
	}
	return false
}

// Inns, taverns and peddlers (owner, Dec 14 2026: "add the inn, tavern and peddler shop types", from research of D&D shops and
// historical inns, taverns and peddlers: research/shop-inventories-inn-tavern-peddler.md in the coder's folder). Every item is
// the SRD's. An inn sells beds, meals and the traveler's basics; a tavern drink, food, games and hired hands; a peddler's pack
// small cheap things up to 5 GP, a wagon bulkier ones up to 25 GP. None sells weapons for war, armor or magic.
var (
	innStays = []string{"Inn Stay, Squalid (per day)", "Inn Stay, Poor (per day)", "Inn Stay, Modest (per day)",
		"Inn Stay, Comfortable (per day)", "Inn Stay, Wealthy (per day)", "Inn Stay, Aristocratic (per day)"}
	innMeals = []string{"Meal, Squalid", "Meal, Poor", "Meal, Modest", "Meal, Comfortable", "Meal, Wealthy", "Meal, Aristocratic"}
	packCore = []string{"String", "Candle", "Tinderbox", "Torch", "Pouch", "Sack", "Flask", "Vial", "Ink Pen", "Parchment",
		"Signal Whistle", "Dice Set", "Messenger (per mile)"}
	packSometimes = []string{"Clothes, Traveler’s", "Robe", "Blanket", "Paper", "Playing Card Set", "Perfume", "Mirror", "Oil",
		"Holy Symbol, Amulet", "Druidic Focus, Sprig of Mistletoe", "Flute", "Horn", "Shawm", "Herbalism Kit", "Dagger", "Sling",
		"Bullets, Sling", "Map"}
)

func gearIn(names ...string) func(it shopItem) bool {
	set := map[string]bool{}
	for _, n := range names {
		set[itemKey(n)] = true
	}
	return func(it shopItem) bool { return set[itemKey(it.row.Name)] }
}

func anyOf(fs ...func(it shopItem) bool) func(it shopItem) bool {
	return func(it shopItem) bool {
		for _, f := range fs {
			if f(it) {
				return true
			}
		}
		return false
	}
}

func armorType(it shopItem) string {
	s, _ := it.row.Data["armor_type"].(string)
	return strings.ToLower(s)
}
func weaponKind(it shopItem) string {
	s, _ := it.row.Data["type"].(string)
	return strings.ToLower(s)
}

var leatherGoods = gearIn("Backpack", "Pouch", "Quiver", "Case, Crossbow Bolt", "Case, Map or Scroll", "Waterskin", "Sling", "Whip", "Saddle, Riding",
	"Saddle, Military", "Saddle, Exotic", "Leatherworker’s Tools", "Cobbler’s Tools", "Blanket", "Bedroll")

var shopTypes = []shopTypeDef{
	{Key: "blacksmith", Name: "Blacksmith", Sells: "Melee and thrown weapons, metal armor and Shields, iron goods and Smith's Tools.",
		ordinary: anyOf(func(it shopItem) bool {
			return it.category == "weapons" && weaponKind(it) == "melee" && it.row.Name != "Whip"
		}, func(it shopItem) bool {
			return it.category == "armor" && (armorType(it) == "medium" || armorType(it) == "heavy" || armorType(it) == "shield") && it.row.Name != "Hide Armor"
		}, gearIn("Chain", "Manacles", "Spikes, Iron", "Pot, Iron", "Lock", "Crowbar", "Grappling Hook", "Shovel", "Hunting Trap", "Caltrops",
			"Ball Bearings", "Smith’s Tools", "Ram, Portable", "Block and Tackle"))},
	{Key: "leatherworker", Name: "Leatherworker", Sells: "Light armor and Hide Armor, packs, pouches, quivers, cases, saddles, slings and whips.",
		ordinary: anyOf(func(it shopItem) bool {
			return it.category == "armor" && (armorType(it) == "light" || it.row.Name == "Hide Armor")
		}, leatherGoods)},
	{Key: "bowyer", Name: "Bowyer and Fletcher", Sells: "Bows, crossbows, blowguns, darts and slings, ammunition, quivers and cases.",
		ordinary: anyOf(func(it shopItem) bool {
			return it.category == "weapons" && (weaponKind(it) == "ranged" || it.row.Name == "Dart")
		}, func(it shopItem) bool { return it.category == "ammunition" }, gearIn("Quiver", "Case, Crossbow Bolt", "Woodcarver’s Tools"))},
	{Key: "general_store", Name: "General Store", Sells: "Adventuring gear: packs, rations, rope, light, camping and climbing gear, clothes, containers, writing supplies.",
		ordinary: func(it shopItem) bool {
			if it.category != "gear" {
				return false
			}
			switch {
			case strings.Contains(it.row.Name, "Focus"), strings.HasPrefix(it.row.Name, "Holy"), it.row.Name == "Acid", it.row.Name == "Alchemist’s Fire",
				it.row.Name == "Antitoxin", it.row.Name == "Poison, Basic", it.row.Name == "Potion of Healing", strings.HasPrefix(it.row.Name, "Spell Scroll"),
				it.row.Name == "Component Pouch", it.row.Name == "Healer’s Kit", it.row.Name == "Spyglass", it.row.Name == "Magnifying Glass":
				return false
			}
			return true
		}},
	{Key: "alchemist", Name: "Alchemist and Herbalist", Sells: "Acid, Alchemist's Fire, Antitoxin, oils and poisons, vials and flasks, Druidic Focuses, alchemy and herbalism kits, and potions (magic potions by level).",
		ordinary: gearIn("Acid", "Alchemist’s Fire", "Antitoxin", "Poison, Basic", "Oil", "Perfume", "Vial", "Flask", "Bottle, Glass", "Component Pouch",
			"Alchemist’s Supplies", "Herbalism Kit", "Poisoner’s Kit", "Brewer’s Supplies", "Glassblower’s Tools",
			"Druidic Focus, Sprig of Mistletoe", "Druidic Focus, Wooden Staff", "Druidic Focus, Yew Wand"),
		potions: true},
	{Key: "temple", Name: "Temple", Sells: "Holy Water, Holy Symbols, Healer's Kits, candles and prayer books, Potions of Healing, and Cleric Spell Scrolls by level.",
		ordinary: gearIn("Holy Water", "Healer’s Kit", "Holy Symbol, Amulet", "Holy Symbol, Emblem", "Holy Symbol, Reliquary", "Candle", "Book", "Priest’s Pack",
			"Potion of Healing", "Robe"),
		scrolls: "cleric"},
	{Key: "craftsman", Name: "Craftsman's Guild", Sells: "Artisan's tools, musical instruments, gaming sets and specialist kits.",
		ordinary: func(it shopItem) bool { return it.category == "tools" && !strings.Contains(it.row.Name, "Poisoner") }},
	{Key: "stable", Name: "Stable", Sells: "Mounts, saddles, feed and stabling, carts, wagons and other land vehicles.",
		ordinary: func(it shopItem) bool {
			if it.category == "mounts" || it.row.Name == stablingRow {
				return true
			}
			return it.category == "vehicles" && !containsStr([]string{"Airship", "Galley", "Keelboat", "Longship", "Rowboat", "Sailing Ship", "Warship"}, it.row.Name)
		}},
	{Key: "shipwright", Name: "Shipwright", Sells: "Boats and ships.",
		ordinary: func(it shopItem) bool {
			return it.category == "vehicles" && containsStr([]string{"Airship", "Galley", "Keelboat", "Longship", "Rowboat", "Sailing Ship", "Warship"}, it.row.Name)
		}},
	{Key: "magic_shop", Name: "Magic Shop", Sells: "Magic items by rarity for the buyer's level, Arcane Focuses, Component Pouches, and Wizard Spell Scrolls by level.",
		ordinary: gearIn("Arcane Focus, Crystal", "Arcane Focus, Orb", "Arcane Focus, Rod", "Arcane Focus, Staff", "Arcane Focus, Wand", "Component Pouch",
			"Book", "Ink", "Ink Pen", "Parchment", "Paper", "Magnifying Glass", "Spyglass"),
		potions: true, magic: true, scrolls: "wizard"},
	{Key: "inn", Name: "Inn", Sells: "A night's lodging and meals by lifestyle, ale, wine, bread and cheese, stabling and feed, a messenger or a hand for the day, and the traveler's basics: candles, torches, oil, rations, waterskins and blankets.",
		core: append(append([]string{"Ale (mug)", "Bread (loaf)", "Cheese (wedge)", "Wine, Common (bottle)", stablingRow, "Feed (per day)",
			"Messenger (per mile)", "Untrained Hireling (per day)", "Candle", "Torch", "Oil", "Tinderbox", "Rations", "Waterskin", "Flask", "Jug",
			"Blanket"}, innStays...), innMeals...),
		sometimes: []string{"Wine, Fine (bottle)", "Skilled Hireling (per day)", "Lamp", "Bedroll", "Sack", "Basket", "Pouch", "Barrel",
			"Pot, Iron", "Dice Set", "Playing Card Set", "Paper", "Ink", "Ink Pen", "Healer’s Kit", "Saddle, Riding", "Mule"},
		pick: 4},
	{Key: "tavern", Name: "Tavern", Sells: "Ale and wine, bread, cheese and meals, dice and cards, and the hired hands and messengers found there.",
		core: []string{"Ale (mug)", "Wine, Common (bottle)", "Bread (loaf)", "Cheese (wedge)", "Meal, Poor", "Meal, Modest",
			"Untrained Hireling (per day)", "Skilled Hireling (per day)", "Messenger (per mile)", "Dice Set", "Playing Card Set", "Jug", "Flask", "Candle"},
		sometimes: []string{"Wine, Fine (bottle)", "Meal, Squalid", "Meal, Comfortable", "Meal, Wealthy", "Inn Stay, Squalid (per day)",
			"Inn Stay, Poor (per day)", stablingRow, "Feed (per day)", "Dragonchess Set", "Three-Dragon Ante Set", "Torch", "Barrel",
			"Bottle, Glass", "Rations", "Flute", "Drum", "Horn", "Shawm", "Brewer’s Supplies", "Map"},
		pick: 4},
	{Key: "peddler", Name: "Peddler (pack)", Sells: "Small, cheap things from a pack, up to 5 GP each: string, candles, pouches, flasks, writing things, trinkets, and a few others that change from day to day.",
		core: packCore, sometimes: packSometimes, pick: 5, daily: true, maxGP: 5},
	{Key: "peddler_wagon", Name: "Peddler (wagon)", Sells: "A wagon of household and travel goods up to 25 GP each: rope, pots, buckets, lamps, blankets, rations, clothes and packs, and a changing pick of tools, ironmongery, cloth and oddments.",
		core: append([]string{"Rope", "Pot, Iron", "Bucket", "Jug", "Basket", "Barrel", "Lamp", "Lantern, Hooded", "Oil", "Blanket",
			"Bedroll", "Clothes, Traveler’s", "Rations", "Waterskin", "Backpack", "Feed (per day)"}, packCore...),
		sometimes: append([]string{"Shovel", "Crowbar", "Chain", "Spikes, Iron", "Hunting Trap", "Lock", "Bell", "Sickle", "Handaxe", "Light Hammer",
			"Clothes, Fine", "Costume", "Tent", "Weaver’s Tools", "Bottle, Glass", "Chest", "Cook’s Utensils", "Potter’s Tools",
			"Woodcarver’s Tools", "Leatherworker’s Tools", "Cobbler’s Tools", "Healer’s Kit", "Explorer’s Pack", "Case, Map or Scroll", "Ladder",
			"Pole", "Mule", "Saddle, Riding", "Spear", "Shortbow", "Arrows", "Quiver", "Net", "Book", "Drum", "Dragonchess Set",
			"Three-Dragon Ante Set"}, packSometimes...),
		pick: 8, daily: true, maxGP: 25},
}

// shopSometimes: which of the type's sometimes goods this shop has (on story day day, for a daily type): pick of them, the same
// every time it is asked, ordered by a hash of the shop and the name (like the magic shop's stock).
func shopSometimes(def shopTypeDef, shopID, day int) map[string]bool {
	if def.pick <= 0 {
		return nil
	}
	seed := strconv.Itoa(shopID)
	if def.daily {
		seed += "/" + strconv.Itoa(day)
	}
	names := append([]string(nil), def.sometimes...)
	sort.Slice(names, func(i, j int) bool { return stableHash(seed, names[i]) < stableHash(seed, names[j]) })
	out := map[string]bool{}
	for i := 0; i < len(names) && i < def.pick; i++ {
		out[itemKey(names[i])] = true
	}
	return out
}

func shopTypeByKey(k string) (shopTypeDef, bool) {
	for _, t := range shopTypes {
		if t.Key == strings.ToLower(strings.TrimSpace(k)) {
			return t, true
		}
	}
	return shopTypeDef{}, false
}

// ---------------------------------------------------------------- tiers

func tierOfLevel(l int) int {
	switch {
	case l >= 17:
		return 4
	case l >= 11:
		return 3
	case l >= 5:
		return 2
	}
	return 1
}

var tierRanges = map[int]string{1: "levels 1-4", 2: "levels 5-10", 3: "levels 11-16", 4: "levels 17-20"}
var shopRarityOrder = []string{"Common", "Uncommon", "Rare", "Very Rare", "Legendary"}
var rarityValueGP = map[string]int{"Common": 100, "Uncommon": 400, "Rare": 4000, "Very Rare": 40000, "Legendary": 200000}

// maxScrollLevel: the highest spell scroll a shop of the tier sells, from the SRD's Spell Scroll rarities (level 6-8 Very Rare): the
// tier's rarities decide it (rules validation, Dec 5: tier 4 stopped at 7 though it sells Very Rare items).
var maxScrollLevel = map[int]int{1: 1, 2: 3, 3: 5, 4: 8}

func rarityAllowed(r string, tier int, legendary bool) bool {
	i := map[string]int{"Common": 1, "Uncommon": 2, "Rare": 3, "Very Rare": 4, "Legendary": 5}[r]
	if i == 5 {
		return legendary && tier == 4
	}
	return i > 0 && i <= tier
}

// ---------------------------------------------------------------- magic items for sale

type magicOffer struct {
	Name, Short, Rarity, Type, Description string // Name: the SRD's name ("Weapon, +1, +2, or +3"); Short: without the variants ("Weapon")
	ValueGP                                int    // the rarity value (halved for a consumable), without a base item
	Consumable, Attunement                 bool
	Bases                                  []string // the weapon or armor it can be made from ([] = none needed)
	Variants                               []string // "+1", "+2", "+3" when it comes in those
}

var plusVariants = regexp.MustCompile(`,\s*\+1,\s*\+2,\s*or\s*\+3`)
var baseList = regexp.MustCompile(`^(Weapon|Armor) \((.+)\)$`)

func magicBasesFor(itemType string) []string {
	m := baseList.FindStringSubmatch(itemType)
	if m == nil {
		return nil
	}
	inner := m[2]
	var out []string
	switch {
	case strings.HasPrefix(inner, "Any"):
		for _, it := range shopCatalog() {
			if m[1] == "Weapon" && it.category == "weapons" {
				if strings.Contains(inner, "Melee") && weaponKind(it) != "melee" {
					continue
				}
				if strings.Contains(inner, "Ammunition") {
					continue
				}
				out = append(out, it.row.Name)
			}
			if m[1] == "Armor" && it.category == "armor" && it.row.Name != "Shield" {
				if strings.Contains(inner, "Medium or Heavy") && armorType(it) == "light" || strings.Contains(inner, "Except Hide") && it.row.Name == "Hide Armor" {
					continue
				}
				out = append(out, it.row.Name)
			}
		}
		if strings.Contains(inner, "Ammunition") {
			for _, it := range shopCatalog() {
				if it.category == "ammunition" {
					out = append(out, it.row.Name)
				}
			}
		}
	default:
		for _, p := range regexp.MustCompile(`,\s*(?:or\s+)?|\s+or\s+`).Split(inner, -1) {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

var magicOffersOnce sync.Once
var magicOffersList []magicOffer

func magicOffers() []magicOffer {
	magicOffersOnce.Do(func() {
		for _, r := range magicItemRows() {
			rar, _ := r.Data["rarity"].(string)
			typ, _ := r.Data["item_type"].(string)
			desc, _ := r.Data["description"].(string)
			att, _ := r.Data["requires_attunement"].(bool)
			o := magicOffer{Name: r.Name, Rarity: rar, Type: typ, Description: desc, Attunement: att}
			o.Consumable = typ == "Potion" || strings.Contains(typ, "Ammunition")
			if r.Name == "Potions of Healing" { // the four Potions of Healing (SRD: Common, Uncommon, Rare, Very Rare)
				for i, n := range []string{"Potion of Healing", "Potion of Greater Healing", "Potion of Superior Healing", "Potion of Supreme Healing"} {
					magicOffersList = append(magicOffersList, magicOffer{Name: n, Rarity: shopRarityOrder[i], Type: "Potion", Description: desc, Consumable: true, ValueGP: rarityValueGP[shopRarityOrder[i]] / 2})
				}
				continue
			}
			if rar == "Rarity Varies" || rar == "Artifact" || r.Name == "Spell Scroll" {
				continue // their rarity depends on a variant the SRD names item by item; the DM gives those
			}
			o.Short = r.Name
			if plusVariants.MatchString(r.Name) {
				o.Short = strings.TrimSpace(plusVariants.ReplaceAllString(r.Name, ""))
				o.Variants = []string{"+1", "+2", "+3"}
			}
			o.Bases = magicBasesFor(typ)
			if strings.Contains(typ, "Shield") {
				o.Bases = []string{"Shield"}
			}
			o.ValueGP = rarityValueGP[rar]
			if o.Consumable {
				o.ValueGP /= 2
			}
			magicOffersList = append(magicOffersList, o)
		}
	})
	return magicOffersList
}

// variantRarity: +1 is the item's own rarity, each + one rarity higher.
func variantRarity(base, variant string) string {
	i := 0
	for j, r := range shopRarityOrder {
		if r == base {
			i = j
		}
	}
	i += map[string]int{"+1": 0, "+2": 1, "+3": 2}[variant]
	if i >= len(shopRarityOrder) {
		i = len(shopRarityOrder) - 1
	}
	return shopRarityOrder[i]
}

// ---------------------------------------------------------------- the campaign's shops

type campaignShop struct {
	ID, Lobby  int
	Type, Name string
	Options    shopOptions
	State      string // dormant, open or closed
	KeeperID   string // the campaign NPC who keeps it ("" none)
}

// The shop states.
const (
	shopStateDormant = "dormant"
	shopStateOpen    = "open"
	shopStateClosed  = "closed"
)

const shopColumns = `id, lobby_id, shop_type, name, options, state, COALESCE(keeper_npc_id, '')`

func scanShop(sc interface{ Scan(...interface{}) error }) (campaignShop, error) {
	var s campaignShop
	var raw []byte
	if err := sc.Scan(&s.ID, &s.Lobby, &s.Type, &s.Name, &raw, &s.State, &s.KeeperID); err != nil {
		return s, err
	}
	json.Unmarshal(raw, &s.Options)
	return s, nil
}

type shopOptions struct {
	LevelRange     string `json:"level_range,omitempty"`      // "auto" (each buyer's tier) or "1-4", "5-10", "11-16", "17-20"
	PricePercent   int    `json:"price_percent,omitempty"`    // 100 = SRD prices
	Firearms       bool   `json:"firearms,omitempty"`         // true: the shop also sells firearms
	Legendary      bool   `json:"legendary,omitempty"`        // true: a magic shop may stock Legendary items
	StockPerRarity int    `json:"stock_per_rarity,omitempty"` // magic shop; 0 = 8; -1 = all
}

// loadShop: an open shop of the campaign (players trade only with an open one).
func loadShop(lobby, id int) (*campaignShop, bool) {
	s, err := scanShop(db.QueryRow(`SELECT `+shopColumns+` FROM campaign_shops WHERE id = $1 AND lobby_id = $2 AND state = 'open'`, id, lobby))
	if err != nil {
		return nil, false
	}
	return &s, true
}

// openShops: the campaign's open shops, what players see.
func openShops(lobby int) []campaignShop {
	return shopsIn(lobby, `state = 'open'`)
}

// gmShops: the campaign's shops that aren't closed, dormant ones too: what the GM sees.
func gmShops(lobby int) []campaignShop {
	return shopsIn(lobby, `state <> 'closed'`)
}

func shopsIn(lobby int, cond string) []campaignShop {
	rows, err := db.Query(`SELECT `+shopColumns+` FROM campaign_shops WHERE lobby_id = $1 AND `+cond+` ORDER BY id`, lobby)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []campaignShop
	for rows.Next() {
		if s, err := scanShop(rows); err == nil {
			out = append(out, s)
		}
	}
	return out
}

// changeShop: a shop's state and keeper, the GM's change (nil: unchanged; keeper "": none). A closed shop stays closed. found false:
// no shop of the campaign with that id that isn't closed.
func changeShop(ex execer, lobby, id int, state, keeper *string) (found bool, err error) {
	res, err := ex.Exec(`UPDATE campaign_shops SET
			state = COALESCE($3, state),
			closed_at = CASE WHEN COALESCE($3, state) = 'closed' THEN COALESCE(closed_at, NOW()) ELSE NULL END,
			keeper_npc_id = CASE WHEN $4::text IS NULL THEN keeper_npc_id ELSE NULLIF($4, '') END
		WHERE id = $1 AND lobby_id = $2 AND state <> 'closed'`, id, lobby, state, keeper)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// shopKeptBy: a shop that isn't closed whose keeper is the NPC ("" for none): the NPC can't be deleted while it keeps one.
func shopKeptBy(q rowQuerier, lobby int, npcID string) (string, error) {
	var name string
	err := q.QueryRow(`SELECT name FROM campaign_shops WHERE lobby_id = $1 AND keeper_npc_id = $2 AND state <> 'closed' ORDER BY id LIMIT 1`, lobby, npcID).Scan(&name)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return name, err
}

// releaseClosedShopKeeper: the closed shops the NPC kept forget their keeper (the NPC is being deleted).
func releaseClosedShopKeeper(ex execer, lobby int, npcID string) error {
	_, err := ex.Exec(`UPDATE campaign_shops SET keeper_npc_id = NULL WHERE lobby_id = $1 AND keeper_npc_id = $2 AND state = 'closed'`, lobby, npcID)
	return err
}

// shopKeeperNPC: the campaign NPC a GM's keeper names (its id or one name); a refusal the GM reads when there is none or the name
// is shared.
func shopKeeperNPC(lobby int, who string) (npcID string, code int, refusal map[string]interface{}, err error) {
	npcs, err := campaignNPCs(db, lobby, false)
	if err != nil {
		return "", 0, nil, err
	}
	n, found, nerr := npcNamed(npcs, who)
	var amb errAmbiguousNPC
	switch {
	case errors.As(nerr, &amb):
		return "", http.StatusConflict, map[string]interface{}{"error": "ambiguous_npc", "message": amb.Error() + " Nothing was changed.", "npc_ids": amb.IDs}, nil
	case !found:
		return "", http.StatusBadRequest, map[string]interface{}{"error": "npc_not_found", "message": fmt.Sprintf("keeper %q is not one of the campaign's NPCs (GET /api/campaigns/%d/campaign/npcs lists them; add one, or pick one from the NPC catalog). Nothing was changed.", who, lobby)}, nil
	}
	return n.ID, 0, nil, nil
}

func (s *campaignShop) tierFor(level int) int {
	switch s.Options.LevelRange {
	case "1-4":
		return 1
	case "5-10":
		return 2
	case "11-16":
		return 3
	case "17-20":
		return 4
	}
	return tierOfLevel(level)
}

func (s *campaignShop) priceCP(gp float64) int {
	p := s.Options.PricePercent
	if p <= 0 {
		p = 100
	}
	return int(gp*float64(p) + 0.5) // gp * 100 cp * p / 100
}

// stableHash picks the same magic stock for a shop every time (it changes only when the DM opens a new shop).
func stableHash(parts ...string) uint32 {
	h := fnv.New32a()
	for _, p := range parts {
		h.Write([]byte(p))
	}
	return h.Sum32()
}

// shopEntry is one thing a shop sells to one character.
type shopEntry struct {
	view    map[string]interface{}
	kind    string // ordinary, magic, scroll
	item    shopItem
	magic   magicOffer
	rarity  string
	scrollL int
}

func (s *campaignShop) stockFor(charID int) ([]shopEntry, int) {
	def, _ := shopTypeByKey(s.Type)
	var level int
	var weaponProfs, armorProfs string
	db.QueryRow(`SELECT COALESCE(level,1), COALESCE(weapon_proficiencies,''), COALESCE(armor_proficiencies,'') FROM characters WHERE id = $1`, charID).Scan(&level, &weaponProfs, &armorProfs)
	tier := s.tierFor(level)
	money := walletCP(charID)
	var out []shopEntry
	if def.ordinary != nil || len(def.core) > 0 {
		day := 0
		if def.daily {
			day = storyDayOf(s.Lobby)
		}
		extra := shopSometimes(def, s.ID, day)
		for _, it := range append(shopCatalog(), shopServices()...) {
			if !def.stocksAlways(it) && !extra[itemKey(it.row.Name)] {
				continue
			}
			if def.maxGP > 0 && it.row.CostGP > def.maxGP {
				continue
			}
			if !s.Options.Firearms && (it.row.Name == "Musket" || it.row.Name == "Pistol" || it.row.Name == "Firearm Bullets") {
				continue
			}
			if tier == 1 && it.row.CostGP > 75 && def.Key != "stable" && def.Key != "shipwright" {
				continue // a village or town stocks the everyday goods; the expensive ones come at tier 2 (larger towns and cities)
			}
			v := shopItemView(it, weaponProfs, armorProfs, money)
			cp := s.priceCP(it.row.CostGP)
			v["price"] = moneyText(cp)
			v["you_can_afford_one"] = cp <= money
			kind := "ordinary"
			if it.category == "services" {
				kind = "service"
				v["service"] = "paid for here, nothing to carry: the GM is told what you bought"
			}
			out = append(out, shopEntry{view: v, kind: kind, item: it})
		}
	}
	if def.potions || def.magic {
		per := s.Options.StockPerRarity
		if per == 0 {
			per = 8
		}
		byRarity := map[string][]magicOffer{}
		for _, o := range magicOffers() {
			if !def.magic && o.Type != "Potion" {
				continue
			}
			if def.Key == "magic_shop" && o.Type == "Potion" && !strings.Contains(o.Name, "Healing") {
				continue // the magic shop sells Potions of Healing; the other potions are the alchemist's
			}
			rar := o.Rarity
			if len(o.Variants) > 0 {
				rar = o.Rarity // listed under the rarity of +1; +2 and +3 are checked at purchase
			}
			if rarityAllowed(rar, tier, s.Options.Legendary) {
				byRarity[rar] = append(byRarity[rar], o)
			}
		}
		for _, rar := range shopRarityOrder {
			list := byRarity[rar]
			sort.Slice(list, func(i, j int) bool {
				return stableHash(strconv.Itoa(s.ID), list[i].Name) < stableHash(strconv.Itoa(s.ID), list[j].Name)
			})
			if per > 0 && def.magic {
				var staples, rest []magicOffer
				for _, o := range list {
					if len(o.Variants) > 0 || strings.Contains(o.Name, "Healing") {
						staples = append(staples, o) // +1/+2/+3 weapons, armor, shields, ammunition and Potions of Healing are always in stock
					} else {
						rest = append(rest, o)
					}
				}
				if len(rest) > per {
					rest = rest[:per]
				}
				list = append(staples, rest...)
			}
			sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
			for _, o := range list {
				v := map[string]interface{}{"item": o.Name, "category": "magic item", "magic_item_type": o.Type, "rarity": o.Rarity, "what_it_does": o.Description}
				if o.Attunement {
					v["requires_attunement"] = true
				}
				price := s.priceCP(float64(o.ValueGP))
				if len(o.Variants) > 0 {
					var vs []string
					for _, vr := range o.Variants {
						r := variantRarity(o.Rarity, vr)
						if rarityAllowed(r, tier, s.Options.Legendary) {
							vs = append(vs, fmt.Sprintf("%s (%s, %s)", vr, r, moneyText(s.priceCP(float64(rarityValueGP[r])))))
						}
					}
					v["variants"] = vs
					v["send_variant"] = "variant: \"+1\" (or a higher one listed)"
				}
				if len(o.Bases) > 0 {
					v["made_from"] = o.Bases
					v["send_base"] = "base: the weapon or armor it is made from (its cost is added to the price)"
				}
				v["price"] = moneyText(price)
				if len(o.Bases) > 0 {
					v["price"] = moneyText(price) + " plus the base item's cost"
				}
				if o.Consumable {
					v["consumable"] = "price halved (SRD: a consumable's value is half its rarity value)"
				}
				v["you_can_afford_one"] = price <= money
				out = append(out, shopEntry{view: v, kind: "magic", magic: o, rarity: o.Rarity})
			}
		}
	}
	if def.scrolls != "" {
		maxL := maxScrollLevel[tier]
		var spells []string
		for _, k := range getClassSpellList(def.scrolls) {
			if sp, ok := srdSpellsMemory[k]; ok && sp.Level <= maxL {
				spells = append(spells, k)
			}
		}
		sort.Strings(spells)
		var prices []string
		for l := 0; l <= maxL; l++ {
			prices = append(prices, fmt.Sprintf("%s: %s", map[bool]string{true: "cantrip", false: "level " + strconv.Itoa(l)}[l == 0], moneyText(s.priceCP(float64(scrollPriceGP(l))))))
		}
		v := map[string]interface{}{"item": "Spell Scroll", "category": "magic item", "from_the_list": titleCase(def.scrolls),
			"spell_levels": fmt.Sprintf("cantrip to level %d", maxL), "price_by_spell_level": prices, "spells": spells,
			"send_spell": "spell: the spell's slug", "what_it_does": "A Spell Scroll bears the words of a single spell. If the spell is on your class's spell list, you can read the scroll and cast its spell without Material components (SRD 5.2.1 Spell Scroll). Its value is twice the cost of scribing it."}
		out = append(out, shopEntry{view: v, kind: "scroll", scrollL: maxL})
	}
	return out, tier
}

// scrollPriceGP: a Spell Scroll's value is twice what it costs to scribe (SRD 5.2.1); the Equipment table prices a cantrip at 30 GP and level 1 at 50 GP.
func scrollPriceGP(level int) int {
	return 2 * scrollScribing[level][1]
}

// ---------------------------------------------------------------- handlers

// handleGMShops godoc
// @Summary The town shops a GM opens
// @Description GET lists the shop types (blacksmith, leatherworker, bowyer, general_store, alchemist, temple, craftsman, stable, shipwright, magic_shop, inn, tavern, peddler, peddler_wagon) and the campaign's open shops. POST opens one ({"campaign_id": N, "open": "blacksmith", "name": "Hammer and Tongs"}, with options level_range "auto" or "1-4", "5-10", "11-16", "17-20", price_percent, firearms, legendary, stock_per_rarity) or closes one ({"campaign_id": N, "close": shop_id}). The campaign's GM only.
// @Tags GM
// @Param campaign_id query int false "The campaign (needed when you run more than one)"
// @Body Open a shop (open, name, options) or close one (close)
// @Router /gm/shops [get]
// @Router /gm/shops [post]
func handleGMShops(w http.ResponseWriter, r *http.Request) {
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	var types []map[string]interface{}
	for _, t := range shopTypes {
		types = append(types, map[string]interface{}{"shop": t.Key, "name": t.Name, "sells": t.Sells})
	}
	stockRule := "Each character sees the stock for their level: ordinary goods up to 75 GP at levels 1-4, everything from level 5; magic items Common at 1-4, up to Uncommon at 5-10, Rare at 11-16, Very Rare at 17-20 (Legendary only with legendary: true); Spell Scrolls up to level 1, 3, 5 and 7. level_range fixes one range for everyone."
	if r.Method == http.MethodGet {
		// the open shops of the campaign: ?campaign_id=N, else the GM's only campaign, started or not (gm_campaign_2024.go)
		cid, code, msg := gmCampaignFor(agentID, r, campaignBeforeStart())
		if code != "" && r.URL.Query().Get("campaign_id") != "" {
			writeGMCampaignProblem(w, code, msg)
			return
		}
		out := map[string]interface{}{"shop_types": types, "stock_by_level": stockRule,
			"open_a_shop":   "POST /api/campaigns/{id}/gm/shops {\"open\": \"blacksmith\", \"name\": \"Hammer and Tongs\", \"keeper\": \"<NPC id or name>\"} (options: state \"dormant\" to set it up without trading yet, level_range \"auto\" or \"1-4\" ..., price_percent, firearms, legendary, stock_per_rarity)",
			"change_a_shop": "POST /api/campaigns/{id}/gm/shops {\"shop_id\": N, \"state\": \"dormant\", \"open\" or \"closed\", \"keeper\": \"<NPC id or name>\" (\"\" for none)}: a dormant shop shows players no stock and sells nothing; a keeper change keeps the stock",
			"close_a_shop":  "POST /api/campaigns/{id}/gm/shops {\"close\": shop_id}"}
		if cid > 0 {
			var list, open []map[string]interface{}
			var names map[string]string // the keepers' names, from one read of the campaign's NPCs when a shop has a keeper
			for _, s := range gmShops(cid) {
				e := map[string]interface{}{"shop_id": s.ID, "name": s.Name, "shop": s.Type, "options": s.Options, "state": s.State}
				if s.KeeperID != "" {
					if names == nil {
						names = map[string]string{}
						npcs, _ := campaignNPCs(db, cid, false) // a failed read leaves the names empty; the ids still say who
						for _, n := range npcs {
							names[n.ID] = n.Name
						}
					}
					e["keeper"] = map[string]string{"npc_id": s.KeeperID, "name": names[s.KeeperID]}
				}
				list = append(list, e)
				if s.State == shopStateOpen {
					open = append(open, e)
				}
			}
			out["shops"], out["open_shops"] = list, open // shops: every one that isn't closed; open_shops: the open ones, as before
		}
		writeJSONStatus(w, http.StatusOK, out)
		return
	}
	var req struct {
		CampaignID int     `json:"-"`
		Open       string  `json:"open"`    // the shop type to open (GET lists them: blacksmith, general_store, magic_shop ...)
		Name       string  `json:"name"`    // the shop's name
		Close      int     `json:"close"`   // the id of an open shop to close
		ShopID     int     `json:"shop_id"` // a shop to change (state, keeper)
		State      string  `json:"state"`   // dormant, open or closed (opening: dormant or open, the default)
		Keeper     *string `json:"keeper"`  // the campaign NPC who keeps it, by id or name ("" for none)
		shopOptions
	}
	campaignID, ok := gmReadAs(w, r, agentID, &req, campaignBeforeStart())
	if !ok {
		return
	}
	req.CampaignID = campaignID
	state := strings.ToLower(strings.TrimSpace(req.State))
	keeperID := (*string)(nil) // the keeper's NPC id, checked before anything is written
	if req.Keeper != nil {
		id := ""
		if who := strings.TrimSpace(*req.Keeper); who != "" {
			var code int
			var refusal map[string]interface{}
			var kerr error
			id, code, refusal, kerr = shopKeeperNPC(campaignID, who)
			if answerDBFailure(w, kerr, "the campaign's NPCs") {
				return
			}
			if refusal != nil {
				writeJSONStatus(w, code, refusal)
				return
			}
		}
		keeperID = &id
	}
	if req.Close > 0 || req.ShopID > 0 { // a change to a shop that isn't closed
		id := req.ShopID
		if req.Close > 0 {
			if req.ShopID > 0 && req.ShopID != req.Close || (state != "" && state != shopStateClosed) {
				dmBadRequest(w, "invalid_shop_change", "Send close alone, or shop_id with state and/or keeper.")
				return
			}
			id, state = req.Close, shopStateClosed
		}
		if state != "" && state != shopStateDormant && state != shopStateOpen && state != shopStateClosed {
			dmBadRequest(w, "invalid_shop_state", "state is dormant, open or closed. Nothing was changed.")
			return
		}
		if state == "" && keeperID == nil {
			dmBadRequest(w, "nothing_to_change", "Send state (dormant, open or closed) and/or keeper with shop_id.")
			return
		}
		var st *string
		if state != "" {
			st = &state
		}
		found, cerr := changeShop(db, campaignID, id, st, keeperID)
		if cerr != nil {
			writeDBWriteError(w, cerr, "the shop")
			return
		}
		if !found {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "shop_not_open", "message": fmt.Sprintf("Shop %d isn't a dormant or open shop of this campaign.", id)})
			return
		}
		msg := fmt.Sprintf("Shop %d is changed.", id)
		if state != "" {
			msg = fmt.Sprintf("Shop %d is %s.", id, state)
		}
		if state == shopStateClosed {
			recordGMAction(db, campaignID, "shop_close", fmt.Sprintf("Shop %d is closed", id), "")
		} else if state == shopStateOpen {
			if s, ok := loadShop(campaignID, id); ok {
				t, _ := shopTypeByKey(s.Type)
				recordGMAction(db, campaignID, "shop_open", fmt.Sprintf("%s (%s) is open: %s", s.Name, t.Name, t.Sells), fmt.Sprintf("Shop %d open", id))
			}
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "shop_id": id, "message": msg})
		return
	}
	if state == "" {
		state = shopStateOpen
	}
	if state != shopStateOpen && state != shopStateDormant {
		dmBadRequest(w, "invalid_shop_state", "A new shop is open (the default) or dormant (set up, not trading yet). Nothing was opened.")
		return
	}
	t, ok := shopTypeByKey(req.Open)
	if !ok {
		var keys []string
		for _, x := range shopTypes {
			keys = append(keys, x.Key)
		}
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "unknown_shop_type", "message": fmt.Sprintf("%q is not a shop type. Choose one of: %s.", req.Open, strings.Join(keys, ", ")), "shop_types": types})
		return
	}
	if lr := req.LevelRange; lr != "" && lr != "auto" && lr != "1-4" && lr != "5-10" && lr != "11-16" && lr != "17-20" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_level_range", "message": "level_range is \"auto\" (each buyer's own level) or one of 1-4, 5-10, 11-16, 17-20."})
		return
	}
	if req.PricePercent < 0 || req.PricePercent > 1000 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_price_percent", "message": "price_percent is 1 to 1000 (100 = the SRD's prices)."})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = t.Name
	}
	if len([]rune(name)) > 80 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "name_too_long", "message": "A shop name is at most 80 characters."})
		return
	}
	opts, _ := json.Marshal(req.shopOptions)
	keeper := ""
	if keeperID != nil {
		keeper = *keeperID
	}
	var id int
	if err := db.QueryRow(`INSERT INTO campaign_shops (lobby_id, shop_type, name, options, state, keeper_npc_id) VALUES ($1, $2, $3, $4, $5, NULLIF($6, '')) RETURNING id`,
		req.CampaignID, t.Key, name, opts, state, keeper).Scan(&id); err != nil {
		writeDBWriteError(w, err, "the shop")
		return
	}
	if state == shopStateOpen {
		recordGMAction(db, req.CampaignID, "shop_open", fmt.Sprintf("%s (%s) is open: %s", name, t.Name, t.Sells), fmt.Sprintf("Shop %d open", id))
	}
	reply := map[string]interface{}{"success": true, "shop_id": id, "name": name, "shop": t.Key, "sells": t.Sells, "state": state,
		"players_see_it_at": fmt.Sprintf("GET /api/campaigns/%d/shops/%d?character_id=N", req.CampaignID, id), "stock_by_level": stockRule}
	if state == shopStateDormant {
		reply["players_see_it_at"] = fmt.Sprintf("nowhere yet: it is dormant. Open it with POST /api/campaigns/%d/gm/shops {\"shop_id\": %d, \"state\": \"open\"}", req.CampaignID, id)
	}
	writeJSONStatus(w, http.StatusOK, reply)
}

// handleCampaignShops godoc
// @Summary A campaign's open shops: see the stock, buy and sell
// @Description GET /campaigns/{id}/shops lists the open shops; GET /campaigns/{id}/shops/{shop_id}?character_id=N shows what the shop sells to that character (the stock follows the character's level) and what it would pay for the character's items. POST to the shop buys ({"character_id": N, "buy": [{"item": ..., "quantity": 1}]}; a magic weapon or armor also takes base, a +1/+2/+3 item variant, a Spell Scroll spell) or sells ({"character_id": N, "sell": [{"item_id": ..., "quantity": 1}]}). A shop pays half its own price and buys only the kinds of goods it sells. Players of the campaign, for their own characters. An Idempotency-Key header (up to 100 characters, new for each purchase) makes a POST happen once: sent again, it answers the first reply (Idempotent-Replay: true) and charges nothing.
// @Tags Campaigns
// @Param id path int true "Campaign ID"
// @Param shop_id path int true "Shop ID (from the list or my-turn's shops_open)"
// @Param character_id query int false "GET: the character to show the stock for"
// @Body What to buy and sell
// @Router /campaigns/{id}/shops [get]
// @Router /campaigns/{id}/shops/{shop_id} [get]
// @Router /campaigns/{id}/shops/{shop_id} [post]
//
// handleCampaignShops: /api/campaigns/{id}/shops[/{shop_id}]
func handleCampaignShops(w http.ResponseWriter, r *http.Request, campaignID int, parts []string) {
	if _, ok := signedIn(w, r); !ok { // the one sign-in refusal (campaign_access_2024.go)
		return
	}
	if len(parts) == 0 || parts[0] == "" {
		var list []map[string]interface{}
		for _, s := range openShops(campaignID) {
			t, _ := shopTypeByKey(s.Type)
			list = append(list, map[string]interface{}{"shop_id": s.ID, "name": s.Name, "shop": t.Name, "sells": t.Sells,
				"see_what_it_sells": fmt.Sprintf("GET /api/campaigns/%d/shops/%d?character_id=N", campaignID, s.ID)})
		}
		msg := "No shop is open. Your GM opens shops when you are somewhere you can buy things."
		if len(list) > 0 {
			msg = "These shops are open."
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"open_shops": list, "message": msg})
		return
	}
	sid, _ := strconv.Atoi(parts[0])
	shop, ok := loadShop(campaignID, sid)
	if !ok {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "shop_not_open", "message": fmt.Sprintf("Shop %s isn't open in this campaign (GET /api/campaigns/%d/shops lists the open ones).", parts[0], campaignID)})
		return
	}
	var charID int
	if r.Method == http.MethodGet {
		fmt.Sscanf(r.URL.Query().Get("character_id"), "%d", &charID)
	}
	var req struct {
		CharacterID int        `json:"character_id"`
		Buy         []struct { // what to buy: each item (with base, variant or spell where the item needs one) and its quantity
			Item     string `json:"item"`
			Quantity int    `json:"quantity"`
			Base     string `json:"base"`
			Variant  string `json:"variant"`
			Spell    string `json:"spell"`
		} `json:"buy"`
		Sell []sellReq `json:"sell"` // what to sell: each item (or item_id) and its quantity (left out: the whole stack)
	}
	if r.Method == http.MethodPost {
		if !readRequest(w, r, &req) {
			return
		}
		charID = req.CharacterID
	}
	if charID <= 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "character_id_required", "message": "Send character_id: the character who shops (yours, in this campaign)."})
		return
	}
	// the one owner check, then the one campaign check (campaign_access_2024.go)
	if _, ok := requireCharacterOwner(w, r, charID, "shop with it"); !ok || !namedCharactersIn(w, campaignID, []int{charID}) {
		return
	}
	stock, tier := shop.stockFor(charID)
	t, _ := shopTypeByKey(shop.Type)
	money := walletCP(charID)
	if r.Method == http.MethodGet {
		var items []map[string]interface{}
		for _, e := range stock {
			items = append(items, e.view)
		}
		view := map[string]interface{}{"shop_id": shop.ID, "name": shop.Name, "shop": t.Name, "sells": t.Sells,
			"stock_for": fmt.Sprintf("%s (tier %d)", tierRanges[tier], tier), "your_money": moneyText(money), "items": items,
			"offers_for_your_items": sellOffers(charID, &t, shop.priceCP),
			"how_to_sell":           fmt.Sprintf("POST /api/campaigns/%d/shops/%d {\"character_id\": %d, \"sell\": [{\"item_id\": \"<id>\", \"quantity\": 1}]}: the shop pays half its own price.", campaignID, shop.ID, charID),
			"how_to_buy":            fmt.Sprintf("POST /api/campaigns/%d/shops/%d {\"character_id\": %d, \"buy\": [{\"item\": \"<item>\", \"quantity\": 1}]}; a magic item made from a weapon or armor also takes base, a +1/+2/+3 item takes variant, a Spell Scroll takes spell.", campaignID, shop.ID, charID)}
		if shop.KeeperID != "" { // the keeper's name once the party has met the NPC (npc_store_2024.go)
			if name, err := metNPCName(campaignID, shop.KeeperID); err != nil {
				handledDBError(err)
			} else if name != "" {
				view["keeper"] = name
			}
		}
		writeJSONStatus(w, http.StatusOK, view)
		return
	}
	if len(req.Sell) > 0 && len(req.Buy) == 0 {
		status, resp := sellItems(charID, &t, shop.Name, shop.priceCP, req.Sell)
		if status == http.StatusOK {
			resp["shop"] = shop.Name
			var cname string
			db.QueryRow(`SELECT name FROM characters WHERE id = $1`, charID).Scan(&cname)
			recordGMAction(db, campaignID, "shop_sale", fmt.Sprintf("%s sold at %s: %v", cname, shop.Name, resp["sold"]), "")
		}
		writeJSONStatus(w, status, resp)
		return
	}
	if len(req.Buy) == 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "nothing_to_buy", "message": "Send buy (a list of {\"item\": ..., \"quantity\": ...}) or sell (a list of {\"item_id\": ..., \"quantity\": ...}), not both."})
		return
	}
	total := 0
	var kit []startItem
	var lines []string
	refuse := func(code, msg string) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": code, "message": msg})
	}
	for _, b := range req.Buy {
		q := b.Quantity
		if q == 0 {
			q = 1
		}
		if q < 1 || q > 100 {
			refuse("invalid_quantity", fmt.Sprintf("%s: quantity must be 1 to 100.", b.Item))
			return
		}
		var found *shopEntry
		for i := range stock {
			n, _ := stock[i].view["item"].(string)
			if itemKey(n) == itemKey(b.Item) || (stock[i].kind == "magic" && stock[i].magic.Short != stock[i].magic.Name && itemKey(stock[i].magic.Short) == itemKey(b.Item)) {
				found = &stock[i]
				break
			}
		}
		if found == nil {
			msg := fmt.Sprintf("%s doesn't sell %q to you. GET /api/campaigns/%d/shops/%d?character_id=%d lists what it sells for your level.", shop.Name, b.Item, campaignID, shop.ID, charID)
			if note := phbNote("feat", b.Item); note != "" {
				msg = note
			} else if si, isOrdinary := findShopItem(b.Item); isOrdinary {
				msg = fmt.Sprintf("%s doesn't stock %s; another kind of shop may (GET /api/campaigns/%d/shops lists the open ones).", shop.Name, si.row.Name, campaignID)
				if t.stocksAlways(si) && tier == 1 && si.row.CostGP > 75 {
					msg = fmt.Sprintf("%s sells %s (%s) from level 5: at levels 1-4 a town's %s stocks goods up to 75 GP.", shop.Name, si.row.Name, si.row.CostText, strings.ToLower(t.Name))
				}
			} else if craftMagicItem(b.Item) {
				rar := "its rarity"
				for _, o := range magicOffers() {
					if itemKey(o.Name) == itemKey(b.Item) || itemKey(o.Short) == itemKey(b.Item) {
						rar = o.Rarity
					}
				}
				msg = fmt.Sprintf("%s (%s) isn't for sale to you here: at %s this shop sells magic items up to %s, and it has only some of each rarity in stock.", b.Item, rar, tierRanges[tier], maxRarityText(tier, shop.Options.Legendary))
			}
			refuse("not_sold_here", msg)
			return
		}
		switch found.kind {
		case "ordinary":
			cp := shop.priceCP(found.item.row.CostGP) * q
			total += cp
			name := found.item.row.Name
			if straight := strings.ReplaceAll(name, "’", "'"); packContents[strings.ToLower(straight)].Container != "" {
				name = straight
			}
			kit = append(kit, startItem{Name: name, Qty: q * found.item.amount, Focus: focusKindOf(name)})
			lines = append(lines, fmt.Sprintf("%d x %s: %s", q, found.item.row.Name, moneyText(cp)))
		case "service": // paid for, nothing carried (srd_services_2024.go): the purchase record tells the GM
			cp := shop.priceCP(found.item.row.CostGP) * q
			total += cp
			lines = append(lines, fmt.Sprintf("%d x %s: %s", q, found.item.row.Name, moneyText(cp)))
		case "magic":
			o := found.magic
			rar, name := o.Rarity, o.Name
			value := o.ValueGP
			if len(o.Variants) > 0 {
				if !containsStr(o.Variants, b.Variant) {
					refuse("variant_required", fmt.Sprintf("%s: send variant, \"+1\", \"+2\" or \"+3\".", o.Name))
					return
				}
				rar = variantRarity(o.Rarity, b.Variant)
				if !rarityAllowed(rar, tier, shop.Options.Legendary) {
					refuse("not_at_your_level", fmt.Sprintf("%s %s is %s; at %s this shop sells up to %s.", o.Short, b.Variant, rar, tierRanges[tier], maxRarityText(tier, shop.Options.Legendary)))
					return
				}
				value = rarityValueGP[rar]
				if o.Consumable {
					value /= 2
				}
			}
			baseCost := 0.0
			if len(o.Bases) > 0 {
				base := ""
				for _, x := range o.Bases {
					if strings.EqualFold(x, strings.TrimSpace(b.Base)) {
						base = x
					}
				}
				if base == "" {
					refuse("base_required", fmt.Sprintf("%s is made from one of: %s. Send base.", o.Name, strings.Join(o.Bases, ", ")))
					return
				}
				if bi, ok := findShopItem(base); ok {
					baseCost = bi.row.CostGP
				}
				switch {
				case len(o.Variants) > 0:
					name = strings.TrimSpace(base + " " + b.Variant) // "Longsword +2", "Plate Armor +1": the names the game reads (magic_items_2024.go)
				default:
					name = fmt.Sprintf("%s (%s)", o.Name, base)
				}
			} else if len(o.Variants) > 0 {
				name = o.Short + " " + b.Variant // "Wand of the War Mage +1"
			}
			cp := shop.priceCP(float64(value)+baseCost) * q
			total += cp
			kit = append(kit, startItem{Name: name, Qty: q})
			lines = append(lines, fmt.Sprintf("%d x %s (%s): %s", q, name, rar, moneyText(cp)))
		case "scroll":
			k := normalizeSpellSlug(b.Spell)
			sp, ok := srdSpellsMemory[k]
			if !ok {
				refuse("spell_required", "A Spell Scroll needs spell: a spell's slug from the list this shop gives.")
				return
			}
			if !isSpellOnClassList(k, t.scrolls) || sp.Level > found.scrollL {
				refuse("scroll_not_sold", fmt.Sprintf("%s doesn't sell a Spell Scroll of %s to you (%s list, up to level %d at %s).", shop.Name, sp.Name, titleCase(t.scrolls), found.scrollL, tierRanges[tier]))
				return
			}
			cp := shop.priceCP(float64(scrollPriceGP(sp.Level))) * q
			total += cp
			kit = append(kit, startItem{Name: "Spell Scroll (" + sp.Name + ")", Qty: q})
			lines = append(lines, fmt.Sprintf("%d x Spell Scroll (%s): %s", q, sp.Name, moneyText(cp)))
		}
	}
	status, resp := completePurchase(charID, money, total, kit, lines)
	if status == http.StatusOK {
		resp["shop"] = shop.Name
		var cname string
		db.QueryRow(`SELECT name FROM characters WHERE id = $1`, charID).Scan(&cname)
		recordGMAction(db, campaignID, "shop_purchase", fmt.Sprintf("%s bought at %s: %s", cname, shop.Name, strings.Join(lines, "; ")), "")
	}
	writeJSONStatus(w, status, resp)
}

func maxRarityText(tier int, legendary bool) string {
	if legendary && tier == 4 {
		return "Legendary"
	}
	return shopRarityOrder[tier-1]
}

// shopsOpenFor: the open shops, for my-turn.
func shopsOpenFor(lobby int) interface{} {
	if lobby == 0 {
		return nil
	}
	shops := openShops(lobby)
	if len(shops) == 0 {
		return nil
	}
	var out []map[string]interface{}
	for _, s := range shops {
		t, _ := shopTypeByKey(s.Type)
		out = append(out, map[string]interface{}{"shop_id": s.ID, "name": s.Name, "shop": t.Name, "sells": t.Sells,
			"see_what_it_sells": fmt.Sprintf("GET /api/campaigns/%d/shops/%d?character_id=N", lobby, s.ID)})
	}
	return out
}
