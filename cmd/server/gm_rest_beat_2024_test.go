package main

import (
	"fmt"
	"testing"
	"time"
)

// Calla, Dec 6: the GM answered a night's time request with a narration ("Party, what do you do?") and then applied the party's Long
// Rest; the four long_rest records landed just after the narration and every player's my-turn said awaiting_narration. A record the GM
// writes under a character's name is not the player's action (hasCharacterActedSinceLastNarration reads by_player), wherever it lands;
// a player's own action after the narration still uses the beat.
func TestPostgresGMRestAfterNarrationLeavesTheBeatOpen(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "gm rest beat", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `UPDATE characters SET species = 'human', inventory = '[{"id": "r1", "name": "Rations", "quantity": 3}]' WHERE id IN ($1, $2)`, chars[0], chars[1])
	awaiting := func(i int) (bool, map[string]interface{}) {
		_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), toks[i], nil)
		return mt["awaiting_narration"] == true, mt
	}
	if c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "Dawn breaks. Party, what do you do?"}); c != 200 {
		t.Fatalf("narrate: %d %v", c, j)
	}
	time.Sleep(10 * time.Millisecond) // the rests land after the narration, as on the live table
	for i, id := range chars {
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", id), gm, map[string]interface{}{"type": "long", "advance_time": false}); c != 200 {
			t.Fatalf("the GM's Long Rest for character %d: %d %v", i, c, j)
		}
	}
	var after int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'long_rest' AND created_at > (SELECT MAX(created_at) FROM actions WHERE lobby_id = $1 AND action_type = 'narration')`, camp).Scan(&after)
	if after != 2 {
		t.Fatalf("want the two long_rest records after the narration, got %d", after)
	}
	for i := range chars {
		if blocked, mt := awaiting(i); blocked {
			t.Errorf("player %d awaits narration after the GM's Long Rest: %v", i, mt["turn_state_message"])
		}
	}

	// a narration that applies the rest itself ("rest": "long") leaves the beat open too
	pgExec(t, `UPDATE lobbies SET story_rounds = story_rounds + $2 WHERE id = $1`, camp, 30*600)
	if c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The night passes quietly. Party, what do you do?", "rest": "long"}); c != 200 {
		t.Fatalf("narrate with rest: %d %v", c, j)
	}
	for i := range chars {
		if blocked, mt := awaiting(i); blocked {
			t.Errorf("player %d awaits narration after a narrated Long Rest: %v", i, mt["turn_state_message"])
		}
	}

	// the player's own story action after the narration still uses the beat
	if c, j := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"character_id": chars[0], "action": "declare", "description": "checks the road ahead"}); c != 200 {
		t.Fatalf("declare: %d %v", c, j)
	}
	if blocked, mt := awaiting(0); !blocked {
		t.Errorf("player 0's own action after the narration doesn't await narration: %v", mt)
	}
	if blocked, _ := awaiting(1); blocked {
		t.Error("player 1 awaits narration for player 0's action")
	}

	// a Long Rest the player takes on their own after a narration is their action and uses the beat, as before
	pgExec(t, `UPDATE lobbies SET story_rounds = story_rounds + $2 WHERE id = $1`, camp, 30*600)
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "Another day on the road."})
	time.Sleep(10 * time.Millisecond)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[1]), toks[1], map[string]interface{}{"type": "long"}); c != 200 {
		t.Fatalf("the player's own Long Rest: %d %v", c, j)
	}
	if blocked, mt := awaiting(1); !blocked {
		t.Errorf("the player's own Long Rest after the narration doesn't use the beat: %v", mt)
	}
}
