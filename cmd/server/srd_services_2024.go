package main

// The SRD 5.2.1's food, drink, lodging and hirelings (Equipment, pages 101-102), read from data/srd521_services.json
// (tools/extractors/extract_services.py), and the shops' services. A shop sells two kinds of things from these tables
// (campaign_shops_2024.go):
//   - goods a character carries away: bread, cheese, a bottle of wine. They are gear in shopCatalog, like the rest.
//   - services paid for and had on the spot: a mug of ale, a meal, a night's lodging, stabling, a hireling, a messenger.
//     They are shopServices, never in shopCatalog: buying one takes the money and records the purchase for the GM, and
//     puts nothing in the pack. Stabling stays a row of the SRD's Tack table in the item catalog (item_catalog_more.go);
//     only a shop treats it as a service.
// The data file also holds the SRD's Lifestyle Expenses and Spellcasting Services tables, which no shop sells yet.

import (
	_ "embed"
	"encoding/json"
	"log"
	"strings"
	"sync"
)

//go:embed data/srd521_services.json
var srd521ServicesJSON []byte

type srdServiceTables struct {
	Food []struct {
		Group string `json:"group"`
		Item  string `json:"item"`
		Cost  string `json:"cost"`
	} `json:"food_drink_and_lodging"`
	Hirelings []struct {
		Service string `json:"service"`
		Cost    string `json:"cost"`
	} `json:"hirelings"`
}

// servedOnTheSpot: the Food, Drink, and Lodging rows that are had where they are bought, not carried away.
var servedOnTheSpot = map[string]bool{"Ale (mug)": true, "Inn Stay per Day": true, "Meal": true}

// stablingRow: the SRD's stabling (Tack, Harness, and Drawn Vehicles table), a service in a shop.
const stablingRow = "Stabling (per day)"

var srdServicesOnce sync.Once
var srdFoodGoods, srdServiceRows []catalogRow

// loadSRDServices: the food goods and the services, as catalog rows ("Inn Stay, Modest (per day)", "Meal, Modest",
// "Wine, Common (bottle)", "Skilled Hireling (per day)", "Messenger (per mile)").
func loadSRDServices() ([]catalogRow, []catalogRow) {
	srdServicesOnce.Do(func() {
		var t srdServiceTables
		if err := json.Unmarshal(srd521ServicesJSON, &t); err != nil {
			log.Printf("srd521_services.json: %v", err)
			return
		}
		row := func(cat, name, cost string) catalogRow {
			return catalogRow{Category: cat, Slug: itemSlug(name), Name: name, Source: "SRD 5.2.1", CostText: cost, CostGP: costGP(cost), WeightLb: -1,
				Data: map[string]interface{}{}}
		}
		for _, f := range t.Food {
			name := f.Item
			switch f.Group {
			case "":
			case "Inn Stay per Day":
				name = "Inn Stay, " + f.Item + " (per day)"
			case "Wine (bottle)":
				name = "Wine, " + f.Item + " (bottle)"
			default:
				name = f.Group + ", " + f.Item
			}
			if servedOnTheSpot[f.Item] || servedOnTheSpot[f.Group] {
				srdServiceRows = append(srdServiceRows, row("service", name, f.Cost))
			} else {
				srdFoodGoods = append(srdFoodGoods, row("gear", name, f.Cost))
			}
		}
		for _, h := range t.Hirelings {
			cost, per, _ := strings.Cut(h.Cost, " per ") // "2 GP per day"
			name := titleCase(h.Service)
			if per != "" {
				name += " (per " + per + ")"
			}
			srdServiceRows = append(srdServiceRows, row("service", name, cost))
		}
		for _, r := range mountAndVehicleRows() {
			if r.Name == stablingRow {
				r.Category = "service"
				srdServiceRows = append(srdServiceRows, r)
			}
		}
	})
	return srdFoodGoods, srdServiceRows
}

// shopServices: the services a shop can sell, as shop items of the category "services".
func shopServices() []shopItem {
	_, services := loadSRDServices()
	out := make([]shopItem, 0, len(services))
	for _, r := range services {
		out = append(out, shopItem{row: r, category: "services", amount: 1})
	}
	return out
}

// isShopService: the name is one of shopServices (never an item to carry).
func isShopService(name string) bool {
	_, services := loadSRDServices()
	for _, r := range services {
		if itemKey(r.Name) == itemKey(name) {
			return true
		}
	}
	return false
}
