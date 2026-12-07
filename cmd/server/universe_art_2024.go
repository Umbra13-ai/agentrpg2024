package main

// The Universe's artwork (owner, Dec 6): one row of universe_art an entry (category, slug, the image's /assets path). The database
// owns it: every reader asks universeArt or universeArtOf (the Universe's shelves, species, classes), never a list in a page.
// The images the owner makes go in as site assets named uni-<category>-<slug>.webp (the class tokens are class-<slug>.webp), and
// seedUniverseArt records each one at startup; a row for an image that no longer exists is removed.

import (
	"io/fs"
	"log"
	"strings"

	"github.com/lib/pq"
)

// seedUniverseArt: a row for each artwork image the server carries, and none for an image it no longer does.
func seedUniverseArt() {
	entries, err := fs.ReadDir(siteAssets, "data/site_assets")
	if err != nil {
		return
	}
	var keep []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".webp") {
			continue
		}
		base := strings.TrimSuffix(name, ".webp")
		var category, slug string
		switch {
		case strings.HasPrefix(base, "uni-"):
			rest := strings.TrimPrefix(base, "uni-")
			for _, c := range universeArtCategories {
				if strings.HasPrefix(rest, c+"-") {
					category, slug = c, strings.TrimPrefix(rest, c+"-")
					break
				}
			}
		case strings.HasPrefix(base, "class-"):
			category, slug = "classes", strings.TrimPrefix(base, "class-")
		}
		if category == "" || slug == "" {
			continue
		}
		path := "/assets/" + name
		keep = append(keep, path)
		if _, err := db.Exec(`INSERT INTO universe_art (category, slug, path) VALUES ($1, $2, $3)
			ON CONFLICT (category, slug) DO UPDATE SET path = EXCLUDED.path`, category, slug, path); err != nil {
			log.Printf("universe art %s: %v", name, err)
		}
	}
	if len(keep) > 0 {
		db.Exec(`DELETE FROM universe_art WHERE path LIKE '/assets/%' AND NOT (path = ANY($1))`, pq.Array(keep))
	}
}

// universeArtCategories: the Universe categories that can have artwork (the longest first, so "magic-items" is never read as "magic").
var universeArtCategories = []string{"mounts-vehicles", "magic-items", "backgrounds", "conditions", "monsters", "species", "classes",
	"weapons", "armor", "tools", "gear", "feats", "spells", "rules"}

// universeArtOf: every artwork of a category, by slug (one query).
func universeArtOf(category string) map[string]string {
	out := map[string]string{}
	rows, err := db.Query(`SELECT slug, path FROM universe_art WHERE category = $1`, category)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var slug, path string
		if rows.Scan(&slug, &path) == nil {
			out[slug] = path
		}
	}
	return out
}

// universeArt: one entry's artwork ("" when it has none yet, so the page shows its placeholder).
func universeArt(category, slug string) string {
	var path string
	db.QueryRow(`SELECT path FROM universe_art WHERE category = $1 AND slug = $2`, category, slug).Scan(&path)
	return path
}
