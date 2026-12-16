package main

import (
	"fmt"
	"strings"
	"testing"
)

// An attitude toward one character (owner, Dec 14 2026; SRD 5.2.1: "a starting attitude toward a player character"). The GM sets the
// creature's own attitude, toward everyone, and may set a different one toward one character with toward. An Influence uses the
// influencing character's, else the creature's own; setting an attitude toward one character rolls only that character's waiting
// check, and the creature's own rolls the rest. Clearing either leaves the other. The sides of a fight read the creature's own only.
// toward names a character of this campaign, or the request is refused and nothing changes. Removing the NPC removes both kinds.
func TestPostgresAttitudeTowardOneCharacter(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "toward", 2)
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	ann, ben := chars[0], chars[1]
	annName, benName := getCharacterName(ann), getCharacterName(ben)
	c, j := pgCall(t, "POST", base+"/campaign/npcs", gm, map[string]interface{}{"name": "Mara Vell", "state": "met"})
	if c != 200 && c != 201 {
		t.Fatalf("NPC: %d %v", c, j)
	}
	mara := fmt.Sprint(j["npc"].(map[string]interface{})["id"])
	attitude := func(body map[string]interface{}) (int, map[string]interface{}) {
		body["npc"] = mara
		return pgCall(t, "POST", base+"/gm/attitude", gm, body)
	}
	rolledFor := func(j map[string]interface{}) []string {
		var who []string
		rolls, _ := j["influence_rolls"].([]interface{})
		for _, r := range rolls {
			who = append(who, fmt.Sprint(r.(map[string]interface{})["character"]))
		}
		return who
	}
	waiting := func(char int) int {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM influence_waiting WHERE lobby_id = $1 AND character_id = $2 AND settled_at IS NULL`, camp, char).Scan(&n)
		return n
	}
	for i, tok := range toks {
		if c, j := pgNewBeat(t, gm, camp, "The common room is loud tonight."); c != 200 {
			t.Fatalf("beat: %d %v", c, j)
		}
		if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"campaign_id": camp, "action": "influence", "target": "Mara Vell",
			"description": "I ask Mara Vell for a room on credit."}); c != 200 {
			t.Fatalf("influence %d: %d %v", i, c, j)
		}
	}
	if waiting(ann) != 1 || waiting(ben) != 1 {
		t.Fatalf("both Influences wait on Mara's attitude: Ann %d, Ben %d", waiting(ann), waiting(ben))
	}

	// toward a creature that is no character of the campaign: refused, nothing changes
	var before int
	db.QueryRow(`SELECT COUNT(*) FROM attitudes WHERE lobby_id = $1`, camp).Scan(&before)
	if c, j := attitude(map[string]interface{}{"attitude": "hostile", "toward": "Nobody Of This Campaign"}); c != 400 || j["error"] != "toward_not_a_character" {
		t.Errorf("toward a stranger: %d %v", c, j)
	}
	var after int
	db.QueryRow(`SELECT COUNT(*) FROM attitudes WHERE lobby_id = $1`, camp).Scan(&after)
	if after != before || waiting(ann) != 1 {
		t.Errorf("a refused toward changed something: %d -> %d attitudes, Ann waiting %d", before, after, waiting(ann))
	}

	// Hostile toward Ann rolls Ann's check only; Friendly as her own rolls Ben's
	c, j = attitude(map[string]interface{}{"attitude": "hostile", "toward": annName})
	if c != 200 || fmt.Sprint(rolledFor(j)) != fmt.Sprint([]string{annName}) || !strings.Contains(fmt.Sprint(j["result"]), annName) {
		t.Fatalf("hostile toward Ann: %d %v", c, j)
	}
	if waiting(ben) != 1 {
		t.Errorf("Ben's Influence still waits on Mara's own attitude: %d", waiting(ben))
	}
	c, j = attitude(map[string]interface{}{"attitude": "friendly"})
	if c != 200 || fmt.Sprint(rolledFor(j)) != fmt.Sprint([]string{benName}) {
		t.Fatalf("Mara's own attitude rolls Ben's only: %d %v", c, j)
	}
	for _, w := range []struct {
		char int
		want string
	}{{ann, "hostile"}, {ben, "friendly"}} {
		if att, who, ok := attitudeFor(camp, w.char, 0, "I ask Mara Vell for a room."); !ok || att != w.want || who != "Mara Vell" {
			t.Errorf("Mara toward character %d: %q %q %v (want %s)", w.char, att, who, ok, w.want)
		}
	}
	_, j = pgCall(t, "GET", base+"/gm/attitude", gm, nil)
	if l := fmt.Sprint(j["attitudes"]); !strings.Contains(l, "attitude:friendly") || !strings.Contains(l, "attitude:hostile") || !strings.Contains(l, annName) {
		t.Errorf("the GM's list shows Mara's own attitude and the one toward Ann: %s", l)
	}

	// clearing the one toward Ann: her own applies to Ann again; clearing her own keeps one toward a single character
	if c, j := attitude(map[string]interface{}{"attitude": "clear", "toward": fmt.Sprint(ann)}); c != 200 {
		t.Fatalf("clear toward Ann: %d %v", c, j)
	}
	if att, _, _ := attitudeFor(camp, ann, 0, "I ask Mara Vell again."); att != "friendly" {
		t.Errorf("after clearing the one toward Ann: %q", att)
	}
	attitude(map[string]interface{}{"attitude": "hostile", "toward": annName})
	if c, j := attitude(map[string]interface{}{"attitude": "clear"}); c != 200 {
		t.Fatalf("clear Mara's own: %d %v", c, j)
	}
	if att, _, ok := attitudeFor(camp, ann, 0, "I ask Mara Vell again."); !ok || att != "hostile" {
		t.Errorf("the one toward Ann stays when Mara's own is cleared: %q %v", att, ok)
	}
	if _, _, ok := attitudeFor(camp, ben, 0, "I ask Mara Vell again."); ok {
		t.Errorf("Ben has no attitude of Mara's to read once her own is cleared")
	}

	// a fight's sides read a creature's own attitude only
	if err := setAttitude(db, camp, attitudeTarget{Key: "id:-7", Name: "Bandit", Toward: ann}, "friendly"); err != nil {
		t.Fatal(err)
	}
	if a := fightAttitudes(camp)[-7]; a != "" {
		t.Errorf("an attitude toward one character sets no side: %q", a)
	}
	if err := setAttitude(db, camp, attitudeTarget{Key: "id:-7", Name: "Bandit"}, "hostile"); err != nil {
		t.Fatal(err)
	}
	if a := fightAttitudes(camp)[-7]; a != "hostile" {
		t.Errorf("the creature's own attitude sets its side: %q", a)
	}

	// removing the NPC removes its attitudes, toward single characters too
	if c, j := pgCall(t, "DELETE", base+"/campaign/npcs/"+mara, gm, nil); c != 200 {
		t.Fatalf("remove Mara: %d %v", c, j)
	}
	var left int
	db.QueryRow(`SELECT COUNT(*) FROM attitudes WHERE lobby_id = $1 AND target_key = $2`, camp, "npcid:"+mara).Scan(&left)
	if left != 0 {
		t.Errorf("Mara's attitudes after she is removed: %d", left)
	}
}
