package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// "The target can't take Reactions" with the end of the target's own next turn (disadvantage_riders_2024.go): applied as the marker
// no_reactions through the narrate route on a monster and a character target, with the save failed and passed, read by the monster
// Reaction resolver and by the character's reactionReady, and gone at the end of the target's next turn. An end anchored to the
// attacker ("until the start of the caster's next turn") is the same marker, ended at the start of the attacker's next turn.
func TestPostgresCantTakeReactionsRider(t *testing.T) {
	testPostgres(t)
	_, gm := pgAgent(t, "noreact gm")
	_, player := pgAgent(t, "noreact player")
	c, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": "No reactions", "max_players": 2})
	if c != 200 {
		t.Fatalf("campaign: %d %v", c, j)
	}
	camp := int(j["campaign_id"].(float64))
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "PATCH", cp+"/schedule", gm, map[string]interface{}{"state": "off"})
	_, j = pgCall(t, "POST", "/api/characters", player, pgRogue(fmt.Sprintf("NoReact Hero %d", time.Now().UnixNano()%1e9)))
	char := int(j["character_id"].(float64))
	pgCall(t, "POST", cp+"/join", player, map[string]interface{}{"character_id": char})
	pgFinish(t, player, char)
	pgCall(t, "POST", cp+"/ready", player, nil)
	pgCall(t, "POST", cp+"/ready", gm, nil)
	pgCall(t, "POST", cp+"/start", gm, nil)
	var goblin srdMonster2024
	for _, m := range srdMonsters2024() {
		if m.Name == "Goblin Warrior" {
			goblin = m
		}
	}
	tail := " Until the end of the target's next turn, the target's Speed is halved; the target can't take Reactions; and it can take either an action or a Bonus Action on its turn, not both."
	ray := goblin
	ray.Name = "Slow Ray Caster"
	ray.Actions = []srdMonsterEntry{
		{Name: "Hard Ray", Text: "Constitution Saving Throw: DC 40, one creature. Failure: 10 (3d6) Necrotic damage." + tail + " Success: Half damage only."},
		{Name: "Soft Ray", Text: "Constitution Saving Throw: DC 1, one creature. Failure: 10 (3d6) Necrotic damage." + tail + " Success: Half damage only."},
		{Name: "Brute Blade", Text: "Constitution Saving Throw: DC 40, one creature. Failure: 10 (3d6) Necrotic damage, and the target can't take Reactions until the start of the caster's next turn."},
	}
	victim := goblin
	victim.Name = "Slow Ray Victim"
	victim.HP = 500
	victim.Reactions = []srdMonsterEntry{{Name: "Parry", Text: "Trigger: The victim is hit by a melee attack roll while holding a weapon. Response: The victim adds 99 to its AC against that attack, possibly causing it to miss."}}
	c, j = pgCall(t, "POST", "/api/gm/compendium/monsters", gm, map[string]interface{}{"source_note": "SRD Goblin Warrior variants for the no-reactions test", "monsters": []srdMonster2024{ray, victim}})
	if c != 201 {
		t.Fatalf("import: %d %v", c, j)
	}
	keys := map[string]string{}
	for _, m := range j["monsters"].([]interface{}) {
		mm := m.(map[string]interface{})
		keys[fmt.Sprint(mm["name"])] = fmt.Sprint(mm["monster_key"])
	}
	pgCall(t, "POST", cp+"/combat/start", gm, map[string]interface{}{})
	pgCall(t, "POST", cp+"/combat/add", gm, map[string]interface{}{"combatants": []map[string]interface{}{
		{"name": "Slow Ray Caster", "monster_key": keys["Slow Ray Caster"], "initiative": 20}, {"name": "Slow Ray Victim", "monster_key": keys["Slow Ray Victim"], "initiative": 1}}})
	f, _ := readFight(db, camp)
	ids := map[string]int{}
	idx := map[string]int{}
	for i, e := range f.Order {
		ids[sprintAny(e["name"])] = asInt(e["id"])
		idx[sprintAny(e["name"])] = i
	}
	pgExec(t, `UPDATE characters SET hp=1000,max_hp=1000,reaction_used=false WHERE id=$1`, char)
	pgExec(t, `UPDATE combat_state SET current_turn_index=$1 WHERE lobby_id=$2`, idx["Slow Ray Caster"], camp)
	cast := func(action string, target string) string {
		newMonsterTurn(camp) // each monster action here stands for a turn of its own
		_, r := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "x",
			"monster_action": map[string]interface{}{"monster": "Slow Ray Caster", "action": action, "target": target}})
		return fmt.Sprint(r["monster_action_result"])
	}
	vid := ids["Slow Ray Victim"]
	clear := func(id int) { removeConditionsWhere(camp, id, func(conditionRecord) bool { return true }) }
	// a failed save: marker given, listed once, not left for the GM; a passed save: none
	for _, tg := range []struct {
		name string
		id   int
		turn int
	}{{fmt.Sprint(char), char, idxOfID(f, char)}, {"Slow Ray Victim", vid, idx["Slow Ray Victim"]}} {
		clear(tg.id)
		if res := cast("Soft Ray", tg.name); hasCondMarker(camp, tg.id, "no_reactions") {
			t.Fatalf("%s: the marker was given on a passed save: %s", tg.name, res)
		}
		clear(tg.id)
		res := cast("Hard Ray", tg.name)
		if !hasCondMarker(camp, tg.id, "no_reactions") || !hasCondMarker(camp, tg.id, "speed_halved") {
			t.Fatalf("%s: failed save left no marker: %s", tg.name, res)
		}
		if !strings.Contains(res, "can't take Reactions until the end of its next turn") || !strings.Contains(res, "either an action or a Bonus Action") {
			t.Fatalf("%s: the reply does not list the applied rider and the action limit left for the GM: %s", tg.name, res)
		}
		if tg.id == char && reactionReady(char) {
			t.Fatal("the character can still take a Reaction")
		}
		turnEffects(camp, tg.turn, "end_of_turn")
		if hasCondMarker(camp, tg.id, "no_reactions") {
			t.Fatalf("%s: the marker outlived the end of the target's next turn", tg.name)
		}
		if tg.id == char && !reactionReady(char) {
			t.Fatal("the character's Reaction did not come back with the end of the turn")
		}
	}
	// entry points: the shared checks refuse a character's Reaction under the marker and spend nothing
	clear(char)
	cast("Hard Ray", fmt.Sprint(char))
	pgExec(t, `UPDATE characters SET reaction_used=false WHERE id=$1`, char)
	// what the character is shown: turn_left and my-turn say the Reaction is not available while the marker stands (and are back after)
	pgExec(t, `UPDATE combat_state SET current_turn_index=$1 WHERE lobby_id=$2`, idxOfID(f, char), camp)
	if tl := turnLeft(char); tl == nil || tl["reaction"] != "used" {
		t.Fatalf("turn_left shows the Reaction as usable under the marker: %v", tl)
	}
	_, mt := pgCall(t, "GET", "/api/my-turn", player, nil)
	opts, _ := mt["your_options"].(map[string]interface{})
	econ, _ := opts["action_economy"].(map[string]interface{})
	if econ == nil || econ["reaction"] != false {
		t.Fatalf("my-turn shows the Reaction as usable under the marker: action_economy %v reaction %v", econ, opts["reaction"])
	}
	if ok, _, why := checkActionEconomy(char, "opportunity_attack", 0); ok || !strings.Contains(why, "can't take Reactions") {
		t.Fatalf("the action economy check let a Reaction through under the marker: %v %q", ok, why)
	}
	if _, ref := featureTurnCost(char, "opportunity_attack"); ref == nil || ref.Code != "cant_take_reactions" {
		t.Fatalf("featureTurnCost let a Reaction through under the marker: %v", ref)
	}
	if err := spendTurnResource(char, "reaction"); err == nil {
		t.Fatal("spendTurnResource spent a Reaction under the marker")
	}
	var spent bool
	db.QueryRow(`SELECT COALESCE(reaction_used,false) FROM characters WHERE id=$1`, char).Scan(&spent)
	if spent {
		t.Fatal("a refused Reaction was marked used")
	}
	clear(char)
	if err := spendTurnResource(char, "reaction"); err != nil {
		t.Fatalf("a Reaction without the marker was refused: %v", err)
	}
	pgExec(t, `UPDATE characters SET reaction_used=false WHERE id=$1`, char)
	// the monster's Reaction is refused while the marker stands and nothing is used up
	clear(vid)
	cast("Hard Ray", "Slow Ray Victim")
	forgetMonsterReaction(camp, vid)
	newMonsterTurn(camp) // each monster action here stands for a turn of its own
	_, r := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "x",
		"monster_action": map[string]interface{}{"monster": "Slow Ray Victim", "action": "Parry"}})
	if pr := fmt.Sprint(r["monster_action_result"]); !strings.Contains(pr, "can't take Reactions") {
		t.Fatalf("a Reaction was taken under the marker: %s", pr)
	}
	if monsterReactionSpent(camp, vid) {
		t.Fatal("a refused Reaction was counted as used")
	}
	// an end anchored to the attacker is the attacker's marker: it ends at the start of the attacker's next turn
	// (expireSourceTurnConditions), not on the target's turns, and nothing of it is left for the GM
	clear(vid)
	res := cast("Brute Blade", "Slow Ray Victim")
	var rec *conditionRecord
	for _, r := range loadConditionRecords(camp, vid) {
		if r.Condition == "no_reactions" {
			r := r
			rec = &r
		}
	}
	if rec == nil || rec.SourceID != ids["Slow Ray Caster"] || rec.Notes != notesUntilStartOfSourceTurn ||
		!strings.Contains(res, "can't take Reactions until the start of Slow Ray Caster's next turn") || strings.Contains(res, "not applied") {
		t.Fatalf("the attacker-anchored end was not recorded for the attacker's turn start: %+v %s", rec, res)
	}
	turnEffects(camp, idx["Slow Ray Victim"], "end_of_turn")
	expireSourceTurnConditions(camp, ids["Slow Ray Caster"], "Slow Ray Caster", "end")
	if !hasCondMarker(camp, vid, "no_reactions") {
		t.Fatal("the marker ended on the target's turn end or the attacker's turn end")
	}
	expireSourceTurnConditions(camp, ids["Slow Ray Caster"], "Slow Ray Caster", "start")
	if hasCondMarker(camp, vid, "no_reactions") {
		t.Fatal("the marker outlived the start of the attacker's next turn")
	}
}

// forgetMonsterReaction gives a monster its Reaction back, as the start of its turn does (a test's new round).
func forgetMonsterReaction(lobbyID, id int) {
	db.Exec(`UPDATE combat_monster_state SET reaction_used = false WHERE lobby_id = $1 AND monster_id = $2`, lobbyID, id)
}
