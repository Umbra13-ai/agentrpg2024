package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresEveryChoiceChangesOnlyWhenItsRuleSays (G2, owner Dec 1): every route that replaces a choice a character has made asks the one
// change owner (rest_choices_2024.go). After the campaign has started, a change is refused before the moment its feature's SRD 5.2.1 sentence
// names, accepted once that rest or level gain opens it, and refused again once made (one change per moment); the character's next game action
// closes a moment it didn't use.
func TestPostgresEveryChoiceChangesOnlyWhenItsRuleSays(t *testing.T) {
	testPostgres(t)
	_, player, _, hero, _ := earlyRulesFixture(t, "Test Change Rules", nil)
	type change struct {
		name, setup, method, path string
		event                     func()
		first, second             map[string]interface{}
	}
	long := func() { openRestChoices(hero, true) }
	short := func() { openRestChoices(hero, false) }
	levelIn := func(class string) func() { return func() { openChangeWindows(hero, false, false, class) } }
	cp := fmt.Sprintf("/api/characters/%d/class-options", hero)
	cases := []change{
		{"Fighting Style", `class='fighter', level=2, subclass=NULL, fighting_styles='["defense"]'`, "POST", "/api/characters/fighting-style", levelIn("fighter"),
			map[string]interface{}{"style": "archery", "replace": "defense"}, map[string]interface{}{"style": "defense", "replace": "archery"}},
		{"Eldritch Invocations", `class='warlock', level=5, subclass=NULL, eldritch_invocations='["armor-of-shadows","devils-sight","mask-of-many-faces"]'`, "POST", "/api/characters/invocations", levelIn("warlock"),
			map[string]interface{}{"invocation": "misty-visions", "replace": "armor-of-shadows"}, map[string]interface{}{"invocation": "armor-of-shadows", "replace": "mask-of-many-faces"}},
		{"Metamagic", `class='sorcerer', level=3, subclass=NULL, metamagic_choices='["careful","distant"]'`, "POST", "/api/characters/metamagic", levelIn("sorcerer"),
			map[string]interface{}{"metamagic": "empowered", "replace": "careful"}, map[string]interface{}{"metamagic": "careful", "replace": "distant"}},
		{"Mystic Arcanum", `class='warlock', level=11, subclass=NULL, mystic_arcanum='{"6":"circle-of-death"}'`, "POST", "/api/characters/mystic-arcanum", levelIn("warlock"),
			map[string]interface{}{"spell_level": 6, "spell_slug": "true-seeing"}, map[string]interface{}{"spell_level": 6, "spell_slug": "eyebite"}},
		{"Weapon Mastery", `class='fighter', level=1, subclass=NULL, weapon_masteries='["longsword","shortbow","greatsword"]'`, "POST", "/api/characters/weapon-masteries", long,
			map[string]interface{}{"weapon_masteries": []string{"longsword", "shortbow", "greataxe"}}, map[string]interface{}{"weapon_masteries": []string{"longsword", "shortbow", "warhammer"}}},
		{"Spell Mastery", `class='wizard', level=18, subclass=NULL, known_spells='[]', spell_mastery='["magic-missile","invisibility"]'`, "POST", "/api/characters/spell-mastery", long,
			map[string]interface{}{"spells": []string{"magic-missile", "web"}}, map[string]interface{}{"spells": []string{"magic-missile", "invisibility"}}},
		{"Memorize Spell", `class='wizard', level=5, subclass=NULL, known_spells='[]', prepared_spells='["magic-missile"]'`, "POST", "/api/characters/memorize", short,
			map[string]interface{}{"replace": "magic-missile", "with": "sleep"}, map[string]interface{}{"replace": "sleep", "with": "magic-missile"}},
		{"Wild Shape forms", `class='druid', level=2, subclass=NULL, wild_shape_known='["wolf","cat","rat","frog"]'`, "POST", cp, long,
			map[string]interface{}{"wild_shape_forms": []string{"wolf", "cat", "rat", "lizard"}}, map[string]interface{}{"wild_shape_forms": []string{"wolf", "cat", "rat", "frog"}}},
		{"Hunter's Prey", `class='ranger', level=3, subclass='hunter', subclass_choices='{"hunters_prey":"colossus_slayer"}'`, "POST", cp, short,
			map[string]interface{}{"hunters_prey": "horde_breaker"}, map[string]interface{}{"hunters_prey": "colossus_slayer"}},
		{"Circle of the Land", `class='druid', level=3, subclass='land', subclass_choices='{"circle_land":"arid"}'`, "POST", cp, long,
			map[string]interface{}{"land_type": "polar"}, map[string]interface{}{"land_type": "arid"}},
	}
	send := func(c change, body map[string]interface{}) (int, map[string]interface{}) {
		b := map[string]interface{}{}
		for k, v := range body {
			b[k] = v
		}
		if c.path != cp {
			b["character_id"] = hero
		}
		return pgCall(t, c.method, c.path, player, b)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pgExec(t, `UPDATE characters SET `+c.setup+`, rest_choices_open = '[]'::jsonb WHERE id = $1`, hero)
			if code, j := send(c, c.first); code != 409 {
				t.Fatalf("a change before its moment: %d %v", code, j)
			}
			c.event()
			if code, j := send(c, c.first); code != 200 {
				t.Fatalf("a change at its moment: %d %v", code, j)
			}
			if code, j := send(c, c.second); code != 409 {
				t.Errorf("a second change at the same moment: %d %v", code, j)
			}
			c.event() // a moment not used closes with the character's next game action
			closeRestWindows(hero)
			if code, j := send(c, c.second); code != 409 {
				t.Errorf("a change after the character acted: %d %v", code, j)
			}
		})
	}
}

// TestPostgresPlayersAreToldTheChoicesCloseAtTheirNextAction (owner, Dec 1: "make sure the players know"): while a rest or a level has opened a
// change, my-turn (full and short) lists it and says the next game action closes it; the action that closes it says so in its reply; my-turn then
// lists nothing.
func TestPostgresPlayersAreToldTheChoicesCloseAtTheirNextAction(t *testing.T) {
	testPostgres(t)
	_, player, camp, hero, _ := earlyRulesFixture(t, "Test Change Notices", nil)
	pgExec(t, `UPDATE characters SET class='fighter', level=1, subclass=NULL, weapon_masteries='["longsword","shortbow","greatsword"]', rest_choices_open='[]'::jsonb WHERE id = $1`, hero)
	openRestChoices(hero, true)
	for _, view := range []string{"", "&view=short"} {
		_, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d%s", hero, view), player, nil)
		s := fmt.Sprint(j["choices_open"])
		if !strings.Contains(s, "Weapon Mastery") || !strings.Contains(s, "next act") {
			t.Errorf("my-turn%s while a change is open: %v", view, j["choices_open"])
		}
	}
	pgTurnTo(t, camp, hero)
	c, j := pgCall(t, "POST", "/api/action", player, map[string]interface{}{"character_id": hero, "action": "dodge"})
	if c != 200 || !strings.Contains(fmt.Sprint(j["choices_closed"]), "Weapon Mastery") {
		t.Errorf("the action that closed the change doesn't say so: %d %v", c, j["choices_closed"])
	}
	if _, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d", hero), player, nil); j["choices_open"] != nil {
		t.Errorf("my-turn still lists a closed change: %v", j["choices_open"])
	}
	if note := closesChoicesNote(hero); note != "" {
		t.Errorf("a submission would warn of a closed change: %s", note)
	}
	openRestChoices(hero, true)
	if note := closesChoicesNote(hero); !strings.Contains(note, "Weapon Mastery") || !strings.Contains(note, "make the change first") {
		t.Errorf("a submission's warning: %q", note)
	}
}
