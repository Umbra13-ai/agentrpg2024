package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentrpg/agentrpg/game"
)

// Tests for the last 16 unchecked rows of the rules ledger (docs/rules/ledger/rules_glossary.tsv), SRD 5.2.1 Rules Glossary.

// SRD-GL-Blinded-3: attack rolls against a Blinded creature have Advantage. SRD-GL-Unconscious-7: a hit on an Unconscious creature is a
// Critical Hit only if the attacker is within 5 feet. SRD-GL-Invisible-5: attacks against an Invisible creature have Disadvantage, its
// attacks have Advantage; SRD-GL-Invisible-6: a creature that can see it (Truesight) loses neither.
func TestPostgresBlindedUnconsciousInvisibleRows(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, mons := pgFightWith(t, "sightrows", 1)
	hero, m := chars[0], mons[0]
	clear := func() {
		removeConditionsWhere(camp, m, func(conditionRecord) bool { return true })
		removeConditionsWhere(camp, hero, func(conditionRecord) bool { return true })
	}
	roll := func(attacker, target int, near bool) game.AttackRoll {
		n := near
		return (&attackCtx{lobby: camp, attacker: attacker, target: target, bonus: 5, melee: near, weapon: true, within5: &n}).gather()
	}
	has := func(xs []string, s string) bool { return strings.Contains(strings.Join(xs, "; "), s) }

	clear()
	addCondition(camp, m, condAdd{Condition: "blinded", Source: "test", Force: true})
	if a := roll(hero, m, true); !has(a.Advantage, "the target is Blinded") {
		t.Errorf("a Blinded target: Advantage %v", a.Advantage)
	}

	clear()
	addCondition(camp, m, condAdd{Condition: "unconscious", Source: "test", Force: true})
	if a := roll(hero, m, true); !a.AutoCrit {
		t.Errorf("an Unconscious target within 5 feet: no automatic Critical Hit")
	}
	if a := roll(hero, m, false); a.AutoCrit {
		t.Errorf("an Unconscious target more than 5 feet away: an automatic Critical Hit")
	}

	clear()
	pgExec(t, `UPDATE characters SET darkvision_range = 0, blindsight_range = 0, truesight_range = 0 WHERE id = $1`, hero)
	addCondition(camp, hero, condAdd{Condition: "invisible", Source: "test", Force: true})
	if a := roll(hero, m, true); !has(a.Advantage, "the target can't see the attacker") {
		t.Errorf("an Invisible attacker: Advantage %v", a.Advantage)
	}
	clear()
	addCondition(camp, m, condAdd{Condition: "invisible", Source: "test", Force: true})
	if a := roll(hero, m, true); !has(a.Disadvantage, "the attacker can't see the target") {
		t.Errorf("an Invisible target: Disadvantage %v", a.Disadvantage)
	}
	pgExec(t, `UPDATE characters SET truesight_range = 60 WHERE id = $1`, hero)
	if a := roll(hero, m, true); has(a.Disadvantage, "the attacker can't see the target") {
		t.Errorf("an attacker with Truesight 60 ft against an Invisible target: Disadvantage %v", a.Disadvantage)
	}
	clear()
}

// SRD-GL-CarryingCapacity-2: a creature can drag, lift or push twice its carrying capacity (Strength x 30 for a Medium one).
func TestPostgresDragLiftPush(t *testing.T) {
	testPostgres(t)
	if got := carryingCapacity(10, "human"); got != 150 {
		t.Errorf("Strength 10, Medium: capacity %v, want 150", got)
	}
	_, tok := pgAgent(t, "pg dragger")
	c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Dragger %d", time.Now().UnixNano()%1e9)))
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	id := int(j["character_id"].(float64))
	c, enc := pgCall(t, "GET", fmt.Sprintf("/api/characters/encumbrance?character_id=%d", id), tok, nil)
	capacity, _ := enc["carrying_capacity"].(float64)
	drag, _ := enc["drag_lift_push"].(float64)
	if c != 200 || capacity <= 0 || drag != 2*capacity {
		t.Errorf("encumbrance %d: capacity %v, drag/lift/push %v (want twice the capacity)", c, capacity, drag)
	}
}

// SRD-GL-Cone-5: a Cone's point of origin is not in its area; the caster's own square is left out.
func TestConeLeavesOutItsOrigin(t *testing.T) {
	caster := mapToken{ID: 1, Position: mapSquare{5, 5}, Size: 1}
	aim := mapToken{ID: -1, Position: mapSquare{8, 5}, Size: 1}
	if tokenInLineOrCone("cone", caster, aim, mapToken{ID: 2, Position: mapSquare{5, 5}, Size: 1}, 15, 0) {
		t.Error("a 15-foot Cone includes the square of its point of origin")
	}
	big := mapToken{ID: -9, Position: mapSquare{10, 4}, Size: 3}
	if tokenInLineOrCone("cone", big, aim, mapToken{ID: 2, Position: mapSquare{10, 5}, Size: 1}, 30, 0) {
		t.Error("a Huge creature's Cone includes a square of its own space")
	}
}

// SRD-GL-Hostile-2: Disadvantage on a check to influence a Hostile creature. SRD-GL-Influence-7: a Friendly creature gives Advantage, an
// Indifferent one neither.
func TestPostgresInfluenceByAttitude(t *testing.T) {
	testPostgres(t)
	for _, c := range []struct{ attitude, adv, dis string }{{"hostile", "", "a Hostile creature"}, {"friendly", "a Friendly creature", ""}, {"indifferent", "", ""}} {
		w := checkCtx{ability: "cha", skill: "persuasion", attitude: c.attitude}.sources()
		adv, dis := strings.Join(w.Adv, "; "), strings.Join(w.Dis, "; ")
		if adv != c.adv || dis != c.dis {
			t.Errorf("%s: Advantage %q, Disadvantage %q; want %q, %q", c.attitude, adv, dis, c.adv, c.dis)
		}
	}
}

// SRD-GL-ImprovisedWeapons-2: a Ranged weapon used for a melee attack is an improvised weapon (1d4 Bludgeoning).
func TestRangedWeaponInMeleeIsImprovised(t *testing.T) {
	bow := SRDWeapon{Name: "Longbow", Type: "ranged", Damage: "1d8", DamageType: "piercing"}
	w, ok := improvisedWeapon("I bash the goblin with my longbow", "longbow", bow, true)
	if !ok || w.Damage != "1d4" || w.DamageType != "bludgeoning" {
		t.Errorf("a Longbow swung in melee: %+v (ok %v), want an improvised 1d4 Bludgeoning weapon", w, ok)
	}
	if _, ok := improvisedWeapon("I shoot the goblin", "longbow", bow, true); ok {
		t.Error("a Longbow shot as designed counts as improvised")
	}
}

// SRD-GL-Incapacitated-4: an Incapacitated creature can't speak; the speak action is refused like any other.
func TestPostgresIncapacitatedCantSpeak(t *testing.T) {
	testPostgres(t)
	_, toks, _, chars, _ := pgFightWith(t, "speechless", 1)
	hero := chars[0]
	addCharacterCondition(hero, "incapacitated")
	defer removeCondition(hero, "incapacitated")
	c, r := pgCall(t, "POST", "/api/action", toks[0], map[string]interface{}{"character_id": hero, "action": "speak", "description": "\"Help!\" I shout."})
	if c != 400 || r["blocking_condition"] != "incapacitated" {
		t.Errorf("an Incapacitated character speaks: %d %v", c, r)
	}
}

// SRD-GL-ShortRest-5, -6: each Hit Point Die spent heals its roll plus the Constitution modifier, at least 1 per die.
func TestPostgresHitDiceAddConstitution(t *testing.T) {
	testPostgres(t)
	_, _, _, chars, _ := pgFightWith(t, "hitdicecon", 1)
	hero := chars[0]
	pgExec(t, `UPDATE characters SET class = 'wizard', level = 5, con = 18, hit_dice_spent = 0, max_hp = 200, hp = 1 WHERE id = $1`, hero)
	r, err := rollHitDice(hero, 3)
	if err != nil {
		t.Fatal(err)
	}
	sum := 0
	for _, x := range r.Rolls {
		sum += x
	}
	if r.ConMod != 4 || r.Healing != sum+3*4 {
		t.Errorf("Con 18, three d6: rolls %v, healing %d; want %d", r.Rolls, r.Healing, sum+12)
	}
	pgExec(t, `UPDATE characters SET con = 1, hit_dice_spent = 0, hp = 1 WHERE id = $1`, hero)
	r, err = rollHitDice(hero, 3)
	if err != nil {
		t.Fatal(err)
	}
	if r.ConMod != -5 || r.Healing != 3 {
		t.Errorf("Con 1 (-5), three d6: rolls %v, healing %d; want 3 (at least 1 a die)", r.Rolls, r.Healing)
	}
}

// SRD-GL-UnarmedStrike-6: a non-Monk's Unarmed Strike deals 1 + the Strength modifier.
func TestUnarmedStrikeDamage(t *testing.T) {
	if d := unarmedDice("fighter", 5); d != "0d1+1" {
		t.Errorf("a Fighter's Unarmed Strike: %q, want 1 (0d1+1)", d)
	}
	if mods := weaponAttackMods(weaponUse{class: "fighter", level: 5, str: 16, dex: 10}); mods.Damage != 3 {
		t.Errorf("Strength 16: damage modifier %d, want +3", mods.Damage)
	}
}

// SRD-GL-UnarmedStrike-2: grapple and shove reach a target within 5 feet. -8: a grapple's escape DC is 8 + Strength modifier +
// Proficiency Bonus. -10: a failed save against a Shove pushes the target 5 feet away or knocks it Prone.
func TestPostgresGrappleAndShoveResults(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, mons := pgFightWith(t, "shoveresult", 1)
	hero, m := chars[0], mons[0]
	// Strength 30 at level 17: DC 8 + 10 + 6 = 24, past any save a Goblin Warrior can roll
	pgExec(t, `UPDATE characters SET str = 30, level = 17 WHERE id = $1`, hero)
	place := func(hx, mx int) {
		mp := encounterMap{Grid: []string{"............"}, Tokens: []mapToken{{ID: hero, Position: mapSquare{hx, 0}, Size: 1}, {ID: m, Position: mapSquare{mx, 0}, Size: 1}}}
		raw, _ := json.Marshal(mp)
		pgExec(t, `UPDATE combat_state SET battle_map = $2::jsonb WHERE lobby_id = $1 AND active = true`, camp, string(raw))
	}
	clear := func() { removeConditionsWhere(camp, m, func(conditionRecord) bool { return true }) }

	place(1, 3) // 10 feet apart
	if o, ok, _ := resolveUnarmedOption(camp, hero, m, "shove", "push"); ok || !strings.Contains(o.String(), "reaches 5 feet") {
		t.Errorf("a Shove at 10 feet: %q", o.String())
	}

	place(1, 2)
	_, ok, out := resolveUnarmedOption(camp, hero, m, "grapple", "")
	if !ok || out["escape_dc"] != 24 || !hasCond(creatureConditions(camp, m), "grappled") {
		t.Errorf("a grapple: ok %v, %v; want Grappled with escape DC 24", ok, out)
	}
	clear()

	_, ok, _ = resolveUnarmedOption(camp, hero, m, "shove", "prone")
	if !ok || !hasCond(creatureConditions(camp, m), "prone") {
		t.Errorf("a Shove to knock Prone: ok %v, conditions %v", ok, creatureConditions(camp, m))
	}
	clear()

	place(1, 2)
	if _, ok, _ = resolveUnarmedOption(camp, hero, m, "shove", "push"); !ok {
		t.Fatal("the Shove to push failed")
	}
	mp, _ := activeEncounterMap(camp)
	if tk, _ := mp.token(m); tk.Position.X != 3 {
		t.Errorf("a Shove pushed the target to %v, want 5 feet away (x 3)", tk.Position)
	}
}
