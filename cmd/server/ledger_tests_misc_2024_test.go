package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// SRD-GL-Attack-4: a weapon equipped before an attack needn't be the one used for it. SRD-GL-UnarmedStrike-4: an Unarmed Strike makes an
// attack roll against the target (a non-Monk's included).
func TestPostgresEquippedWeaponNotObligedAndUnarmedRolls(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, mons := pgFightWith(t, "equipfree", 1)
	tok, hero, m := toks[0], chars[0], mons[0]
	pgArm(t, hero, `[{"name":"Handaxe","quantity":1}]`, "Handaxe", "")
	pgTurnTo(t, camp, hero)
	c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "target_id": m, "description": "unarmed strike, a punch"})
	r := fmt.Sprint(j["result"])
	if c != 200 || !strings.Contains(strings.ToLower(r), "unarmed") || strings.Contains(r, "Handaxe") || !(strings.Contains(r, "HIT") || strings.Contains(r, "MISS")) {
		t.Errorf("an Unarmed Strike with a Handaxe in hand: %d %q", c, r)
	}
}

// SRD-GL-Attack-7: with Extra Attack a character can move between the attacks of one Attack action.
func TestPostgresMoveBetweenAttacks(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "movebetween", 1)
	tok, hero, a, b := toks[0], chars[0], mons[0], mons[1]
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	_, state := pgCall(t, "GET", cp+"/battle-map", gm, nil)
	req := map[string]interface{}{"map": encounterMap{Grid: []string{"......", "......"}, Tokens: []mapToken{
		{ID: hero, Name: "hero", Position: mapSquare{0, 0}, Size: 1}, {ID: a, Name: "a", Position: mapSquare{1, 0}, Size: 1}, {ID: b, Name: "b", Position: mapSquare{2, 1}, Size: 1}}},
		"forced_movement": true}
	if rev, ok := state["revision"].(string); ok {
		req["confirmation"] = rev
	}
	if c, r := pgCall(t, "PUT", cp+"/battle-map", gm, req); c != 200 {
		t.Fatalf("put map: %d %v", c, r)
	}
	pgExec(t, `UPDATE characters SET class = 'fighter', subclass = NULL, level = 5, action_used = false, attacks_remaining = NULL, movement_remaining = 30 WHERE id = $1`, hero)
	pgArm(t, hero, `[{"name":"Handaxe","quantity":1}]`, "Handaxe", "")
	pgTurnTo(t, camp, hero)
	if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "target_id": a, "description": "handaxe"}); c != 200 {
		t.Fatalf("the first attack: %d %v", c, j)
	}
	body := map[string]interface{}{"character_id": hero, "path": []mapSquare{{1, 1}}}
	c, pv := pgCall(t, "POST", cp+"/battle-map/preview", tok, body)
	if c != 200 {
		t.Fatalf("moving between the attacks (preview): %d %v", c, pv)
	}
	body["confirmation"] = pv["confirmation"]
	if c, r := pgCall(t, "POST", cp+"/battle-map/move", tok, body); c != 200 {
		t.Fatalf("moving between the attacks: %d %v", c, r)
	}
	c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "attack", "target_id": b, "description": "handaxe"})
	if r := fmt.Sprint(j["result"]); c != 200 || !(strings.Contains(r, "HIT") || strings.Contains(r, "MISS")) {
		t.Errorf("the second attack after moving: %d %v", c, j)
	}
}

// SRD-GL-Cantrip-1: a cantrip is cast without a spell slot.
func TestPostgresCantripSpendsNoSlot(t *testing.T) {
	testPostgres(t)
	_, char, _, target, cast := spellFightFixture(t, "cantripslot")
	pgExec(t, `UPDATE characters SET class = 'wizard', subclass = NULL, level = 5, intl = 16, known_spells = '["fire-bolt"]'::jsonb, prepared_spells = '["fire-bolt"]'::jsonb,
		inventory = $2::jsonb WHERE id = $1`, char, focusInventory)
	out := cast("fire-bolt", map[string]interface{}{"target_id": target}) // the cast starts from spell_slots_used = {}
	var after string
	db.QueryRow(`SELECT COALESCE(spell_slots_used,'{}')::text FROM characters WHERE id = $1`, char).Scan(&after)
	if after != "{}" || !strings.Contains(out, "Fire Bolt") {
		t.Errorf("a Fire Bolt: spell slots used %s, want none (%q)", after, out)
	}
}

// SRD-GL-Concentration-3: a spell held by Concentration ends when its duration runs out, and the Concentration with it.
func TestPostgresConcentrationDurationRunsOut(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, mons := pgFightWith(t, "concend", 1)
	hero, m := chars[0], mons[0]
	startConcentration(hero, "Bless") // the cast starts Concentration, then puts its effect on
	addSpellEffect(camp, m, hero, "Bless", "blessed", "", 2, "", 0)
	conc := func() string {
		var s string
		db.QueryRow(`SELECT COALESCE(concentrating_on,'') FROM characters WHERE id = $1`, hero).Scan(&s)
		return s
	}
	spellEffectsTurnEnd(camp, hero, "hero")
	if len(spellEffectsOn(camp, m)) == 0 || conc() != "Bless" {
		t.Fatalf("one round of two: the effect or the Concentration already ended (%q)", conc())
	}
	log := spellEffectsTurnEnd(camp, hero, "hero")
	if len(spellEffectsOn(camp, m)) != 0 || conc() != "" {
		t.Errorf("after its duration: effects %v, concentrating on %q (%v)", spellEffectsOn(camp, m), conc(), log)
	}
}

// SRD-GL-Cylinder-3: a Cylinder's point of origin is in its area. SRD-GL-Emanation-4: an Emanation's origin creature isn't, unless its
// creator says so.
func TestPostgresAreaOrigins(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, mons := pgFightWith(t, "areaorigin", 1)
	hero, a, b := chars[0], mons[0], mons[1]
	pgLineMap(t, gm, camp, mapToken{ID: hero, Name: "hero", Position: mapSquare{0, 0}, Size: 1},
		mapToken{ID: a, Name: "a", Position: mapSquare{6, 0}, Size: 1}, mapToken{ID: b, Name: "b", Position: mapSquare{11, 0}, Size: 1})
	cyl := SRDSpell{Name: "Test Pillar", AoEShape: "cylinder", AoESize: 10}
	if kept, _ := areaFilter(camp, hero, cyl, []int{a, b}); len(kept) != 1 || kept[0] != a {
		t.Errorf("a 10-foot Cylinder centred on a: kept %v, want only a", kept)
	}
	em := SRDSpell{Name: "Test Aura", AoEShape: "emanation", AoESize: 30}
	kept, _ := areaFilter(camp, hero, em, []int{a, b})
	for _, id := range kept {
		if id == hero {
			t.Errorf("a 30-foot Emanation from the hero took in the hero: %v", kept)
		}
	}
	if len(kept) != 1 || kept[0] != a {
		t.Errorf("a 30-foot Emanation from the hero: kept %v, want only a (30 feet away)", kept)
	}
}

// SRD-GL-PassivePerception-3: Passive Perception is 10 plus the Wisdom (Perception) check bonus; the character sheet shows it so.
func TestPassivePerceptionIsTenPlusTheBonus(t *testing.T) {
	b, err := os.ReadFile("data/desktop_preview_2024.html")
	if err != nil {
		t.Fatal(err)
	}
	// the Dec 6 sheet shows the server's passive score (10 + the bonus, with Advantage/Disadvantage's +5/-5), else 10 + the bonus
	if !strings.Contains(string(b), "ps[k].score : sk[k] != null ? 10 + sk[k] : '—'") || !strings.Contains(string(b), "passive('perception')") {
		t.Errorf("the sheet doesn't show Passive Perception as 10 + the Perception bonus")
	}
}

// SRD-GL-ShapeShifting-2: conditions and spells on a creature carry over when it changes form.
func TestPostgresConditionsCarryAcrossAFormChange(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "formcarry", 1)
	hero := chars[0]
	addCondition(camp, hero, condAdd{Condition: "poisoned", Source: "test", Force: true})
	startConcentration(hero, "Bless") // Bless needs Concentration, which a change of form doesn't break
	addSpellEffect(camp, hero, hero, "Bless", "blessed", "", 10, "", 0)
	enterWildShapeStats(hero, "wolf", "")
	poisoned := false
	for _, r := range loadConditionRecords(camp, hero) {
		poisoned = poisoned || r.Condition == "poisoned"
	}
	if !poisoned || len(spellEffectsOn(camp, hero)) == 0 {
		t.Errorf("after taking a wolf's form: Poisoned %v, spell effects %v", poisoned, spellEffectsOn(camp, hero))
	}
}

// SRD-GL-Speed-8, -9, -10: a change to a creature's Speed changes its special speeds the same way (Speed 0: Climb Speed 0; Speed halved:
// Fly Speed halved). effectiveSpeed applies the creature's factors to whatever speed it is given.
func TestPostgresSpecialSpeedsChangeWithSpeed(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "specialspeed", 1)
	hero := chars[0]
	addCondition(camp, hero, condAdd{Condition: "speed_halved", Source: "test", Force: true})
	if got, _, _ := effectiveSpeed(camp, hero, 60); got != 30 {
		t.Errorf("a Fly Speed of 60 with Speed halved: %d, want 30", got)
	}
	addCondition(camp, hero, condAdd{Condition: "grappled", Source: "test", Force: true})
	if got, _, _ := effectiveSpeed(camp, hero, 20); got != 0 {
		t.Errorf("a Climb Speed of 20 with Speed 0 (Grappled): %d, want 0", got)
	}
}

// SRD-GL-Truesight-3: Truesight within its range sees in normal and magical Darkness.
func TestPostgresTruesightSeesInDarkness(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "truesight", 1)
	hero := chars[0]
	pgExec(t, `UPDATE characters SET darkvision_range = 0, blindsight_range = 0, truesight_range = 60 WHERE id = $1`, hero)
	for _, light := range []string{"darkness", "magical darkness"} {
		if !creatureSeesInLighting(camp, hero, light, 30) {
			t.Errorf("Truesight 60 ft, a creature 30 feet away in %s: unseen", light)
		}
		if creatureSeesInLighting(camp, hero, light, 90) {
			t.Errorf("Truesight 60 ft, a creature 90 feet away in %s: seen", light)
		}
	}
}

// SRD-GL-Vulnerability-2: Vulnerability is applied only once to an instance of damage, however many times it is listed.
func TestPostgresVulnerabilityOnlyOnce(t *testing.T) {
	testPostgres(t)
	slug := fmt.Sprintf("vv-test-%d", time.Now().UnixNano()%1e9)
	pgExec(t, `INSERT INTO monsters (slug, name, damage_vulnerabilities) VALUES ($1, $1, 'fire, fire')`, slug)
	defer pgExec(t, `DELETE FROM monsters WHERE slug = $1`, slug)
	if d, _ := adjustMonsterDamage(monsterAt{Key: slug}, "fire", 7); d != 14 {
		t.Errorf("7 fire to a creature vulnerable to fire twice over: %d, want 14", d)
	}
}
