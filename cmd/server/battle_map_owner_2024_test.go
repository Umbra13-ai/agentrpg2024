package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// R19: the battle map has one writer. A value written into battle_map anywhere but battle_map_owner_2024.go (changeBattleMap,
// writeBattleMapIn) is a write without the row lock or the revision. A fight's start and end clear it (battle_map = NULL) under changeFight.
func TestNoOtherBattleMapWriter(t *testing.T) {
	re := regexp.MustCompile(`(?i)\bbattle_map\s*=\s*\$`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "battle_map_owner_2024.go" {
			continue
		}
		src, _ := os.ReadFile(f)
		for i, line := range strings.Split(string(src), "\n") {
			if re.MatchString(line) {
				t.Errorf("%s:%d writes the battle map without changeBattleMap or writeBattleMapIn: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// R43: a creature that enters Spirit Guardians makes the save whatever moved it, the caster's own move included (it ran only on the GM's
// map update), and a creature the caster spares (Friendly or Indifferent in the fight) makes none. A map read takes no lock (E6).
func TestPostgresSpiritGuardiansOnAPlayersMove(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, monsters := pgFightWith(t, "sg move", 1)
	player, caster := toks[0], chars[0]
	foe, friend := monsters[0], monsters[1]
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	_, state := pgCall(t, "GET", cp+"/battle-map", gm, nil)
	req := map[string]interface{}{"map": encounterMap{Grid: []string{"...............", "..............."}, Tokens: []mapToken{
		{ID: caster, Name: "caster", Position: mapSquare{3, 0}, Size: 1},
		{ID: foe, Name: "foe", Position: mapSquare{10, 0}, Size: 1},
		{ID: friend, Name: "friend", Position: mapSquare{10, 1}, Size: 1}}}, "forced_movement": true}
	if rev, ok := state["revision"].(string); ok {
		req["confirmation"] = rev
	}
	if c, r := pgCall(t, "PUT", cp+"/battle-map", gm, req); c != 200 {
		t.Fatalf("put map: %d %v", c, r)
	}
	if err := setAttitude(db, camp, attitudeTarget{Key: fmt.Sprintf("id:%d", friend), Name: "friend"}, "friendly"); err != nil {
		t.Fatal(err)
	}
	pgExec(t, `UPDATE characters SET concentrating_on='Spirit Guardians', movement_remaining=30 WHERE id=$1`, caster)
	raw, _ := json.Marshal(sgDetail{Dice: "1d1+9", Type: "radiant", DC: 40})
	addSpellEffect(camp, caster, caster, "Spirit Guardians", "spirit_guardians", string(raw), 100, "", 0)
	foeHP, friendHP := monsterHPNow(camp, foe), monsterHPNow(camp, friend)

	body := map[string]interface{}{"character_id": caster, "path": []mapSquare{{4, 0}, {5, 0}, {6, 0}, {7, 0}, {8, 0}}}
	if c, pv := pgCall(t, "POST", cp+"/battle-map/preview", player, body); c != 200 {
		t.Fatalf("preview: %d %v", c, pv)
	} else {
		body["confirmation"] = pv["confirmation"]
	}
	if c, r := pgCall(t, "POST", cp+"/battle-map/move", player, body); c != 200 {
		t.Fatalf("move: %d %v", c, r)
	}
	if hp := monsterHPNow(camp, foe); hp != foeHP-10 && hp != foeHP-5 {
		t.Errorf("the foe the caster's move brought into the spirits took %d damage, want 10 (or 5 on a save)", foeHP-hp)
	}
	if hp := monsterHPNow(camp, friend); hp != friendHP {
		t.Errorf("a Friendly creature took %d damage from Spirit Guardians", friendHP-hp)
	}
	// the map's revision moved with the write, so the GM's stale copy is refused
	if c, r := pgCall(t, "PUT", cp+"/battle-map", gm, req); c != 409 {
		t.Errorf("a stale map was accepted after the move: %d %v", c, r)
	}
}
