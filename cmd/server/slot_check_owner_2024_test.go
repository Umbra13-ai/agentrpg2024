package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestPostgresSentTurnSlotCheckIsTheCasts: a sent turn's slot check (ptSlotProblem) gives the cast's answer (castSlot): a spell with
// no slot_level needs a slot of its own level. Before Dec 2 the sent turn accepted it when only a higher slot was free, and the cast
// then refused it.
func TestPostgresSentTurnSlotCheckIsTheCasts(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "pg slot check")
	c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Slots %d", time.Now().UnixNano()%1e9)))
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	id := int(j["character_id"].(float64))
	pgExec(t, `UPDATE characters SET class = 'wizard', level = 3, spell_slots_used = '{"1": 4}' WHERE id = $1`, id)
	sp := SRDSpell{Name: "Magic Missile", Level: 1}
	if p := ptSlotProblem(id, sp, "magic-missile", ptStep{}); p == "" {
		t.Error("a level 1 spell was accepted with every level 1 slot spent (the cast refuses it)")
	}
	up := ptStep{}
	up.SlotLevel = 2
	if p := ptSlotProblem(id, sp, "magic-missile", up); p != "" {
		t.Errorf("slot_level 2 with a level 2 slot free: %s", p)
	}
	if !slotFreeAtOrAbove(id, 1) {
		t.Error("the reminders: a level 1 spell can be upcast with a free level 2 slot")
	}
	pgExec(t, `UPDATE characters SET class = 'warlock', level = 5, spell_slots_used = '{}' WHERE id = $1`, id)
	if lvl, total, used := castSlot(id, "warlock", 5, 1); lvl != 3 || total != 2 || used != 0 {
		t.Errorf("a level 5 Warlock's level 1 spell: slot %d, %d of them, %d spent", lvl, total, used)
	}
}

// TestNoOtherSlotCheck: whether a cast has a slot is castSlot / slotFreeFor (resources_2024.go); nothing else reads spell_slots_used
// against the slot table to decide it.
func TestNoOtherSlotCheck(t *testing.T) {
	re := regexp.MustCompile(`characterSpellSlots\(`)
	allowed := map[string]bool{"resources_2024.go": true, "class_levels_2024.go": true}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || allowed[f] {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) && strings.Contains(l, "used") {
				t.Errorf("%s:%d checks a slot by hand: castSlot / slotFreeFor (resources_2024.go)", f, n+1)
			}
		}
	}
}
