package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// TestPostgresRitualSaysTheClockMoved: a Ritual's casting time and its 10 minutes more pass on the story clock by themselves, so every Ritual's result
// says the clock already moved, from and to (the day too, across midnight), on POST /api/action and in the turn the GM resolves. A cast
// that moves no clock says nothing of it.
func TestPostgresRitualSaysTheClockMoved(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, _, annTok, _, base := scheduledPair(t, "Pg Ritual Clock", "")
	var slugs []string
	for slug, sp := range srdSpellsMemory {
		if sp.IsRitual {
			slugs = append(slugs, slug)
		}
	}
	sort.Strings(slugs)
	if len(slugs) < 20 {
		t.Fatalf("the Ritual spells: %v", slugs)
	}
	clock := func() (int64, int64) {
		_, rounds, start := whereState(lobby)
		return rounds, start
	}
	prepare := func(slug string) {
		class := strings.ToLower(srdSpellsMemory[slug].Classes[0])
		known := fmt.Sprintf(`[%q]`, slug)
		inv, _ := json.Marshal([]map[string]interface{}{{"name": "Component Pouch", "quantity": 1}, {"name": "Costly " + srdSpellsMemory[slug].Material, "quantity": 1, "value": 5000}})
		pgExec(t, `UPDATE characters SET class = $2, subclass = NULL, level = 17, intl = 18, wis = 18, cha = 18, known_spells = $3::jsonb, prepared_spells = $3::jsonb,
			inventory = $4::jsonb WHERE id = $1`, ann, class, known, string(inv))
	}
	want := func(before, after, start int64) string {
		return fmt.Sprintf("Story clock advanced %s: %s -> %s.", storyLengthText(int(after-before)/10), storyClockExact(before, start), storyClockExact(after, start))
	}

	for _, slug := range slugs {
		prepare(slug)
		before, start := clock()
		out := fmt.Sprint(resolveAction("cast", "as a Ritual", ann, slug))
		after, _ := clock()
		if rounds := int64(100 + 10*castingMinutes(srdSpellsMemory[slug].CastingTime)); after-before != rounds {
			t.Errorf("%s as a Ritual moved the clock %d rounds, want %d: %.300s", slug, after-before, rounds, out)
		} else if !strings.Contains(out, want(before, after, start)) {
			t.Errorf("%s: the result doesn't say %q: %.300s", slug, want(before, after, start), out)
		}
	}

	// across midnight, in the turn the player sent and the GM resolves: both days are said
	prepare("detect-magic")
	_, start := clock()
	pgExec(t, `UPDATE lobbies SET story_rounds = ((story_rounds + $2 * 10) / 14400 + 1) * 14400 - $2 * 10 - 50 WHERE id = $1`, lobby, start) // 23:55
	before, start := clock()
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "cast", "spell_slug": "detect-magic", "ritual": true}); c != 200 && c != 202 {
		t.Fatalf("Ann's Ritual: %d %v", c, j)
	}
	c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann})
	after, _ := clock()
	if line := want(before, after, start); c != 200 || after-before != 100 || !strings.Contains(line, "23:55") || !strings.Contains(line, "00:05") || !strings.Contains(fmt.Sprint(j), line) {
		t.Errorf("the GM's resolved turn (moved %d) doesn't say %q: %d %v", after-before, line, c, j)
	}

	// the same spell with a slot moves no clock and says nothing of it
	before, _ = clock()
	out := fmt.Sprint(resolveAction("cast", "", ann, "detect-magic"))
	if after, _ := clock(); after != before || !strings.Contains(out, "Cast Detect Magic") || strings.Contains(out, "Story clock") {
		t.Errorf("a cast with a slot (moved %d): %s", after-before, out)
	}
}
