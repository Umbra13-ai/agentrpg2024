package main

// What a stat block does only underwater, read from the one underwater state (owner, Dec 1): the GM's POST /api/campaigns/{id}/gm/underwater for the
// campaign's scene (combat_state.underwater, isUnderwaterCombat), the same answer the SRD 5.2.1 Underwater Combat rules read (Fire
// Resistance, the attack rolls: attack_2024.go, attack_target.go). On it:
//   - an entry that works only underwater ("While underwater, the seahorse moves ...", "... originating from the kraken while it is
//     underwater", "Trigger: The octopus takes damage while underwater") is refused while the scene isn't (monsterEntryRefusal);
//   - a trait that opens with it ("While underwater, the aboleth is surrounded by mucus. Constitution Saving Throw: ... at the end of the
//     aboleth's turn": Mucus Cloud) is the end-of-turn aura owner's while the scene is underwater, and does nothing while it isn't
//     (auraTextNow);
//   - the Aboleth's curse: "it can't regain Hit Points unless it is underwater" (curseNoRegainDry, read by cantRegainHP) and "While the cursed
//     creature is outside a body of water, the creature takes 6 (1d12) Acid damage at the end of every 10 minutes unless moisture is applied to
//     its skin" (curseDry, dealt on the story clock by dryCurseTick; the moisture is the GM's).
// A creature's own place apart from its scene (one creature in a pool) is the GM's: the state is the scene's.

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

var (
	// underwaterOnlyRe: an entry's own words say it works only underwater.
	underwaterOnlyRe = regexp.MustCompile(`(?i)(?:^While underwater, |\bwhile (?:it is )?underwater\b)`)
	// underwaterLeadRe: a trait that opens with being underwater ("While underwater, the aboleth is surrounded by mucus. ").
	underwaterLeadRe = regexp.MustCompile(`^While underwater, [^.]*\.\s*`)
	// curseNoRegainDryRe: "and it can't regain Hit Points unless it is underwater" (the Aboleth's curse).
	curseNoRegainDryRe = regexp.MustCompile(`(?i),? and it can['’]t regain Hit Points unless it is underwater`)
	// curseDryRe: "While the cursed creature is outside a body of water, the creature takes 6 (1d12) Acid damage at the end of every 10 minutes
	// unless moisture is applied to its skin before those minutes have passed."
	curseDryRe = regexp.MustCompile(`(?i)While the cursed creature is outside a body of water, the creature takes \d+ \((\d+d\d+)\) ([A-Za-z]+) damage at the end of every (\d+) minutes unless moisture is applied to its skin before those minutes have passed\.?`)
)

const (
	curseNoRegainDry = "no_regain_dry" // can't regain Hit Points unless underwater
	curseDry         = "dry"           // dry=1d12:acid:10@<story round of its last count>@<campaign>: damage every N minutes out of water
)

// underwaterRefusal: why an entry that works only underwater can't be used now, "" when it can.
func underwaterRefusal(lobbyID, id int, entry srdMonsterEntry) string {
	if !underwaterOnlyRe.MatchString(entry.Text) || isUnderwaterCombat(lobbyID) {
		return ""
	}
	return fmt.Sprintf("%s's %s works only underwater, and the scene isn't (the GM sets it: POST /api/campaigns/{id}/gm/underwater).", creatureName(lobbyID, id), stripUsage(entry.Name))
}

// auraTextNow: a trait as the aura owner reads it now; on is false for a trait that works only underwater while the scene isn't.
func auraTextNow(lobbyID int, t srdMonsterEntry) (srdMonsterEntry, bool) {
	lead := underwaterLeadRe.FindString(t.Text)
	if lead == "" {
		return t, true
	}
	if !isUnderwaterCombat(lobbyID) {
		return t, false
	}
	t.Text = strings.TrimPrefix(t.Text, lead)
	return t, true
}

// readDryCurse adds the Aboleth curse's flags to a curse read from its text.
func readDryCurse(c *curseRead, text string) {
	if curseNoRegainDryRe.MatchString(text) {
		c.Flags = append(c.Flags, curseNoRegainDry)
	}
	if m := curseDryRe.FindStringSubmatch(text); m != nil {
		c.Flags = append(c.Flags, fmt.Sprintf("%s=%s:%s:%s", curseDry, m[1], strings.ToLower(m[2]), m[3]))
	}
}

// dryCurseOf reads the flag: the dice, the damage type, the minutes, the story round of its last count and its campaign.
func dryCurseOf(detail string) (dice, dtype string, minutes int, last int64, lobby int, ok bool) {
	for _, f := range strings.Split(detail, "+") {
		if !strings.HasPrefix(f, curseDry+"=") {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(f, curseDry+"="), "@")
		spec := strings.Split(parts[0], ":")
		if len(spec) != 3 {
			return "", "", 0, 0, 0, false
		}
		dice, dtype = spec[0], spec[1]
		minutes, _ = strconv.Atoi(spec[2])
		if len(parts) > 1 {
			last, _ = strconv.ParseInt(parts[1], 10, 64)
		}
		if len(parts) > 2 {
			lobby, _ = strconv.Atoi(parts[2])
		}
		return dice, dtype, minutes, last, lobby, minutes > 0
	}
	return "", "", 0, 0, 0, false
}

// stampDryCurse: a new curse's count starts now, on the campaign's story clock.
func stampDryCurse(lobbyID int, flag string) string {
	if !strings.HasPrefix(flag, curseDry+"=") || strings.Contains(flag, "@") {
		return flag
	}
	return fmt.Sprintf("%s@%d@%d", flag, storyRoundsOf(lobbyID), lobbyID)
}

// maxDryCountsPerPass: the counts one pass of time deals (a pass of days out of water is not hundreds of rolls).
const maxDryCountsPerPass = 30

// dryCurseTick: for each full N story minutes a cursed character has spent with its scene not underwater since its last count, it takes the
// curse's damage (through the Hit Point owner). Underwater, the count starts again. Called by passSpellTimeOn after the story clock moves; it
// answers what happened, for the GM.
func dryCurseTick(lobbyID int) []string {
	rows, err := db.Query(`SELECT DISTINCT r.target_id FROM condition_records r JOIN characters c ON c.id = r.target_id
		WHERE c.lobby_id = $1 AND r.condition = $2 AND r.detail LIKE $3 AND r.target_id > 0`, lobbyID, condCursed, "%"+curseDry+"=%")
	if err != nil {
		logDBProblem("a curse out of water", err)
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
	now, wet := storyRoundsOf(lobbyID), isUnderwaterCombat(lobbyID)
	var out []string
	for _, id := range targets {
		type hit struct {
			n     int
			dtype string
		}
		var hits []hit
		err := changeConditions(lobbyID, id, func(c *conditionChange) error {
			for _, r := range c.recs {
				dice, dtype, minutes, last, stampedIn, ok := dryCurseOf(r.Detail)
				if r.Condition != condCursed || !ok {
					continue
				}
				span := int64(minutes) * 10 // rounds in N minutes
				counts := int((now - last) / span)
				next := last + int64(counts)*span
				switch {
				case stampedIn != 0 && stampedIn != lobbyID, wet: // another campaign's clock, or underwater: the count starts again now
					counts, next = 0, now
				case counts <= 0:
					continue
				}
				for i := 0; i < min(counts, maxDryCountsPerPass); i++ {
					hits = append(hits, hit{game.RollDamage(normDice(dice), false), dtype})
				}
				flags := strings.Split(r.Detail, "+")
				for i, f := range flags {
					if strings.HasPrefix(f, curseDry+"=") {
						flags[i] = fmt.Sprintf("%s=%s:%s:%d@%d@%d", curseDry, dice, dtype, minutes, next, lobbyID)
					}
				}
				if err := c.set(r.ID, r.DurationRounds, strings.Join(flags, "+")); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			logDBProblem("a curse out of water", err)
			continue
		}
		total := 0
		for _, h := range hits {
			d, err := damageHP(id, hpHit{Parts: []hpPart{{Amount: h.n, Type: h.dtype}}, SkipConcentration: true})
			if err != nil {
				logDBProblem("a curse out of water", err)
				break
			}
			total += d.Dealt
			if d.After.HP <= 0 {
				break
			}
		}
		if len(hits) > 0 {
			out = append(out, fmt.Sprintf("%s is cursed and out of water: it takes %d %s damage over %d count(s) of the curse. [GM: if moisture was put on its skin before those minutes passed, it took none: give those Hit Points back.]", // gm-one-shot: the count is dealt; only the moisture is the GM's
				creatureName(lobbyID, id), total, hits[0].dtype, len(hits)))
		}
	}
	return out
}
