package main

// Which creature of a campaign a request names (code review R1, Nov 29). Four lookups answered it and disagreed: a player's "target"
// took any number as an id with no campaign check (a Cure Wounds healed a character of another campaign), a Legendary Action's
// "makes one Rend attack" aimed at a monster passed "-1", which the monster lookup (a name or "#-1" only) couldn't read, so the attack
// was rolled against nobody; adjust-monster had a matcher of its own. campaignCreature is the one answer: every reader of a creature
// named by text (POST /api/action's and a pending step's "target", a monster's attack and its save and Reaction targets, the GM's
// monster adjustment) goes through it.

import (
	"fmt"
	"strconv"
	"strings"
)

// The kinds of creature a campaign has.
const (
	creatureCharacter = "character"
	creatureMonster   = "monster"
	creatureCompanion = "companion"
)

// namedCreature: a creature of the campaign, its kind and the id its kind uses (a character's row id, a monster's negative combat id,
// a companion's combat id) and its name.
type namedCreature struct {
	Kind string
	ID   int
	Name string
}

// campaignCreature: the creature of campaign lobbyID that who names, and whether one does.
//   - An id ("57", "-3", "#-3", a companion's combat id) names a character of this campaign (not deleted), a monster of its fight or one
//     of its companions; an id of anything else is no creature of the campaign.
//   - A name: a character of the campaign by its whole name; a monster of the fight by monsterIDsByKeyOrName's best match (its exact
//     name, the first living one; else its kind or numbered copies, only when one is living); a companion by name or nickname; then a
//     name part that only one combatant or one character has ("Kobold" for "Kobold 4", "Aldren" for "Aldren Voss").
func campaignCreature(lobbyID int, who string) (namedCreature, bool) {
	who = strings.TrimSpace(who)
	if who == "" || lobbyID <= 0 {
		return namedCreature{}, false
	}
	if n, err := strconv.Atoi(strings.TrimPrefix(who, "#")); err == nil && n != 0 {
		return creatureByID(lobbyID, n)
	}
	var id int
	var name string
	if db.QueryRow(`SELECT id, name FROM characters WHERE lobby_id = $1 AND LOWER(name) = LOWER($2) AND deleted_at IS NULL`, lobbyID, who).Scan(&id, &name) == nil {
		return namedCreature{creatureCharacter, id, name}, true
	}
	if c, ok := monsterByName(lobbyID, who); ok {
		return c, true
	}
	for _, c := range campaignCompanions(lobbyID) {
		if c.Status == "active" && c.HP > 0 && (strings.EqualFold(c.Name, who) || strings.EqualFold(strings.TrimPrefix(strings.ToLower(who), "companion "), strings.ToLower(c.Name)) ||
			(c.Nickname != "" && strings.EqualFold(c.Nickname, who))) {
			return namedCreature{creatureCompanion, c.CombatID, c.Name}, true
		}
	}
	return creatureByNamePart(lobbyID, who)
}

// creatureByID: the creature of the campaign with id n.
func creatureByID(lobbyID, n int) (namedCreature, bool) {
	switch {
	case n >= companionIDBase:
		for _, c := range campaignCompanions(lobbyID) {
			if c.CombatID == n && c.Status == "active" {
				return namedCreature{creatureCompanion, n, c.Name}, true
			}
		}
	case n < 0:
		for _, e := range combatEntries(lobbyID) {
			if m, _ := e["is_monster"].(bool); m && asInt(e["id"]) == n {
				return namedCreature{creatureMonster, n, fmt.Sprint(e["name"])}, true
			}
		}
	default:
		var name string
		if db.QueryRow(`SELECT name FROM characters WHERE id = $1 AND lobby_id = $2 AND deleted_at IS NULL`, n, lobbyID).Scan(&name) == nil {
			return namedCreature{creatureCharacter, n, name}, true
		}
	}
	return namedCreature{}, false
}

// monsterByName: the monster of the fight a name means, ranked as monsterIDsByKeyOrName ranks it: its exact name (the first living copy,
// else the first), else its kind or a numbered copy ("Bandit 2"), only when one of those is living; more than one is no answer (the GM
// names which). A longer name that begins with it ("Bandit Captain" for "Bandit") is a name part (creatureByNamePart).
func monsterByName(lobbyID int, who string) (namedCreature, bool) {
	norm := func(s string) string { return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), " ", "-")) }
	want := norm(who)
	var exact, kind []namedCreature
	for _, e := range combatEntries(lobbyID) {
		if m, _ := e["is_monster"].(bool); !m {
			continue
		}
		c := namedCreature{creatureMonster, asInt(e["id"]), fmt.Sprint(e["name"])}
		name := norm(c.Name)
		alive := asInt(e["hp"]) > 0
		switch {
		case name == want:
			if alive {
				exact = append([]namedCreature{c}, exact...) // a living copy first
			} else {
				exact = append(exact, c)
			}
		case alive && (norm(fmt.Sprint(e["monster_key"])) == want ||
			(strings.HasPrefix(name, want+"-") && strings.Trim(name[len(want)+1:], "0123456789") == "")):
			kind = append(kind, c)
		}
	}
	if len(exact) > 0 {
		return exact[0], true
	}
	if len(kind) == 1 {
		return kind[0], true
	}
	return namedCreature{}, false
}

// creatureByNamePart: a part of a name only one creature has: a combatant of the fight whose name holds it, else a character of the
// campaign one of whose name's words it is.
func creatureByNamePart(lobbyID int, who string) (namedCreature, bool) {
	want := strings.ToLower(who)
	var found []namedCreature
	for _, e := range combatEntries(lobbyID) {
		if nm := fmt.Sprint(e["name"]); strings.Contains(strings.ToLower(nm), want) {
			kind := creatureCharacter
			if m, _ := e["is_monster"].(bool); m {
				kind = creatureMonster
			} else if asInt(e["id"]) >= companionIDBase {
				kind = creatureCompanion
			}
			found = append(found, namedCreature{kind, asInt(e["id"]), nm})
		}
	}
	if len(found) == 1 {
		if found[0].Kind == creatureCharacter {
			return creatureByID(lobbyID, found[0].ID) // a character of the fight is checked against the campaign like any id
		}
		return found[0], true
	}
	if len(found) > 1 {
		return namedCreature{}, false
	}
	rows, err := db.Query(`SELECT id, name FROM characters WHERE lobby_id = $1 AND deleted_at IS NULL AND (LOWER(name) LIKE $2||' %' OR LOWER(name) LIKE '% '||$2 OR LOWER(name) LIKE '% '||$2||' %')`, lobbyID, want)
	if err != nil {
		return namedCreature{}, false
	}
	defer rows.Close()
	var chars []namedCreature
	for rows.Next() {
		var c namedCreature
		if rows.Scan(&c.ID, &c.Name) == nil {
			c.Kind = creatureCharacter
			chars = append(chars, c)
		}
	}
	if len(chars) == 1 {
		return chars[0], true
	}
	return namedCreature{}, false
}

// combatantNames: the names of the fight's creatures, for a refusal that lists what can be named.
func combatantNames(lobbyID int) []string {
	var names []string
	for _, e := range combatEntries(lobbyID) {
		names = append(names, fmt.Sprint(e["name"]))
	}
	return names
}
