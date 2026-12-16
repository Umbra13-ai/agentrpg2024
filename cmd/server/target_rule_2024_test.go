package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The owner, Dec 13 2026: an act aimed at a creature that names none is refused, with the reason, before anything is spent. The probe of
// that day found Stunning Strike, Grapple, Shove, Land's Aid, Bane, Command, Faerie Fire, Hold Person, Charm Person, Sleep, Slow and
// Hunter's Mark spending their action, Focus or slot on no one. This test goes through every type the action table marks Target, the
// spells the server applies to the creatures a request names, and a turn sent ahead.
func TestPostgresAimedActsNameATargetBeforeAnythingIsSpent(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "aimed", 1)
	tok, char := toks[0], chars[0]
	pgExec(t, `UPDATE characters SET class = 'bard', subclass = NULL, level = 9, cha = 18,
		known_spells = '["bane","command","faerie-fire","hold-person","charm-person","sleep","slow","fireball","vicious-mockery"]',
		inventory = COALESCE(inventory,'[]'::jsonb) || '[{"name":"Lute","quantity":1}]'::jsonb WHERE id = $1`, char)
	snap := func() string {
		var raw string
		db.QueryRow(`SELECT to_jsonb(c)::text FROM characters c WHERE id = $1`, char).Scan(&raw)
		m := map[string]interface{}{}
		json.Unmarshal([]byte(raw), &m)
		for _, k := range []string{"updated_at", "last_active_at", "last_action_at"} {
			delete(m, k)
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		for _, k := range keys {
			fmt.Fprintf(&b, "%s=%v;", k, m[k])
		}
		return b.String()
	}
	logged := func() (n int) {
		db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1`, camp).Scan(&n)
		return
	}
	reset := func() {
		pgExec(t, `UPDATE characters SET action_used = false, bonus_action_used = false, attacks_remaining = NULL, reaction_used = false,
			concentrating_on = NULL, slot_spent_turn = '', spell_slots_used = '{}'::jsonb WHERE id = $1`, char)
		pgTurnTo(t, camp, char)
	}
	refusedUnchanged := func(label string, body map[string]interface{}) {
		t.Helper()
		reset()
		before, n := snap(), logged()
		c, j := pgCall(t, "POST", "/api/action", tok, body)
		// target_required, or a feature's own refusal that comes first and says why (Stabilize: invalid_stabilize_target)
		if msg := fmt.Sprint(j["message"]); c != 400 || (j["error"] != "target_required" && j["error"] != "invalid_stabilize_target") ||
			!(strings.Contains(msg, "Nothing was spent") || strings.Contains(msg, "no action was taken")) {
			t.Errorf("%s with no target: %d %v; want 400 with the reason and nothing spent", label, c, j)
		}
		if after := snap(); after != before || logged() != n {
			t.Errorf("%s with no target changed the character or the log (log %d -> %d)", label, n, logged())
		}
	}

	// every action type the table marks as aimed at a creature (a type added later is covered by its row)
	for _, at := range actionTypes {
		if !at.Target || at.Send == sendForward || at.Send == sendFamily {
			continue
		}
		refusedUnchanged(at.Name, map[string]interface{}{"action": at.Name, "description": "I do it"})
	}
	// the spells the server applies to the creatures a request names (castAimsAtCreatures): a save, a condition, a mark, an area's damage
	for _, s := range []string{"bane", "command", "faerie-fire", "hold-person", "charm-person", "sleep", "slow", "fireball", "vicious-mockery"} {
		refusedUnchanged("cast "+s, map[string]interface{}{"action": "cast", "spell_slug": s})
	}

	// naming the target lets the act go on: Hold Person on the monster rolls its save
	reset()
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "hold-person", "target_id": mons[0]}); c != 200 ||
		!strings.Contains(fmt.Sprint(j["result"]), "Hold Person") {
		t.Errorf("Hold Person on a named monster: %d %v", c, j)
	}
	// in a fight, the monster a description names is the target (F249)
	reset()
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "cast", "spell_slug": "vicious-mockery", "description": "Vicious Mockery at Other Target"}); c != 200 {
		t.Errorf("a cast whose description names a monster of the fight: %d %v", c, j)
	}

	// a turn sent ahead is checked the same way when it is sent
	c, j := pgCall(t, "POST", "/api/pending-turn", tok, map[string]interface{}{"steps": []map[string]interface{}{{"action": "grapple"}}})
	if c == 200 || !strings.Contains(fmt.Sprint(j), "aimed at a creature") {
		t.Errorf("a turn sent ahead with a Grapple naming no one: %d %v", c, j)
	}

	// Stunning Strike with its target: one Focus Point and the target's save (it spent the point and applied nothing)
	pgExec(t, `UPDATE characters SET class = 'monk', subclass = 'open-hand', level = 5, class_resources_used = '{}'::jsonb WHERE id = $1`, char)
	pgExec(t, `UPDATE characters SET turn_uses = '{}'::jsonb WHERE id = $1`, char)
	reset()
	c, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "stunning_strike", "target_id": mons[0]})
	if res := fmt.Sprint(j["result"]); c != 200 || !strings.Contains(res, "Stunning Strike (1 Focus Point)") || !strings.Contains(res, "Rider Target") {
		t.Errorf("Stunning Strike on a named monster: %d %v", c, j)
	}
	if c, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "stunning_strike", "target_id": mons[0]}); c == 200 && !strings.Contains(fmt.Sprint(j), "once per turn") {
		t.Errorf("a second Stunning Strike in the turn: %d %v", c, j)
	}

	// outside a fight a story character's name is a target: an attack on the bandit goes to the GM
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `UPDATE characters SET class = 'fighter', subclass = NULL WHERE id = $1`, char)
	if c, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "target": "the bandit on the road", "description": "I swing at the bandit"}); c == 400 && j["error"] == "target_required" {
		t.Errorf("an attack on a story character by name was refused: %v", j)
	}
	if c, j = pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "description": "I swing"}); c != 400 || j["error"] != "target_required" {
		t.Errorf("an attack naming no one outside a fight: %d %v", c, j)
	}
}

// TestNoOtherTargetCheck: whether an act names its target is asked in one place, targetProblem, before anything is spent; a second
// copy inside a feature's resolution would answer after the turn's other checks and in another form (the copies this replaced).
func TestNoOtherTargetCheck(t *testing.T) {
	asked := regexp.MustCompile(`\b(castNeedsNamedTarget|missingTargetRefusal|influenceWhomProblem|castAimsAtCreatures)\(`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "target_rule_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if m := asked.FindStringSubmatch(l); m != nil && !strings.HasPrefix(strings.TrimSpace(l), "func ") && !strings.HasPrefix(strings.TrimSpace(l), "//") {
				t.Errorf("%s:%d asks %s itself: an act's target is checked by targetProblem (target_rule_2024.go)", f, n+1, m[1])
			}
		}
	}
}
