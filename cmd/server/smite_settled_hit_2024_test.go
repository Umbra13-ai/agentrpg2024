package main

import (
	"fmt"
	"strings"
	"testing"
)

// A smite is cast on the settled hit, never before it (smite_2024.go: planSmite, castPlannedSmite; code review of f7e4dc1): a miss spends
// nothing and leaves no GM task or slot mark (N14); Paladin's Smite rolls Divine Smite's own level whatever level the words name (N2); a
// used Bonus Action refuses the smite before anything is spent, and a cast spends it (N3); Shining Smite starts the caster's Concentration
// and its GM task stays live while it lasts (N7); words that decline the smite cast none (N1); Divine Smite, instantaneous, leaves the GM
// nothing to run (N11).
func TestPostgresSmiteOnTheSettledHit(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "settled smites", 1)
	tok, char, mon := toks[0], chars[0], mons[0]
	pgExec(t, `UPDATE characters SET class = 'paladin', subclass = NULL, level = 5, cha = 16, str = 18,
		known_spells = '[]'::jsonb, prepared_spells = '["divine-smite","searing-smite","shining-smite"]'::jsonb,
		inventory = COALESCE(inventory,'[]'::jsonb) || '[{"name":"Longsword","quantity":1}]'::jsonb,
		equipped_main_hand = 'Longsword', equipped_off_hand = NULL, concentrating_on = NULL WHERE id = $1`, char)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/add", camp), gm, map[string]interface{}{"combatants": []map[string]interface{}{
		{"name": "Smite Wall", "monster_key": "goblin-warrior", "hp": 900, "ac": 99}}}); c != 200 {
		t.Fatalf("add a monster no attack hits: %d %v", c, j)
	}
	wall := monsterIDsByKeyOrName(camp, "Smite Wall")[0]
	newTurn := func(bonusUsed bool) {
		pgExec(t, `UPDATE combat_state SET round_number = round_number + 1 WHERE lobby_id = $1 AND active = true`, camp)
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = $2, attacks_remaining = NULL,
			spell_slots_used = '{}'::jsonb, slot_spent_turn = '', class_resources_used = '{}'::jsonb WHERE id = $1`, char, bonusUsed)
		pgTurnTo(t, camp, char)
	}
	read := func() (slots, slotTurn, conc string, bonus bool) {
		db.QueryRow(`SELECT COALESCE(spell_slots_used,'{}')::text, COALESCE(slot_spent_turn,''), COALESCE(concentrating_on,''), COALESCE(bonus_action_used,false)
			FROM characters WHERE id = $1`, char).Scan(&slots, &slotTurn, &conc, &bonus)
		return
	}
	openItems := func(entry string) int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM gm_open_items WHERE lobby_id = $1 AND entry = $2 AND resolved_at IS NULL`, camp, entry).Scan(&n)
		return n
	}
	attack := func(target int, words string, bonusUsed bool) string {
		t.Helper()
		newTurn(bonusUsed)
		c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "target_id": target, "description": words})
		if c >= 500 {
			t.Fatalf("attack %q: %d %v", words, c, j)
		}
		return fmt.Sprint(j["result"])
	}
	hit := func(words string, bonusUsed bool) string {
		t.Helper()
		for try := 0; try < 10; try++ {
			if res := attack(mon, words, bonusUsed); strings.Contains(res, "HIT") {
				return res
			}
		}
		t.Fatalf("no hit in 10 attacks: %q", words)
		return ""
	}

	// N14: a miss casts nothing: no slot spent or marked, no GM task, the Bonus Action unused
	res := ""
	for try := 0; try < 10; try++ { // a natural 20 hits even AC 99: roll again, so the die can't decide the test
		if res = attack(wall, "searing smite", false); strings.Contains(res, "MISS") {
			break
		}
		pgExec(t, `UPDATE gm_open_items SET resolved_at = now() WHERE lobby_id = $1 AND entry = 'Searing Smite'`, camp)
		pgExec(t, `UPDATE characters SET concentrating_on = NULL WHERE id = $1`, char)
	}
	if !strings.Contains(res, "MISS") {
		t.Fatalf("an attack at AC 99 hit 10 times: %q", res)
	}
	if slots, slotTurn, _, bonus := read(); slots != "{}" || slotTurn != "" || bonus || openItems("Searing Smite") != 0 {
		t.Errorf("a missed Searing Smite left slots %s, slot mark %q, bonus action %v, %d GM tasks", slots, slotTurn, bonus, openItems("Searing Smite"))
	}

	// N1: words that decline the smite cast none
	res = hit("I attack without smite", false)
	if slots, _, _, bonus := read(); strings.Contains(res, "Divine Smite") || slots != "{}" || bonus {
		t.Errorf("\"without smite\": %q, slots %s, bonus action %v", res, slots, bonus)
	}

	// N3: a used Bonus Action refuses the smite before anything is spent; a cast spends it
	res = hit("smite", true)
	if slots, _, _, _ := read(); !strings.Contains(res, "Cannot use Divine Smite") || !strings.Contains(strings.ToLower(res), "bonus action") || slots != "{}" {
		t.Errorf("a smite after the Bonus Action was used: %q, slots %s", res, slots)
	}
	res = hit("smite", false)
	if slots, _, _, bonus := read(); !strings.Contains(res, "Divine Smite, ") || !strings.Contains(slots, `"1": 1`) || !bonus {
		t.Errorf("a smite on a hit: %q, slots %s, bonus action used %v", res, slots, bonus)
	}
	// N11: Divine Smite is instantaneous: no GM task
	if n := openItems("Divine Smite"); n != 0 {
		t.Errorf("Divine Smite left %d GM tasks", n)
	}

	// N2: Paladin's Smite rolls Divine Smite's level 1 dice (2d8, 4d8 on a Critical Hit), never the level the words name, and spends no slot
	res = hit("free smite 9", false)
	if slots, _, _, _ := read(); !(strings.Contains(res, "Divine Smite, 2d8 ") || strings.Contains(res, "Divine Smite, 4d8 ")) || strings.Contains(res, "10d8") || slots != "{}" {
		t.Errorf("Paladin's Smite with level 9 named: %q, slots %s", res, slots)
	}

	// N7: Shining Smite starts the caster's Concentration, and its GM task is from the caster and live
	res = hit("shining smite", false)
	if _, _, conc, _ := read(); !strings.Contains(res, "Shining Smite, ") || !strings.EqualFold(conc, "Shining Smite") {
		t.Errorf("Shining Smite: %q, concentrating on %q", res, conc)
	}
	list, _, err := gmOpenItems(camp, false)
	if err != nil {
		t.Fatal(err)
	}
	live := false
	for _, it := range list {
		if strings.Contains(fmt.Sprint(it), "Shining Smite") {
			live = true
		}
	}
	if !live {
		t.Errorf("Shining Smite's GM task is not in the GM's live list: %+v", list)
	}
	// its task ends with the caster's Concentration
	breakConcentration(char)
	list, _, _ = gmOpenItems(camp, false)
	for _, it := range list {
		if strings.Contains(fmt.Sprint(it), "Shining Smite") {
			t.Errorf("Shining Smite's GM task outlived the caster's Concentration: %+v", it)
		}
	}
}
