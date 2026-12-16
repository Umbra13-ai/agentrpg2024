package main

import (
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// curse_records_2024.go: a curse a stat block or a GM puts on a creature is a `cursed` record in the one condition store; its Detail is
// the flags of what it does, joined by "+" (the rules owners read them: curseHas). Remove Curse and Greater Restoration end the record
// (endCursesBySpell). The record survives a fight and a Long Rest (keptRecordKinds): it ends with its time or the spell.
//
//	no_regain     "While cursed, the target can't regain Hit Points" (SRD 5.2.1 Mummy): cantRegainHP
//	short_rest    "the target gains no benefit from finishing Short Rests" (Incubus), "a Short or Long Rest" (Rakshasa): the rest owners
//	long_rest     the Long Rest half of it
//	lycanthropy   "If the cursed target drops to 0 Hit Points, it instead becomes a Werewolf under the GM's control" (the lycanthropes):
//	              what the record means to the GM when the creature drops (hitAfterDamage names it); the transformation is the GM's
//	until_dies=<creature id>  "the target is cursed for 24 hours or until the incubus dies" (owner, Dec 1): the source's lasting identity in the
//	              campaign (its creature_id, kept across fights); its death ends the curse (curseEndsAtDeathIn records it with the death,
//	              endCursesAtDeath ends it after the request, through the death owner). A source with no lasting identity (a creature
//	              the fight made, "fight:<id>") can't be followed after its fight: then the GM is told, as before.
const (
	condCursed        = "cursed"
	curseNoRegain     = "no_regain"
	curseShortRest    = "short_rest"
	curseLongRest     = "long_rest"
	curseLycanthropy  = "lycanthropy"
	curseHPMax        = "hpmax"      // hpmax=3d6@<story round of its last tick>: "its Hit Point maximum decreases by 10 (3d6) every 24 hours that elapse"
	curseUntilDies    = "until_dies" // until_dies=<creature id>: the curse ends when that creature dies
	woundedConditions = "wounded"
)

// keptRecordKinds: the record kinds that are not rules conditions and still survive the cleanups of a fight and of a Long Rest
// (dropMarkersKeepConditions, longRestConditions): their own time or spell ends them.
var keptRecordKinds = map[string]bool{"disease": true, condCursed: true, woundedConditions: true}

var (
	// curseIsRe: "the target is cursed for 24 hours or until the incubus dies" / "it is cursed" / "the target is cursed".
	curseIsRe = regexp.MustCompile(`(?i)(?:the target|it) is cursed(?: for (\d+) (minutes?|hours?))?(?: or until [^.,;]*? dies)?`)
	// curseRestRe: "Until the curse ends, the target gains no benefit from finishing Short Rests" / "While cursed, ... a Short or Long Rest".
	curseRestRe = regexp.MustCompile(`(?i)(?:(?:Until the curse ends|While cursed), the target|, it) gains no benefit from finishing (?:a )?(Short or Long Rests?|Short Rests?|Long Rests?)`)
	// curseHPMaxRe: "its Hit Point maximum doesn't return to normal when finishing a Long Rest, and its Hit Point maximum decreases by 10 (3d6) every 24 hours
	// that elapse" (Mummy) / "it gains no benefit from finishing a Long Rest, and its Hit Point maximum decreases by 10 (3d6) every 24 hours that elapse".
	curseHPMaxRe = regexp.MustCompile(`(?i)(?:, )?(?:and )?its Hit Point maximum decreases by \d+ \((\d+d\d+)\) every 24 hours that elapse`)
	// curseHPMaxStaysRe: "its Hit Point maximum doesn't return to normal when finishing a Long Rest".
	curseHPMaxStaysRe = regexp.MustCompile(`(?i)(?:, )?its Hit Point maximum doesn['’]t return to normal when finishing a Long Rest`)
	// curseNoRegainRe: "While cursed, the target can't regain Hit Points".
	curseNoRegainRe = regexp.MustCompile(`(?i)While cursed, the target can['’]t regain Hit Points`)
	// curseDropRe: "If the cursed target drops to 0 Hit Points, it instead becomes a Werewolf under the GM's control and has 10 Hit Points."
	curseDropRe = regexp.MustCompile(`(?i)If the cursed target drops to 0 Hit Points, it instead becomes [^.]*`)
	// curseConditionsRe: "Until the curse ends, the target has the Charmed and Poisoned conditions" (Lamia): the conditions end with the record.
	curseConditionsRe = regexp.MustCompile(`(?i)Until the curse ends, the target has the [A-Za-z, ]+ conditions?`)
	// humanoidGateRe: "If the target is a Humanoid, it is subjected to the following effect" (the lycanthropes).
	humanoidGateRe = regexp.MustCompile(`(?i)If the target is a Humanoid`)
)

// curseRead is a text's curse: the flags of what it does and how long it lasts (0: until a spell ends it).
type curseRead struct {
	Flags   []string
	Rounds  int
	Until   string // "or until the incubus dies": followed by its creature id (giveCurse), else the GM's
	LycanHP int    // "and has 10 Hit Points": what the cursed creature has when it turns (lycanthropy_2024.go)
}

// readCurse reads the curse of a Failure or a Hit.
func (e *saveEffect) readCurse(text string) {
	m := curseIsRe.FindStringSubmatch(text)
	if m == nil {
		return
	}
	c := &curseRead{}
	if m[1] != "" {
		n := 0
		fmt.Sscanf(m[1], "%d", &n)
		unit := 10 // rounds in a minute
		if strings.HasPrefix(strings.ToLower(m[2]), "hour") {
			unit = 600
		}
		c.Rounds = n * unit
	}
	if i := strings.Index(strings.ToLower(m[0]), " or until "); i >= 0 {
		c.Until = strings.TrimSpace(m[0][i+1:])
	}
	if curseNoRegainRe.MatchString(text) {
		c.Flags = append(c.Flags, curseNoRegain)
	}
	if r := curseRestRe.FindStringSubmatch(text); r != nil {
		if strings.Contains(strings.ToLower(r[1]), "short") {
			c.Flags = append(c.Flags, curseShortRest)
		}
		if strings.Contains(strings.ToLower(r[1]), "long") {
			c.Flags = append(c.Flags, curseLongRest)
		}
	}
	if h := curseHPMaxRe.FindStringSubmatch(text); h != nil {
		c.Flags = append(c.Flags, curseHPMax+"="+h[1]) // the dice; the day it began is added when it is given (giveCurse)
	}
	readDryCurse(c, text) // the Aboleth's: no Hit Points regained out of water, damage every 10 minutes out of it (underwater_rules_2024.go)
	if d := curseDropRe.FindString(text); d != "" {
		c.Flags = append(c.Flags, curseLycanthropy)
		c.LycanHP = lycanthropyHP(d)
	}
	e.Curse = c
	e.CurseLinked = curseConditionsRe.MatchString(text)
}

// stripCurse removes what readCurse applies from a sentence.
func stripCurse(s string) string {
	for _, re := range []*regexp.Regexp{curseNoRegainRe, curseRestRe, curseHPMaxRe, curseHPMaxStaysRe, curseConditionsRe, humanoidGateRe, curseNoRegainDryRe, curseDryRe} {
		s = re.ReplaceAllString(s, "")
	}
	return curseIsRe.ReplaceAllString(s, "") // "or until the incubus dies" is giveCurse's: it says so when it can't follow the source
}

// giveCurse puts the curse record on the target.
func (e saveEffect) giveCurse(lobbyID, tid int, source string) []string {
	if e.Curse == nil {
		return nil
	}
	flags := append([]string{}, e.Curse.Flags...)
	for i, f := range flags {
		if strings.HasPrefix(f, curseHPMax+"=") && !strings.Contains(f, "@") {
			if holdsHPMaxCurse(lobbyID, tid) { // a second hit doesn't start a second count: the creature is cursed once
				return []string{"already cursed (its days keep counting)"}
			}
			flags[i] = fmt.Sprintf("%s@%d@%d", f, storyRoundsOf(lobbyID), lobbyID) // its day count starts now, on this campaign's clock
		}
		flags[i] = stampDryCurse(lobbyID, flags[i]) // the count out of water starts now
		if f == curseLycanthropy {
			flags[i] = lycanthropyFlag(lobbyID, e.SourceID, e.Curse.LycanHP) // the creature it turns into: the source's stat block
		}
	}
	gmNote := ""
	if e.Curse.Until != "" {
		if cid := lastingCreatureID(lobbyID, e.SourceID); cid != "" {
			flags = append(flags, curseUntilDies+"="+cid)
		} else {
			gmNote = fmt.Sprintf(" [GM: it also ends %s: the server can't follow that creature after this fight, so end the curse then (POST /api/campaigns/{id}/gm/conditions).]", e.Curse.Until) // gm-one-shot: told once, with the curse
		}
	}
	a := condAdd{Condition: condCursed + ":" + strings.Join(flags, "+"), Source: source, SourceID: e.SourceID, Magical: e.IsSpell, Rounds: e.Curse.Rounds}
	if res := addCondition(lobbyID, tid, a); res.Err != nil {
		return []string{riderNotApplied("cursed")}
	}
	words := "cursed"
	if shown := curseWords(flags); shown != "" {
		words += " (" + shown + ")"
	}
	words += gmNote
	return []string{words}
}

// curseWords: the flags in words, for a reply.
func curseWords(flags []string) string {
	var out []string
	for _, f := range flags {
		switch f {
		case curseNoRegain:
			out = append(out, "can't regain Hit Points")
		case curseNoRegainDry:
			out = append(out, "can't regain Hit Points unless it is underwater")
		case curseShortRest:
			out = append(out, "no benefit from Short Rests")
		case curseLongRest:
			out = append(out, "no benefit from Long Rests")
		case curseLycanthropy:
			out = append(out, "dropping to 0 Hit Points turns it into the creature, under the GM's control")
		default:
			if dice, dtype, minutes, _, _, ok := dryCurseOf(f); ok {
				out = append(out, fmt.Sprintf("%s %s damage every %d minutes out of water", dice, dtype, minutes))
				continue
			}
			if strings.HasPrefix(f, curseLycanthropy+"=") {
				key, _, _ := strings.Cut(strings.TrimPrefix(f, curseLycanthropy+"="), "@")
				out = append(out, "dropping to 0 Hit Points turns it into "+creatureLabel(key)+", under the GM's control")
				continue
			}
			if strings.HasPrefix(f, curseUntilDies+"=") {
				out = append(out, "it ends when its source dies")
				continue
			}
			if strings.HasPrefix(f, curseHPMax+"=") {
				out = append(out, "its Hit Point maximum falls every 24 hours and a Long Rest doesn't return it")
			}
		}
	}
	return strings.Join(out, ", ")
}

// curseHas: the creature has a curse with the flag.
func curseHas(lobbyID, who int, flag string) bool {
	if lobbyID == 0 || who == 0 {
		return false
	}
	for _, r := range loadConditionRecords(lobbyID, who) {
		if r.Condition != condCursed {
			continue
		}
		for _, f := range strings.Split(r.Detail, "+") {
			if f == flag {
				return true
			}
		}
	}
	return false
}

// restBenefit: whether a character's rest gives its benefits (a curse of "gains no benefit from finishing a Short or Long Rest" says no).
// The rest still takes its time; only what it restores is withheld.
func restBenefit(charID int, long bool) (bool, string) {
	lobby := lobbyOfChar(charID)
	if long && curseHas(lobby, charID, curseLongRest) {
		return false, "it is cursed: it gains no benefit from finishing a Long Rest"
	}
	if curseHas(lobby, charID, curseShortRest) && !long {
		return false, "it is cursed: it gains no benefit from finishing a Short Rest"
	}
	if long && curseHas(lobby, charID, curseShortRest) && curseHas(lobby, charID, curseLongRest) {
		return false, "it is cursed: it gains no benefit from finishing a Long Rest"
	}
	return true, ""
}

// curseTakesHPMax: the record's Detail has the Hit Point maximum flag.
func curseTakesHPMax(detail string) bool {
	_, _, _, ok := curseHPMaxOf(detail)
	return ok
}

// curseHPMaxOf reads the flag out of a record's Detail: the dice, the story round of its last tick and the campaign whose clock that round is on
// (0: not recorded).
func curseHPMaxOf(detail string) (dice string, last int64, lobby int, ok bool) {
	for _, f := range strings.Split(detail, "+") {
		if !strings.HasPrefix(f, curseHPMax+"=") {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(f, curseHPMax+"="), "@")
		dice = parts[0]
		if len(parts) > 1 {
			n, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil {
				return dice, 0, 0, false
			}
			last = n
		}
		if len(parts) > 2 {
			lobby, _ = strconv.Atoi(parts[2])
		}
		return dice, last, lobby, dice != ""
	}
	return "", 0, 0, false
}

// holdsHPMaxCurse: the creature already has a curse that takes Hit Point maximum.
func holdsHPMaxCurse(lobbyID, who int) bool {
	for _, r := range loadConditionRecords(lobbyID, who) {
		if r.Condition == condCursed && curseTakesHPMax(r.Detail) {
			return true
		}
	}
	return false
}

// storyRoundsOf: the campaign's story clock (lobbies.story_rounds: the GM's pass-time and travel).
func storyRoundsOf(lobbyID int) int64 {
	n, _ := storyRoundsIn(db, lobbyID)
	return n
}

// storyRoundsIn: the campaign's story clock read in the caller's transaction (q).
func storyRoundsIn(q rowQuerier, lobbyID int) (int64, error) {
	var n int64
	err := q.QueryRow(`SELECT COALESCE(story_rounds,0) FROM lobbies WHERE id = $1`, lobbyID).Scan(&n)
	return n, err
}

const storyDayRounds = 14400 // 24 hours of 6-second rounds

// maxCurseDaysPerPass: the days one pass of time counts for a curse (a pass of years is not thousands of rolls and transactions).
const maxCurseDaysPerPass = 100

// cursedHPMaxTick: for each full 24 story hours since a cursed character's last tick, its Hit Point maximum decreases by the curse's dice (the Mummy's
// Rotting Fist). The record's day count is advanced first (it is the claim), then the maximum reduced (reduceCursedMaxHP); a maximum that reaches 0 is a
// death. Called by passSpellTimeOn after the story clock moves. It answers what happened, for the GM.
func cursedHPMaxTick(lobbyID int) []string {
	rows, err := db.Query(`SELECT DISTINCT r.target_id FROM condition_records r JOIN characters c ON c.id = r.target_id
		WHERE c.lobby_id = $1 AND r.condition = $2 AND r.detail LIKE $3 AND r.target_id > 0`, // the creature's campaign now: not the one it was cursed in
		lobbyID, condCursed, "%"+curseHPMax+"=%")
	if err != nil {
		logDBProblem("cursed hit point maximum", err)
		return nil
	}
	var targets []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil && !isCompanionCombatID(id) {
			targets = append(targets, id)
		}
	}
	rows.Close()
	now := storyRoundsOf(lobbyID)
	var out []string
	for _, id := range targets {
		var amounts []int
		err := changeConditions(lobbyID, id, func(c *conditionChange) error {
			for _, r := range c.recs {
				dice, last, stampedIn, ok := curseHPMaxOf(r.Detail)
				if r.Condition != condCursed || !ok {
					continue
				}
				days := int((now - last) / storyDayRounds)
				if stampedIn != 0 && stampedIn != lobbyID { // the creature is in another campaign now: its days count again from this clock
					days, last = 0, now
				} else if days <= 0 {
					continue
				}
				days = min(days, maxCurseDaysPerPass)
				for i := 0; i < days; i++ {
					amounts = append(amounts, game.RollDamage(normDice(dice), false))
				}
				flags := strings.Split(r.Detail, "+")
				for i, f := range flags {
					if strings.HasPrefix(f, curseHPMax+"=") {
						flags[i] = fmt.Sprintf("%s=%s@%d@%d", curseHPMax, dice, last+int64(days)*storyDayRounds, lobbyID)
					}
				}
				if err := c.set(r.ID, r.DurationRounds, strings.Join(flags, "+")); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			logDBProblem("cursed hit point maximum", err)
			continue
		}
		for _, a := range amounts {
			cut, died, err := reduceCursedMaxHP(id, a)
			if err == nil && cut == 0 && !died {
				break // dead already, or nothing left to take
			}
			if err != nil {
				logDBProblem("cursed hit point maximum", err)
				continue
			}
			line := fmt.Sprintf("%s is cursed: its Hit Point maximum decreases by %d (%d taken; a Long Rest doesn't return it).", creatureName(lobbyID, id), a, cut)
			if died {
				if ok, _ := killCharacter(id); ok {
					line += " Its Hit Point maximum is 0: it dies."
				}
				out = append(out, line)
				break // the rest of the days are for the dead
			}
			out = append(out, line)
		}
	}
	return out
}

// lastingCreatureID: the identity a monster of the fight keeps across fights (its creature_id), "" for one the fight made by itself.
func lastingCreatureID(lobbyID, id int) string {
	if id >= 0 {
		return ""
	}
	cid := dayCreatureID(lobbyID, id)
	if cid == "" || strings.HasPrefix(cid, "fight:") {
		return ""
	}
	return cid
}

// curseEndsAtDeathIn: when a monster dies (monsterDiedIn, in the damage's transaction), the curses that last until it dies are noted for the
// death owner to end after the request (a pending_death_triggers row with no trait: endCursesAtDeath). Nothing is ended here.
func curseEndsAtDeathIn(tx *sql.Tx, lobby, id int, name, creatureID string) error {
	if creatureID == "" || strings.HasPrefix(creatureID, "fight:") {
		return nil
	}
	flag := curseUntilDies + "=" + creatureID
	var any bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM condition_records WHERE condition = $1 AND ('+' || detail || '+') LIKE $2)`, condCursed, "%+"+flag+"+%").Scan(&any); err != nil || !any {
		return err
	}
	return noteDeathWorkIn(tx, lobby, id, name, "", flag)
}

// endCursesAtDeath ends every curse whose flag names the creature that died (any campaign's character carries it: a character's curse follows
// it), through the condition owner. It answers what it ended, for the GM.
func endCursesAtDeath(lobby int, name, flag string) string {
	rows, err := db.Query(`SELECT DISTINCT lobby_id, target_id FROM condition_records WHERE condition = $1 AND ('+' || detail || '+') LIKE $2`, condCursed, "%+"+flag+"+%")
	if err != nil {
		logDBProblem("curses that end at a death", err)
		return ""
	}
	type who struct{ lobby, id int }
	var all []who
	for rows.Next() {
		var w who
		if rows.Scan(&w.lobby, &w.id) == nil {
			all = append(all, w)
		}
	}
	rows.Close()
	var ended []string
	for _, w := range all {
		gone := removeConditionsWhere(w.lobby, w.id, func(r conditionRecord) bool {
			return r.Condition == condCursed && slices.Contains(strings.Split(r.Detail, "+"), flag)
		})
		if len(gone) > 0 {
			ended = append(ended, creatureName(lobby, w.id))
		}
	}
	if len(ended) == 0 {
		return ""
	}
	return fmt.Sprintf("%s dies: the curse it put on %s ends.", name, strings.Join(ended, ", "))
}
