package main

import (
	"regexp"
	"strings"
	"sync"
	"testing"
)

// TestPostgresRestUseClaimedOnce: a feature usable once (or N times) per rest is claimed by one guarded statement (claimRestUse,
// claimRestCount in resources_2024.go). Eight claims at once give one use; a counted feature stops at its number; the GM routes
// refuse the second use.
func TestPostgresRestUseClaimedOnce(t *testing.T) {
	testPostgres(t)
	gm, _, _, chars, _ := pgFightWith(t, "restonce", 2)
	rogue, warlock := chars[0], chars[1]
	pgExec(t, `UPDATE characters SET class = 'Rogue', subclass = 'Thief', level = 20, stroke_of_luck_used = false, uncanny_metabolism_used = false WHERE id = $1`, rogue)
	pgExec(t, `UPDATE characters SET class = 'Warlock', subclass = 'Fiend', level = 6, cha = 14, dark_ones_luck_count = 0, dark_ones_luck_used = false WHERE id = $1`, warlock)

	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if claimRestUse(rogue, "uncanny_metabolism_used") {
				mu.Lock()
				won++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if won != 1 {
		t.Errorf("8 claims at once: %d won", won)
	}
	if claimRestUse(rogue, "bonus_action_used") {
		t.Error("a column that is not a rest use was claimed")
	}

	for i, want := range []int{200, 400} {
		if c, b := pgCall(t, "POST", "/api/gm/stroke-of-luck", gm, map[string]interface{}{"character_id": rogue, "mode": "attack"}); c != want {
			t.Errorf("Stroke of Luck use %d: %d %v", i+1, c, b)
		}
	}
	// Charisma 14: two uses of Dark One's Own Luck, then none
	for i, want := range []int{200, 200, 400} {
		if c, b := pgCall(t, "POST", "/api/gm/dark-ones-luck", gm, map[string]interface{}{"character_id": warlock, "roll_type": "saving", "original_roll": 9}); c != want {
			t.Errorf("Dark One's Own Luck use %d: %d %v", i+1, c, b)
		}
	}
	var count int
	var used bool
	db.QueryRow(`SELECT COALESCE(dark_ones_luck_count,0), COALESCE(dark_ones_luck_used,false) FROM characters WHERE id = $1`, warlock).Scan(&count, &used)
	if count != 2 || !used {
		t.Errorf("Dark One's Own Luck: count %d used %v, want 2 true", count, used)
	}
}

// TestNoOtherRestUseWriter: the once-per-rest marks in their own columns are set only by claimRestUse / claimRestCount
// (resources_2024.go); a rest may reset them to false or 0. Before Dec 2 eight routes read the mark, then wrote it.
func TestNoOtherRestUseWriter(t *testing.T) {
	var cols []string
	for c := range restUseMarks {
		cols = append(cols, c)
	}
	cols = append(cols, "dark_ones_luck_used")
	reset := regexp.MustCompile(`^(false|0)\s*$`)
	for _, w := range columnWriters(t, cols, map[string]bool{"resources_2024.go": true}, func(file, col, rhs string) bool {
		return reset.MatchString(strings.Fields(rhs + " ")[0])
	}) {
		t.Errorf("%s: claim a once-per-rest use through claimRestUse / claimRestCount (resources_2024.go)", w)
	}
}
