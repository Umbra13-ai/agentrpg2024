package main

// What a character's weapon hit adds once the hit is settled, against the creature it actually hit (code review R8, Nov 29). Divine Strike
// and Colossus Slayer were rolled inside the damage roll, before the hit was known and against a character named in the description:
// Divine Strike was added untyped on every hit and again, typed and once a turn, by the monster route; Colossus Slayer had no once-a-turn
// record and read the named character's Hit Points; Divine Smite's Fiend or Undead die asked two tables that don't exist (a 500 with a
// party member named); Lifedrinker spent a Hit Point Die before the hit, by hand. weaponHitExtras is the one step both hit routes call
// after the hit (resolveAttackOnMonster for a monster, the attack's own judged hit for a character); fiendOrUndead is the one type answer
// (Divine Smite, the Mace of Disruption; Polymorph keeps the true type: monsterTypeOf); spendLifedrinkerDie spends the die on the hit
// through the Hit Point Die owner (rollHitDice).

import (
	"fmt"
	"strings"
	"sync"

	"github.com/agentrpg/agentrpg/game"
)

var colossusSlayerUsed sync.Map // charID -> the combat turn marker of the turn Colossus Slayer was dealt

// weaponHitExtras: the extra damage of a hit with a weapon (weapon "" or "unarmed": none). targetID is the creature hit (a monster's
// negative id, or a character), monsterKey "" for a character; wounded: the target was missing Hit Points before this hit; words: the
// attack's description (Divine Strike's Necrotic); dtype: the weapon's damage type (Colossus Slayer's die).
func weaponHitExtras(lobbyID, charID, targetID int, monsterKey, weapon string, wounded, crit bool, words, dtype string) (int, string) {
	if weapon == "" || strings.EqualFold(weapon, "unarmed") || targetID == 0 {
		return 0, ""
	}
	total, notes := 0, ""
	if d, n := divineStrikeHit(lobbyID, charID, monsterKey, crit, words); d > 0 || n != "" { // Blessed Strikes (cleric_fixes_2024.go)
		total, notes = total+d, notes+n
	}
	if d, n := colossusSlayerHit(lobbyID, charID, monsterKey, wounded, crit, dtype); d > 0 || n != "" {
		total, notes = total+d, notes+n
	}
	return total, notes
}

// colossusSlayerHit: the Hunter's Colossus Slayer (Hunter's Prey), once on each of the Ranger's turns: 1d8 more of the weapon's type when
// the target was missing any of its Hit Points.
func colossusSlayerHit(lobbyID, charID int, monsterKey string, wounded, crit bool, dtype string) (int, string) {
	class, sub, level := subclassOf(charID)
	if !wounded || !strings.EqualFold(class, "ranger") || sub != "hunter" || level < 3 || subclassChoicesOf(charID)["hunters_prey"] != "colossus_slayer" {
		return 0, ""
	}
	if marker := combatTurnMarker(lobbyID); marker != "" {
		if v, ok := colossusSlayerUsed.Load(charID); ok && v.(string) == marker {
			return 0, ""
		}
		colossusSlayerUsed.Store(charID, marker)
	}
	if dtype == "" {
		dtype = "slashing"
	}
	d, how := adjustMonsterExtra(monsterKey, dtype, game.RollDamage("1d8", crit))
	switch how {
	case "absorbed":
		return d, absorbedExtraText("Colossus Slayer", dtype, d)
	case "immune":
		return 0, fmt.Sprintf(" Colossus Slayer: it is immune to %s damage.", titleCase(dtype))
	}
	note := fmt.Sprintf(" Colossus Slayer: +%d %s (%s, the target was wounded)", d, titleCase(dtype), critDice("1d8", crit))
	if how == "resistant" {
		note += ", resisted"
	}
	return d, note
}

// fiendOrUndead: the creature is a Fiend or an Undead (a monster's type, its true type under Polymorph); a character never is.
func fiendOrUndead(lobbyID, id int) bool {
	if id >= 0 {
		return false
	}
	for _, w := range creatureTypeWords(monsterTypeOf(lobbyID, id)) {
		if w == "fiend" || w == "undead" {
			return true
		}
	}
	return false
}

var lifedrinkerDie sync.Map // charID -> true: the attack asked Lifedrinker to spend a Hit Point Die, on a hit

// spendLifedrinkerDie spends the Hit Point Die Lifedrinker asked for, now that the attack hit (rollHitDice: one guarded claim, the
// Periapt, the Hit Point owner). "" when none was asked.
func spendLifedrinkerDie(charID int) string {
	if _, asked := lifedrinkerDie.LoadAndDelete(charID); !asked {
		return ""
	}
	r, err := rollHitDice(charID, 1, "")
	if err != nil {
		return " [no Hit Point Dice left for Lifedrinker]"
	}
	return fmt.Sprintf(" [Lifedrinker: a Hit Point Die, +%d HP, now %d]", r.Healed, r.HP)
}
