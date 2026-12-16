package main

import (
	"fmt"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// Keep target_ids in request order, including a monster named separately by target_id.
// attackTargets also holds the first monster inferred from the list, which must not move ahead of a character.
func directedTargets(charID int) []int {
	var ids []int
	if v, ok := castTargets.Load(charID); ok {
		ids = v.([]int)
	}
	if main := attackTargetOf(charID); main < 0 {
		for _, id := range ids {
			if id == main {
				return withoutRepeats(ids)
			}
		}
		ids = append([]int{main}, ids...)
	}
	return withoutRepeats(ids)
}

// All targets draw from one cast. A prevented hit spends its allocation.
func resolveProjectiles(caster int, key string, sp SRDSpell, count int, dice string, auto bool, level, mod int) string {
	ids := directedTargets(caster)
	if len(ids) == 0 {
		return ""
	}
	lobby := lobbyOfChar(caster)
	bonus := firstHit{left: spellOneRollBonus(caster, key, sp)}
	dtype := strings.ToLower(sp.DamageType)
	var lines []string
	var shares map[int]int
	// Simultaneous darts are applied together per recipient. Rays are separate attacks in order.
	steps := count
	if auto {
		shares = dartShares(count, ids)
		steps = min(count, len(ids))
	}
	for i := 0; i < steps; i++ {
		id := ids[i%len(ids)]
		name := creatureName(lobby, id)
		if antimagicCovers(lobby, id) {
			lines = append(lines, fmt.Sprintf(" %s is inside an Antimagic Field: the spell has no effect on it.", name))
			continue
		}
		if auto {
			if id > 0 && magicMissileImmune(id, sp.Name) {
				lines = append(lines, fmt.Sprintf(" %s is immune to Magic Missile (Brooch of Shielding).", name))
				continue
			}
			total := 0
			var darts strings.Builder
			for d := 0; d < shares[id]; d++ {
				v, n := bonus.add(game.RollDamage(dice, false))
				total += v
				fmt.Fprintf(&darts, " Dart %d hits: %d %s damage%s.", i+1+d*len(ids), v, dtype, n)
			}
			lines = append(lines, fmt.Sprintf(" %s:%s %d of %d dart(s) hit, %s", name, darts.String(), shares[id], count, projectileDamage(lobby, id, total, dtype, false, nil)))
			continue
		}
		sa := attackCtx{lobby: lobby, attacker: caster, target: id, name: "Spell attack against " + name, bonus: characterSpellAttackBonus(caster, level, mod), spell: true, melee: spellAttackIsMelee(sp.Range)}
		if lost, note := sa.blocked(); lost {
			lines = append(lines, " "+note)
			continue
		}
		ar, out, note := sa.roll()
		line := fmt.Sprintf(" Beam %d: %s%s", i+1, ar.LineForAttacker(sa.name, out), note)
		if out.Hit {
			d, extra := bonus.add(game.RollDamage(dice, out.Critical) + agonizingBlastBonus(caster, key))
			riders := hitRiders(caster, id, out.Critical)
			line += fmt.Sprintf(", %d %s damage%s%s. %s", d, dtype, extra, riderNote(riders), projectileDamage(lobby, id, d, dtype, out.Critical, riders))
		} else {
			line += "."
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "")
}

func projectileDamage(lobby, id, d int, dtype string, crit bool, riders []hitRider) string {
	if id > 0 {
		return damageCharacterWithRiders(id, d, dtype, crit, riders) + "."
	}
	text, _ := damageMonster(lobby, id, d, dtype, crit)
	return text + dealRiders(lobby, id, riders, crit)
}

// Validate before paying any resources. Area spells and spells that create a lasting effect
// have their own target rules.
func directedSpellRefusal(caster int, key string, sp SRDSpell, level, slot int) string {
	count, _, _ := beamPlan(key, sp.Level, slot, level)
	if count == 0 {
		if !isSpellAttack(sp) || sp.AoEShape != "" || isHybridSpell(sp) || castDealsNoDamage(key) {
			return ""
		}
		count = 1
	}
	ids := directedTargets(caster)
	if len(ids) > count {
		return fmt.Sprintf("Cannot cast %s at more than %d target(s). Nothing was spent.", sp.Name, count)
	}
	lobby := 0
	for _, id := range ids {
		if id == 0 {
			return "Choose a creature as the target. Nothing was spent."
		}
		if id < 0 {
			if lobby == 0 {
				lobby = lobbyOfChar(caster)
			}
			if ok, why := validateAttackTarget(lobby, id); !ok {
				return why
			}
		}
	}
	return ""
}
