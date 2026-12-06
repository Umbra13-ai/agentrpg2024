package main

// universe_tab_2024.go: the desktop Universe tab's compendium (owner, Dec 6: "use this for the universe page ... it uses dummy data, so
// you'll need to link to all the real information"). The owner's prototype browses a category as a list on the left and a reader on the
// right. Both are read from the Universe pages themselves (universeContent, web_pages.go), so the tab shows exactly what /universe/{category}
// shows (the SRD 5.2.1 text as stored, the monsters' player view without stat blocks), never a second copy of the data:
//
//   GET /api/universe/browse/{category}         its entries in groups: name, meta, the page that holds it, and for an entry that has no
//                                               page of its own (a weapon's row, a condition) its reader text
//   GET /api/universe/browse/{category}/{key}   the reader of an entry that has its own page: its title, its line and its body
//
// The lists come from four forms the pages print: the browse lists (spells, monsters, magic items, gear, tools, feats, rules), the card
// grids (classes, species, backgrounds, campaign templates), the reference tables (weapons, armor, mounts and vehicles, each row with the
// definitions its property and mastery links name) and the conditions' sections.

import (
	"encoding/json"
	"html"
	"net/http"
	"regexp"
	"strings"
	"sync"
)

// universeTabEntry is one entry of a category's list.
type universeTabEntry struct {
	Key  string `json:"key"`            // its page's last path part, the reader's key ("" when the entry has no page)
	Name string `json:"name"`           // its name, as the page prints it
	Meta string `json:"meta,omitempty"` // the line under the name
	Href string `json:"href,omitempty"` // its page on the site
	Img  string `json:"img,omitempty"`  // a monster's painted token
	Body string `json:"body,omitempty"` // the reader of an entry with no page of its own (HTML, from the page)
}

// universeTabGroup is a heading of the list and its entries, in the page's order.
type universeTabGroup struct {
	Name    string             `json:"name"`
	Entries []universeTabEntry `json:"entries"`
}

var (
	utListGroup  = regexp.MustCompile(`<h3 class="browse-group">(.*?)</h3>`)
	utListItem   = regexp.MustCompile(`<div class="list-item"[^>]*><a href="([^"]*)"><strong>(.*?)</strong></a> <span class="muted">(.*?)</span></div>`)
	utCard       = regexp.MustCompile(`(?s)<div class="category-card"><a href="([^"]*)">\s*<h3>(.*?)</h3>(.*?)</div>`)
	utCardDesc   = regexp.MustCompile(`(?s)<span class="count">(.*?)</span>|<p class="description">(.*?)</p>`)
	utHeading    = regexp.MustCompile(`(?s)<h2[^>]*>(.*?)</h2>`)
	utTable      = regexp.MustCompile(`(?s)<table class="ref">(.*?)</table>`)
	utHeadCell   = regexp.MustCompile(`(?s)<th[^>]*>(.*?)</th>`)
	utRow        = regexp.MustCompile(`(?s)<tr( class="grp")?>(.*?)</tr>`)
	utCell       = regexp.MustCompile(`(?s)<td[^>]*>(.*?)</td>`)
	utAnchor     = regexp.MustCompile(`href="#([a-z0-9-]+)"`)
	utTags       = regexp.MustCompile(`(?s)<[^>]+>`)
	utH1         = regexp.MustCompile(`(?s)^\s*(?:<style>.*?</style>)?\s*<img class="monster-token"[^>]*>\s*`)
	utTitle      = regexp.MustCompile(`(?s)<h1>(.*?)</h1>`)
	utLine       = regexp.MustCompile(`(?s)^\s*<p class="muted">(.*?)</p>`)
	utBackLink   = regexp.MustCompile(`(?s)<p><a href="/universe[^"]*">←[^<]*</a></p>`)
	utLeadEmoji  = regexp.MustCompile(`^[^\p{L}\p{N}]+\s*`)
	utConditions = regexp.MustCompile(`(?s)<h2 id="([a-z-]+)">(.*?)</h2>`)
	utDefHead    = regexp.MustCompile(`(?s)<h3 id="([a-z0-9-]+)">(.*?)</h3>`)
	utAnyHead    = regexp.MustCompile(`<h[1-3][ >]`)
)

// utText is a fragment's plain text (tags removed, entities kept as the page wrote them).
func utText(s string) string {
	return strings.Join(strings.Fields(utTags.ReplaceAllString(s, " ")), " ")
}

// utName is a heading without the emoji the pages put in front of it ("✨ Fireball": "Fireball").
func utName(s string) string { return utLeadEmoji.ReplaceAllString(utText(s), "") }

// utKey is an entry's key: its page's last path part.
func utKey(href string) string {
	href = strings.TrimSuffix(href, "/")
	if i := strings.LastIndex(href, "/"); i >= 0 {
		return href[i+1:]
	}
	return href
}

// universeTabList reads a category's list from its page. ok is false for a category the Universe has no page for.
func universeTabList(category string) ([]universeTabGroup, bool) {
	if category == "srd" {
		return nil, false
	}
	content, found := universeContent(category, []string{category})
	if found != universeFound {
		return nil, false
	}
	var groups []universeTabGroup
	add := func(group string, en universeTabEntry) {
		if n := len(groups); n == 0 || groups[n-1].Name != group {
			groups = append(groups, universeTabGroup{Name: group})
		}
		groups[len(groups)-1].Entries = append(groups[len(groups)-1].Entries, en)
	}
	switch {
	case strings.Contains(content, `class="list-item"`): // a browse list: its groups in order, each with its entries
		heads := utListGroup.FindAllStringSubmatchIndex(content, -1)
		for i, h := range heads {
			to := len(content)
			if i+1 < len(heads) {
				to = heads[i+1][0]
			}
			group := utText(content[h[2]:h[3]])
			for _, m := range utListItem.FindAllStringSubmatch(content[h[1]:to], -1) {
				en := universeTabEntry{Key: utKey(html.UnescapeString(m[1])), Name: utText(m[2]), Meta: utText(m[3]), Href: html.UnescapeString(m[1])}
				if category == "monsters" {
					en.Img = monsterTokenURL(en.Key)
				}
				add(group, en)
			}
		}
	case strings.Contains(content, `class="category-card"`): // a card grid: one group
		for _, m := range utCard.FindAllStringSubmatch(content, -1) {
			var meta []string
			for _, d := range utCardDesc.FindAllStringSubmatch(m[3], -1) {
				if t := utText(d[1] + d[2]); t != "" {
					meta = append(meta, t)
				}
			}
			add("", universeTabEntry{Key: utKey(html.UnescapeString(m[1])), Name: utText(m[2]), Meta: strings.Join(meta, " · "), Href: html.UnescapeString(m[1])})
		}
	case category == "conditions": // one section a condition
		for _, m := range utConditions.FindAllStringSubmatchIndex(content, -1) {
			body := utUntilHeading(content[m[1]:])
			id := content[m[2]:m[3]]
			add("", universeTabEntry{Name: utText(content[m[4]:m[5]]), Meta: utText(firstParagraph(body)), Href: "/universe/conditions#" + id, Body: body})
		}
	case strings.Contains(content, `class="ref"`): // reference tables: a row an entry, under its heading or its table's group row
		defs := utDefinitions(content)
		heads := utHeading.FindAllStringSubmatchIndex(content, -1)
		for _, t := range utTable.FindAllStringSubmatchIndex(content, -1) {
			group := ""
			for _, h := range heads {
				if h[0] < t[0] {
					group = utText(content[h[2]:h[3]])
				}
			}
			table := content[t[2]:t[3]]
			var cols []string
			for _, c := range utHeadCell.FindAllStringSubmatch(table, -1) {
				cols = append(cols, utText(c[1]))
			}
			rowGroup := group
			for _, r := range utRow.FindAllStringSubmatch(table, -1) {
				cells := utCell.FindAllStringSubmatch(r[2], -1)
				if len(cells) == 0 {
					continue
				}
				if r[1] != "" { // a group row ("Light Armor (1 Minute to Don or Doff)")
					rowGroup = utText(cells[0][1])
					continue
				}
				en := universeTabEntry{Name: utText(cells[0][1]), Href: "/universe/" + category}
				var meta []string
				var body strings.Builder
				body.WriteString(`<table class="ref"><tbody>`)
				var named []string
				for i := 1; i < len(cells); i++ {
					v := cells[i][1]
					if t := utText(v); t != "" && t != "—" && len(meta) < 3 {
						meta = append(meta, t)
					}
					col := ""
					if i < len(cols) {
						col = cols[i]
					}
					body.WriteString(`<tr><th>` + col + `</th><td>` + utAnchor.ReplaceAllString(v, `href="/universe/`+category+`#$1"`) + `</td></tr>`)
					for _, a := range utAnchor.FindAllStringSubmatch(v, -1) {
						if !containsString(named, a[1]) {
							named = append(named, a[1])
						}
					}
				}
				body.WriteString(`</tbody></table>`)
				for _, id := range named { // the definitions of the properties and the mastery the row names, from the same page
					if d, ok := defs[id]; ok {
						body.WriteString(d)
					}
				}
				en.Meta, en.Body = strings.Join(meta, " · "), body.String()
				add(rowGroup, en)
			}
		}
	default:
		return nil, false
	}
	return groups, true
}

// utDefinitions: a page's definitions by id ("prop-light", "mastery-vex"): each h3 with an id and the paragraphs after it.
func utDefinitions(content string) map[string]string {
	out := map[string]string{}
	for _, m := range utDefHead.FindAllStringSubmatchIndex(content, -1) {
		out[content[m[2]:m[3]]] = `<h4>` + content[m[4]:m[5]] + `</h4>` + utUntilHeading(content[m[1]:])
	}
	return out
}

// utUntilHeading: a page from a point up to its next heading (h1 to h3) or its end.
func utUntilHeading(s string) string {
	if loc := utAnyHead.FindStringIndex(s); loc != nil {
		return s[:loc[0]]
	}
	return s
}

// firstParagraph: a section's first paragraph.
func firstParagraph(s string) string {
	if i := strings.Index(s, "<p>"); i >= 0 {
		if j := strings.Index(s[i:], "</p>"); j >= 0 {
			return s[i+3 : i+j]
		}
	}
	return ""
}

// universeTabReader: an entry's page as the reader shows it: its title, its line (the muted line under the title) and its body, without
// the page's back link. ok is false when the entry has no page.
func universeTabReader(category, key string) (title, line, body string, ok bool) {
	content, found := universeContent(category, []string{category, key})
	if found != universeFound || strings.Contains(content, "not found</h1>") || strings.Contains(content, "<h1>Not found</h1>") {
		return "", "", "", false
	}
	content = utBackLink.ReplaceAllString(content, "")
	content = utH1.ReplaceAllString(content, "") // a monster's token: the tab draws its own
	if m := utTitle.FindStringSubmatchIndex(content); m != nil {
		title = utName(content[m[2]:m[3]])
		content = content[:m[0]] + content[m[1]:]
	}
	if m := utLine.FindStringSubmatchIndex(content); m != nil {
		line = utText(content[m[2]:m[3]])
		content = content[:m[0]] + content[m[1]:]
	}
	return title, line, strings.TrimSpace(content), true
}

// The lists are the SRD's and change only with a deploy (the catalogue is seeded at start), so each is read once a process.
var (
	universeTabMu    sync.Mutex
	universeTabLists = map[string][]universeTabGroup{}
)

// handleUniverseBrowse godoc
// @Summary Browse a Universe category
// @Description The Universe tab's lists and reader (see the file's head): a category's entries in groups (name, meta, the page that holds
// @Description it), or with a key the reader of one entry that has its own page (its title, its line and its body).
// @Tags Universe
// @Produce json
// @Param category path string true "The category (spells, monsters, magic-items, gear, tools, feats, rules, ...)"
// @Param key path string false "An entry's key"
// @Success 200 {object} map[string]interface{} "The category's groups, or the entry's reader"
// @Failure 404 {object} map[string]interface{} "No such category or entry"
// @Router /universe/browse/{category} [get]
// @Router /universe/browse/{category}/{key} [get]
func handleUniverseBrowse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, "GET")
		return
	}
	parts := strings.SplitN(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/universe/browse/"), "/"), "/", 2)
	category := parts[0]
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	if len(parts) == 2 && parts[1] != "" {
		title, line, body, ok := universeTabReader(category, parts[1])
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "not_found", "message": "No such entry in this category."})
			return
		}
		out := map[string]string{"title": title, "line": line, "body": body}
		if category == "monsters" {
			out["img"] = monsterTokenURL(parts[1])
		}
		json.NewEncoder(w).Encode(out)
		return
	}
	universeTabMu.Lock()
	groups, cached := universeTabLists[category]
	universeTabMu.Unlock()
	if !cached {
		var ok bool
		if groups, ok = universeTabList(category); !ok {
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "no_category", "message": "The Universe has no such category."})
			return
		}
		universeTabMu.Lock()
		universeTabLists[category] = groups
		universeTabMu.Unlock()
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"category": category, "groups": groups})
}
