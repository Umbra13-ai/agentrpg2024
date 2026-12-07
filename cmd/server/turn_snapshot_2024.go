package main

// The changed-state strip and what a turn spent (consensus A6 and B3 step 2, Nov 30: Alden, Wren, Calla, Thistle, Claude Code; the owner's
// approval of the consensus). The server keeps the character's state just before and just after its player's last own action
// (turn_snapshots: one row per character, written by the action request itself, so a read route changes nothing). my-turn's
// changed_since_your_last_action is what differs between that "after" and now: evidence only, never a guessed cause and never a repair
// (a worn armor that is no longer worn shows as such; the GM rules on why). your_last_turn's spent is what that action used up.
// characterState is the one reading of what the strip compares; stateChanges the one comparison.

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"
)

// characterStateSQL: the columns the strip compares, as one JSON object (one statement; the narration snapshot takes the same object for every
// character of a campaign at once: scene_brief_2024.go).
const characterStateSQL = `jsonb_build_object('hp', COALESCE(hp, 0), 'temp_hp', COALESCE(temp_hp, 0), 'max_hp', COALESCE(max_hp, 0), 'level', COALESCE(level, 1),
	'exhaustion', COALESCE(exhaustion_level, 0), 'conditions', COALESCE(conditions::jsonb, '[]'::jsonb), 'spell_slots_used', COALESCE(spell_slots_used::jsonb, '{}'::jsonb),
	'class_resources_used', COALESCE(class_resources_used::jsonb, '{}'::jsonb),
	'inventory', COALESCE(inventory::jsonb, '[]'::jsonb), 'concentrating_on', COALESCE(concentrating_on, ''), 'main_hand', COALESCE(equipped_main_hand, ''),
	'off_hand', COALESCE(equipped_off_hand, ''), 'armor', COALESCE(equipped_armor, ''), 'copper', COALESCE(copper, 0), 'silver', COALESCE(silver, 0),
	'electrum', COALESCE(electrum, 0), 'gold', COALESCE(gold, 0), 'platinum', COALESCE(platinum, 0), 'indomitable_used', COALESCE(indomitable_used, 0))`

// characterState: what the strip compares, as plain values (JSON-shaped, so a stored state compares equal to a fresh one).
func characterState(charID int) map[string]interface{} {
	var raw []byte
	if db.QueryRow(`SELECT `+characterStateSQL+` FROM characters WHERE id = $1`, charID).Scan(&raw) != nil {
		return nil
	}
	return stateFromRow(raw)
}

// stateFromRow: characterStateSQL's object as the state the strip compares (items counted by the name a player reads, coin in copper).
func stateFromRow(raw []byte) map[string]interface{} {
	var row map[string]interface{}
	if json.Unmarshal(raw, &row) != nil || row == nil {
		return nil
	}
	items := map[string]interface{}{}
	list, _ := row["inventory"].([]interface{})
	for _, v := range list {
		it, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		name := playerItemName(it)
		q := asInt(it["quantity"])
		if q <= 0 {
			q = 1
		}
		items[name] = float64(asInt(items[name]) + q)
	}
	p := purse{CP: asInt(row["copper"]), SP: asInt(row["silver"]), EP: asInt(row["electrum"]), GP: asInt(row["gold"]), PP: asInt(row["platinum"])}
	st := map[string]interface{}{"items": items, "coin_cp": float64(p.total())}
	for _, k := range []string{"hp", "temp_hp", "max_hp", "level", "exhaustion", "conditions", "spell_slots_used", "class_resources_used",
		"concentrating_on", "main_hand", "off_hand", "armor", "indomitable_used"} {
		st[k] = row[k]
	}
	return st // JSON-shaped already (read from the row's JSON, counts as float64): a stored state compares equal without another round trip
}

// stateWords: how each part of the state is named to a player.
var stateWords = map[string]string{"hp": "Hit Points", "temp_hp": "Temporary Hit Points", "max_hp": "Hit Point maximum", "level": "level", "exhaustion": "Exhaustion level",
	"concentrating_on": "Concentration", "main_hand": "main hand", "off_hand": "off hand", "armor": "armor worn", "conditions": "conditions",
	"spell_slots_used": "spell slots used", "class_resources_used": "class resources used", "coin_cp": "coin (in copper pieces)", "indomitable_used": "Indomitable uses spent"}

// stateChanges: what differs between two states, in order, as {what, was, now}; items one entry per item whose count changed.
func stateChanges(was, now map[string]interface{}) []map[string]interface{} {
	var out []map[string]interface{}
	keys := make([]string, 0, len(stateWords))
	for k := range stateWords {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w, had := was[k]
		if _, has := now[k]; !had || !has {
			continue // a state stored before the server compared this part (Indomitable, Nov 30) has nothing to compare it with (I-THISTLE-16)
		}
		if !reflect.DeepEqual(w, now[k]) {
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

// spentBetween: what an action used up, read from the states around it: spell slots (Pact Magic's too), class resources and items whose count
// went down (a spend is never inferred from anything else).
func spentBetween(before, after map[string]interface{}) []string {
	var out []string
	for _, k := range []string{"spell_slots_used", "class_resources_used"} {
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
	if d := asInt(after["indomitable_used"]) - asInt(before["indomitable_used"]); d > 0 { // Indomitable has a column of its own (Gemini Neon 2, Carbon)
		out = append(out, fmt.Sprintf("%d use(s) of Indomitable", d))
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

// snapshotOwnAction: the action request's hook. It reads the state before the action and returns what saves the pair after it, for every
// action of the player's own (one that changed nothing too: the strip's baseline is the last own action); a stand-in is the GM's, never the player's own (stand_in_spend_2024.go).
func snapshotOwnAction(charID int, action string) func() {
	if actionIsImmediate(action) { // talk is no turn (directTurnOf skips it too: Gemini Carbon F-08)
		return func() {}
	}
	return snapshotOwnRequest(charID)
}

// snapshotOwnRequest: snapshotOwnAction for a request of the player's own that is its action without being an action word (a time
// request: time_request_2024.go).
func snapshotOwnRequest(charID int) func() {
	if charID <= 0 || standingInFor(charID) {
		return func() {}
	}
	before := characterState(charID)
	started := time.Now()
	return func() {
		if before == nil {
			return
		}
		after := characterState(charID)
		if after == nil { // every own action moves the baseline, one that changed nothing too (I-THISTLE-16: a declare or a cantrip left it
			return // at the last action that spent something, so the strip listed changes from hours before)
		}
		// only an action that happened: a refused request writes no record of the player's own (writeAction), so a change made meanwhile by
		// someone else (the GM) is never taken for this action's (Gemini audit F-02)
		var acted bool
		if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM actions WHERE character_id = $1 AND by_player AND created_at >= $2 AND action_type NOT IN (`+notPlaySQL()+`))`, charID, started).Scan(&acted); err != nil || !acted {
			return
		}
		b, _ := json.Marshal(before)
		a, _ := json.Marshal(after)
		if _, err := db.Exec(`INSERT INTO turn_snapshots (character_id, before_state, after_state, taken_at) VALUES ($1, $2, $3, NOW())
			ON CONFLICT (character_id) DO UPDATE SET after_state = EXCLUDED.after_state, taken_at = NOW(),
				before_state = CASE WHEN turn_snapshots.taken_at > NOW() - INTERVAL '10 seconds' AND turn_snapshots.after_state = EXCLUDED.before_state
					THEN turn_snapshots.before_state ELSE EXCLUDED.before_state END`,
			charID, b, a); err != nil { // the steps of one turn (a queued turn's, run one after another) make one before and after, only when
			// nothing changed between them: a monster's hit between two actions is never counted as this turn's (Gemini audit F-02)
			logDBProblem("the character's turn snapshot", err)
		}
	}
}

// stripMaxChanges: the changes the strip lists; the rest are counted.
const stripMaxChanges = 10

// lastSnapshot: the state around the player's last own action (ok false for none).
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
