package main

// Recovering spell slots after a Short Rest (SRD 5.2.1: the Wizard's Arcane Recovery; the Circle of the Land Druid's Natural Recovery, level
// 6): slots with a combined level up to half the class level (round up), none of level 6 or higher, once until a Long Rest. Code review R40:
// Natural Recovery was written in four places that disagreed (the Short Rest's recover_slots from level 2 under natural_recovery, the action
// route from level 6 under natural_recovery_slots, which no rest ever gave back, and a resource row giving every Druid a use from level 1).
// slotRecoveryOf is who has which (the Wizard's from game.SlotRecoveryAbility, the Druid's from the action table's row), recoverSpellSlots
// the one recovery, on the locked counts under the ability's own key, which the Long Rest gives back (its resource row); both routes call it,
// so either refuses after the other.

import (
	"fmt"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// subclassResources: a class resource only one subclass has, read by the maxima (class_levels_2024.go).
var subclassResources = map[string]string{"natural_recovery": "land"}

// slotRecoveryOf: the character's slot recovery ("arcane_recovery", "natural_recovery", "" for none) and its combined-level budget.
func slotRecoveryOf(charID int) (ability string, budget int) {
	class, _, level := subclassOf(charID)
	if name, max, _ := game.SlotRecoveryAbility(class, "", level); name != "" {
		return name, max
	}
	if actionRefusal("natural_recovery", charID) == nil { // the action table's Who: a Circle of the Land Druid of level 6
		return "natural_recovery", (level + 1) / 2
	}
	return "", 0
}

// recoverSpellSlots recovers the expended slots of the given levels with the ability, in one locked step: refused (nothing changes) when the
// ability was used since the last Long Rest, a level is outside 1 to 5 or not expended, or the levels add up to more than the budget.
func recoverSpellSlots(charID int, ability string, budget int, levels []int) ([]string, error) {
	var got []string
	_, _, err := changeSpent(charID, slotRecoveryChange(ability, budget, levels, &got))
	return got, err
}

// slotRecoveryProblem is the same check on the slots as they are now, unlocked and changing nothing (fix plan phase 5, step 50, code review
// R37): the Short Rest asks it before its hour passes and its Hit Point Dice are spent, so a refused recover_slots changes nothing; the
// locked change (recoverSpellSlots) checks again.
func slotRecoveryProblem(charID int, ability string, budget int, levels []int) error {
	sp, err := scanSpent(db.QueryRow(`SELECT `+spentColumns+` FROM characters WHERE id = $1`, charID))
	if err != nil {
		return err
	}
	var got []string
	c := sp.copy()
	return slotRecoveryChange(ability, budget, levels, &got)(&c)
}

// slotRecoveryChange: the one rule of a recovery, as a change of what was spent.
func slotRecoveryChange(ability string, budget int, levels []int, out *[]string) func(sp *spent) error {
	name := titleCase(strings.ReplaceAll(ability, "_", " "))
	return func(sp *spent) error {
		var got []string
		defer func() { *out = got }()
		if sp.Uses[ability] > 0 {
			return &notEnough{fmt.Sprintf("You already recovered spell slots with %s; finish a Long Rest.", name), 0}
		}
		if len(levels) == 0 {
			return &notEnough{fmt.Sprintf("Say which expended slots to recover (combined level up to %d), for example 2 1.", budget), 0}
		}
		total := 0
		for _, lv := range levels {
			if lv < 1 || lv > 5 {
				return &notEnough{"Choose expended spell slots of level 1 to 5.", 0}
			}
			if !regainSlotIn(sp.Slots, lv) {
				return &notEnough{fmt.Sprintf("You have no expended level %d spell slot.", lv), 0}
			}
			if total += lv; total > budget {
				return &notEnough{fmt.Sprintf("The slots can have a combined level of %d or less.", budget), 0}
			}
			got = append(got, fmt.Sprintf("level %d", lv))
		}
		sp.Uses[ability] = 1
		return nil
	}
}
