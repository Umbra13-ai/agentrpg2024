package main

// long_casting_2024.go: a spell with a casting time of 1 minute or longer, cast in a fight (SRD 5.2.1 Magic action: "If you cast a spell
// that has a casting time of 1 minute or longer, you must take the Magic action on each turn of that casting, and you must maintain
// Concentration while you do so. If your Concentration is broken, the spell fails, but you don't expend a spell slot." SRD-GL-Magic-2/3).
// Before Dec 6 such a cast resolved at once in a fight.
//
// The first cast starts the casting: it takes the action, the caster concentrates on "Casting <spell>" (which ends an earlier
// Concentration) and nothing else is spent. Each later turn the player sends the same cast again (the Magic action); the last turn's cast
// is the spell itself, spending its slot and its materials as any cast does. One minute is 10 turns (a round is 6 seconds). The casting
// fails, with nothing spent, when the Concentration is no longer "Casting <spell>" (broken, or another spell's), when a round of the
// fight passes without the cast, or when the fight ends. Outside a fight the time passes on the story clock (passCastTime).

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// castingMinutesRe: a casting time in minutes or hours ("1 minute", "10 minutes", "8 hours").
var castingMinutesRe = regexp.MustCompile(`(?i)^\s*(\d+)\s*(minute|hour)s?\b`)

// castingMinutes: the casting time in minutes, 0 for an Action, a Bonus Action or a Reaction.
func castingMinutes(castingTime string) int {
	m := castingMinutesRe.FindStringSubmatch(castingTime)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	if strings.EqualFold(m[2], "hour") {
		n *= 60
	}
	return n
}

// longCastingName: the Concentration a casting in progress holds.
func longCastingName(spell SRDSpell) string { return "Casting " + spell.Name }

type longCasting struct {
	Spell        string
	TurnsNeeded  int
	TurnsDone    int
	LastRound    int
	ConcentrName string
}

func loadLongCasting(charID int) (longCasting, bool) {
	var l longCasting
	err := db.QueryRow(`SELECT spell_slug, turns_needed, turns_done, last_round, concentration FROM long_castings WHERE character_id = $1`, charID).
		Scan(&l.Spell, &l.TurnsNeeded, &l.TurnsDone, &l.LastRound, &l.ConcentrName)
	return l, err == nil
}

func dropLongCasting(charID int) {
	db.Exec(`DELETE FROM long_castings WHERE character_id = $1`, charID)
}

// longCastingFailure: why a casting in progress has failed ("" while it holds): the Concentration on it ended, or a round passed without
// the Magic action. round is the fight's round now (0 outside a fight: the fight ended).
func longCastingFailure(charID int, l longCasting, round int) string {
	switch {
	case round == 0:
		return "the fight ended before the casting was done"
	case characterConcentration(charID) != l.ConcentrName:
		return "your Concentration on it ended"
	case round > l.LastRound+1:
		return fmt.Sprintf("you didn't take the Magic action for it in round %d", l.LastRound+1)
	}
	return ""
}

// longCastStep runs one turn of a long casting for a cast of spellKey (ritual: cast as a Ritual, 10 minutes longer). proceed is true
// when the cast goes on as an ordinary cast: outside a fight, a casting time under a minute, or the casting's last turn. Otherwise the
// outcome is this turn's: the casting begun or continued (the action is taken), or a refusal.
func longCastStep(charID int, spellKey string, spell SRDSpell, ritual bool) (actionOutcome, bool) {
	needed := castRounds(spell.CastingTime, ritual) // a turn each round
	lobby := lobbyOfChar(charID)
	if db == nil || lobby == 0 || needed == 0 {
		return actionOutcome{}, true
	}
	round := 0
	if c, ok := ptLoadCombat(lobby); ok {
		round = c.Round
	}
	prior, has := loadLongCasting(charID)
	if round == 0 { // outside a fight: a casting left over from a fight is gone, and the time passes on the story clock
		if has {
			dropLongCasting(charID)
		}
		return actionOutcome{}, true
	}
	name := longCastingName(spell)
	note := ""
	if has {
		why := longCastingFailure(charID, prior, round)
		if why == "" && prior.Spell != spellKey {
			why = "you began casting another spell"
		}
		if why != "" {
			dropLongCasting(charID)
			failed := fmt.Sprintf("Your casting of %s failed: %s. No spell slot was spent.", spellNamedOr(prior.Spell), why)
			if prior.Spell == spellKey { // the player meant to continue it: say so, spend nothing
				return refusedText(failed + " Cast it again to start over."), false
			}
			note = failed + " "
		} else {
			if round == prior.LastRound {
				return refusedText(fmt.Sprintf("You already took the Magic action for %s this round (turn %d of %d). Nothing was spent.", spell.Name, prior.TurnsDone, prior.TurnsNeeded)), false
			}
			done := prior.TurnsDone + 1
			if done >= prior.TurnsNeeded { // the last turn: the spell is cast now, as any cast
				dropLongCasting(charID)
				startConcentration(charID, "") // the casting's Concentration ends; a Concentration spell starts its own as it is cast
				return actionOutcome{}, true
			}
			db.Exec(`UPDATE long_castings SET turns_done = $2, last_round = $3 WHERE character_id = $1`, charID, done, round)
			return actionDone(fmt.Sprintf("You keep casting %s (Magic action, turn %d of %d), holding your Concentration on it. Send the same cast on each of your turns; it takes effect on turn %d.",
				spell.Name, done, prior.TurnsNeeded, prior.TurnsNeeded)), false
		}
	}
	db.Exec(`INSERT INTO long_castings (character_id, lobby_id, spell_slug, turns_needed, turns_done, last_round, concentration) VALUES ($1, $2, $3, $4, 1, $5, $6)
		ON CONFLICT (character_id) DO UPDATE SET lobby_id = $2, spell_slug = $3, turns_needed = $4, turns_done = 1, last_round = $5, concentration = $6, started_at = NOW()`,
		charID, lobby, spellKey, needed, round, name)
	startConcentration(charID, name) // ends an earlier Concentration, as casting a Concentration spell does
	return actionDone(fmt.Sprintf("%sYou begin casting %s (casting time %s: %d turns in this fight). Take the Magic action for it on each of your turns (send the same cast) "+
		"and keep your Concentration: if it breaks, or a round passes without the cast, the spell fails and no spell slot is spent. The slot is spent when it takes effect, on turn %d.",
		note, spell.Name, strings.ToLower(spell.CastingTime), needed, needed)), false
}

// castRounds: the story time a cast takes, in rounds: its casting time in minutes or hours, and 10 minutes more as a Ritual (2024 PHB,
// Rituals and Longer Casting Times). 0 for a spell cast as an Action, a Bonus Action or a Reaction.
func castRounds(castingTime string, ritual bool) int {
	minutes := castingMinutes(castingTime)
	if ritual {
		minutes += 10
	}
	return minutes * 10
}

// passCastTime passes a cast's own time (castRounds) on the campaign's story clock and returns the cast's note of it: the clock before
// and after, as it really moved, so a GM doesn't pass the time again, and what ended as the time passed. In a fight the turns are the
// time (longCastStep), and in no campaign there is no clock: no note. Call it once nothing can refuse the cast any more.
func passCastTime(lobby int, spellName, castingTime string, ritual bool) string {
	rounds := castRounds(castingTime, ritual)
	if lobby == 0 || rounds == 0 || inActiveCombat(lobby) {
		return ""
	}
	before := storyRoundsOf(lobby)
	ended := passSpellTime(lobby, rounds)
	_, after, startMin := whereState(lobby)
	note := ""
	if moved := storyClockAdvanced(before, after, startMin, ""); moved != "" {
		note = " [" + moved + " No more time needs to pass for this cast.]"
		ended = append(ended, dawnsPassed(lobby, rounds)...) // a casting time of 24 hours (Hallow)
	}
	if len(ended) > 0 {
		note += " [As " + spellName + " was cast: " + strings.Join(ended, "; ") + "]"
	}
	return note
}

// spellNamedOr: a spell's name from its key, or the key.
func spellNamedOr(key string) string {
	if sp, ok := spellNamed(key); ok {
		return sp.Name
	}
	return key
}

// longCastingView: my-turn's word on a casting in progress (nil when none): its turns, and whether it still holds.
func longCastingView(charID int) map[string]interface{} {
	l, ok := loadLongCasting(charID)
	if !ok {
		return nil
	}
	round := 0
	if c, ok := ptLoadCombat(lobbyOfChar(charID)); ok {
		round = c.Round
	}
	out := map[string]interface{}{"spell": spellNamedOr(l.Spell), "turn": l.TurnsDone, "of": l.TurnsNeeded,
		"continue": fmt.Sprintf(`POST /api/action {"action": "cast", "spell_slug": %q} on each of your turns`, l.Spell)}
	if why := longCastingFailure(charID, l, round); why != "" {
		out["failed"] = why + ": no spell slot was spent"
		delete(out, "continue")
	}
	return out
}
