package main

// A rider a hit's text leaves to its creature ("Once on each of its turns, Strongheart can also cause the blade to gleam with holy light.
// If it does so, the target has the Blinded condition until the start of Strongheart's next turn": owner, Nov 29). It is the creature's
// choice, so a plain hit gives none: the GM's `use` names it for an attack (withOptionalRider, read by prepareMonsterAttack for every
// attack route) and it is taken once a turn (reserveOptionalRider; the turn's start gives it back, resetMonsterTurnUses).

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

var (
	// optionalLeadRe: the sentence that offers the rider ("... can also cause the blade to gleam with holy light")
	optionalLeadRe = regexp.MustCompile(`(?i)\bcan also cause\b`)
	// optionalDoesSoRe: the sentence that gives what it does ("If it does so, the target has ...": group 1 is what it gives)
	optionalDoesSoRe = regexp.MustCompile(`(?i)\bif [^,.]{1,40} does so,\s*(.+)$`)
)

// optionalRiderOf: the hit's sentences without the optional rider, the lead sentence and what the rider gives ("" when the hit has none).
func optionalRiderOf(desc string) (rest, lead, gives string) {
	i := strings.Index(desc, "Hit:")
	if i < 0 || !optionalLeadRe.MatchString(desc) {
		return desc, "", ""
	}
	head, hit := desc[:i+len("Hit:")], desc[i+len("Hit:"):]
	parts := sentenceSplitRe.Split(strings.TrimSpace(hit), -1)
	kept := []string{}
	for j := 0; j < len(parts); j++ {
		if optionalLeadRe.MatchString(parts[j]) && j+1 < len(parts) {
			if m := optionalDoesSoRe.FindStringSubmatch(parts[j+1]); m != nil {
				lead, gives = strings.TrimSpace(parts[j]), strings.TrimSuffix(strings.TrimSpace(m[1]), ".")
				j++
				continue
			}
		}
		kept = append(kept, parts[j])
	}
	if gives == "" {
		return desc, "", ""
	}
	rest = head + " " + strings.Join(kept, ". ")
	if !strings.HasSuffix(rest, ".") {
		rest += "."
	}
	return rest, lead, gives
}

// optionalNamedBy: whether the GM's use names the rider: the word "optional" or "also", or a distinctive word of the lead sentence
// ("gleam", "holy").
func optionalNamedBy(use, lead string) bool {
	u := strings.ToLower(use)
	if strings.TrimSpace(u) == "" {
		return false
	}
	if strings.Contains(u, "optional") || strings.Contains(u, "also") {
		return true
	}
	skip := map[string]bool{"once": true, "turns": true, "cause": true, "light": true, "blade": true}
	for _, w := range strings.FieldsFunc(strings.ToLower(lead), func(r rune) bool { return r < 'a' || r > 'z' }) {
		if len(w) >= 5 && !skip[w] && strings.Contains(u, w) {
			return true
		}
	}
	return false
}

// withOptionalRider: the hit's text as the attack is made: without the optional rider, or, when use names it, with what it gives as part of
// the hit. taken says the rider is in (the once-a-turn use is the caller's to reserve).
func withOptionalRider(desc, use string) (text string, taken bool) {
	rest, lead, gives := optionalRiderOf(desc)
	if gives == "" {
		return desc, false
	}
	if !optionalNamedBy(use, lead) {
		return rest, false
	}
	gives = strings.ToUpper(gives[:1]) + gives[1:]
	return strings.TrimSuffix(rest, ".") + ". " + gives + ".", true
}

// reserveOptionalRider: the turn's one use of an optional hit rider, taken in one statement (false when already taken this turn).
func reserveOptionalRider(lobbyID, id int) bool {
	if db == nil {
		return true
	}
	var took bool
	err := db.QueryRow(`INSERT INTO combat_monster_state (lobby_id, monster_id, optional_used) VALUES ($1, $2, true)
		ON CONFLICT (lobby_id, monster_id) DO UPDATE SET optional_used = true WHERE combat_monster_state.optional_used = false RETURNING true`, lobbyID, id).Scan(&took)
	return err == nil && took
}

// optionalRiderUsed: whether the turn's use is gone (a preview reads it).
func optionalRiderUsed(lobbyID, id int) bool {
	if db == nil {
		return false
	}
	var used bool
	db.QueryRow(`SELECT optional_used FROM combat_monster_state WHERE lobby_id = $1 AND monster_id = $2`, lobbyID, id).Scan(&used)
	return used
}

// settleOptionalRiders: the optional rider goes to the first attack that took it, once a turn (a later attack of the same Multiattack
// is made without it); a use already gone this turn is refused here, before anything is rolled. The use itself is spent by the hit
// (claimOptionalRider): "can also cause ... If it does so" is chosen on a hit, so a miss leaves it for a later attack of the turn.
func settleOptionalRiders(r *http.Request, campaignID, attackerID int, apply bool, chosen []monsterActionRow, use string) (string, bool) {
	given := false
	for i := range chosen {
		if !chosen[i].OptionalTaken {
			continue
		}
		if given { // one a turn: the rest of the Multiattack goes without it
			chosen[i] = withoutOptionalRider(chosen[i])
			continue
		}
		if attackerID != 0 && optionalRiderUsed(campaignID, attackerID) { // read only: the use is spent by the hit (claimOptionalRider)
			return "The optional effect of " + stripUsage(chosen[i].Name) + " was already used this turn. Nothing was rolled.", false
		}
		given = true
	}
	return "", true
}

// claimOptionalRider: the attack that took the optional rider hit: the turn's use is spent now, in one statement; when another request
// spent it first, the hit goes without the rider (its text without it). A preview spends nothing.
func claimOptionalRider(lobbyID, attackerID int, apply bool, a monsterActionRow) monsterActionRow {
	if !a.OptionalTaken || !apply || attackerID == 0 {
		return a
	}
	if !reserveOptionalRider(lobbyID, attackerID) {
		a = withoutOptionalRider(a)
	}
	return a
}

// withoutOptionalRider: the attack made without the optional rider it took: its text as it was before the rider went in (PlainDesc, kept
// when the rider was taken). Its taken text no longer holds the rider's lead sentence, so it can't be read out of it again (code review N4:
// the second attack of a Multiattack kept Blinded with its claim cleared).
func withoutOptionalRider(a monsterActionRow) monsterActionRow {
	if !a.OptionalTaken {
		return a
	}
	if a.PlainDesc != "" {
		a.Desc = a.PlainDesc
	}
	a.OptionalTaken = false
	return a
}

// optionalEffectsView: the optional hit riders of a stat block as the GM's list of what the creature may choose on its turn: the attack, what
// the effect is, what it gives, that it is once a turn, and the request that takes it.
func optionalEffectsView(meta *monsterMeta) []map[string]interface{} {
	if meta == nil {
		return nil
	}
	var out []map[string]interface{}
	for _, group := range [][]srdMonsterEntry{meta.Actions, meta.BonusActions} {
		for _, e := range group {
			_, lead, gives := optionalRiderOf(e.Text)
			if gives == "" {
				continue
			}
			word := "also"
			out = append(out, map[string]interface{}{
				"action":      e.Name,
				"effect":      lead,
				"gives":       gives,
				"once_a_turn": true,
				"how":         fmt.Sprintf(`monster_action {"action": %q, "use": %q}: the hit also gives that (once on each of its turns; a plain hit gives none)`, stripUsage(e.Name), word),
			})
		}
	}
	return out
}
