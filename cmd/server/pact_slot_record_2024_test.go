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
	pgExec(t, `UPDATE characters SET class = 'warlock', level = 5, spell_slots_used = '{}' WHERE id = $1`, id)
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

// TestNoOtherPactSlotRecord: a Warlock's Pact Magic slots are counted only in spell_slots_used (F132). The second record,
// pact_slots_used, let a GM route, a reaction order or a smite spend a slot the next cast read as unspent (Dec 2); it was retired
// Dec 3 (the column dropped in database_init.go), and no code may read or write it again.
func TestNoOtherPactSlotRecord(t *testing.T) {
	re := regexp.MustCompile(`pact_slots_used|\bs\.Pact\b|\.Pact\b\s*(=|\[|,|\})`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if tl := strings.TrimSpace(l); re.MatchString(l) && !strings.HasPrefix(tl, "//") && !strings.HasPrefix(tl, "--") &&
				!(f == "database_init.go" && strings.Contains(l, "DROP COLUMN IF EXISTS pact_slots_used")) {
				t.Errorf("%s:%d uses pact_slots_used, the retired second record of Pact Magic slots: they are counted in spell_slots_used (slotSpendChange, resources_2024.go)", f, n+1)
			}
		}
	}
}
