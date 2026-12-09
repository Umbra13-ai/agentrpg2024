package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// I-ALDEN-22: a Lore Bard's Magical Discoveries spells are always prepared and castable, and the sheet's Spells Prepared group lists
// them with where they come from.
func TestPostgresMagicalDiscoveriesOnSheet(t *testing.T) {
	testPostgres(t)
	agent, _ := pgAgent(t, "lore-sheet")
	id := newTestCharacter(t, agent, fmt.Sprintf("Lore Sheet %d", time.Now().UnixNano()%1e9))
	pgExec(t, `UPDATE characters SET class = 'Bard', subclass = 'lore', level = 6, magical_discoveries = '["counterspell","remove-curse"]' WHERE id = $1`, id)
	g := spellGroupsForSheet(id, "Bard", 6, "lore", map[string]interface{}{})
	if len(g) == 0 {
		t.Fatal("no spell groups")
	}
	s := fmt.Sprint(g[0]["spells"])
	for _, want := range []string{"Counterspell", "Remove Curse", "Magical Discoveries"} {
		if !strings.Contains(s, want) {
			t.Errorf("Spells Prepared lacks %q: %s", want, s)
		}
	}
	if ok, why := spellAvailable(id, "counterspell", "cast Counterspell"); !ok {
		t.Errorf("Counterspell isn't castable: %s", why)
	}
}
