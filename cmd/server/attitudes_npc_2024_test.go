package main

// Story-flow plan stage 8: one attitude per creature. A campaign NPC has one attitude, kept by its record (through a rename and
// after a fight); a creature of the fight added as the NPC shares it; a name two NPCs share is refused, never guessed; the
// dispositions written before go on the GM's review list once and are never turned into attitudes by the server.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestPostgresOneAttitudePerCreature(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "oneattitude", 1)
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	addNPC := func(name, disposition string) string {
		t.Helper()
		c, j := pgCall(t, "POST", base+"/campaign/npcs", gm, map[string]interface{}{"name": name, "disposition": disposition, "state": "met"})
		if c != 200 && c != 201 {
			t.Fatalf("NPC %s: %d %v", name, c, j)
		}
		npc, _ := j["npc"].(map[string]interface{})
		id := fmt.Sprint(npc["id"])
		if id == "" || id == "<nil>" {
			t.Fatalf("NPC %s has no id: %v", name, j)
		}
		return id
	}
	attitude := func(body map[string]interface{}) (int, map[string]interface{}) {
		return pgCall(t, "POST", base+"/gm/attitude", gm, body)
	}
	list := func() map[string]interface{} {
		_, j := pgCall(t, "GET", base+"/gm/attitude", gm, nil)
		return j
	}
	reviewIDs := func() string { return fmt.Sprint(list()["review"]) }

	guard1, guard2 := addNPC("Gate Guard", "hostile"), addNPC("Gate Guard", "unknown")
	hesk := addNPC("Hesk", "wary of strangers")
	ilse := addNPC("Ilse", "friendly")

	// two NPCs with the same name: refused by name, with their ids; each by its id
	if c, j := attitude(map[string]interface{}{"npc": "gate guard", "attitude": "hostile"}); c != 409 || j["error"] != "ambiguous_npc" ||
		!strings.Contains(fmt.Sprint(j["npc_ids"]), guard1) || !strings.Contains(fmt.Sprint(j["npc_ids"]), guard2) {
		t.Errorf("a shared name should be refused with both ids: %d %v", c, j)
	}
	if c, j := attitude(map[string]interface{}{"npc": guard1, "attitude": "hostile"}); c != 200 {
		t.Fatalf("an NPC by its id: %d %v", c, j)
	}
	if _, _, ok := attitudeFor(camp, 0, 0, "I tell the Gate Guard we mean no harm."); !ok {
		t.Errorf("one guard has an attitude and the other none: the recorded one should be found")
	}
	if c, j := attitude(map[string]interface{}{"npc": guard2, "attitude": "friendly"}); c != 200 {
		t.Fatalf("the second guard by its id: %d %v", c, j)
	}
	if _, _, ok := attitudeFor(camp, 0, 0, "I tell the Gate Guard we mean no harm."); ok {
		t.Errorf("two guards with two attitudes: the server must not pick one")
	}

	// the dispositions written before: on the review list once, never an attitude; "unknown" is not on it
	if _, err := db.Exec(npcAttitudeReviewMark); err != nil {
		t.Fatal(err)
	}
	r := reviewIDs()
	for _, want := range []string{hesk, ilse} {
		if !strings.Contains(r, want) {
			t.Errorf("%s should be on the review list: %s", want, r)
		}
	}
	if strings.Contains(r, guard1) || strings.Contains(r, guard2) {
		t.Errorf("guards with an attitude (or an unknown disposition) are not on the review list: %s", r)
	}
	if strings.Contains(fmt.Sprint(list()["attitudes"]), "Ilse") {
		t.Errorf("a written disposition became an attitude by itself: %v", list()["attitudes"])
	}
	unknown := fmt.Sprint(list()["npcs_with_no_attitude"])
	if !strings.Contains(unknown, hesk) || !strings.Contains(unknown, ilse) || strings.Contains(unknown, guard1) {
		t.Errorf("the NPCs with no attitude: %s", unknown)
	}
	_, brief := pgCall(t, "GET", base+"/gm/scene-brief", gm, nil)
	if ar, _ := brief["attitude_review"].(map[string]interface{}); fmt.Sprint(ar["due"]) != "2" {
		t.Errorf("the scene brief's review count: %v", brief["attitude_review"])
	}

	// a cleared attitude stays cleared: clearing takes Hesk off, and the review never runs again (the migration ledger)
	if c, j := attitude(map[string]interface{}{"npc": "Hesk", "attitude": "clear"}); c != 200 {
		t.Fatalf("clear Hesk: %d %v", c, j)
	}
	if err := migrate(); err != nil {
		t.Fatal(err)
	}
	if r := reviewIDs(); strings.Contains(r, hesk) || !strings.Contains(r, ilse) {
		t.Errorf("after a clear and a second migrate, Hesk is off and Ilse still on: %s", r)
	}

	// a rename keeps the attitude (its key is the NPC's id) and the Influence finds it by the new name
	if c, j := attitude(map[string]interface{}{"npc": "Ilse", "attitude": "friendly"}); c != 200 {
		t.Fatalf("Ilse: %d %v", c, j)
	}
	if strings.Contains(reviewIDs(), ilse) {
		t.Errorf("setting Ilse's attitude should take her off the review list")
	}
	if c, j := pgCall(t, "PUT", base+"/campaign/npcs/"+ilse, gm, map[string]interface{}{"name": "Mother Ilse"}); c != 200 {
		t.Fatalf("rename: %d %v", c, j)
	}
	if att, who, ok := attitudeFor(camp, 0, 0, "I ask Mother Ilse for a bed."); !ok || att != "friendly" || who != "Mother Ilse" {
		t.Errorf("after the rename: %q %q %v", att, who, ok)
	}

	// in a fight: the NPC added as a creature shares its one attitude; the fight's end keeps the NPC's and drops the fight's
	c, j := pgCall(t, "POST", base+"/combat/add", gm, map[string]interface{}{"combatants": []map[string]interface{}{
		{"npc": ilse, "monster_key": "commoner", "attitude": "indifferent"}, {"name": "Bandit", "monster_key": "bandit", "attitude": "hostile"}}})
	if c != 200 {
		t.Fatalf("combat/add: %d %v", c, j)
	}
	added, _ := j["combatants_added"].([]interface{})
	if len(added) != 2 {
		t.Fatalf("added: %v", j)
	}
	ilseCombat := asInt(added[0].(map[string]interface{})["id"])
	if n := added[0].(map[string]interface{})["name"]; n != "Mother Ilse" {
		t.Errorf("the creature takes the NPC's name: %v", n)
	}
	if c, j := pgCall(t, "POST", base+"/combat/add", gm, map[string]interface{}{"combatants": []map[string]interface{}{{"npc": ilse, "monster_key": "commoner"}}}); c != 400 || j["error"] != "npc_already_in_fight" {
		t.Errorf("an NPC in the fight twice: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/combat/add", gm, map[string]interface{}{"combatants": []map[string]interface{}{{"npc": "Gate Guard", "monster_key": "guard"}}}); c != 409 {
		t.Errorf("a shared name in combat/add: %d %v", c, j)
	}
	if fightAttitudes(camp)[ilseCombat] != "indifferent" {
		t.Errorf("the creature has the NPC's attitude: %v", fightAttitudes(camp))
	}
	if c, j := attitude(map[string]interface{}{"target_id": ilseCombat, "attitude": "hostile"}); c != 200 {
		t.Fatalf("by target_id: %d %v", c, j)
	}
	rows := 0
	for _, a := range list()["attitudes"].([]interface{}) {
		if m := a.(map[string]interface{}); m["npc_id"] == ilse {
			rows++
			if m["attitude"] != "hostile" {
				t.Errorf("the NPC's one attitude follows the fight's ruling: %v", m)
			}
		}
		if m := a.(map[string]interface{}); m["key"] == fmt.Sprintf("id:%d", ilseCombat) {
			t.Errorf("a second attitude for the creature of the fight: %v", m)
		}
	}
	if rows != 1 {
		t.Errorf("Ilse has %d attitude rows", rows)
	}
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	after := fmt.Sprint(list()["attitudes"])
	if !strings.Contains(after, "Mother Ilse") || strings.Contains(after, "Bandit") {
		t.Errorf("after the fight: the NPC's attitude stays, the bandit's ends: %s", after)
	}
	if n, err := npcInFight(db, camp, ilse); err != nil || n != 0 {
		t.Errorf("the link ends with the fight: %d %v", n, err)
	}

	// review done: everything off at once, no attitude changed
	addNPC("Brask the Ferryman", "neutral")
	if _, err := db.Exec(npcAttitudeReviewMark); err != nil {
		t.Fatal(err)
	}
	if c, j := attitude(map[string]interface{}{"review": "done"}); c != 200 {
		t.Fatalf("review done: %d %v", c, j)
	}
	if r := list()["review"].([]interface{}); len(r) != 0 {
		t.Errorf("review done leaves %v", r)
	}
	if !strings.Contains(fmt.Sprint(list()["attitudes"]), "Mother Ilse") {
		t.Errorf("review done changed an attitude")
	}

	// deleting the NPC deletes its attitude
	if c, j := pgCall(t, "DELETE", base+"/campaign/npcs/"+ilse, gm, nil); c != 200 {
		t.Fatalf("delete: %d %v", c, j)
	}
	if strings.Contains(fmt.Sprint(list()["attitudes"]), "Mother Ilse") {
		t.Errorf("a deleted NPC's attitude stays")
	}
}

// TestNoOtherAttitudeWriter: attitudes and the fight's NPC links are written only by their owner (attitudes_2024.go).
func TestNoOtherAttitudeWriter(t *testing.T) {
	write := regexp.MustCompile(`(?i)(INSERT\s+INTO|UPDATE|DELETE\s+FROM)\s+(attitudes|fight_npcs)\b`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "attitudes_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if write.MatchString(l) {
				t.Errorf("%s:%d writes attitudes itself: use setAttitude (attitudes_2024.go)", f, n+1)
			}
		}
	}
}
