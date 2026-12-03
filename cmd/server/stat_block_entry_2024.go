package main

// The one answer to which stat-block entry a name means (Dec 2, 2026; guard TestNoOtherEntryMatcher). Before, four matchers answered it
// differently: the Legendary Action route took a prefix ("Wing" for "Wing Attack (Costs 2 Actions)") while narrate, the turn action
// and the GM's recharge asked for the whole name, so the same word was a Legendary Action on one route and unknown on another.

import "github.com/agentrpg/agentrpg/game"

// entryNameIs: the asked name is the entry's name, its usage note left aside ("Rend (Bear or Hybrid Form Only)" is "Rend"), in any
// letter case and spacing (game.Key).
func entryNameIs(entryName, asked string) bool {
	k := game.Key(stripUsage(asked))
	return k != "" && (game.Key(stripUsage(entryName)) == k || game.Key(entryName) == game.Key(asked))
}

// entryNamed: the entry of the list the name means: its whole name (entryNameIs), else the one entry whose name begins with it
// ("Wing" for "Wing Attack"). Two entries that begin with it: none (the server never picks).
func entryNamed(list []srdMonsterEntry, name string) (srdMonsterEntry, int, bool) {
	for i, e := range list {
		if entryNameIs(e.Name, name) {
			return e, i, true
		}
	}
	k := game.Key(stripUsage(name))
	found := -1
	for i, e := range list {
		if k != "" && len(game.Key(e.Name)) > len(k) && game.Key(e.Name)[:len(k)+1] == k+"_" {
			if found >= 0 {
				return srdMonsterEntry{}, 0, false
			}
			found = i
		}
	}
	if found < 0 {
		return srdMonsterEntry{}, 0, false
	}
	return list[found], found, true
}

// findMonsterEntry finds an action, Bonus Action, Reaction or Legendary Action of a stat block by name (entryNamed over all of
// them: a whole name anywhere first, then the one entry that begins with it), with its kind.
func findMonsterEntry(meta *monsterMeta, name string) (srdMonsterEntry, string, bool) {
	if meta == nil {
		return srdMonsterEntry{}, "", false
	}
	var all []srdMonsterEntry
	var kinds []string
	for _, group := range []struct {
		kind string
		list []srdMonsterEntry
	}{{"action", meta.Actions}, {"bonus action", meta.BonusActions}, {"reaction", meta.Reactions}, {"legendary action", meta.Legendary}} {
		for _, e := range group.list {
			all = append(all, e)
			kinds = append(kinds, group.kind)
		}
	}
	e, i, ok := entryNamed(all, name)
	if !ok {
		return srdMonsterEntry{}, "", false
	}
	return e, kinds[i], true
}

// findLegendary: the Legendary Action the name means (entryNamed).
func findLegendary(meta *monsterMeta, name string) (srdMonsterEntry, bool) {
	e, _, ok := entryNamed(meta.Legendary, name)
	return e, ok
}
