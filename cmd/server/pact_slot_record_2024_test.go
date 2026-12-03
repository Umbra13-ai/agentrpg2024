package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestPostgresWarlockSlotSpentByTheGMIsSpentForCasts: a Pact Magic slot a GM route spends (spendSlot: Counterspell, Hurl Through
// Hell) is in spell_slots_used, the record a Warlock's casts read (F132). Before Dec 2 it went to pact_slots_used and the next cast
// found the slot unspent.
func TestPostgresWarlockSlotSpentByTheGMIsSpentForCasts(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "pg pact record")
	c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Pact %d", time.Now().UnixNano()%1e9)))
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	id := int(j["character_id"].(float64))
	pgExec(t, `UPDATE characters SET class = 'warlock', level = 5, spell_slots_used = '{}', pact_slots_used = '{}' WHERE id = $1`, id)
	if !spendSlot(id, "warlock", 5, 3) || !spendSlot(id, "warlock", 5, 1) {
		t.Fatal("a level 5 Warlock has two Pact Magic slots")
	}
	if spendSlot(id, "warlock", 5, 3) {
		t.Error("a third Pact Magic slot was spent")
	}
	var raw []byte
	db.QueryRow(`SELECT COALESCE(spell_slots_used,'{}') FROM characters WHERE id = $1`, id).Scan(&raw)
	used := map[string]int{}
	json.Unmarshal(raw, &used)
	if used["3"] != 2 {
		t.Errorf("spell_slots_used after two Pact Magic slots: %s", raw)
	}
}

// TestNoOtherPactSlotRecord: a Warlock's Pact Magic slots are spent in spell_slots_used (F132); nothing spends or regains them in
// pact_slots_used (s.Pact) — only the Long Rest clears it.
func TestNoOtherPactSlotRecord(t *testing.T) {
	re := regexp.MustCompile(`counts = s\.Pact|SlotIn\(s\.Pact|s\.Pact\[`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) {
				t.Errorf("%s:%d spends a Pact Magic slot in pact_slots_used: spell_slots_used (slotSpendChange, resources_2024.go)", f, n+1)
			}
		}
	}
}
