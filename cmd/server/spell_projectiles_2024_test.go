package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestPostgresDirectedSpells(t *testing.T) {
	testPostgres(t)
	_, ts, c, cs, ms := pgFightWith(t, "directed", 2)
	caster, friend, first, second := cs[0], cs[1], ms[0], ms[1]
	prepare := func(class string, level int, key string) {
		pgExec(t, `UPDATE characters SET class=$2,subclass=NULL,level=$3,intl=18,cha=18,wis=18,action_used=false,bonus_action_used=false,slot_spent_turn='',spell_slots_used='{}',known_spells=$4::jsonb,prepared_spells=$4::jsonb WHERE id=$1`, caster, class, level, fmt.Sprintf("[\"%s\"]", key))
		pgExec(t, `UPDATE characters SET hp=1000,max_hp=1000 WHERE id=$1`, friend)
	}
	send := func(body map[string]any, wantOK bool) string {
		t.Helper()
		body["character_id"] = caster
		status, j := pgCall(t, "POST", "/api/action", ts[0], body)
		if wantOK && status != 200 || !wantOK && (status < 400 || status >= 500) {
			t.Fatalf("request %v returned %d %v", body, status, j)
		}
		return fmt.Sprint(j["result"])
	}
	used := func(action, bonus bool) {
		t.Helper()
		var a, b bool
		if err := db.QueryRow("SELECT action_used,bonus_action_used FROM characters WHERE id=$1", caster).Scan(&a, &b); err != nil || a != action || b != bonus {
			t.Fatalf("action and bonus spent %t %t, want %t %t (%v)", a, b, action, bonus, err)
		}
	}
	for _, tc := range []struct {
		ids    []int
		slot   int
		shares [3]int
	}{
		{[]int{first, friend}, 1, [3]int{2, 0, 1}},
		{[]int{friend, first}, 1, [3]int{1, 0, 2}},
		{[]int{first, second}, 1, [3]int{2, 1, 0}},
		{[]int{first, friend, second}, 2, [3]int{2, 1, 1}},
	} {
		prepare("wizard", 5, "magic-missile")
		a, b := monsterHPNow(c, first), monsterHPNow(c, second)
		res := send(map[string]any{"action": "cast", "spell_slug": "magic-missile", "target_ids": tc.ids, "slot_level": tc.slot}, true)
		for i, lost := range []int{a - monsterHPNow(c, first), b - monsterHPNow(c, second), 1000 - characterHP(friend)} {
			n := tc.shares[i]
			if lost < 2*n || lost > 5*n || n > 0 && !strings.Contains(res, fmt.Sprintf("%d of %d dart", n, tc.slot+2)) {
				t.Errorf("%v target %d lost %d: %s", tc, i, lost, res)
			}
		}
	}
	prepare("wizard", 5, "fire-bolt")
	hp := monsterHPNow(c, first)
	send(map[string]any{"action": "cast", "spell_slug": "fire-bolt", "target_ids": []int{first, friend}}, false)
	used(false, false)
	if monsterHPNow(c, first) != hp || characterHP(friend) != 1000 {
		t.Error("refused cast dealt damage")
	}
	for _, tc := range []struct {
		class, spell string
		level, rolls int
		ids          []int
	}{
		{"warlock", "eldritch-blast", 1, 1, []int{friend}},
		{"warlock", "eldritch-blast", 5, 2, []int{friend, first}},
		{"warlock", "eldritch-blast", 17, 4, []int{friend}},
		{"warlock", "eldritch-blast", 17, 4, []int{first, second}},
		{"warlock", "eldritch-blast", 11, 3, []int{friend, first}},
		{"wizard", "scorching-ray", 5, 3, []int{friend}},
	} {
		prepare(tc.class, tc.level, tc.spell)
		res := send(map[string]any{"action": "cast", "spell_slug": tc.spell, "target_ids": tc.ids}, true)
		if strings.Count(res, "Spell attack against") != tc.rolls {
			t.Errorf("want %d rolls: %s", tc.rolls, res)
		}
		for i := 0; i < tc.rolls; i++ {
			name := creatureName(c, tc.ids[i%len(tc.ids)])
			if !strings.Contains(res, fmt.Sprintf("Beam %d: Spell attack against %s", i+1, name)) {
				t.Errorf("beam %d should target %s: %s", i+1, name, res)
			}
		}
	}
	prepare("druid", 5, "produce-flame")
	pgExec(t, `UPDATE characters SET action_used=true WHERE id=$1`, caster)
	hp = monsterHPNow(c, first)
	res := send(map[string]any{"action": "cast", "spell_slug": "produce-flame", "target_ids": []int{first}}, true)
	used(true, true)
	if strings.Contains(res, "Spell attack against") || monsterHPNow(c, first) != hp || !hasSpellEffect(c, caster, "produce_flame") {
		t.Fatalf("creation: %s", res)
	}
	hurl := map[string]any{"action": "hurl_flame", "target_id": first}
	send(hurl, false)
	pgExec(t, `UPDATE characters SET action_used=false,bonus_action_used=false WHERE id=$1`, caster)
	if res := send(hurl, true); strings.Count(res, "Spell attack against") != 1 {
		t.Errorf("hurl: %s", res)
	}
	used(true, false)
	pgExec(t, `UPDATE characters SET action_used=false WHERE id=$1`, caster)
	endSpellEffects(c, 0, "lobby_id=$1 AND target_id=$2 AND kind='produce_flame'", c, caster)
	send(hurl, false)
	used(false, false)
}

func TestPostgresSpellCoverAdjustments(t *testing.T) {
	testPostgres(t)
	_, _, c, cs, ms := pgFightWith(t, "spellcover", 2)
	for _, id := range []int{cs[1], ms[0]} {
		for kind, n := range map[string]int{"half": 2, "three_quarters": 5} {
			if err := setCover(c, id, kind); err != nil {
				t.Fatal(err)
			}
			for slug, want := range map[string]int{"sacred-flame": 0, "acid-splash": n} {
				sc := &saveCtx{lobby: c, saver: id, ability: "dex", spell: true, dc: 15, source: cs[0], spellSlug: slug}
				got := 0
				for _, fn := range saveAdjusts {
					if v, why := fn(sc); strings.Contains(why, "cover") {
						got += v
					}
				}
				if got != want {
					t.Errorf("%s against %d with %s cover: got %d want %d", slug, id, kind, got, want)
				}
			}
		}
	}
}
