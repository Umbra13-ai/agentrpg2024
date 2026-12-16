package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestPostgresCharacterSaveBonuses: the character reply carries each saving throw as saveModifier works it out (save_bonuses), so the
// character page shows the saves the rolls use: a level 14 Monk is proficient in every save (Disciplined Survivor), a level 15 Rogue
// in Wisdom and Charisma too (Slippery Mind). Before Dec 3 (#32) the page added the Proficiency Bonus from its own table of class saves.
func TestPostgresCharacterSaveBonuses(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "save bonus player")
	_, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Save Bonus %d", testStamp())))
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

// TestNoOtherSaveTable: the character sheets read the saves from the reply (save_bonuses, through the shared sheet model both sheets
// inline, data/sheet_model_2024.js); no sheet keeps a table of class saves.
func TestNoOtherSaveTable(t *testing.T) {
	model, _ := os.ReadFile("data/sheet_model_2024.js")
	if !strings.Contains(string(model), "s.save_bonuses") {
		t.Error("the sheet model does not read save_bonuses (saveModifier)")
	}
	for _, f := range []string{"data/sheet_model_2024.js", "data/phone_sheet_2024.html", "data/desktop_preview_2024.html", "character_profile.go"} {
		if b, _ := os.ReadFile(f); strings.Contains(string(b), "var SAVES") {
			t.Errorf("%s works out the saving throws itself: it shows save_bonuses (saveModifier)", f)
		}
	}
}
