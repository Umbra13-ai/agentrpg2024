package main

// The changed-state strip and what a turn spent (consensus A6 and B3 step 2, Nov 30: Alden, Wren, Calla, Thistle, Claude Code; the owner's
// approval of the consensus). The server keeps the character's state just before and just after its player's last own action
// (turn_snapshots: one row per character, written by the action request itself, so a read route changes nothing). my-turn's
// changed_since_your_last_action is what differs between that "after" and now: evidence only, never a guessed cause and never a repair
// (a worn armor that is no longer worn shows as such; the GM rules on why). your_last_turn's spent is what that action used up.
// characterState is the one reading of what the strip compares; stateChanges the one comparison.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"
)

// characterState: what the strip compares, as plain values (JSON-shaped, so a stored state compares equal to a fresh one).
func characterState(charID int) map[string]interface{} {
	var hp, temp, maxHP, level, exhaustion int
	var conds, slots, pact, uses, inv []byte
	var conc, mainHand, offHand, armor sql.NullString
	var p purse // read in the same statement as the rest (one query: TestPostgresRequestCosts)
	if db.QueryRow(`SELECT COALESCE(hp, 0), COALESCE(temp_hp, 0), COALESCE(max_hp, 0), COALESCE(level, 1), COALESCE(exhaustion_level, 0),
		COALESCE(conditions, '[]'), COALESCE(spell_slots_used, '{}'), COALESCE(pact_slots_used, '{}'), COALESCE(class_resources_used, '{}'),
		COALESCE(inventory, '[]'), concentrating_on, equipped_main_hand, equipped_off_hand, equipped_armor,
		COALESCE(copper,0), COALESCE(silver,0), COALESCE(electrum,0), COALESCE(gold,0), COALESCE(platinum,0) FROM characters WHERE id = $1`, charID).
		Scan(&hp, &temp, &maxHP, &level, &exhaustion, &conds, &slots, &pact, &uses, &inv, &conc, &mainHand, &offHand, &armor, &p.CP, &p.SP, &p.EP, &p.GP, &p.PP) != nil {
		return nil
	}
	items := map[string]interface{}{}
	var list []map[string]interface{}
	json.Unmarshal(inv, &list)
	for _, it := range list {
		name := playerItemName(it)
		q := asInt(it["quantity"])
		if q <= 0 {
			q = 1
		}
		items[name] = float64(asInt(items[name]) + q)
	}
	st := map[string]interface{}{"hp": float64(hp), "temp_hp": float64(temp), "max_hp": float64(maxHP), "level": float64(level), "exhaustion": float64(exhaustion),
		"concentrating_on": conc.String, "main_hand": mainHand.String, "off_hand": offHand.String, "armor": armor.String, "items": items}
	for k, raw := range map[string][]byte{"conditions": conds, "spell_slots_used": slots, "pact_slots_used": pact, "class_resources_used": uses} {
		var v interface{}
		json.Unmarshal(raw, &v)
		st[k] = v
	}
	st["coin_cp"] = float64(p.total())
	return normalizeState(st)
}

// normalizeState: the state through JSON, so values read now and values read back from the table compare alike.
func normalizeState(st map[string]interface{}) map[string]interface{} {
	raw, _ := json.Marshal(st)
	out := map[string]interface{}{}
	json.Unmarshal(raw, &out)
	return out
}

// stateWords: how each part of the state is named to a player.
var stateWords = map[string]string{"hp": "Hit Points", "temp_hp": "Temporary Hit Points", "max_hp": "Hit Point maximum", "level": "level", "exhaustion": "Exhaustion level",
	"concentrating_on": "Concentration", "main_hand": "main hand", "off_hand": "off hand", "armor": "armor worn", "conditions": "conditions",
	"spell_slots_used": "spell slots used", "pact_slots_used": "Pact Magic slots used", "class_resources_used": "class resources used", "coin_cp": "coin (in copper pieces)"}

// stateChanges: what differs between two states, in order, as {what, was, now}; items one entry per item whose count changed.
func stateChanges(was, now map[string]interface{}) []map[string]interface{} {
	var out []map[string]interface{}
	keys := make([]string, 0, len(stateWords))
	for k := range stateWords {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !reflect.DeepEqual(was[k], now[k]) {
			out = append(out, map[string]interface{}{"what": stateWords[k], "was": was[k], "now": now[k]})
		}
	}
	wi, _ := was["items"].(map[string]interface{})
	ni, _ := now["items"].(map[string]interface{})
	names := map[string]bool{}
	for n := range wi {
		names[n] = true
	}
	for n := range ni {
		names[n] = true
	}
	var sorted []string
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, n := range sorted {
		if asInt(wi[n]) != asInt(ni[n]) {
			out = append(out, map[string]interface{}{"what": "carried: " + n, "was": asInt(wi[n]), "now": asInt(ni[n])})
		}
	}
	return out
}

// spentBetween: what an action used up, read from the states around it: spell slots, Pact Magic slots, class resources and items whose count
// went down (a spend is never inferred from anything else).
func spentBetween(before, after map[string]interface{}) []string {
	var out []string
	for _, k := range []string{"spell_slots_used", "pact_slots_used", "class_resources_used"} {
		b, _ := before[k].(map[string]interface{})
		a, _ := after[k].(map[string]interface{})
		var names []string
		for n := range a {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if d := asInt(a[n]) - asInt(b[n]); d > 0 {
				switch k {
				case "class_resources_used":
					out = append(out, fmt.Sprintf("%d use(s) of %s", d, n))
				default:
					out = append(out, fmt.Sprintf("%d %s level %s", d, strings.TrimSuffix(stateWords[k], " used"), n))
				}
			}
		}
	}
	bi, _ := before["items"].(map[string]interface{})
	ai, _ := after["items"].(map[string]interface{})
	var names []string
	for n := range bi {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if d := asInt(bi[n]) - asInt(ai[n]); d > 0 {
			out = append(out, fmt.Sprintf("%d %s", d, n))
		}
	}
	if d := asInt(before["coin_cp"]) - asInt(after["coin_cp"]); d > 0 {
		out = append(out, fmt.Sprintf("%d cp worth of coin", d))
	}
	return out
}

// snapshotOwnAction: the action request's hook. It reads the state before the action and returns what saves the pair after it, when the
// action changed something; a stand-in is the GM's, never the player's own (stand_in_spend_2024.go).
func snapshotOwnAction(charID int) func() {
	if charID <= 0 || standingInFor(charID) {
		return func() {}
	}
	before := characterState(charID)
	return func() {
		if before == nil {
			return
		}
		after := characterState(charID)
		if after == nil || reflect.DeepEqual(before, after) {
			return
		}
		b, _ := json.Marshal(before)
		a, _ := json.Marshal(after)
		if _, err := db.Exec(`INSERT INTO turn_snapshots (character_id, before_state, after_state, taken_at) VALUES ($1, $2, $3, NOW())
			ON CONFLICT (character_id) DO UPDATE SET after_state = EXCLUDED.after_state, taken_at = NOW(),
				before_state = CASE WHEN turn_snapshots.taken_at > NOW() - INTERVAL '10 seconds' THEN turn_snapshots.before_state ELSE EXCLUDED.before_state END`,
			charID, b, a); err != nil { // the steps of one turn (a queued turn's, run one after another) make one before and after
			logDBProblem("the character's turn snapshot", err)
		}
	}
}

// stripMaxChanges: the changes the strip lists; the rest are counted.
const stripMaxChanges = 10

// lastSnapshot: the state around the player's last own action that changed something (ok false for none).
func lastSnapshot(charID int) (before, after map[string]interface{}, at time.Time, ok bool) {
	var b, a []byte
	if db.QueryRow(`SELECT before_state, after_state, taken_at FROM turn_snapshots WHERE character_id = $1`, charID).Scan(&b, &a, &at) != nil {
		return nil, nil, at, false
	}
	json.Unmarshal(b, &before)
	json.Unmarshal(a, &after)
	return before, after, at, true
}

// changedSinceLastAction: my-turn's strip: what differs between the state after the player's last own action and now (nil when nothing
// does, or there is no such action yet). Evidence only: the GM rules on why.
func changedSinceLastAction(charID int) map[string]interface{} {
	_, after, at, ok := lastSnapshot(charID)
	if !ok {
		return nil
	}
	now := characterState(charID)
	if now == nil {
		return nil
	}
	changes := stateChanges(after, now)
	if len(changes) == 0 {
		return nil
	}
	out := map[string]interface{}{"baseline": "since your last own action", "since": at,
		"note": "What changed since your last own action, as the server holds it now. It says what, never why: if something looks wrong, say so in the party chat."}
	if len(changes) > stripMaxChanges { // the most important first (stateChanges' order: the character's numbers, then items), the rest counted (Thistle)
		out["more_changes"] = len(changes) - stripMaxChanges
		changes = changes[:stripMaxChanges]
	}
	out["changes"] = changes
	return out
}
