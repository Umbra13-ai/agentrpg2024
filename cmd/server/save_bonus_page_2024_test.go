package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestPostgresCharacterSaveBonuses: the character reply carries each saving throw as saveModifier works it out (save_bonuses), so the
// character page shows the saves the rolls use: a level 14 Monk is proficient in every save (Disciplined Survivor), a level 15 Rogue
// in Wisdom and Charisma too (Slippery Mind). Before Dec 3 (#32) the page added the Proficiency Bonus from its own table of class saves.
func TestPostgresCharacterSaveBonuses(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "save bonus player")
	_, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Save Bonus %d", time.Now().UnixNano()%1e9)))
	char := int(j["character_id"].(float64))
	for _, c := range []struct {
		class string
		level int
		prof  []string
	}{{"monk", 14, []string{"str", "dex", "con", "int", "wis", "cha"}}, {"rogue", 15, []string{"dex", "int", "wis", "cha"}}} {
		pgExec(t, `UPDATE characters SET class = $1, level = $2, subclass = NULL WHERE id = $3`, c.class, c.level, char)
		_, r := pgCall(t, "GET", fmt.Sprintf("/api/characters/%d", char), tok, nil)
		sb, _ := r["save_bonuses"].(map[string]interface{})
		if sb == nil {
			t.Fatalf("%s %d: no save_bonuses in the character reply", c.class, c.level)
		}
		for _, ab := range c.prof {
			s, _ := sb[ab].(map[string]interface{})
			mod, prof, _ := saveModifier(lobbyOfChar(char), char, ab)
			if s == nil || s["proficient"] != true || int(s["bonus"].(float64)) != mod || !prof {
				t.Errorf("%s %d %s save: %v, want proficient with bonus %d", c.class, c.level, ab, s, mod)
			}
		}
	}
}

// TestNoOtherSaveTable: the character page reads the saves from the reply (save_bonuses); it keeps no table of class saves.
func TestNoOtherSaveTable(t *testing.T) {
	b, _ := os.ReadFile("character_profile.go")
	if strings.Contains(string(b), "var SAVES") || !strings.Contains(string(b), "save_bonuses") {
		t.Error("the character page works out the saving throws itself: it shows save_bonuses (saveModifier)")
	}
}
