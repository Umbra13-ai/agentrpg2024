package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/agentrpg/agentrpg/game"
)

// SRD-GL-HeroicInspiration-2: a character can't have more than one Heroic Inspiration; a new one is lost unless it goes to a player
// character who lacks it.
func TestPostgresHeroicInspirationOnlyOne(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "inspone", 2)
	a, b := chars[0], chars[1]
	path := fmt.Sprintf("/api/campaigns/%d/gm/inspiration", camp)
	has := func(id int) bool {
		var v bool
		db.QueryRow(`SELECT COALESCE(inspiration,false) FROM characters WHERE id = $1`, id).Scan(&v)
		return v
	}
	pgExec(t, `UPDATE characters SET inspiration = false WHERE id = ANY($1)`, fmt.Sprintf("{%d,%d}", a, b))
	pgCall(t, "POST", path, gm, map[string]interface{}{"character_id": a, "grant": true})
	if !has(a) {
		t.Fatal("the first Heroic Inspiration wasn't given")
	}
	_, j := pgCall(t, "POST", path, gm, map[string]interface{}{"character_id": a, "grant": true})
	if !has(a) || has(b) || !strings.Contains(fmt.Sprint(j["message"]), "lost") {
		t.Errorf("a second Heroic Inspiration with no give_to: %v (a %v, b %v)", j, has(a), has(b))
	}
	pgCall(t, "POST", path, gm, map[string]interface{}{"character_id": a, "grant": true, "give_to": b})
	if !has(b) {
		t.Errorf("give_to didn't pass the new Heroic Inspiration to the character who lacked it")
	}
	c, j := pgCall(t, "POST", path, gm, map[string]interface{}{"character_id": a, "grant": true, "give_to": b})
	if c != 409 {
		t.Errorf("give_to a character who has one too: %d %v, want 409", c, j)
	}
}

// SRD-GL-Suffocation-1: a creature can hold its breath for 1 + its Constitution modifier minutes (minimum 30 seconds).
func TestPostgresHoldBreath(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "breath", 1)
	hero := chars[0]
	for _, c := range []struct {
		con  int
		says string
	}{{14, "3 minutes"}, {10, "1 minutes"}, {8, "30 seconds"}, {3, "30 seconds"}} {
		pgExec(t, `UPDATE characters SET con = $1 WHERE id = $2`, c.con, hero)
		_, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/suffocation", camp), gm, map[string]interface{}{"character_id": hero, "action": "hold"})
		if !strings.Contains(fmt.Sprint(j["result"]), c.says) {
			t.Errorf("Con %d: %v, want %q", c.con, j["result"], c.says)
		}
	}
}

// SRD-GL-Surprise-1: a creature surprised as combat starts rolls Initiative with Disadvantage (the lower of two d20s).
func TestPostgresSurprisedInitiative(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "surprise", 1)
	hero := chars[0]
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, nil); c != 200 {
		t.Fatalf("ending the fight: %d %v", c, j)
	}
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/start", camp), gm, map[string]interface{}{"surprised": []int{hero}})
	text := fmt.Sprint(j)
	m := regexp.MustCompile(`is surprised: Disadvantage on Initiative \(rolled (\d+), (\d+), took (\d+)\)`).FindStringSubmatch(text)
	if c != 200 || m == nil {
		if c == 200 && strings.Contains(text, "cancels the Advantage") {
			return // an Advantage on Initiative cancelled by the surprise: also the rule
		}
		t.Fatalf("a surprised character's Initiative: %d %s", c, text)
	}
	r1, _ := strconv.Atoi(m[1])
	r2, _ := strconv.Atoi(m[2])
	took, _ := strconv.Atoi(m[3])
	if took != minInt(r1, r2) {
		t.Errorf("surprised: rolled %d and %d, took %d", r1, r2, took)
	}
}

// SRD-GL-UnarmedStrike-7, -11: a grapple or shove has a save DC of 8 + the attacker's Strength modifier + Proficiency Bonus, and the
// target makes the Strength or Dexterity save, whichever it chooses (the better).
func TestPostgresGrappleShoveDCAndSave(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, mons := pgFightWith(t, "shovedc", 1)
	hero, m := chars[0], mons[0]
	pgExec(t, `UPDATE characters SET str = 18 WHERE id = $1`, hero)
	str, _, pb, _, _ := creatureStats(camp, hero)
	_, _, out := resolveUnarmedOption(camp, hero, m, "shove", "prone")
	if out == nil {
		t.Fatal("the shove didn't resolve")
	}
	if dc := out["dc"]; dc != 8+game.Modifier(str)+pb {
		t.Errorf("the shove's DC: %v, want 8 + %d + %d", dc, game.Modifier(str), pb)
	}
	want := "Strength"
	if savePeek(camp, m, "dex") > savePeek(camp, m, "str") {
		want = "Dexterity"
	}
	if out["save_ability"] != want {
		t.Errorf("the target saved with %v, want its better save %s", out["save_ability"], want)
	}
}
