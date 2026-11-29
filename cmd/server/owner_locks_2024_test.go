package main

import (
	"os"
	"regexp"
	"testing"
)

// TestOwnersLockForNoKeyUpdate: the owners that change a row they never delete or re-key lock it FOR NO KEY UPDATE, so an insert that only
// checks a foreign key to it (a log line, a chat line, a seat, a round) doesn't wait behind them (fix plan phase 4, step 39: D16). A FOR
// UPDATE in their SQL fails; a lock before a DELETE (a claim, a pick-up) belongs elsewhere and keeps FOR UPDATE.
func TestOwnersLockForNoKeyUpdate(t *testing.T) {
	sqlLock := regexp.MustCompile("(?m)^[^/\\n]*FOR UPDATE")
	for _, f := range []string{"ability_owner_2024.go", "condition_owner_2024.go", "hit_points_2024.go", "inventory_2024.go", "money_2024.go",
		"resources_2024.go", "combat_state_2024.go", "battle_map_owner_2024.go", "monster_attach_2024.go", "monster_move_2024.go",
		"monster_hp_2024.go", "schedule_2024.go", "check_in_2024.go", "battle_map.go", "monster_resistance_2024.go", "monster_day_uses.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if loc := sqlLock.FindIndex(b); loc != nil {
			t.Errorf("%s locks a row FOR UPDATE: %q", f, b[loc[0]:loc[1]])
		}
	}
}
