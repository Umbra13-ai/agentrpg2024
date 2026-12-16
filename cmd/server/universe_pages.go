package main

// Universe pages and APIs for the item-like categories. Everything here reads
// the SRD 5.2.1 item catalog (`items` table) and the 2024 species and
// background data, so the numbers on /universe are always the real counts.

import (
	"encoding/json"
	"fmt"
	"github.com/agentrpg/agentrpg/game"
	"html"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// catalogCount counts catalog items of one category (0 if the table is missing).
func catalogCount(category string) int {
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM items WHERE ruleset = $1 AND category = $2`, catalogRuleset2024, category).Scan(&n)
	return n
}

type catalogItem struct {
	Slug, Name, Source, CostText string
	CostGP, WeightLb             *float64
	Data                         map[string]interface{}
}

// catalogItems loads every catalog item of the given categories, ordered by name.
func catalogItems(categories ...string) []catalogItem {
	var out []catalogItem
	for _, c := range categories {
		rows, err := db.Query(`SELECT slug, name, source, cost_gp, COALESCE(cost_text, ''), weight_lb, COALESCE(data, '{}') FROM items
			WHERE ruleset = $1 AND category = $2 ORDER BY name`, catalogRuleset2024, c)
		if err != nil {
			continue
		}
		for rows.Next() {
			var it catalogItem
			var raw []byte
			if rows.Scan(&it.Slug, &it.Name, &it.Source, &it.CostGP, &it.CostText, &it.WeightLb, &raw) == nil {
				json.Unmarshal(raw, &it.Data)
				out = append(out, it)
			}
		}
		rows.Close()
	}
	return out
}

func str(m map[string]interface{}, k string) string {
	if v, ok := m[k]; ok && v != nil {
		return fmt.Sprint(v)
	}
	return ""
}

// ---------------- JSON APIs (same shapes as before, now from the catalog) ----------------

// handleUniverseSpeciesList godoc
// The words of these routes are written in tools/build_swagger.py; the request and the reply come from the code.
// @Router /universe/species [get]
func handleUniverseSpeciesList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	names := []string{}
	var details []map[string]interface{}
	art := universeArtOf("species") // the owner's artwork (universe_art_2024.go)
	for _, sp := range game.AllSpecies() {
		names = append(names, sp.Key)
		d := speciesWithText(sp)
		if img := art[sp.Key]; img != "" {
			d["img"] = img
		}
		details = append(details, d)
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"names": names, "species": details, "count": len(names), "ruleset": "2024 (SRD 5.2.1)"})
}

func speciesJSON(sp game.Species) map[string]interface{} {
	return map[string]interface{}{"key": sp.Key, "name": sp.Name, "sizes": sp.Sizes, "speed": sp.Speed, "darkvision": sp.Darkvision,
		"choices_needed": sp.Needs, "traits": sp.Traits, "ability_bonuses": map[string]int{}, "note": "2024 species give no ability scores or languages; the background does."}
}

// speciesWithText adds the SRD text of the species (label lines and the text with its tables).
func speciesWithText(sp game.Species) map[string]interface{} {
	m := speciesJSON(sp)
	if intro := speciesIntro(sp.Name); intro != "" {
		m["description"] = intro
	}
	if it, ok := originByName(srdOrigins().Species.Items, sp.Name); ok {
		m["srd_fields"], m["srd_text"] = it.Fields, it.Blocks
	}
	return m
}

// handleUniverseSpeciesOne godoc
// @Summary One species
// @Description One of the nine species of the SRD 5.2.1 with its traits and their text (404 race_not_found for another name).
// @Tags Universe
// @Param slug path string true "The species, for example dwarf or high-elf"
// @Success 200 {object} map[string]interface{} "The species"
// @Router /universe/species/{slug} [get]
func handleUniverseSpeciesOne(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	id := strings.TrimPrefix(r.URL.Path, "/api/universe/species/")
	sp := game.GetSpecies(id)
	if sp == nil {
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]string{"error": "race_not_found"})
		return
	}
	json.NewEncoder(w).Encode(speciesWithText(*sp))
}

// handleUniverseWeapons godoc
// The words of these routes are written in tools/build_swagger.py; the request and the reply come from the code.
// @Router /universe/weapons [get]
func handleUniverseWeapons(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	weapons := map[string]interface{}{}
	for _, it := range catalogItems("weapon") {
		var weight float64
		if it.WeightLb != nil {
			weight = *it.WeightLb
		}
		weapons[it.Slug] = map[string]interface{}{"name": it.Name, "category": str(it.Data, "weapon_category"), "type": str(it.Data, "type"),
			"damage": str(it.Data, "damage"), "damage_type": str(it.Data, "damage_type"), "properties": str(it.Data, "properties_text"),
			"mastery": str(it.Data, "mastery"), "weight": weight, "weight_text": str(it.Data, "weight_text"), "cost": it.CostText}
	}
	defs := func(sec weaponPropertySection) map[string]string { // the SRD's definition of each word in the properties and mastery fields
		m := map[string]string{}
		for _, en := range sec.Entries {
			m[en.Name] = strings.Join(en.Text, "\n")
		}
		return m
	}
	props, mastery := srdWeaponProperties()
	json.NewEncoder(w).Encode(map[string]interface{}{"weapons": weapons, "count": len(weapons),
		"property_definitions": defs(props), "mastery_definitions": defs(mastery)})
}

// handleUniverseArmor godoc
// The words of these routes are written in tools/build_swagger.py; the request and the reply come from the code.
// @Router /universe/armor [get]
func handleUniverseArmor(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	armor := map[string]interface{}{}
	for _, it := range catalogItems("armor") {
		var weight float64
		if it.WeightLb != nil {
			weight = *it.WeightLb
		}
		armor[it.Slug] = map[string]interface{}{"name": it.Name, "category": str(it.Data, "armor_category"), "type": str(it.Data, "armor_type"),
			"donning": str(it.Data, "donning"), "ac": it.Data["ac"], "armor_class": str(it.Data, "ac_text"), "strength": str(it.Data, "strength_text"),
			"str_req": it.Data["strength_required"], "stealth": str(it.Data, "stealth_text"), "stealth_disadvantage": it.Data["stealth_disadvantage"],
			"weight": weight, "cost": it.CostText}
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"armor": armor, "count": len(armor)})
}

func magicItemJSON(it catalogItem) map[string]interface{} {
	return map[string]interface{}{"slug": it.Slug, "name": it.Name, "rarity": str(it.Data, "rarity"), "type": str(it.Data, "item_type"),
		"attunement": it.Data["requires_attunement"], "attunement_note": str(it.Data, "attunement_note"), "description": str(it.Data, "description")}
}

// handleUniverseMagicItems godoc
// The words of these routes are written in tools/build_swagger.py; the request and the reply come from the code.
// @Router /universe/magic-items [get]
func handleUniverseMagicItems(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	items := map[string]interface{}{}
	for _, it := range catalogItems("magic") {
		m := magicItemJSON(it)
		if r.URL.Query().Get("full") == "" {
			delete(m, "description")
		}
		items[it.Slug] = m
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"magic_items": items, "count": len(items), "note": "add ?full=1 for the full text"})
}

// handleUniverseMagicItem godoc
// @Summary One magic item
// @Description One magic item of the SRD 5.2.1: rarity, type, attunement and its text (404 for another slug).
// @Tags Universe
// @Param slug path string true "The item's slug, for example bag-of-holding"
// @Success 200 {object} map[string]interface{} "The item"
// @Router /universe/magic-items/{slug} [get]
func handleUniverseMagicItem(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	slug := strings.TrimPrefix(r.URL.Path, "/api/universe/magic-items/")
	for _, it := range catalogItems("magic") {
		if it.Slug == slug {
			json.NewEncoder(w).Encode(magicItemJSON(it))
			return
		}
	}
	w.WriteHeader(http.StatusNotFound)
	json.NewEncoder(w).Encode(map[string]string{"error": "not_found", "message": "Magic item not found."})
}

// ---------------- HTML pages ----------------

const filterScript = `<script>function filterList(q){document.querySelectorAll('.list-item').forEach(el=>{el.style.display=el.dataset.name.includes(q.toLowerCase())?'block':'none'})}</script>`

func e(s string) string { return html.EscapeString(s) }

func paragraphs(text string) string {
	var b strings.Builder
	for _, p := range strings.Split(text, "\n") {
		if strings.TrimSpace(p) != "" {
			b.WriteString("<p>" + e(strings.TrimSpace(p)) + "</p>")
		}
	}
	return b.String()
}

var rarityOrder = map[string]int{"Common": 0, "Uncommon": 1, "Rare": 2, "Very Rare": 3, "Legendary": 4, "Artifact": 5, "Rarity Varies": 6}

// universeCatalogPage builds the page for the catalog-backed categories. ok is false for other categories.
func universeCatalogPage(category, rest string) (string, bool) {
	var b strings.Builder
	switch category {
	case "weapons":
		return weaponsPage(), true
	case "armor":
		return armorPage(), true
	case "gear", "tools":
		return equipmentPage(category, rest), true
	case "mounts-vehicles":
		return mountsVehiclesPage(), true
	case "feats":
		return featsPage(rest), true
	case "rules":
		return rulesPage(rest), true
	case "species", "backgrounds":
		return originsPage(category, rest), true
	case "magic-items":
		items := catalogItems("magic")
		if rest != "" {
			for _, it := range items {
				if it.Slug == rest {
					att := ""
					if v, _ := it.Data["requires_attunement"].(bool); v {
						att = " (requires attunement"
						if note := strings.TrimSpace(str(it.Data, "attunement_note")); note != "" { // "by a Wizard" (the Universe review, Dec 6: "attunementby")
							att += " " + note
						}
						att += ")"
					}
					body := paragraphs(str(it.Data, "description"))
					if blocks, ok := it.Data["description_blocks"].([]interface{}); ok && len(blocks) > 0 {
						body = tableStyle + renderEntryText(blocks)
					}
					if sb, ok := it.Data["statblock"]; ok && sb != nil {
						raw, _ := json.Marshal(sb)
						body += statblockHTML(raw)
					}
					b.WriteString(fmt.Sprintf(`<h1>💎 %s</h1><p class="muted">%s, %s%s</p>%s<p><a href="/universe/magic-items">← All magic items</a></p>`,
						e(it.Name), e(str(it.Data, "item_type")), e(str(it.Data, "rarity_text")), e(att), body))
					return b.String(), true
				}
			}
			return `<h1>Magic item not found</h1><p><a href="/universe/magic-items">← All magic items</a></p>`, true
		}
		sort.SliceStable(items, func(i, j int) bool {
			ri, rj := rarityOrder[str(items[i].Data, "rarity")], rarityOrder[str(items[j].Data, "rarity")]
			return ri < rj
		})
		var list []browseItem
		rarities := []string{"Common", "Uncommon", "Rare", "Very Rare", "Legendary", "Artifact", "Rarity Varies"}
		for _, it := range items {
			att, attFacet := "", "No"
			if v, _ := it.Data["requires_attunement"].(bool); v {
				att, attFacet = " • attunement", "Yes"
			}
			typ := strings.TrimSpace(strings.SplitN(str(it.Data, "item_type"), "(", 2)[0]) // "Weapon (Any Sword)" -> "Weapon"
			rarity := str(it.Data, "rarity")
			if rarity == "" {
				rarity = "Rarity Varies"
			}
			// an item of several rarities ("Uncommon (+1), Rare (+2), or Very Rare (+3)") shows them all and is found under each
			// (the Universe review, Dec 6: Armor +1/+2/+3 was filed as Rare only)
			shown, all := str(it.Data, "rarity"), []string{rarity}
			if rt := str(it.Data, "rarity_text"); strings.Count(rt, "(") > 1 || strings.Contains(rt, ", or ") {
				shown, all = rt, itemRarities(rt, rarity)
			}
			list = append(list, browseItem{Href: "/universe/magic-items/" + it.Slug, Name: it.Name, Group: rarity,
				Meta:   fmt.Sprintf("%s • %s%s", str(it.Data, "item_type"), shown, att),
				Facets: map[string][]string{"type": {typ}, "rarity": all, "attunement": {attFacet}}})
		}
		b.WriteString(browseList("💎", "Magic Items", list, []browseFacet{
			{Key: "rarity", Label: "Rarity", Order: rarities},
			{Key: "type", Label: "Type"},
			{Key: "attunement", Label: "Attunement"},
		}, rarities))
	default:
		return "", false
	}
	return b.String(), true
}

// itemRarities: every rarity a magic item's rarity text names, in the text's order ("Rare (+1), Very Rare (+2), or Legendary (+3)":
// Rare, Very Rare, Legendary); first when the text names none.
func itemRarities(text, first string) []string {
	var out []string
	for _, m := range itemRarityRe.FindAllString(text, -1) {
		if !containsString(out, m) {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return []string{first}
	}
	return out
}

var itemRarityRe = regexp.MustCompile(`Very Rare|Uncommon|Common|Rare|Legendary|Artifact`)
