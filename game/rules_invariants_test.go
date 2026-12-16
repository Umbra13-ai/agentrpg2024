package game

// Rules invariants (rules-validation plan, Phase 1 item 3): property and table-driven checks of the pure rule functions in this
// package, each against the SRD 5.2.1 wording (checked against the 2024 Player's Handbook too; that book is paraphrased only).
// The rules that have no pure function live in database-bound code in cmd/server and are not tested here:
//   - the order Immunity, Resistance, Vulnerability (applyDamageResistance in main.go, adjustMonsterDamage in attack_target.go);
//   - Temporary Hit Points replace and never add (grantTempHP in temp_hp_2024.go: one SQL GREATEST);
//   - death at Exhaustion level 6 as a state change (character_handlers.go, battle_map.go).

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
	"testing/quick"
)

var ri24Classes = []string{"barbarian", "bard", "cleric", "druid", "fighter", "monk", "paladin", "ranger", "rogue", "sorcerer", "warlock", "wizard"}

// SRD 5.2.1 "Character Creation", Character Advancement table (p. 23): the Proficiency Bonus is +2 at levels 1-4 and rises by 1 every
// four levels (+6 at 17-20). Every class's Features table prints the same column.
func TestRulesInvariantProficiencyBonusByLevel(t *testing.T) {
	for level := 1; level <= MaxLevel; level++ {
		want := 2 + (level-1)/4
		if got := ProficiencyBonus(level); got != want {
			t.Errorf("ProficiencyBonus(%d) = %d, want %d", level, got, want)
		}
		for _, class := range ri24Classes {
			if col := ClassTableRow(class, level)["Proficiency Bonus"]; col != fmt.Sprintf("+%d", want) {
				t.Errorf("%s level %d: the Features table's Proficiency Bonus is %q, want +%d", class, level, col, want)
			}
		}
	}
	// never decreases from one level to the next
	for level := 2; level <= MaxLevel; level++ {
		if ProficiencyBonus(level) < ProficiencyBonus(level-1) {
			t.Errorf("ProficiencyBonus drops from level %d to %d", level-1, level)
		}
	}
}

// SRD 5.2.1 "Playing the Game", Ability Scores and Modifiers: the modifier is the score minus 10, divided by 2, rounded down.
func TestRulesInvariantAbilityModifierIsFloor(t *testing.T) {
	for score := -40; score <= 60; score++ {
		want := int(math.Floor(float64(score-10) / 2))
		if got := Modifier(score); got != want {
			t.Errorf("Modifier(%d) = %d, want %d", score, got, want)
		}
	}
	prop := func(s int16) bool {
		score := int(s)
		return Modifier(score) == int(math.Floor(float64(score-10)/2))
	}
	if err := quick.Check(prop, &quick.Config{MaxCount: 5000}); err != nil {
		t.Error(err)
	}
}

// SRD 5.2.1 class Features tables: a caster never loses a spell slot of a level by gaining a character level. The Warlock's Pact
// Magic slots all share one level that rises, so for it the number of slots and the slot level never decrease (and the slots
// equal its Features table's Spell Slots and Slot Level columns).
func TestRulesInvariantSpellSlotsNeverDecrease(t *testing.T) {
	for _, class := range ri24Classes {
		prev := map[int]int{}
		prevTotal, prevTop := 0, 0
		for level := 1; level <= MaxLevel; level++ {
			slots := SpellSlots(class, level)
			total, top := 0, 0
			for sl, n := range slots {
				if sl < 1 || sl > 9 || n < 0 {
					t.Errorf("%s level %d: slot level %d count %d", class, level, sl, n)
				}
				total += n
				if n > 0 && sl > top {
					top = sl
				}
			}
			if class == "warlock" {
				if total < prevTotal || top < prevTop {
					t.Errorf("warlock level %d: %d slots of level %d after %d of level %d", level, total, top, prevTotal, prevTop)
				}
				row := ClassTableRow("warlock", level)
				if fmt.Sprint(total) != row["Spell Slots"] || fmt.Sprint(top) != row["Slot Level"] {
					t.Errorf("warlock level %d: %d slots of level %d, the Features table says %s of level %s", level, total, top, row["Spell Slots"], row["Slot Level"])
				}
			} else {
				for sl := 1; sl <= 9; sl++ {
					if slots[sl] < prev[sl] {
						t.Errorf("%s level %d: %d level-%d slots, %d at level %d", class, level, slots[sl], sl, prev[sl], level-1)
					}
				}
			}
			prev, prevTotal, prevTop = slots, total, top
		}
	}
}

// SRD 5.2.1 Rules Glossary "Concentration": damage calls for a Constitution save, DC 10 or half the damage taken (round down),
// whichever is higher, up to a maximum DC of 30.
func TestRulesInvariantConcentrationDC(t *testing.T) {
	for d := 0; d <= 200; d++ {
		want := d / 2
		if want < 10 {
			want = 10
		}
		if want > 30 {
			want = 30
		}
		if got := ConcentrationDC(d); got != want {
			t.Errorf("ConcentrationDC(%d) = %d, want %d", d, got, want)
		}
	}
	prop := func(u uint16) bool {
		dc := ConcentrationDC(int(u))
		return dc >= 10 && dc <= 30 && (dc == 10 || dc == 30 || dc == int(u)/2)
	}
	if err := quick.Check(prop, &quick.Config{MaxCount: 5000}); err != nil {
		t.Error(err)
	}
}

// SRD 5.2.1 "Playing the Game", Damage and Healing, Temporary Hit Points: damage takes Temporary Hit Points first and the rest
// carries over to Hit Points; they aren't Hit Points or healing: healing can't restore them, and gaining them at 0 Hit Points
// doesn't wake a creature. (That a new grant replaces the old pool, never adds to it, is grantTempHP's SQL in cmd/server.)
func TestRulesInvariantTemporaryHitPoints(t *testing.T) {
	prop := func(hp, max, temp, amount uint8) bool {
		v := Vitals{Max: int(max)%60 + 1, Temp: int(temp) % 40}
		v.HP = int(hp) % (v.Max + 1)
		if v.HP == 0 {
			v.HP = 1
		}
		r := TakeDamage(v, int(amount)%120, false, false)
		absorbed := min(v.Temp, int(amount)%120)
		if r.Absorbed != absorbed || r.After.Temp != v.Temp-absorbed || r.ToHP != int(amount)%120-absorbed {
			return false
		}
		if r.ToHP == 0 && r.After.HP != v.HP { // all absorbed: Hit Points untouched
			return false
		}
		if r.After.Temp > v.Temp { // damage never adds Temporary Hit Points
			return false
		}
		healed, _ := Heal(r.After, int(amount), 0)
		return healed.Temp == r.After.Temp // healing never restores Temporary Hit Points
	}
	if err := quick.Check(prop, &quick.Config{MaxCount: 5000}); err != nil {
		t.Error(err)
	}
	// Temporary Hit Points at 0 Hit Points leave the creature dying
	if v := (Vitals{HP: 0, Max: 20, Temp: 10}); !v.Dying() {
		t.Error("a creature at 0 Hit Points with Temporary Hit Points should still be dying")
	}
}

// SRD 5.2.1 Rules Glossary "Exhaustion": a D20 Test is reduced by 2 times the Exhaustion level, Speed by 5 times it, and the
// creature dies at level 6. The 2024 rule replaced the old Disadvantage steps: Exhaustion alone gives no Disadvantage.
func TestRulesInvariantExhaustion(t *testing.T) {
	for level := 0; level <= 6; level++ {
		if got := ExhaustionD20Penalty(level); got != 2*level {
			t.Errorf("ExhaustionD20Penalty(%d) = %d, want %d", level, got, 2*level)
		}
		if got := ExhaustionSpeedPenalty(level); got != 5*level {
			t.Errorf("ExhaustionSpeedPenalty(%d) = %d, want %d", level, got, 5*level)
		}
		if GetAttackDisadvantage(nil, level, false) || GetAbilityCheckDisadvantage(nil, level, false) {
			t.Errorf("Exhaustion %d alone gives Disadvantage (2024: only the -2 per level)", level)
		}
		dead := ExhaustionEffects(level) == "DEAD (exhaustion level 6)"
		if dead != (level == 6) {
			t.Errorf("ExhaustionEffects(%d) = %q (dead at 6 only)", level, ExhaustionEffects(level))
		}
	}
	if ExhaustionD20Penalty(-1) != 0 {
		t.Error("a negative Exhaustion level gives a penalty")
	}
}

// SRD 5.2.1 "Playing the Game", Death Saving Throws: successes and failures needn't be consecutive and are kept until three of a
// kind; both reset to zero when the creature regains any Hit Points or becomes Stable. A 1 counts as two failures, a 20 regains
// 1 Hit Point. Damage at 0 Hit Points is one failure (two from a Critical Hit) and ends Stable; damage at least the Hit Point
// maximum kills.
func TestRulesInvariantDeathSaveTallies(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	for run := 0; run < 2000; run++ {
		v := Vitals{HP: 0, Max: 10 + rng.Intn(40)}
		succ, fail := 0, 0
		for step := 0; step < 12 && !v.Dead && v.HP == 0 && !v.Stable; step++ {
			before := v
			switch rng.Intn(4) {
			case 0, 1: // a Death Saving Throw
				n := 1 + rng.Intn(20)
				var out DeathSaveOutcome
				v, out = v.DeathSave(n, n >= 10)
				switch {
				case n == 20:
					if out != DeathSaveRegained || v.HP != 1 || v.Successes != 0 || v.Failures != 0 {
						t.Fatalf("a natural 20 from %+v gave %+v (%s)", before, v, out)
					}
				case n == 1 || n < 10:
					add := 1
					if n == 1 {
						add = 2
					}
					fail += add
					if fail >= 3 {
						if !v.Dead || out != DeathSaveDied {
							t.Fatalf("the third failure from %+v (roll %d) gave %+v (%s)", before, n, v, out)
						}
					} else if v.Failures != fail || v.Successes != succ || out != DeathSaveFailure {
						t.Fatalf("roll %d from %+v gave %+v (%s), want %d failures and %d successes kept", n, before, v, out, fail, succ)
					}
				default:
					succ++
					if succ >= 3 {
						if !v.Stable || v.Successes != 0 || v.Failures != 0 || out != DeathSaveStable {
							t.Fatalf("the third success from %+v gave %+v (%s): Stable with both reset", before, v, out)
						}
					} else if v.Successes != succ || v.Failures != fail {
						t.Fatalf("roll %d from %+v gave %+v, want %d successes and %d failures kept", n, before, v, succ, fail)
					}
				}
			case 2: // damage at 0 Hit Points
				crit := rng.Intn(2) == 0
				amount := 1 + rng.Intn(v.Max+5)
				r := TakeDamage(v, amount, crit, false)
				v = r.After
				if amount >= before.Max {
					if !v.Dead {
						t.Fatalf("%d damage at 0 Hit Points (maximum %d) didn't kill", amount, before.Max)
					}
					break
				}
				add := 1
				if crit {
					add = 2
				}
				fail += add
				if v.Stable || (fail < 3 && (v.Failures != fail || v.Successes != succ)) || (fail >= 3 && !v.Dead) {
					t.Fatalf("damage %d (critical %v) at 0 from %+v gave %+v, want %d failures", amount, crit, before, v, fail)
				}
			case 3: // healing
				var got int
				v, got = Heal(v, 1+rng.Intn(5), 0)
				if got <= 0 || v.HP <= 0 || v.Successes != 0 || v.Failures != 0 || v.Stable {
					t.Fatalf("healing from %+v gave %+v: the tallies reset on regaining Hit Points", before, v)
				}
			}
		}
	}
	// a Stable creature that takes damage stops being Stable and starts over with one failure
	st, ok := Vitals{HP: 0, Max: 20}.Stabilize()
	if !ok || st.Successes != 0 || st.Failures != 0 {
		t.Fatalf("Stabilize: %+v %v", st, ok)
	}
	if r := TakeDamage(st, 3, false, false); r.After.Stable || r.After.Failures != 1 {
		t.Errorf("damage to a Stable creature: %+v, want not Stable and one failure", r.After)
	}
}
