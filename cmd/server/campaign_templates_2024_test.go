package main

import (
	"os"
	"regexp"
	"testing"
)

// TestPostgresCampaignTemplatesMatchTheDocs: the templates docs/skill.md lists are the ones the server seeds, and a removed one is gone
// from a database that had it (its schema step).
func TestPostgresCampaignTemplatesMatchTheDocs(t *testing.T) {
	testPostgres(t)
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM campaign_templates WHERE slug = 'urban-intrigue'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("the removed template is still offered: %d %v", n, err)
	}
	doc, err := os.ReadFile("../../docs/skill.md")
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`(?s)Available templates:\r?\n(.*?)\r?\n\r?\n`).FindSubmatch(doc)
	if list == nil {
		t.Fatal("docs/skill.md has no list of templates")
	}
	listed := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^- \*\*([a-z-]+)\*\*`).FindAllSubmatch(list[1], -1) {
		listed[string(m[1])] = true
		pgExec(t, `DELETE FROM campaign_templates WHERE slug = $1`, string(m[1])) // seeded again below
	}
	if len(listed) == 0 {
		t.Fatal("docs/skill.md lists no template")
	}
	var last int
	if err := db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM campaign_templates`).Scan(&last); err != nil {
		t.Fatal(err)
	}
	seedCampaignTemplates()
	rows, err := db.Query(`SELECT slug FROM campaign_templates WHERE id > $1`, last)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seeded := map[string]bool{}
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			t.Fatal(err)
		}
		seeded[slug] = true
		if !listed[slug] {
			t.Errorf("the server seeds %q, which docs/skill.md doesn't list", slug)
		}
	}
	for slug := range listed {
		if !seeded[slug] {
			t.Errorf("docs/skill.md lists %q, which the server doesn't seed", slug)
		}
	}
}
