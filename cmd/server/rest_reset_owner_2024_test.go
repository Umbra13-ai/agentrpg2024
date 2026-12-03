package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresLongRestKeepsTheLessonsCount: a Long Rest gives back every spent slot and use through restoreSpent, and keeps the
// records that aren't uses (keptAcrossRests: the feats taken with Lessons of the First Ones). Before Dec 2 the Long Rest wrote '{}'
// over class_resources_used, so the count was lost and more feats could be taken.
func TestPostgresLongRestKeepsTheLessonsCount(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "rest lessons", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	id := chars[0]
	pgExec(t, `UPDATE characters SET species = 'human', last_long_rest_story = NULL, spell_slots_used = '{"1": 2}',
		class_resources_used = '{"lessons_feats": 1, "second_wind": 1, "holy_nimbus": 1}', indomitable_used = 1 WHERE id = $1`, id)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", id), toks[0], map[string]interface{}{"type": "long"}); c != 200 {
		t.Fatalf("long rest: %d %v", c, j)
	}
	var usesRaw, slotsRaw []byte
	var indomitable int
	db.QueryRow(`SELECT COALESCE(class_resources_used,'{}'), COALESCE(spell_slots_used,'{}'), COALESCE(indomitable_used,0) FROM characters WHERE id = $1`, id).
		Scan(&usesRaw, &slotsRaw, &indomitable)
	uses, slots := map[string]int{}, map[string]int{}
	json.Unmarshal(usesRaw, &uses)
	json.Unmarshal(slotsRaw, &slots)
	if uses["lessons_feats"] != 1 {
		t.Errorf("the Lessons of the First Ones count after a Long Rest: %s", usesRaw)
	}
	if uses["second_wind"] != 0 || uses["holy_nimbus"] != 0 || slots["1"] != 0 || indomitable != 0 {
		t.Errorf("a Long Rest gave back too little: uses %s, slots %s, Indomitable %d", usesRaw, slotsRaw, indomitable)
	}
}

// TestNoOtherRestReset: the spent counts (spell and Pact Magic slots, class_resources_used, Indomitable) are given back only by
// restoreSpent and the spent-count owner (resources_2024.go); no rest writes them by hand.
func TestNoOtherRestReset(t *testing.T) {
	re := regexp.MustCompile(`(spell_slots_used|pact_slots_used|class_resources_used) ?= ?'\{\}'|indomitable_used ?= ?0\b`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "resources_2024.go" || f == "database_init.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if re.MatchString(l) {
				t.Errorf("%s:%d resets spent counts by hand: restoreSpent (resources_2024.go)", f, n+1)
			}
		}
	}
}
