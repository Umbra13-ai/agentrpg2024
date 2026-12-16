package main

import (
	"fmt"
	"strings"
	"testing"
)

// R41: a Signature Spell's free cast is one ledger (class_resources_used "signature_<slug>"): cast through the signature-spells route or
// POST /api/action, the second free cast is refused, every reader shows it used, and a Long Rest gives it back.
func TestPostgresSignatureSpellsOneLedger(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "signature", 1)
	tok, char, mon := toks[0], chars[0], mons[0]
	pgExec(t, `UPDATE characters SET class = 'wizard', subclass = NULL, level = 20, intl = 20, class_resources_used = '{}'::jsonb,
		signature_spells = '["fireball","counterspell"]'::jsonb, known_spells = '["fireball","counterspell"]'::jsonb, prepared_spells = '["fireball"]'::jsonb,
		spell_slots_used = '{"3": 3}'::jsonb, inventory = COALESCE(inventory,'[]'::jsonb) || '[{"name":"Component Pouch","quantity":1}]'::jsonb WHERE id = $1`, char)
	ready := func() {
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, slot_spent_turn = '' WHERE id = $1`, char)
		pgTurnTo(t, camp, char)
	}
	ready()
	c, j := pgCall(t, "POST", "/api/characters/signature-spells", tok, map[string]interface{}{"character_id": char, "action": "cast", "spell": "fireball", "target_ids": []int{mon}, "description": "at the goblins"})
	if c != 200 || !signatureUsed(char, "fireball") {
		t.Fatalf("Fireball through the signature-spells route: %d %v (used %v)", c, j, signatureUsed(char, "fireball"))
	}
	ready()
	c, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "fireball", "slot_level": 3, "target_id": mon, "description": "signature fireball"})
	if res := fmt.Sprint(j["result"]) + fmt.Sprint(j["message"]); c == 200 && strings.Contains(res, "Signature Spells: no spell slot") {
		t.Errorf("a second free Fireball through POST /api/action: %d %q", c, res)
	}
	_, view := pgCall(t, "GET", "/api/my-turn", tok, nil)
	if !strings.Contains(fmt.Sprint(view["signature_spells"]), "available:false") {
		t.Errorf("my-turn doesn't show the free Fireball used: %v", view["signature_spells"])
	}
	pgExec(t, `UPDATE combat_state SET active = false WHERE lobby_id = $1`, camp)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", char), tok, map[string]interface{}{"type": "long"}); c != 200 {
		t.Fatalf("a Long Rest: %d %v", c, j)
	}
	if signatureUsed(char, "fireball") {
		t.Error("a Long Rest didn't give the free Fireball back")
	}
}
