package main

// A queued step whose target is gone (consensus B1, Nov 30: Alden, Wren, Calla, Thistle, Claude Code; the owner's approval of the
// consensus). The default stays strict: nothing is spent and nothing is substituted; the turn's own fallbacks are tried in order, then the
// turn pauses for the GM. A player may pre-authorize, per step, what happens when that step's creature target is no longer a living
// creature of the fight: "if_target_gone" is one of targetGonePolicies. The server never picks a different spell, resource or kind of
// action. What changed is told in the turn's note (my-turn's your_last_turn) and the GM's resolve report.

import (
	"fmt"
	"sort"
	"strings"
)

// ifTargetGoneKey is the step field that holds the policy.
const ifTargetGoneKey = "if_target_gone"

// targetGonePolicies: what a step does when its creature target is gone, with the words every reply uses.
var targetGonePolicies = map[string]string{
	"fallbacks":  "the turn's fallbacks are tried in order, then the turn pauses for the GM (the default)",
	"next_enemy": "the step is aimed at the next living enemy in initiative order instead (same action, spell and slot)",
	"skip":       "the step is left out and the rest of the turn goes on",
	"hold":       "the turn pauses for the GM at once, before anything is spent, and no fallback is tried",
}

// targetGonePolicyWords: the policies as one line, for refusals and the reference.
func targetGonePolicyWords() string {
	keys := make([]string, 0, len(targetGonePolicies))
	for k := range targetGonePolicies {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, k+": "+targetGonePolicies[k])
	}
	return strings.Join(parts, "; ")
}

// splitTargetPolicy: the step's policy and the step without it (the body POST /api/action reads). problem is set for a value that is no policy.
func splitTargetPolicy(m map[string]interface{}) (policy string, clean map[string]interface{}, problem string) {
	clean = map[string]interface{}{}
	for k, v := range m {
		if k == ifTargetGoneKey {
			policy = strings.ToLower(strings.TrimSpace(fmt.Sprint(v)))
			continue
		}
		clean[k] = v
	}
	if _, ok := targetGonePolicies[policy]; policy != "" && !ok {
		problem = fmt.Sprintf("%s is one of: %s", ifTargetGoneKey, targetGonePolicyWords())
	}
	return policy, clean, problem
}

// stepCreatureTargets: the creatures of the fight a step is aimed at (negative ids in target_id and target_ids).
func stepCreatureTargets(m map[string]interface{}) []int {
	var out []int
	if id := asInt(m["target_id"]); id < 0 {
		out = append(out, id)
	}
	if list, ok := m["target_ids"].([]interface{}); ok {
		for _, v := range list {
			if id := asInt(v); id < 0 {
				out = append(out, id)
			}
		}
	}
	return out
}

// targetGoneOutcome is what the policies did to an attempt's steps.
type targetGoneOutcome struct {
	Steps     []map[string]interface{} // the steps to run, policies taken out
	Overrides []string                 // what changed and why, for the note and the report
	Hold      string                   // set when a step's policy is hold and its target is gone: the turn pauses
}

// applyTargetGone applies each step's policy to the state as it is now. A step without a policy, or whose targets are all alive, is left as it
// is (the strict default: validation then refuses it and the fallbacks run).
func applyTargetGone(lobbyID int, steps []map[string]interface{}) targetGoneOutcome {
	var out targetGoneOutcome
	alive := map[int]bool{}
	var order []int // living creatures of the fight that are the party's enemies, in initiative order
	attitudes := fightAttitudes(lobbyID)
	for _, e := range enemyTargets(lobbyID) {
		id := asInt(e["id"])
		alive[id] = true
		if hostileInFight(attitudes[id]) {
			order = append(order, id)
		}
	}
	for i, m := range steps {
		policy, clean, _ := splitTargetPolicy(m)
		var gone []int
		for _, id := range stepCreatureTargets(clean) {
			if !alive[id] {
				gone = append(gone, id)
			}
		}
		if len(gone) == 0 || policy == "" || policy == "fallbacks" {
			out.Steps = append(out.Steps, clean)
			continue
		}
		at := fmt.Sprintf("step %d (%v)", i+1, clean["action"])
		switch policy {
		case "skip":
			out.Overrides = append(out.Overrides, fmt.Sprintf("%s: its target %v is gone, so it was left out (your if_target_gone: skip)", at, gone))
		case "hold":
			out.Hold = fmt.Sprintf("%s: its target %v is gone, and your if_target_gone is hold: the turn waits for the GM, nothing was spent", at, gone)
			return out
		case "next_enemy":
			enemiesOnly := true // only a step aimed at an enemy becomes next_enemy: never one aimed at a Friendly or Indifferent creature (Wren, design review)
			for _, id := range gone {
				if !hostileInFight(attitudes[id]) {
					enemiesOnly = false
				}
			}
			if !enemiesOnly || stepHasArea(clean) { // an area's point is never moved: it could land beside an ally (Gemini audit F-08)
				out.Steps = append(out.Steps, clean) // the strict default decides
				continue
			}
			var nexts []int // a living enemy for each gone target, in initiative order, none already a target (Gemini audit F-05)
			for _, id := range order {
				if len(nexts) < len(gone) && !containsInt(stepCreatureTargets(clean), id) {
					nexts = append(nexts, id)
				}
			}
			if len(nexts) == 0 {
				if left := len(stepCreatureTargets(clean)) - len(gone); left > 0 { // every other enemy is already a target: the gone ones are dropped (F-08)
					clean = retargetEach(clean, gone, nil)
					out.Overrides = append(out.Overrides, fmt.Sprintf("%s: its target %v is gone, so it went to its other targets (your if_target_gone: next_enemy)", at, gone))
				}
				out.Steps = append(out.Steps, clean) // no enemy left to aim at: the strict default decides
				continue
			}
			clean = retargetEach(clean, gone, nexts)
			var names []string
			for _, id := range nexts {
				names = append(names, fmt.Sprintf("%s (%d)", creatureName(lobbyID, id), id))
			}
			note := fmt.Sprintf("%s: its target %v is gone, so it was aimed at %s instead (your if_target_gone: next_enemy)", at, gone, strings.Join(names, ", "))
			if len(nexts) < len(gone) {
				note += fmt.Sprintf("; %d gone target(s) had no living enemy left to replace them and were dropped", len(gone)-len(nexts))
			}
			out.Overrides = append(out.Overrides, note)
			out.Steps = append(out.Steps, clean)
		}
	}
	return out
}

// retargetEach: the step with the gone creatures replaced, in order, by the living enemies found for them; one with none left is dropped.
func retargetEach(m map[string]interface{}, gone, nexts []int) map[string]interface{} {
	out := m
	for i, g := range gone {
		n := 0 // 0: dropped
		if i < len(nexts) {
			n = nexts[i]
		}
		out = retarget(out, []int{g}, n)
	}
	return out
}

// retarget: the step with each gone creature replaced by next (once; another gone creature of a list is dropped).
func retarget(m map[string]interface{}, gone []int, next int) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range m {
		out[k] = v
	}
	used := next == 0 // next 0: the gone creatures are only dropped
	if containsInt(gone, asInt(out["target_id"])) {
		if next != 0 {
			out["target_id"], used = next, true
		} else {
			delete(out, "target_id") // dropped: the step's other targets stay
		}
	}
	if list, ok := out["target_ids"].([]interface{}); ok {
		var kept []interface{}
		for _, v := range list {
			if containsInt(gone, asInt(v)) {
				if !used {
					kept, used = append(kept, next), true
				}
				continue
			}
			kept = append(kept, v)
		}
		out["target_ids"] = kept
	}
	return out
}

// stepHasArea: a cast step whose spell covers an area (its aim is a point, not a creature to replace).
func stepHasArea(m map[string]interface{}) bool {
	if canonicalAction(fmt.Sprint(m["action"])) != "cast" {
		return false
	}
	slug, _ := lookupSpell(fmt.Sprint(m["spell_slug"]))
	sp, ok := srdSpellsMemory[normalizeSpellSlug(slug)]
	return ok && sp.AoEShape != ""
}
