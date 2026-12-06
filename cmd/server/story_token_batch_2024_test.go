package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresStoryTokensAreOneQuery: a page whose records show many different compendium monsters reads their tokens in one query, so its
// cost doesn't grow with the monsters a story has shown (staging's front page: 196 queries; its test campaigns showed a hundred monsters).
func TestPostgresStoryTokensAreOneQuery(t *testing.T) {
	testPostgres(t)
	camp, _, _ := liveTableFixture(t, "token batch", 1)
	path := fmt.Sprintf("/campaign/%d?view=mobile", camp)
	pgPage(t, path)
	_, base, _, _ := pgPage(t, path)
	const monsters = 120
	var keys []string
	for i := 0; i < monsters; i++ {
		key := fmt.Sprintf("custom:zz-token-batch-%d-%d", time.Now().UnixNano(), i)
		keys = append(keys, key)
		pgExec(t, `INSERT INTO custom_monsters (key, definition, stats, source_note, token, token_type, token_updated_at) VALUES ($1, '{}', '{}', 'invented', '\x00', 'image/webp', now())`, key)
		pgExec(t, `INSERT INTO actions (lobby_id, action_type, description, result, creatures) VALUES ($1, 'narration', $2, $2, $3::jsonb)`,
			camp, fmt.Sprintf("Creature %d appears in an invented scene.", i), fmt.Sprintf(`[{"name": "Test Creature %d", "key": %q}]`, i, key))
	}
	t.Cleanup(func() {
		for _, k := range keys {
			db.Exec(`DELETE FROM custom_monsters WHERE key = $1`, k)
		}
	})
	code, with, _, body := pgPage(t, path)
	if code != 200 {
		t.Fatalf("%s: %d", path, code)
	}
	if with > base+4 {
		t.Errorf("%d different monsters in the story: %d queries, %d without them (one more for their tokens, not one each)", monsters, with, base)
	}
	if n := strings.Count(body, "/monster-tokens/custom:zz-token-batch-"); n < monsters/2 {
		t.Errorf("the page shows %d of the %d tokens", n, monsters)
	}
}
