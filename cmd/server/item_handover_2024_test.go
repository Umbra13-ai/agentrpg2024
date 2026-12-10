package main

import (
	"fmt"
	"strings"
	"testing"
)

// Survey step 5 (Dec 10): an interact that names an item and an ally hands it over: the server moves it into the ally's pack, part of
// a stack with amount; an item not carried is refused; an interact with no item stays the GM's to rule on.
func TestPostgresInteractHandsAnItemOver(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "handover", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgCall(t, "PATCH", fmt.Sprintf("/api/campaigns/%d/schedule", camp), gm, map[string]interface{}{"state": "off"})
	pgExec(t, `UPDATE characters SET inventory = '[{"id": "i1", "name": "Rope, Hempen", "quantity": 1}, {"id": "i2", "name": "Rations", "quantity": 5}]'::jsonb WHERE id = $1`, chars[0])
	has := func(id int, name string) int {
		n := 0
		for _, it := range inventoryOf(id) {
			if strings.EqualFold(itemStr(it, "name"), name) {
				n += itemQty(it)
			}
		}
		return n
	}
	c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "interact", "description": "I hand over the rope",
		"item": "Rope, Hempen", "target_character_id": chars[1]})
	if c != 200 || !strings.Contains(fmt.Sprint(j), "now in") {
		t.Fatalf("hand over the rope: %d %v", c, j)
	}
	if has(chars[0], "Rope, Hempen") != 0 || has(chars[1], "Rope, Hempen") != 1 {
		t.Errorf("the rope didn't move: giver %d, ally %d", has(chars[0], "Rope, Hempen"), has(chars[1], "Rope, Hempen"))
	}
	// part of a stack
	allyBefore := has(chars[1], "Rations")
	pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "interact", "description": "Two rations for you",
		"item": "Rations", "target_character_id": chars[1], "amount": 2})
	if has(chars[0], "Rations") != 3 || has(chars[1], "Rations") != allyBefore+2 {
		t.Errorf("two rations: giver %d, ally %d (had %d)", has(chars[0], "Rations"), has(chars[1], "Rations"), allyBefore)
	}
	// an item not carried: refused, nothing moved
	if c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "interact", "description": "Here, my lantern",
		"item": "Hooded Lantern", "target_character_id": chars[1]}); !strings.Contains(fmt.Sprint(j), "Nothing was moved") {
		t.Errorf("an item not carried: %d %v", c, j)
	}
	// no item named: the GM rules on it, nothing moves
	if c, j := pgCall(t, "POST", "/api/action", toks[1], map[string]interface{}{"action": "interact", "description": "I open the door"}); c != 200 || strings.Contains(fmt.Sprint(j), "pack") {
		t.Errorf("a plain interact: %d %v", c, j)
	}
}
