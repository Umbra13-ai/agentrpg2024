package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agentrpg/agentrpg/game"
)

// TestPostgresOneCheckBonus (fix plan phase 5, step 46, code review R17): checkBonus is the only bonus of a character's ability check.
// SRD 5.2.1 Jack of All Trades adds half the Proficiency Bonus only to "an ability check that uses a skill proficiency you lack": a Bard at
// levels 2, 5, 9 and 13 gets it on a skill it lacks and on a tool check that uses one, never on a bare ability check, a word that is no
// skill or Initiative. Reliable Talent comes at Rogue level 7 and holds for a skill or a tool proficiency. The GM's skill check, the GM's
// escape-grapple and the player's escape give the same bonus checkBonus does.
func TestPostgresOneCheckBonus(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "check bonus", 1)
	hero := chars[0]
	for _, level := range []int{2, 5, 9, 13} {
		pgExec(t, `UPDATE characters SET class = 'bard', subclass = NULL, level = $2, class_levels = jsonb_build_object('bard', $2::int), str = 10, dex = 10,
			skill_proficiencies = 'persuasion', expertise = '', tool_proficiencies = '' WHERE id = $1`, hero, level)
		half := game.ProficiencyBonus(level) / 2
		if _, prof, note, _ := checkBonus(hero, "bard", level, "athletics", 10); prof != half || note != " (Jack of All Trades)" {
			t.Errorf("Bard %d, Athletics it lacks: prof %d%s, want %d (Jack of All Trades)", level, prof, note, half)
		}
		if _, prof, _, _ := checkBonus(hero, "bard", level, "persuasion", 10); prof != game.ProficiencyBonus(level) {
			t.Errorf("Bard %d, Persuasion it has: prof %d, want %d", level, prof, game.ProficiencyBonus(level))
		}
		for _, bare := range []string{"", "str", "strength", "lockpicking"} {
			if _, prof, note, _ := checkBonus(hero, "bard", level, bare, 10); prof != 0 {
				t.Errorf("Bard %d, a check with no skill (%q): prof %d%s, want none", level, bare, prof, note)
			}
		}
		if _, prof, _, _, _, _ := toolCheckBonus(hero, "bard", level, "thieves' tools", "", 10); prof != 0 {
			t.Errorf("Bard %d, a tool it lacks with no skill: prof %d, want none", level, prof)
		}
		if _, prof, _, _, _, _ := toolCheckBonus(hero, "bard", level, "thieves' tools", "sleight of hand", 10); prof != half {
			t.Errorf("Bard %d, a tool check that uses a skill it lacks: prof %d, want %d", level, prof, half)
		}
		if b := initiativeBonusFrom(level, 0, false, 0); b != 0 {
			t.Errorf("Bard %d: Initiative +%d, want 0 (no skill, no Jack of All Trades)", level, b)
		}
		// the GM's bare Strength check: the modifier is the Strength modifier alone (a Bard 5 got +1 and passed DC 12 on a 7)
		c, j := pgCall(t, "POST", "/api/gm/skill-check", gm, map[string]interface{}{"campaign_id": camp, "character_id": hero, "ability": "str", "dc": 12})
		if c != 200 || fmt.Sprint(j["modifier"]) != "0" {
			t.Errorf("Bard %d, the GM's bare Strength check: %d modifier %v, want 0 (%v)", level, c, j["modifier"], j["result"])
		}
	}
	// Reliable Talent: Rogue 7 (SRD 5.2.1), a skill or a tool proficiency
	pgExec(t, `UPDATE characters SET class = 'rogue', level = 7, class_levels = '{"rogue":7}', skill_proficiencies = 'stealth', tool_proficiencies = 'Thieves'' Tools' WHERE id = $1`, hero)
	if _, _, _, reliable := checkBonus(hero, "rogue", 7, "stealth", 10); !reliable {
		t.Error("Rogue 7 with Stealth: no Reliable Talent")
	}
	if _, _, _, reliable := checkBonus(hero, "rogue", 6, "stealth", 10); reliable {
		t.Error("Rogue 6: Reliable Talent before level 7")
	}
	if _, _, _, reliable, _, _ := toolCheckBonus(hero, "rogue", 7, "thieves' tools", "", 10); !reliable {
		t.Error("Rogue 7 with Thieves' Tools: no Reliable Talent on the tool check")
	}

	// the escape routes: a proficient Fighter 5 escaping through the GM's route gets its Athletics bonus (+6), the player's route the same
	pgExec(t, `UPDATE characters SET class = 'fighter', level = 5, class_levels = '{"fighter":5}', str = 16, dex = 10, skill_proficiencies = 'athletics', tool_proficiencies = '' WHERE id = $1`, hero)
	want := skillBonuses(hero, "fighter", 5, map[string]int{"str": 16, "dex": 10})["athletics"]
	if want != 6 {
		t.Fatalf("the Fighter's Athletics bonus is %d, want 6", want)
	}
	hold := []conditionEscape{{Label: "Strength (Athletics) DC 40", Ability: "Strength", Skill: "Athletics", DC: 40}}
	addCondition(camp, hero, condAdd{Condition: "grappled", Source: "test", Escapes: hold})
	c, j := pgCall(t, "POST", "/api/gm/escape-grapple", gm, map[string]interface{}{"campaign_id": camp, "target_id": hero})
	if r := fmt.Sprint(j["result"]); c != 200 || !strings.Contains(r, fmt.Sprintf("+ %d) vs DC 40", want)) {
		t.Errorf("the GM's escape-grapple: %d %s, want the Athletics bonus +%d", c, r, want)
	}
	rec := recordsOf(camp, hero, "grappled")
	if len(rec) == 0 {
		t.Fatal("the grapple ended on a DC 40")
	}
	c, j = pgCall(t, "POST", "/api/conditions/escape", toks[0], map[string]interface{}{"character_id": hero, "record_id": rec[0].ID, "escape": 0})
	if c != 200 || fmt.Sprint(j["modifier"]) != fmt.Sprint(want) {
		t.Errorf("the player's escape: %d modifier %v, want %d (%v)", c, j["modifier"], want, j)
	}
}

// TestPostgresOneAfterRollStage (code review R18): every route's check goes through checkRoll.resolve. Indomitable Might comes last, so a
// Heroic Inspiration reroll never adds to a total the Strength score already replaced (a Barbarian 18 with STR 20 rolled 5 + 7, Might made
// it 20, then a reroll of 18 reported 33 against DC 25); a refused Peerless Skill with use_inspiration spends nothing.
func TestPostgresOneAfterRollStage(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "after roll", 1)
	hero := chars[0]
	pgExec(t, `UPDATE characters SET class = 'barbarian', subclass = NULL, level = 18, class_levels = '{"barbarian":18}', str = 20, species = 'Human', inspiration = true WHERE id = $1`, hero)
	for i := 0; i < 40; i++ {
		pgExec(t, `UPDATE characters SET inspiration = true WHERE id = $1`, hero)
		cc := checkCtx{lobby: camp, who: hero, ability: "str", skill: "athletics"}
		res := checkRoll{Final: 5, R1: 5, Kind: "normal"}.resolve(cc, checkAfter{Bonus: 7, DC: 25, Inspiration: true})
		if !res.InspirationSpent || !res.InspirationRerolled {
			t.Fatalf("a failed check with use_inspiration was not rolled again: %+v", res)
		}
		if want := max(res.D20+7, 20); res.Total != want {
			t.Fatalf("d20 %d + 7 with Indomitable Might last should total %d, got %d (%v)", res.D20, want, res.Total, res.Changes)
		}
		if last := res.Changes[len(res.Changes)-1]; res.D20+7 < 20 && !strings.HasPrefix(last, "Indomitable Might") {
			t.Fatalf("Indomitable Might is not the last change: %v", res.Changes)
		}
	}
	// Halfling Luck then Reliable Talent: a Halfling Rogue's 1 is rolled again, and a new roll of 9 or lower counts as 10
	pgExec(t, `UPDATE characters SET class = 'rogue', level = 7, class_levels = '{"rogue":7}', species = 'Halfling' WHERE id = $1`, hero)
	res := checkRoll{Final: 1, R1: 1, Kind: "normal"}.resolve(checkCtx{lobby: camp, who: hero, ability: "dex", skill: "stealth"}, checkAfter{Bonus: 0, Reliable: true})
	if res.D20 < 10 || !strings.HasPrefix(res.Changes[0], "Halfling Luck: 1 → ") {
		t.Errorf("a Halfling Rogue 7's 1: d20 %d, changes %v", res.D20, res.Changes)
	}

	// every refusal before anything is spent: a refused Peerless Skill keeps Heroic Inspiration, on the skill and the tool check alike
	for path, what := range map[string]string{"/api/gm/skill-check": "skill", "/api/gm/tool-check": "tool"} {
		pgExec(t, `UPDATE characters SET inspiration = true WHERE id = $1`, hero)
		body := map[string]interface{}{"campaign_id": camp, "character_id": hero, "dc": 15, "use_inspiration": true, "use_peerless_skill": true}
		body[what] = map[string]string{"skill": "athletics", "tool": "thieves' tools"}[what]
		c, j := pgCall(t, "POST", path, gm, body)
		var kept bool
		db.QueryRow(`SELECT COALESCE(inspiration, false) FROM characters WHERE id = $1`, hero).Scan(&kept)
		if c != 400 || fmt.Sprint(j["error"]) != "no_peerless_skill" || !kept {
			t.Errorf("%s with use_inspiration and a refused Peerless Skill: %d %v, Heroic Inspiration kept %v", path, c, j["error"], kept)
		}
	}
}

// TestNoOtherCheckBonusOrAfterRoll: what changes a D20 Test after its roll is read only by the three roll owners (an attack's, a save's and a
// check's resolve), and a check's proficiency, Jack of All Trades and Reliable Talent only by checkBonus / toolCheckBonus
// (actions_checks_2024.go). A route that reads one of them itself is the drift R17 and R18 found.
func TestNoOtherCheckBonusOrAfterRoll(t *testing.T) {
	allowed := map[string][]string{
		"applyHalflingLucky(":     {"attack_2024.go", "save_2024.go", "check_2024.go", "species_traits.go"},
		"indomitableMight(":       {"save_2024.go", "check_2024.go", "barbarian_fixes_2024.go"},
		"luckReroll(":             {"save_2024.go", "check_2024.go", "attack_target.go", "legendary_more_2024.go"},
		`"jack_of_all_trades")`:   {"actions_checks_2024.go"},
		`"reliable_talent")`:      {"actions_checks_2024.go"},
		"spendHeroicInspiration(": {"check_2024.go", "save_2024.go", "attack_2024.go"}, // spent only with the reroll it pays for: a check's, a save's, a missed attack roll's (SRD-GL-HeroicInspiration-1)
		"inspiration = false":     {"check_2024.go"},
	}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, _ := os.ReadFile(f)
		for i, line := range strings.Split(string(src), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			for word, owners := range allowed {
				if strings.Contains(line, word) && !slices.Contains(owners, f) {
					t.Errorf("%s:%d reads %s outside its owner (%s): %s", f, i+1, word, strings.Join(owners, ", "), strings.TrimSpace(line))
				}
			}
		}
	}
}
