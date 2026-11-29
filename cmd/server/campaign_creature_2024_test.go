package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresOneAnswerToWhichCreatureARequestNames (code review R1, Nov 29): campaignCreature is the one answer to which creature of a
// campaign a request names, for every reader: a character's id or name only in its own campaign, a monster by "-N", "#-N", its name, its
// kind or a numbered copy, a companion. On the routes: a Legendary Action that "makes one Rend attack" or "uses Rend" at a monster deals
// its damage (it passed "-1", which the old monster lookup couldn't read, and was rolled against nobody); adjust-monster takes "#-N" and
// the monster's key like every other GM request.
func TestPostgresOneAnswerToWhichCreatureARequestNames(t *testing.T) {
	f := reviewConcentrationSetup(t, func(m *srdMonster2024) {
		m.Actions = append(m.Actions, srdMonsterEntry{Name: "Rend", Text: "Melee Attack Roll: +60, reach 10 ft. Hit: 20 (3d8 + 7) Slashing damage."})
		m.Legendary = append(m.Legendary,
			srdMonsterEntry{Name: "Pounce", Text: "The caster makes one Rend attack."},
			srdMonsterEntry{Name: "Lunge", Text: "The caster uses Rend."})
	})
	target := monsterIDsByKeyOrName(f.camp, "Opponent")[0]
	var charName string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, f.char).Scan(&charName)

	// the owner itself
	for who, want := range map[string]namedCreature{
		fmt.Sprint(f.char):         {creatureCharacter, f.char, charName},
		charName:                   {creatureCharacter, f.char, charName},
		fmt.Sprint(target):         {Kind: creatureMonster, ID: target},
		fmt.Sprintf("#%d", target): {Kind: creatureMonster, ID: target},
		"Opponent":                 {Kind: creatureMonster, ID: target},
	} {
		got, ok := campaignCreature(f.camp, who)
		if !ok || got.Kind != want.Kind || got.ID != want.ID || (want.Name != "" && got.Name != want.Name) {
			t.Errorf("campaignCreature(%q) = %+v, %v; want %+v", who, got, ok, want)
		}
	}
	// another campaign's character is no creature of this one, by id or by name
	_, _, otherCamp, otherChars, _ := pgFightWith(t, "creature other", 1)
	var otherName string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, otherChars[0]).Scan(&otherName)
	for _, who := range []string{fmt.Sprint(otherChars[0]), otherName, "-987", "#-987", "999999999"} {
		if got, ok := campaignCreature(f.camp, who); ok {
			t.Errorf("campaignCreature(%q) in campaign %d = %+v; want none (campaign %d's or nobody's)", who, f.camp, got, otherCamp)
		}
	}

	// a Legendary Action's attack at a monster is rolled against it and deals its damage
	for i, action := range []string{"Pounce", "Lunge"} {
		state := loadMonsterState(f.camp, f.caster)
		state.LAUsed, state.LAWindow = 0, ""
		saveMonsterState(f.camp, f.caster, state)
		setLastTurnEnded(f.camp, fmt.Sprintf("1:%d", i+2), f.char)
		hp := monsterHPNow(f.camp, target)
		code, j := pgCall(t, "POST", "/api/gm/legendary-action", f.gm, map[string]interface{}{"campaign_id": f.camp, "combatant_id": f.caster, "action": action, "target_ids": []int{target}})
		if code != 200 {
			t.Errorf("%s: %d %v", action, code, j)
			continue
		}
		res := fmt.Sprint(j["result"])
		if !strings.Contains(res, " vs AC ") {
			t.Errorf("%s at monster %d made no attack roll against it: %v", action, target, res)
		} else if after := monsterHPNow(f.camp, target); strings.Contains(res, "HIT") && after >= hp { // a natural 1 misses even AC 1
			t.Errorf("%s at monster %d hit and dealt no damage (HP %d -> %d): %v", action, target, hp, after, res)
		}
	}

	// adjust-monster names the monster as every GM request does
	var key string
	for _, e := range combatEntries(f.camp) {
		if asInt(e["id"]) == target {
			key = fmt.Sprint(e["monster_key"])
		}
	}
	for _, who := range []interface{}{fmt.Sprintf("#%d", target), fmt.Sprint(target), "Opponent", key} {
		one := 1
		if code, j := pgCall(t, "POST", "/api/gm/adjust-monster", f.gm, map[string]interface{}{"campaign_id": f.camp, "target": who, "heal": one}); code != 200 {
			t.Errorf("adjust-monster with target %q: %d %v", who, code, j)
		}
	}
}
