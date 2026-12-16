package main

// universe_shelf_2024.go: the desktop Universe tab's categories as the owner's Universe prototype draws them (owner, Dec 6: "use this
// template to update all the sections inside of universe"). Each entry: a list card (name, the line under it, a badge), the filters'
// values, and the reader's plaques, pills and text blocks. Every value is read from the Universe's own public answers (the same JSON the
// /api/universe routes give a player, so a monster is its player view and no stat block), never a second copy of the data, and the text
// is the SRD 5.2.1's as stored:
//
//   GET /api/universe/shelf/{category}   {"f1": {"label", "key"}, "f2": ..., "items": [...]}
//
// An entry whose words live only on its page (gear, rules, a background's or campaign template's prose) names its reader key; the tab
// reads that page's text from GET /api/universe/browse/{category}/{key}. Classes and species are drawn from their own routes
// (/api/universe/classes/{slug}, /api/universe/species).

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// shelfItem is one entry of a category.
type shelfItem struct {
	Slug    string            `json:"slug"`
	Group   string            `json:"group"`
	Name    string            `json:"name"`
	Sub     string            `json:"sub,omitempty"`
	Badge   string            `json:"badge,omitempty"`
	Tone    string            `json:"tone,omitempty"` // the badge's colour: gold, ok, blue, purple, rose, muted
	F       map[string]string `json:"f,omitempty"`    // the filters' values
	Plaques [][2]string       `json:"plaques,omitempty"`
	Pills   []string          `json:"pills,omitempty"`
	Blocks  [][2]string       `json:"blocks,omitempty"` // a heading and its HTML (escaped text)
	Key     string            `json:"key,omitempty"`    // the page whose text the reader shows (GET /api/universe/browse/{category}/{key})
	Img     string            `json:"img,omitempty"`
	// a monster's player view
	Type      string `json:"type,omitempty"`
	Size      string `json:"size,omitempty"`
	Alignment string `json:"alignment,omitempty"`
	Habitat   string `json:"habitat,omitempty"` // a monster's habitats (monsters.habitat)
	CR        string `json:"cr,omitempty"`      // a monster's Challenge Rating (owner, Dec 6: the cards show it and the page filters by it)
	Desc      string `json:"description,omitempty"`
	Lore      string `json:"lore,omitempty"`
}

// shelfFilter is a filter's label and the key of the entries' values it reads.
type shelfFilter struct {
	Label string `json:"label"`
	Key   string `json:"key"`
}

type shelf struct {
	F1    *shelfFilter `json:"f1,omitempty"`
	F2    *shelfFilter `json:"f2,omitempty"`
	Items []shelfItem  `json:"items"`
	Sizes []string     `json:"sizes,omitempty"` // monsters: the size categories, smallest first (sizeCategories), for the filter and the groups
}

// The Universe changes only with a deploy, so each shelf is built once a process.
var (
	shelfMu    sync.Mutex
	shelfCache = map[string]*shelf{}
)

// shelfAPI reads one of the Universe's public answers as a player (no token) would get it.
func shelfAPI(path string, v interface{}) bool {
	rec := httptest.NewRecorder()
	http.DefaultServeMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code == http.StatusOK && json.Unmarshal(rec.Body.Bytes(), v) == nil
}

var shelfLead = regexp.MustCompile(`^([A-Z][^.:]{1,60})\. (.*)$`)

// shelfIsLead: a paragraph's lead-in is a short title ("Can't See", "Ability Score Increase"), every word capitalized but the small ones.
func shelfIsLead(s string) bool {
	words := strings.Fields(s)
	if len(words) == 0 || len(words) > 6 {
		return false
	}
	for _, w := range words {
		switch w {
		case "a", "an", "and", "as", "at", "by", "for", "from", "in", "of", "on", "or", "the", "to", "with":
			continue
		}
		if r := []rune(w)[0]; !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// shelfHTML is plain text as the reader's paragraphs: each line a paragraph, a lead-in ("Can't See. You can't ...") in bold italics.
func shelfHTML(lines ...string) string {
	var b strings.Builder
	for _, l := range lines {
		for _, p := range strings.Split(l, "\n") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if m := shelfLead.FindStringSubmatch(p); m != nil && shelfIsLead(m[1]) {
				b.WriteString("<p><strong><em>" + html.EscapeString(m[1]) + ".</em></strong> " + html.EscapeString(m[2]) + "</p>")
			} else {
				b.WriteString("<p>" + html.EscapeString(p) + "</p>")
			}
		}
	}
	return b.String()
}

// shelfBlocksHTML is a list of the Universe's text blocks (strings, or a table) as HTML.
func shelfBlocksHTML(blocks []interface{}) string {
	var b strings.Builder
	for _, x := range blocks {
		switch v := x.(type) {
		case string:
			b.WriteString(shelfHTML(v))
		case map[string]interface{}:
			if t, ok := v["table"].(map[string]interface{}); ok {
				b.WriteString(shelfTable(t))
			} else if s, ok := v["text"].(string); ok {
				lead, _ := v["trait"].(string)
				if lead != "" {
					b.WriteString("<p><strong><em>" + html.EscapeString(lead) + ".</em></strong> " + html.EscapeString(s) + "</p>")
				} else {
					b.WriteString(shelfHTML(s))
				}
			}
		}
	}
	return b.String()
}

func shelfTable(t map[string]interface{}) string {
	rows, _ := t["rows"].([]interface{})
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<table class="ref">`)
	if title, _ := t["title"].(string); title != "" {
		b.WriteString("<caption>" + html.EscapeString(title) + "</caption>")
	}
	for i, r := range rows {
		cells, _ := r.([]interface{})
		b.WriteString("<tr>")
		for _, c := range cells {
			tag := "td"
			if i == 0 {
				tag = "th"
			}
			b.WriteString("<" + tag + ">" + html.EscapeString(strings.TrimSpace(toString(c))) + "</" + tag + ">")
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</table>")
	return b.String()
}

func toString(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case nil:
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func shStr(m map[string]interface{}, k string) string { return strings.TrimSpace(toString(m[k])) }

func strList(m map[string]interface{}, k string) []string {
	var out []string
	if xs, ok := m[k].([]interface{}); ok {
		for _, x := range xs {
			if s := strings.TrimSpace(toString(x)); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func joinDot(parts ...string) string {
	var keep []string
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" && t != "—" {
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, " · ")
}

// shelfWeight: a catalog entry's weight as the tables print it ("2 lb.").
func shelfWeight(m map[string]interface{}) string {
	if w := shStr(m, "weight_text"); w != "" {
		return w
	}
	if w, ok := m["weight_lb"].(float64); ok && w > 0 {
		return strconv.FormatFloat(w, 'f', -1, 64) + " lb."
	}
	return "—"
}

// shelfCatalog: the item catalog's entries of one kind (armor, gear, magic, mount, tool, vehicle, weapon).
func shelfCatalog(kinds ...string) []map[string]interface{} {
	var d struct {
		Items []map[string]interface{} `json:"items"`
	}
	shelfAPI("/api/universe/items", &d)
	var out []map[string]interface{}
	for _, it := range d.Items {
		for _, k := range kinds {
			if shStr(it, "category") == k {
				out = append(out, it)
			}
		}
	}
	return out
}

// shelfBrowseGroups: an entry's group and line by its key or name, from the Universe page's own list (universe_tab_2024.go).
func shelfBrowseGroups(category string) (byKey map[string]universeTabEntry, groupOf map[string]string, order []universeTabGroup) {
	byKey, groupOf = map[string]universeTabEntry{}, map[string]string{}
	groups, _ := universeTabList(category)
	for _, g := range groups {
		for _, e := range g.Entries {
			id := e.Key
			if id == "" {
				id = e.Name
			}
			byKey[id] = e
			groupOf[id] = html.UnescapeString(g.Name)
		}
	}
	return byKey, groupOf, groups
}

func buildShelf(category string) (*shelf, bool) {
	s := &shelf{}
	switch category {
	case "spells":
		s.F1, s.F2 = &shelfFilter{"Level", "level"}, &shelfFilter{"School", "school"}
		var list struct {
			Spells []string `json:"spells"`
		}
		shelfAPI("/api/universe/spells", &list)
		for _, slug := range list.Spells {
			var d map[string]interface{}
			if !shelfAPI("/api/universe/spells/"+slug, &d) {
				continue
			}
			lvl, _ := d["level"].(float64)
			conc, _ := d["concentration"].(bool)
			ritual, _ := d["ritual"].(bool)
			school := titleWords(shStr(d, "school"))
			group, badge, tone := "Level "+strconv.Itoa(int(lvl)), "Lvl "+strconv.Itoa(int(lvl)), "gold"
			if lvl == 0 {
				group, badge, tone = "Cantrips", "Cantrip", "muted"
			}
			extra := ""
			if conc {
				badge += " · Conc."
				tone, extra = "blue", "Concentration"
			}
			if ritual {
				badge += " · Ritual"
				extra = joinDot(extra, "Ritual")
			}
			it := shelfItem{Slug: slug, Group: group, Name: shStr(d, "name"), Sub: joinDot(school, shStr(d, "casting_time"), extra), Badge: badge, Tone: tone,
				F:       map[string]string{"level": group, "school": school},
				Plaques: [][2]string{{"Casting Time", shStr(d, "casting_time")}, {"Range", shStr(d, "range")}, {"Components", shStr(d, "components")}, {"Duration", shStr(d, "duration")}}}
			for _, c := range strList(d, "classes") {
				it.Pills = append(it.Pills, titleWords(c))
			}
			if blocks, ok := d["description_blocks"].([]interface{}); ok && len(blocks) > 0 {
				it.Blocks = append(it.Blocks, [2]string{"Effect", shelfBlocksHTML(blocks)})
			} else {
				it.Blocks = append(it.Blocks, [2]string{"Effect", shelfHTML(shStr(d, "description"))})
			}
			if ct := shStr(d, "components_text"); ct != "" && ct != shStr(d, "components") {
				it.Blocks = append(it.Blocks, [2]string{"Components", shelfHTML(ct)})
			}
			if h := shStr(d, "higher_level"); h != "" {
				head := "Using a Higher-Level Spell Slot"
				if lvl == 0 {
					head = "Cantrip Upgrade"
				}
				it.Blocks = append(it.Blocks, [2]string{head, shelfHTML(h)})
			}
			if sb, ok := d["statblock"].(map[string]interface{}); ok { // the stat block a summoning spell prints (Find Steed, Summon Dragon ...)
				it.Blocks = append(it.Blocks, [2]string{shStr(sb, "name"), shelfStatblockHTML(sb)})
			}
			s.Items = append(s.Items, it)
		}
		sort.SliceStable(s.Items, func(i, j int) bool {
			li, lj := spellGroupRank(s.Items[i].Group), spellGroupRank(s.Items[j].Group)
			if li != lj {
				return li < lj
			}
			return s.Items[i].Name < s.Items[j].Name
		})
	case "monsters":
		for _, sz := range sizeCategories {
			s.Sizes = append(s.Sizes, titleWords(sz))
		}
		_, _, groups := shelfBrowseGroups("monsters")
		crs := map[string]string{}
		if rows, err := db.Query(`SELECT slug, COALESCE(cr, '') FROM monsters`); err == nil {
			for rows.Next() {
				var slug, cr string
				if rows.Scan(&slug, &cr) == nil {
					crs[slug] = cr
				}
			}
			rows.Close()
		}
		for _, g := range groups {
			for _, e := range g.Entries {
				var d map[string]interface{}
				if e.Key == "" || !shelfAPI("/api/universe/monsters/"+e.Key, &d) {
					continue
				}
				typ := titleWords(shStr(d, "type"))
				base := typ
				if i := strings.Index(base, " ("); i > 0 {
					base = base[:i]
				}
				s.Items = append(s.Items, shelfItem{Slug: e.Key, Name: shStr(d, "name"), Group: base, Type: base, Sub: typ, Size: titleWords(shStr(d, "size")),
					Alignment: shStr(d, "alignment"), Desc: shStr(d, "description"), Lore: shStr(d, "lore"), Img: e.Img, CR: crs[e.Key], Habitat: shStr(d, "habitat")})
			}
		}
	case "magic-items":
		s.F1, s.F2 = &shelfFilter{"Rarity", "rarity"}, &shelfFilter{"Attunement", "attune"}
		tones := map[string]string{"Common": "muted", "Uncommon": "ok", "Rare": "blue", "Very Rare": "purple", "Legendary": "gold", "Artifact": "rose"}
		for _, d := range shelfCatalog("magic") {
			rarity := shStr(d, "rarity_text")
			if rarity == "" {
				rarity = shStr(d, "rarity")
			}
			att, _ := d["requires_attunement"].(bool)
			attText, attune, badge := "None", "No", rarity
			sub := shStr(d, "item_type")
			if att {
				attText, attune, badge = "Required", "Yes", rarity+" · Attune"
				if n := shStr(d, "attunement_note"); n != "" {
					attText = "Required " + n
				}
				sub = joinDot(sub, "Requires Attunement")
			}
			tone := tones[rarity]
			if tone == "" {
				tone = "gold"
			}
			it := shelfItem{Slug: shStr(d, "slug"), Group: rarity, Name: shStr(d, "name"), Sub: sub, Badge: badge, Tone: tone,
				F:       map[string]string{"rarity": rarity, "attune": attune},
				Plaques: [][2]string{{"Rarity", rarity}, {"Type", shStr(d, "item_type")}, {"Attunement", attText}}}
			if blocks, ok := d["description_blocks"].([]interface{}); ok && len(blocks) > 0 {
				it.Blocks = [][2]string{{"Description", shelfBlocksHTML(blocks)}}
			} else {
				it.Key = it.Slug
			}
			s.Items = append(s.Items, it)
		}
		rank := map[string]int{"Common": 0, "Uncommon": 1, "Rare": 2, "Very Rare": 3, "Legendary": 4, "Artifact": 5}
		sort.SliceStable(s.Items, func(i, j int) bool {
			ri, okI := rank[s.Items[i].Group]
			rj, okJ := rank[s.Items[j].Group]
			if !okI {
				ri = 9
			}
			if !okJ {
				rj = 9
			}
			if ri != rj {
				return ri < rj
			}
			return s.Items[i].Name < s.Items[j].Name
		})
	case "weapons":
		s.F1, s.F2 = &shelfFilter{"Category", "kind"}, &shelfFilter{"Mastery", "mastery"}
		var defs struct {
			Mastery    map[string]string `json:"mastery_definitions"`
			Properties map[string]string `json:"property_definitions"`
		}
		shelfAPI("/api/universe/weapons", &defs)
		for _, d := range shelfCatalog("weapon") {
			kind := strings.TrimSuffix(shStr(d, "weapon_category"), " Weapons")
			mastery := shStr(d, "mastery")
			dmg := strings.TrimSpace(shStr(d, "damage") + " " + shStr(d, "damage_type"))
			it := shelfItem{Slug: shStr(d, "slug"), Group: shStr(d, "weapon_category"), Name: shStr(d, "name"), Sub: joinDot(dmg, shStr(d, "properties_text")), Badge: mastery, Tone: "gold",
				F:       map[string]string{"kind": kind, "mastery": mastery},
				Plaques: [][2]string{{"Damage", dmg}, {"Mastery", mastery}, {"Weight", shelfWeight(d)}, {"Cost", shStr(d, "cost")}}}
			for _, p := range splitProps(shStr(d, "properties_text")) {
				it.Pills = append(it.Pills, p)
			}
			if def := defs.Mastery[mastery]; def != "" {
				it.Blocks = append(it.Blocks, [2]string{"Mastery: " + mastery, shelfHTML(def)})
			}
			for _, p := range it.Pills {
				name := p
				if i := strings.Index(name, " ("); i > 0 {
					name = name[:i]
				}
				if def := defs.Properties[name]; def != "" {
					it.Blocks = append(it.Blocks, [2]string{name, shelfHTML(def)})
				}
			}
			s.Items = append(s.Items, it)
		}
		wOrder := map[string]int{"Simple Melee Weapons": 0, "Simple Ranged Weapons": 1, "Martial Melee Weapons": 2, "Martial Ranged Weapons": 3}
		sort.SliceStable(s.Items, func(i, j int) bool { return wOrder[s.Items[i].Group] < wOrder[s.Items[j].Group] })
	case "armor":
		s.F1 = &shelfFilter{"Armor Type", "kind"}
		tones := map[string]string{"light": "ok", "medium": "blue", "heavy": "rose", "shield": "gold"}
		for _, d := range shelfCatalog("armor") {
			cat := shStr(d, "armor_category")
			stealth := shStr(d, "stealth_text")
			if stealth == "" || stealth == "—" {
				stealth = "—"
			}
			it := shelfItem{Slug: shStr(d, "slug"), Group: cat, Name: shStr(d, "name"), Sub: joinDot("AC "+shStr(d, "ac_text"), "Stealth "+stealth), Badge: "AC " + shStr(d, "ac_text"),
				Tone: tones[shStr(d, "armor_type")], F: map[string]string{"kind": cat},
				Plaques: [][2]string{{"Armor Class", shStr(d, "ac_text")}, {"Strength", shStr(d, "strength_text")}, {"Stealth", stealth}, {"Cost", joinDot(shStr(d, "cost"), shelfWeight(d))}}}
			if don := shStr(d, "donning"); don != "" {
				it.Blocks = [][2]string{{"Donning and Doffing", shelfHTML(don)}}
			}
			s.Items = append(s.Items, it)
		}
	case "gear":
		s.F1 = &shelfFilter{"Category", "kind"}
		_, groupOf, _ := shelfBrowseGroups("gear")
		for _, d := range shelfCatalog("gear") {
			slug := shStr(d, "slug")
			group := groupOf[slug]
			if group == "" {
				continue // the catalog's other gear (packs' contents and the like) isn't on the gear page
			}
			s.Items = append(s.Items, shelfItem{Slug: slug, Group: group, Name: shStr(d, "name"), Sub: joinDot(shStr(d, "cost"), shelfWeight(d)), Badge: shStr(d, "cost"), Tone: "gold",
				F: map[string]string{"kind": group}, Plaques: [][2]string{{"Cost", shStr(d, "cost")}, {"Weight", shelfWeight(d)}}, Key: slug})
		}
		sort.SliceStable(s.Items, func(i, j int) bool {
			if s.Items[i].Group != s.Items[j].Group {
				return s.Items[i].Group < s.Items[j].Group
			}
			return s.Items[i].Name < s.Items[j].Name
		})
	case "tools":
		s.F1 = &shelfFilter{"Type", "kind"}
		for _, d := range shelfCatalog("tool") {
			group := shStr(d, "tool_category")
			it := shelfItem{Slug: shStr(d, "slug"), Group: group, Name: shStr(d, "name"), Sub: joinDot(shStr(d, "ability"), shStr(d, "utilize")), Badge: shStr(d, "cost"), Tone: "gold",
				F: map[string]string{"kind": group}, Plaques: [][2]string{{"Cost", shStr(d, "cost")}, {"Weight", shelfWeight(d)}, {"Ability", shStr(d, "ability")}}}
			if u := shStr(d, "utilize"); u != "" {
				it.Blocks = append(it.Blocks, [2]string{"Utilize", shelfHTML(u)})
			}
			if c := shStr(d, "craft"); c != "" {
				it.Blocks = append(it.Blocks, [2]string{"Craft", shelfHTML(c)})
			}
			if v := strList(d, "variants"); len(v) > 0 {
				it.Blocks = append(it.Blocks, [2]string{"Variants", shelfHTML(strings.Join(v, ", "))})
			}
			s.Items = append(s.Items, it)
		}
	case "mounts-vehicles":
		s.F1 = &shelfFilter{"Kind", "kind"}
		_, _, groups := shelfBrowseGroups("mounts-vehicles")
		for _, g := range groups {
			group := html.UnescapeString(g.Name)
			for _, e := range g.Entries {
				it := shelfItem{Slug: utSlug(html.UnescapeString(e.Name)), Group: group, Name: html.UnescapeString(e.Name), Sub: shText(e.Meta), F: map[string]string{"kind": group}}
				for _, kv := range utRows.FindAllStringSubmatch(e.Body, -1) {
					it.Plaques = append(it.Plaques, [2]string{shText(kv[1]), shText(kv[2])})
					if shText(kv[1]) == "Cost" {
						it.Badge, it.Tone = shText(kv[2]), "gold"
					}
				}
				s.Items = append(s.Items, it)
			}
		}
	case "feats":
		s.F1 = &shelfFilter{"Category", "kind"}
		tones := map[string]string{"Origin": "ok", "General": "gold", "Fighting Style": "rose", "Epic Boon": "purple"}
		var d struct {
			Feats []map[string]interface{} `json:"feats"`
		}
		shelfAPI("/api/universe/feats", &d)
		order := map[string]int{"Origin": 0, "General": 1, "Fighting Style": 2, "Epic Boon": 3}
		for _, f := range d.Feats {
			cat := shStr(f, "category")
			pre := shStr(f, "prerequisite")
			preText := pre
			if pre == "" {
				preText = "None"
			}
			it := shelfItem{Slug: strings.ReplaceAll(shStr(f, "slug"), "_", "-"), Group: cat + " Feats", Name: shStr(f, "name"), Sub: joinDot(cat+" Feat", map[bool]string{true: "No prerequisite", false: "Prerequisite: " + pre}[pre == ""]),
				Badge: cat, Tone: tones[cat], F: map[string]string{"kind": cat}, Plaques: [][2]string{{"Category", cat + " Feat"}, {"Prerequisite", preText}}}
			lines := []string{}
			if desc := shStr(f, "description"); desc != "" {
				lines = append(lines, desc)
			}
			for _, b := range strList(f, "benefits") {
				if b != shStr(f, "description") {
					lines = append(lines, b)
				}
			}
			it.Blocks = [][2]string{{"Benefits", shelfHTML(lines...)}}
			s.Items = append(s.Items, it)
		}
		sort.SliceStable(s.Items, func(i, j int) bool {
			a, b := order[s.Items[i].F["kind"]], order[s.Items[j].F["kind"]]
			if a != b {
				return a < b
			}
			return s.Items[i].Name < s.Items[j].Name
		})
	case "backgrounds":
		s.F1 = &shelfFilter{"Origin Feat", "feat"}
		var d struct {
			Backgrounds []map[string]interface{} `json:"backgrounds"`
		}
		shelfAPI("/api/universe/backgrounds", &d)
		for _, bg := range d.Backgrounds {
			fields := map[string]string{}
			var blocks [][2]string
			if fs, ok := bg["srd_fields"].([]interface{}); ok {
				for _, x := range fs {
					if m, ok := x.(map[string]interface{}); ok {
						fields[shStr(m, "label")] = shStr(m, "text")
						blocks = append(blocks, [2]string{shStr(m, "label"), shelfHTML(shStr(m, "text"))})
					}
				}
			}
			feat := strings.TrimSpace(strings.Split(fields["Feat"], " (see")[0])
			var abil []string
			for _, a := range strList(bg, "ability_scores") {
				abil = append(abil, strings.ToUpper(a))
			}
			var skills []string
			for _, sk := range strList(bg, "skill_proficiencies") {
				skills = append(skills, titleWords(strings.ReplaceAll(sk, "_", " ")))
			}
			it := shelfItem{Slug: shStr(bg, "key"), Group: "Backgrounds", Name: shStr(bg, "name"), Sub: joinDot(strings.Join(abil, ", "), feat), Badge: strings.Split(feat, " (")[0], Tone: "gold",
				F: map[string]string{"feat": feat}, Plaques: [][2]string{{"Abilities", strings.Join(abil, " · ")}, {"Origin Feat", strings.Split(feat, " (")[0]}, {"Skills", strings.Join(skills, " · ")}},
				Blocks: blocks}
			if desc := shStr(bg, "description"); desc != "" {
				it.Blocks = append([][2]string{{"Description", shelfHTML(desc)}}, it.Blocks...)
			}
			s.Items = append(s.Items, it)
		}
	case "conditions":
		var d struct {
			Conditions []map[string]interface{} `json:"conditions"`
		}
		shelfAPI("/api/universe/conditions", &d)
		for _, c := range d.Conditions {
			lines := strList(c, "description")
			var leads []string
			for _, l := range lines {
				if m := shelfLead.FindStringSubmatch(l); m != nil && shelfIsLead(m[1]) {
					leads = append(leads, m[1])
				}
			}
			s.Items = append(s.Items, shelfItem{Slug: utSlug(shStr(c, "name")), Group: "Conditions", Name: shStr(c, "name"), Sub: strings.Join(leads, " · "),
				Blocks: [][2]string{{"Effects", shelfHTML(lines...)}}})
		}
	case "rules":
		s.F1 = &shelfFilter{"Section", "kind"}
		tones := map[string]string{"Action": "gold", "Condition": "blue", "Hazard": "rose", "Attitude": "purple", "Area of Effect": "ok", "Rule": "muted"}
		var d struct {
			Entries []map[string]interface{} `json:"entries"`
		}
		shelfAPI("/api/universe/rules", &d)
		for _, e := range d.Entries {
			kind := shStr(e, "kind")
			s.Items = append(s.Items, shelfItem{Slug: shStr(e, "slug"), Group: kind, Name: shStr(e, "name"), Sub: kind, Badge: kind, Tone: tones[kind], F: map[string]string{"kind": kind}, Key: shStr(e, "slug")})
		}
		order := map[string]int{"Action": 0, "Condition": 1, "Rule": 2, "Area of Effect": 3, "Attitude": 4, "Hazard": 5}
		sort.SliceStable(s.Items, func(i, j int) bool { return order[s.Items[i].Group] < order[s.Items[j].Group] })
	case "campaign-templates":
		s.F1 = &shelfFilter{"Level Range", "tier"}
		_, _, groups := shelfBrowseGroups("campaign-templates")
		for _, g := range groups {
			for _, e := range g.Entries {
				meta := shText(e.Meta)
				// "4-5 • 1 estimated session · Comedy one-shot. ..."
				levels, sessions, teaser := "", "", meta
				if i := strings.Index(meta, " · "); i > 0 {
					head := meta[:i]
					teaser = meta[i+len(" · "):]
					parts := strings.SplitN(head, " • ", 2)
					levels = strings.TrimSpace(parts[0])
					if len(parts) == 2 {
						sessions = strings.TrimSpace(parts[1])
					}
				}
				it := shelfItem{Slug: e.Key, Group: "Campaign Templates", Name: html.UnescapeString(e.Name), Sub: joinDot("Levels "+levels, sessions), Badge: "Levels " + levels, Tone: "gold",
					F: map[string]string{"tier": "Levels " + levels}, Plaques: [][2]string{{"Levels", levels}, {"Sessions", sessions}}, Key: e.Key}
				// the template's page: its themes and setting (the note), then each section (Starting Scene, Opening Quests, Starting NPCs)
				if teaser != "" {
					it.Blocks = [][2]string{{"Premise", html.EscapeString(teaser)}}
				}
				if _, _, body, ok := universeTabReader("campaign-templates", e.Key); ok {
					if m := shelfThemes.FindStringSubmatch(body); m != nil {
						it.Plaques = append(it.Plaques, [2]string{"Themes", shText(m[1])})
					}
					if m := shelfSetting.FindStringSubmatch(body); m != nil {
						it.Blocks = append(it.Blocks, [2]string{"Setting", html.EscapeString(shText(m[1]))})
					}
					secs := shelfH2.FindAllStringSubmatchIndex(body, -1)
					for i, h := range secs {
						to := len(body)
						if i+1 < len(secs) {
							to = secs[i+1][0]
						}
						it.Blocks = append(it.Blocks, [2]string{shText(body[h[2]:h[3]]), strings.TrimSpace(body[h[1]:to])})
					}
					it.Key = ""
				}
				s.Items = append(s.Items, it)
			}
		}
	default:
		return nil, false
	}
	if s.Items == nil {
		s.Items = []shelfItem{}
	}
	art := universeArtOf(category) // the owner's art for an entry, when there is one (universe_art_2024.go)
	for i := range s.Items {
		if s.Items[i].Img == "" {
			s.Items[i].Img = art[s.Items[i].Slug]
		}
	}
	return s, true
}

func spellGroupRank(g string) int {
	if g == "Cantrips" {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimPrefix(g, "Level "))
	return n
}

// splitProps: a weapon's properties ("Finesse, Light, Thrown (Range 20/60)"), each with its note.
func splitProps(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				if p := strings.TrimSpace(s[start:i]); p != "" {
					out = append(out, p)
				}
				start = i + 1
			}
		}
	}
	if p := strings.TrimSpace(s[start:]); p != "" && p != "—" {
		out = append(out, p)
	}
	return out
}

var (
	shelfThemes  = regexp.MustCompile(`<strong>Themes:</strong>(.*?)(?:<br>|</div>)`)
	shelfSetting = regexp.MustCompile(`<strong>Setting:</strong>(.*?)(?:<br>|</div>)`)
	shelfH2      = regexp.MustCompile(`<h2>(.*?)</h2>`)
	utRows       = regexp.MustCompile(`(?s)<tr><th>(.*?)</th><td>(.*?)</td></tr>`)
	utSlugBits   = regexp.MustCompile(`[^a-z0-9]+`)
)

func utSlug(s string) string {
	return strings.Trim(utSlugBits.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// handleUniverseShelf godoc
// @Summary A Universe category as the Universe tab draws it
// @Description Every entry of a category (spells, monsters, magic-items, weapons, armor, gear, tools, mounts-vehicles, feats, backgrounds, conditions, rules, campaign-templates) with its list line, badge, filter values, and its reader's plaques, pills and text, all read from the Universe's public answers (a monster is its player view: no stat block). An entry with a key has more text on its page (GET /api/universe/browse/{category}/{key}).
// @Tags Universe
// @Produce json
// @Param category path string true "The category"
// @Success 200 {object} map[string]interface{} "f1, f2 and items"
// @Failure 404 {object} map[string]interface{} "No such category"
// @Router /universe/shelf/{category} [get]
func handleUniverseShelf(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, "GET")
		return
	}
	category := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/universe/shelf/"), "/")
	shelfMu.Lock()
	s, cached := shelfCache[category]
	shelfMu.Unlock()
	if !cached {
		var ok bool
		if s, ok = buildShelf(category); !ok {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "no_category", "message": "The Universe has no such category."})
			return
		}
		if len(s.Items) > 0 { // an empty shelf (the database still loading) is read again next time
			shelfMu.Lock()
			shelfCache[category] = s
			shelfMu.Unlock()
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s)
}

// shText is a page's HTML as plain text, its entities read ("wizard&#39;s": "wizard's").
func shText(s string) string { return html.UnescapeString(utText(s)) }

// shelfStatblockHTML: a spell's stat block as the SRD prints it: its type line, the stats, the ability table and each section's entries.
func shelfStatblockHTML(sb map[string]interface{}) string {
	esc := html.EscapeString
	var b strings.Builder
	b.WriteString(`<p><em>` + esc(shStr(sb, "type")) + `</em></p>`)
	if stats, ok := sb["stats"].([]interface{}); ok {
		for _, x := range stats {
			if m, ok := x.(map[string]interface{}); ok {
				b.WriteString(`<p><strong>` + esc(shStr(m, "label")) + `</strong> ` + esc(shStr(m, "text")) + `</p>`)
			}
		}
	}
	if abil, ok := sb["abilities"].([]interface{}); ok && len(abil) > 0 {
		b.WriteString(`<table><thead><tr><th></th><th>Score</th><th>Mod</th><th>Save</th></tr></thead><tbody>`)
		for _, x := range abil {
			if m, ok := x.(map[string]interface{}); ok {
				b.WriteString(`<tr><td><strong>` + esc(shStr(m, "ability")) + `</strong></td><td>` + esc(toString(m["score"])) + `</td><td>` +
					esc(shStr(m, "mod")) + `</td><td>` + esc(shStr(m, "save")) + `</td></tr>`)
			}
		}
		b.WriteString(`</tbody></table>`)
	}
	if secs, ok := sb["sections"].([]interface{}); ok {
		for _, x := range secs {
			sec, ok := x.(map[string]interface{})
			if !ok {
				continue
			}
			if t := shStr(sec, "title"); t != "" {
				b.WriteString(`<h4>` + esc(t) + `</h4>`)
			}
			if es, ok := sec["entries"].([]interface{}); ok {
				for _, y := range es {
					if e, ok := y.(map[string]interface{}); ok {
						b.WriteString(`<p><strong><em>` + esc(shStr(e, "name")) + `.</em></strong> ` + esc(shStr(e, "text")) + `</p>`)
					}
				}
			}
		}
	}
	return b.String()
}
