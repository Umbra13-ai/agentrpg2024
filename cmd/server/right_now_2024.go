package main

// "What's true right now" (story-flow plan stage 6): one block, right_now, in a player's my-turn (full and short) and at the top of the
// GM's scene brief, so neither has to rebuild the scene from the feed and players stop opening each turn with a recap.
//   - The shared part (sceneRightNow) is the same values in every view: the story clock as the log stamps it (storyClockExact), the place
//     and the travel note as the GM wrote them (whereState), and the party card's laws and food (partyCardBrief). TestRightNowSharedParts
//     checks the views agree.
//   - A player's part is its own: its rations (rationsLeft), its want (D12) and its open questions (playerQuestionLines).
//   - The GM's part: the open choice and its age (stage 2b; players are shown it only after the stage A sample test) and each character's
//     want.
//   - Who is present (present, in the shared part) is the scene the GM set (POST /api/campaigns/{id}/gm/scene), as players may see it
//     (scenePresent): characters, companions and creatures of the fight by name, an NPC only when its record is met (npc_store_2024.go).
//     A prepared NPC, or a name with no NPC record, is the GM's alone: the GM's part lists them (present_hidden_from_players) with why.
//   - A part with nothing in it is left out (no place named yet, no food line): my-turn's full view has a size cap.
// Nothing here is a new record: each value is read from its own owner.

import (
	"log"
	"strings"
)

// sceneRightNow: the part of right_now every view shares. card is the party card's brief (partyCardBrief), read by the caller: my-turn
// reads it with the character already. hidden, when not nil, gets the scene's members players don't see (the GM's part reads them).
func sceneRightNow(lobby int, card map[string]interface{}, hidden *[]map[string]string) map[string]interface{} {
	rec, rounds, start, scene, sceneOK := whereAndScene(lobby) // one read: the clock, where they are and the GM's scene
	out := map[string]interface{}{"story_time": storyClockExact(rounds, start)}
	shown, unseen, err := scenePresent(lobby, scene, sceneOK)
	if hidden != nil {
		*hidden = unseen
	}
	if err != nil {
		log.Printf("right now %d: who is present: %v", lobby, err)
	}
	if len(shown) > 0 {
		out["present"] = shown
	}
	if rec.Place != "" {
		out["place"] = rec.Place + storyAge(rounds, rec.PlaceRound)
	}
	if rec.Travel != "" {
		out["travel"] = rec.Travel + storyAge(rounds, rec.TravelRound)
	}
	if card != nil {
		for _, k := range []string{"laws", "food_line", "food_sharing"} {
			if v, ok := card[k]; ok {
				out["party_"+k] = v
			}
		}
	}
	return out
}

// scenePresent: who is present, from the scene the GM set, as players may see it (shown), and the members they don't (hidden, each
// with why). A character, a companion or a creature of the fight is shown by name; an NPC only when the campaign's record of it is
// met. A prepared NPC, or a name with no NPC record (a name the GM typed may be a secret), is hidden. err: the NPCs couldn't be read;
// then no NPC is shown.
func scenePresent(lobby int, scene sceneRecord, ok bool) (shown []string, hidden []map[string]string, err error) {
	if !ok || len(scene.Members) == 0 {
		return nil, nil, nil
	}
	var npcs []campaignNPC
	read := false // the NPCs are read once, and only when the scene names one (my-turn's cost: request_costs_2024_test.go)
	for _, m := range scene.Members {
		if m.Kind != "npc" {
			shown = append(shown, m.Name)
			continue
		}
		if !read {
			read = true
			npcs, err = campaignNPCs(db, lobby, false)
		}
		if err != nil {
			hidden = append(hidden, map[string]string{"name": m.Name, "why": dbReadMessage("the campaign's NPCs")})
			continue
		}
		n, found, nerr := npcNamed(npcs, m.Name)
		switch {
		case nerr != nil: // a name two NPCs share: the GM names one by its id in the scene
			hidden = append(hidden, map[string]string{"name": m.Name, "why": nerr.Error()})
		case !found:
			hidden = append(hidden, map[string]string{"name": m.Name, "why": "no NPC record by this name: players see an NPC only once it is met " +
				`(POST /api/campaigns/{id}/campaign/npcs {"name": "...", "state": "met"})`})
		case n.State != npcMet:
			hidden = append(hidden, map[string]string{"name": n.Name, "why": "prepared: mark it met when the party meets it " +
				`(PUT /api/campaigns/{id}/campaign/npcs/` + n.ID + ` {"state": "met"})`})
		default:
			shown = append(shown, n.Name)
		}
	}
	return shown, hidden, err
}

// playerRightNow: right_now in a player's my-turn: the shared part, then the character's own.
func playerRightNow(lobby, charID int, want string, card map[string]interface{}) map[string]interface{} {
	out := sceneRightNow(lobby, card, nil)
	out["your_rations"] = rationsLeft(charID)
	if w := strings.TrimSpace(want); w != "" {
		out["your_want"] = w
	}
	open, answered := playerQuestions(lobby, charID) // one read: the open ones and the answers the player should see
	if len(open) > 0 {
		out["your_open_questions"] = open
	}
	if len(answered) > 0 {
		out["your_answers"] = answered
	}
	return out
}

// gmRightNow: right_now at the top of the GM's scene brief: the shared part, the open choice and each character's want.
func gmRightNow(lobby int) map[string]interface{} {
	var hidden []map[string]string
	out := sceneRightNow(lobby, partyCardBrief(lobby), &hidden)
	if len(hidden) > 0 {
		out["present_hidden_from_players"] = hidden
	}
	if choice, err := openChoiceBrief(lobby); err != nil {
		log.Printf("right now %d: the open choice: %v", lobby, err)
		out["open_choice"] = map[string]interface{}{"error": dbReadMessage("the open choice")}
	} else {
		out["open_choice"] = choice
	}
	rows, err := db.Query(`SELECT COALESCE(name, ''), COALESCE(want, '') FROM characters WHERE lobby_id = $1 AND deleted_at IS NULL ORDER BY id`, lobby)
	if err != nil {
		log.Printf("right now %d: the wants: %v", lobby, err)
		out["wants"] = dbReadMessage("the characters' wants")
		return out
	}
	defer rows.Close()
	wants := map[string]string{}
	for rows.Next() {
		var name, want string
		if err := rows.Scan(&name, &want); err != nil {
			out["wants"] = dbReadMessage("the characters' wants")
			return out
		}
		if w := strings.TrimSpace(want); w != "" {
			wants[name] = w
		}
	}
	if rows.Err() != nil {
		out["wants"] = dbReadMessage("the characters' wants")
	} else if len(wants) > 0 {
		out["wants"] = wants
	}
	return out
}
