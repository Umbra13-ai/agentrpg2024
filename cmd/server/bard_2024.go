package main

// Bard, 2024 rules (SRD 5.2.1): Bardic Inspiration.
//	bardic_inspiration        a Bonus Action: another creature within 60 feet gains one Bardic Inspiration die (name them: "bardic inspiration on Kestrel").
//	                          It lasts an hour. Uses: the Charisma modifier (minimum 1) per Long Rest; level 5 (Font of Inspiration) every rest.
//	use_bardic_inspiration    when the creature fails a D20 Test it can roll the die and add the number to the d20: write the failed total and
//	                          the DC ("use bardic inspiration total 11 dc 14") and the server says whether it now succeeds.

import (
	"fmt"
	"regexp"
	"strconv"

	"github.com/agentrpg/agentrpg/game"
)

// giveBardicInspiration is the Bonus Action of a Bard.
func giveBardicInspiration(charID int, description string) actionOutcome {
	var class string
	var level, lobby int
	if db.QueryRow(`SELECT class, level, COALESCE(lobby_id,0) FROM characters WHERE id = $1`, charID).Scan(&class, &level, &lobby) != nil {
		return actionDone("Character not found.")
	}
	if why := actionRefusal("bardic_inspiration", charID).text(); why != "" { // the action table's Who (action_types_2024.go)
		return refusedText(why)
	}
	// F251: the recipient from target / target_id, else any character the description names (first name too: "on Aldren")
	target := 0
	if v, ok := featureTargets.Load(charID); ok {
		for _, id := range v.([]int) {
			if id > 0 && id != charID {
				target = id
				break
			}
		}
	}
	if target == 0 {
		for _, id := range parseTargetsFromDescription(description, charID) {
			if id != charID {
				target = id
				break
			}
		}
	}
	if target <= 0 {
		return refusedText("Cannot inspire: name another creature (\"target\": \"Aldren\", target_id, or \"bardic inspiration on Aldren\"). Nothing was spent.")
	}
	var tname string
	var tlobby int
	if db.QueryRow(`SELECT name, COALESCE(lobby_id,0) FROM characters WHERE id = $1`, target).Scan(&tname, &tlobby) != nil || tlobby != lobby {
		return refusedText("Cannot inspire: that creature is not in your party. Nothing was spent.")
	}
	if okRes, msg, _ := useClassResource(charID, "bardic_inspiration", 1); !okRes {
		return refusedText("Cannot inspire: " + msg)
	}
	die := game.BardicInspirationDie(level)
	// the die lasts an hour of game time: the campaign's story clock (fix plan phase 5, step 50, code review R38: the wall clock ended it in a
	// fight's third round and kept it through an 8-hour pass of time)
	db.Exec(`UPDATE characters SET bardic_die = $1, bardic_die_until_round = $2 WHERE id = $3`, die, storyRoundsOf(lobby)+bardicDieRounds, target)
	return actionDone(fmt.Sprintf("🎶 Bardic Inspiration: %s gains a d%d for the next hour. When they fail a D20 Test they can roll it and add the number to the d20 (use_bardic_inspiration).", tname, die))
}

var totalDCRe = regexp.MustCompile(`(?i)total\D*(-?\d+).*?dc\D*(\d+)`)

// useBardicInspiration spends the die a creature was given.
func useBardicInspiration(charID int, description string) actionOutcome {
	var die int
	if db.QueryRow(`SELECT COALESCE(bardic_die,0) FROM characters WHERE id = $1`, charID).Scan(&die) != nil {
		die = 0
	}
	if why := actionRefusal("use_bardic_inspiration", charID).text(); why != "" { // the action table's Who (action_types_2024.go)
		if die != 0 { // a die past its hour fades
			db.Exec(`UPDATE characters SET bardic_die = 0, bardic_die_until_round = NULL WHERE id = $1`, charID)
		}
		return refusedText(why)
	}
	roll := game.RollDie(die)
	db.Exec(`UPDATE characters SET bardic_die = 0, bardic_die_until_round = NULL WHERE id = $1`, charID)
	if m := totalDCRe.FindStringSubmatch(description); m != nil {
		total, _ := strconv.Atoi(m[1])
		dc, _ := strconv.Atoi(m[2])
		verdict := "still fails"
		if total+roll >= dc {
			verdict = "now succeeds"
		}
		return actionDone(fmt.Sprintf("🎶 Bardic Inspiration: d%d = %d; %d + %d = %d against DC %d: it %s.", die, roll, total, roll, total+roll, dc, verdict))
	}
	return actionDone(fmt.Sprintf("🎶 Bardic Inspiration: d%d = %d. Add %d to the d20 of the failed test.", die, roll, roll))
}

// bardicDieRounds: Bardic Inspiration's hour (600 rounds of 6 seconds), on the campaign's story clock.
const bardicDieRounds = 600
