package main

// The curse of lycanthropy (owner, Dec 1; SRD 5.2.1 Werebear, Wereboar, Wererat, Weretiger, Werewolf: "Failure: The target is cursed. If the
// cursed target drops to 0 Hit Points, it instead becomes a Werewolf under the GM's control and has 10 Hit Points."). The curse records the
// creature it turns its target into: the cursing monster's stat block and the Hit Points the sentence gives (lycanthropy=<monster key>@<hp>,
// written by giveCurse from the source in the fight). When the cursed creature drops to 0 Hit Points:
//   - a character is kept at those Hit Points by the Hit Point owner's rescue (a row of dropRescues), takes the creature's form through the
//     character form owner (takeForm, wild_shape_2024.go: the stat block's Strength, Dexterity, Constitution, AC and attacks, no time limit)
//     and is under the GM's control: a gm_controlled record (gmControlledMarker), tied to the curse, so Remove Curse or Greater Restoration
//     ends both, and the form with them (the condition owner's remove, leaveFormIn). While it lasts its player can't act (cantActBecause) and
//     its turn is the GM's to play (turnNeedOf's needGM): the walk stops for it and the GM plays it through the stand-in routes whenever it
//     comes (owner, Dec 1: "the GM needs a way to play the character"). The rescue holds once: a creature the curse already turned that drops
//     to 0 again drops (its form ends at 0 Hit Points, as every form does);
//   - a monster takes the creature's stat block with those Hit Points (monsterDropRescue on every route that holds its entry, and
//     exactDamageFortitude for the GM's exact damage).
// A curse whose source wasn't in the fight (a GM's text) keeps the bare flag: the server can't name the creature, and the GM is told at the drop.

import (
	"fmt"
	"strconv"
	"strings"
)

// gmControlledMarker: the record of a character the GM runs (its Detail: the stat block it runs it with).
const gmControlledMarker = "gm_controlled"

// gmControlWords opens cantActBecause's answer for a character the GM plays; turnNeedOf reads it as the GM's turn.
const gmControlWords = "under the GM's control as "

// lycanthropyFlag: the curse's flag, the creature and its Hit Points ("lycanthropy=werewolf@10"), or the bare flag when either is unknown.
func lycanthropyFlag(lobbyID, sourceID, hp int) string {
	if sourceID >= 0 || hp <= 0 {
		return curseLycanthropy
	}
	for _, e := range combatEntries(lobbyID) {
		if asInt(e["id"]) == sourceID {
			if key := sprintAny(e["monster_key"]); key != "" && key != "<nil>" {
				return fmt.Sprintf("%s=%s@%d", curseLycanthropy, key, hp)
			}
		}
	}
	return curseLycanthropy
}

// lycanthropyHP: the Hit Points "and has 10 Hit Points" gives, 0 when the sentence names none.
func lycanthropyHP(sentence string) int {
	i := strings.LastIndex(strings.ToLower(sentence), "and has ")
	if i < 0 {
		return 0
	}
	n, _ := strconv.Atoi(strings.Fields(sentence[i+len("and has "):] + " ")[0])
	return n
}

// lycanthropyOf: the creature a curse on this creature turns it into (its stat block key and Hit Points) and the curse's source text;
// known is false when it has no such curse, key "" when the curse doesn't name the creature.
func lycanthropyOf(lobbyID, who int) (key string, hp int, source string, known bool) {
	for _, r := range loadConditionRecords(lobbyID, who) {
		if r.Condition != condCursed {
			continue
		}
		for _, f := range strings.Split(r.Detail, "+") {
			switch {
			case f == curseLycanthropy:
				return "", 0, r.Source, true
			case strings.HasPrefix(f, curseLycanthropy+"="):
				k, n, _ := strings.Cut(strings.TrimPrefix(f, curseLycanthropy+"="), "@")
				hp, _ = strconv.Atoi(n)
				return k, hp, r.Source, true
			}
		}
	}
	return "", 0, "", false
}

// creatureLabel: "a Werewolf" for a stat block key.
func creatureLabel(key string) string {
	name := titleCase(strings.ReplaceAll(key, "-", " "))
	if m := monsterMetaFor(key); m != nil && m.Name != "" {
		name = m.Name
	}
	return articleFor(name) + " " + name
}

// articleFor: "a" or "an".
func articleFor(word string) string {
	if word != "" && strings.ContainsRune("AEIOUaeiou", rune(word[0])) {
		return "an"
	}
	return "a"
}

// lycanthropyRescue is the dropRescues row: a cursed character that drops to 0 Hit Points has the creature's Hit Points instead, under the
// GM's control.
func lycanthropyRescue(charID, _, _, _ int) (int, string, bool, string) {
	lobby := lobbyOfChar(charID)
	key, hp, source, known := lycanthropyOf(lobby, charID)
	if !known || gmControlledAs(getCharConditions(charID)) != "" { // the curse turns it once; a turned creature that drops, drops
		return 0, "", false, ""
	}
	var name string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, charID).Scan(&name)
	if key == "" || hp <= 0 {
		addGMNotice(lobby, fmt.Sprintf("%s drops to 0 Hit Points while cursed with lycanthropy: it becomes the creature under your control (the server can't tell which creature: rule it).", name)) // gm-one-shot: the drop happens once
		return 0, "", false, ""
	}
	label := creatureLabel(key)
	if res := addCondition(lobby, charID, condAdd{Condition: gmControlledMarker + ":" + key, Source: source, Notes: notesEndsWith + condCursed}); res.Err != nil {
		return 0, "", false, ""
	}
	takeForm(charID, key, "equipment: merge", 0, formBecomes) // the creature's stat block until the curse ends (wild_shape_2024.go)
	handOverToGM(gmHandover{Lobby: lobby, Targets: []int{charID}, Kind: "gm", Entry: "curse of lycanthropy",
		Title:   fmt.Sprintf("%s is %s under your control", name, label),
		Detail:  fmt.Sprintf("%s dropped to 0 Hit Points and became %s with %d Hit Points (%s). It has that stat block's Strength, Dexterity, Constitution, AC and attacks; you play its turns: POST /api/campaigns/%d/combat/stand-in in a fight (an attack uses the form's attacks), POST /api/campaigns/%d/round/stand-in outside one, whenever its turn comes. Its player can't act until Remove Curse or Greater Restoration ends the curse, and the form ends with it.", name, label, hp, source, lobby, lobby),
		EndKind: endNever})
	return hp, fmt.Sprintf("The curse takes hold: instead of dropping to 0 Hit Points, %s becomes %s under the GM's control and has %d Hit Points.", name, label, hp), true, ""
}

// gmControlledAs: the stat block a character runs as under the GM's control, "" when it isn't.
func gmControlledAs(conditions []string) string {
	for _, c := range conditions {
		if base, detail, _ := strings.Cut(c, ":"); base == gmControlledMarker {
			return detail
		}
	}
	return ""
}

// monsterDropRescue: what keeps a monster that this damage would leave at 0 Hit Points standing, for every route that holds its turn-order
// entry (a weapon hit, a Graze, hurtMonster): Undead Fortitude, then a curse of lycanthropy (the entry takes the creature's stat block and Hit
// Points; the caller's write keeps every field it changed).
func monsterDropRescue(lobbyID int, e map[string]interface{}, hp, taken int, dtype string, crit bool) (int, string) {
	hp, note := undeadFortitudeFor(lobbyID, asInt(e["id"]), fmt.Sprint(e["name"]), asInt(e["hp"]), hp, taken, dtype, crit)
	if hp > 0 {
		return hp, note
	}
	n, more := lycanthropeTakesOver(lobbyID, e)
	if n > 0 {
		return n, note + more
	}
	return hp, note
}

// lycanCurse: what a monster's curse of lycanthropy makes it when it drops (the creature's key, Hit Points and Armor Class).
type lycanCurse struct {
	key    string
	hp, ac int
}

// lycanCurseOf reads the monster's curse, before any transaction it is applied in (code review Dec 10, finding 5); hp 0 when it
// isn't cursed so.
func lycanCurseOf(lobbyID, id int) lycanCurse {
	key, hp, _, known := lycanthropyOf(lobbyID, id)
	if !known || key == "" || hp <= 0 {
		return lycanCurse{}
	}
	c := lycanCurse{key: key, hp: hp}
	monsterQueryRow(`SELECT COALESCE(ac, 0) FROM monsters WHERE slug = $1`, key).Scan(&c.ac)
	return c
}

// applyLycanthropy turns the entry into the creature its curse read; 0 when it isn't cursed so.
func applyLycanthropy(e map[string]interface{}, c lycanCurse) (int, string) {
	if c.hp <= 0 {
		return 0, ""
	}
	e["monster_key"], e["hp"], e["max_hp"] = c.key, c.hp, c.hp
	if c.ac > 0 {
		e["ac"] = c.ac
	}
	return c.hp, fmt.Sprintf(" The curse takes hold: instead of dropping to 0 Hit Points, %s becomes %s and has %d Hit Points.", sprintAny(e["name"]), creatureLabel(c.key), c.hp)
}

// lycanthropeTakesOver turns a cursed monster's entry into the creature (its key, Hit Points and Armor Class); 0 when it isn't cursed so.
func lycanthropeTakesOver(lobbyID int, e map[string]interface{}) (int, string) {
	return applyLycanthropy(e, lycanCurseOf(lobbyID, asInt(e["id"])))
}

// lycanthropeTakesOverByID is the same for a route that holds only the monster's id (the GM's exact damage): the entry changes under the
// fight's lock, the curse read before it. It answers the note, "" when the monster isn't cursed so.
func lycanthropeTakesOverByID(lobbyID, id int) string {
	curse := lycanCurseOf(lobbyID, id)
	if curse.hp <= 0 {
		return ""
	}
	note := ""
	_, err := changeFight(lobbyID, func(f *fight) error {
		_, e := f.entry(id)
		if e == nil {
			return errNotInFight
		}
		if n, more := applyLycanthropy(e, curse); n > 0 {
			note = more
		}
		return nil
	})
	if err != nil {
		return ""
	}
	return note
}
