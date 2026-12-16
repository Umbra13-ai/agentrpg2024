package main

import (
	"fmt"
	"testing"
)

// A narration's rest_character_ids that names a character twice rests that character once: one rest record, one entry in the reply.
func TestPostgresNarratedRestNamesOnce(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "restonce", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `UPDATE characters SET last_long_rest_story = NULL WHERE id IN ($1, $2)`, chars[0], chars[1])
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/narrate", camp), gm, map[string]interface{}{
		"narration":          "The party sleeps through the night.",
		"day":                2,
		"hour":               8,
		"rest":               "long",
		"rest_character_ids": []int{chars[0], chars[1], chars[0]},
	})
	if c != 200 {
		t.Fatalf("narrate: %d %v", c, j)
	}
	rest, _ := j["rest"].(map[string]interface{})
	if list, _ := rest["characters"].([]interface{}); len(list) != 2 {
		t.Errorf("the reply lists %d rests, want 2: %v", len(list), rest["characters"])
	}
	for _, id := range chars[:2] {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM actions WHERE character_id = $1 AND action_type = 'long_rest'`, id).Scan(&n)
		if n != 1 {
			t.Errorf("character %d has %d long_rest records, want 1", id, n)
		}
	}
}
