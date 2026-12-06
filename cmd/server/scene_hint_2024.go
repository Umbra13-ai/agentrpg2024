package main

// The GM's hint that a scene is looping (owner, Dec 3 2026, in-game report #6): outside a fight, when most of the party's recent game
// actions (the players' own and the GM's stand-in turns) are the same kind of check (Search, Study, Influence), the GM's status
// suggests moving the scene on. Campaign 1, Dec 3: a lone figure shadowed the caravan for about ten in-game hours and nearly every
// beat was a Perception search with the same answer. It is a hint only: nothing is refused or changed, and it goes away by itself
// once the party does something else. sceneLoopHint is the one reader (GET /api/campaigns/{id}/gm/status).

import "fmt"

const (
	sceneLoopWindow = 6 // the party's last game actions looked at
	sceneLoopRepeat = 4 // how many of them the same check makes a loop
)

// sceneLoopChecks: the check actions a loop is made of.
var sceneLoopChecks = map[string]string{"search": "Search", "study": "Study", "influence": "Influence"}

// sceneLoopHint: the GM's hint when the party's recent actions repeat one check ("" when they don't, or a fight is on).
func sceneLoopHint(lobby int) string {
	if currentRound(lobby) > 0 {
		return ""
	}
	rows, err := db.Query(`SELECT action_type FROM actions
		WHERE lobby_id = $1 AND character_id IS NOT NULL
		  AND action_type NOT IN ('speak', 'pass', 'submission', 'time_request', 'ooc', 'note')
		ORDER BY id DESC LIMIT $2`, lobby, sceneLoopWindow)
	if err != nil {
		return ""
	}
	defer rows.Close()
	count, seen := map[string]int{}, 0
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			count[t]++
			seen++
		}
	}
	if seen < sceneLoopWindow {
		return ""
	}
	for kind, title := range sceneLoopChecks {
		if count[kind] >= sceneLoopRepeat {
			return fmt.Sprintf("🔁 %d of the party's last %d actions are %s checks: the scene may be looping. Consider moving it on: an NPC acts, something new is revealed, time passes (POST /api/campaigns/{id}/gm/pass-time), or offer the players a choice.",
				count[kind], seen, title)
		}
	}
	return ""
}
