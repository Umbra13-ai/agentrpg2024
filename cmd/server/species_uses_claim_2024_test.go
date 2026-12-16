package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// D8: a species use is claimed in one guarded statement on its own key: ten claims at once of a use with 2 left give 2; two different uses
// claimed at once are both recorded (a Goliath's giant_ancestry and large_form at once lost one key).
func TestPostgresSpeciesUsesClaimedOnce(t *testing.T) {
	testPostgres(t)
	_, toks, _, chars, _ := pgFightWith(t, "species claim", 1)
	_, char := toks[0], chars[0]
	pgExec(t, `UPDATE characters SET species_uses = '{}'::jsonb WHERE id = $1`, char)
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := claimSpeciesUse(char, "giant_ancestry", 2); ok {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wins != 2 {
		t.Errorf("ten claims at once of a use with 2 left: %d succeeded", wins)
	}
	pgExec(t, `UPDATE characters SET species_uses = '{}'::jsonb WHERE id = $1`, char)
	for round := 0; round < 5; round++ {
		pgExec(t, `UPDATE characters SET species_uses = '{}'::jsonb WHERE id = $1`, char)
		wg.Add(2)
		go func() { defer wg.Done(); claimSpeciesUse(char, "giant_ancestry", 2) }()
		go func() { defer wg.Done(); claimSpeciesUse(char, "large_form", 1) }()
		wg.Wait()
		u := loadSpeciesUses(char)
		if u.Used["giant_ancestry"] != 1 || u.Used["large_form"] != 1 {
			t.Fatalf("two different uses at once: %v", u.Used)
		}
	}
}

// Only species_abilities.go writes species_uses (its claim, release, effect and reset statements).
func TestNoOtherSpeciesUsesWriter(t *testing.T) {
	re := regexp.MustCompile(`(?i)SET\s+species_uses\s*=`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "species_abilities.go" || f == "database_init.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		if re.Match(b) {
			t.Errorf("%s writes species_uses: use claimSpeciesUse and the other writers in species_abilities.go", f)
		}
	}
}
