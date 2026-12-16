package main

import (
	"fmt"
	"strings"
	"testing"
)

// R15, R45: an unidentified item is not worked on any item route (use-charge spends nothing and names it by its look), and the armor
// pickers never wear unidentified or lost armor.
func TestPostgresUnidentifiedItemsOnTheItemRoutes(t *testing.T) {
	testPostgres(t)
	_, toks, _, chars, _ := pgFightWith(t, "unknown items", 1)
	tok, char := toks[0], chars[0]
	pgExec(t, `UPDATE characters SET class = 'fighter', level = 5, str = 16, armor_proficiencies = '["light","medium","heavy","shields"]'::jsonb, equipped_armor = NULL, inventory = $2::jsonb WHERE id = $1`, char,
		fmt.Sprintf(`[{"id":"w1","name":"Wand of Magic Missiles","location":"held","%s":true,"%s":"a crooked ash wand"},
		  {"id":"a1","name":"Breastplate","%s":true,"%s":"a dented chest piece"},
		  {"id":"a2","name":"Chain Mail","location":"lost"}]`, unidentifiedKey, appearsAsKey, unidentifiedKey, appearsAsKey))
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/equipment/use-charge", char), tok, map[string]interface{}{"item": "a crooked ash wand"})
	if res := fmt.Sprint(j); c == 200 || strings.Contains(res, "Magic Missiles") || !strings.Contains(res, "crooked ash wand") {
		t.Errorf("use-charge on an unidentified wand: %d %s", c, res)
	}
	var inv string
	db.QueryRow(`SELECT inventory::text FROM characters WHERE id = $1`, char).Scan(&inv)
	if strings.Contains(inv, `"charges"`) {
		t.Errorf("use-charge on an unidentified wand spent charges: %s", inv)
	}
	if did, _, note := equipBestArmorAnswered(char); strings.Contains(did+note, "Breastplate") || strings.Contains(did+note, "Chain") {
		t.Errorf("the armor picker wore or named unidentified or lost armor: %q %q", did, note)
	}
	var worn string
	db.QueryRow(`SELECT COALESCE(equipped_armor,'') FROM characters WHERE id = $1`, char).Scan(&worn)
	if worn != "" {
		t.Errorf("armor worn: %q", worn)
	}
}
