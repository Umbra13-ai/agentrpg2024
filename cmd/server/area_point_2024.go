package main

// Where an area of effect starts and what it reaches (SRD 5.2.1 Rules Glossary "Area of Effect" and the shape entries; PHB 2024
// p.361-362 and the Sphere, Cylinder, Cone and Line entries say the same, book check Dec 5):
//   - SRD-GL-AreaOfEffect-5: each shape says where its point of origin goes. A Sphere's or Cylinder's is a point the spell's range
//     reaches, not a creature: a character aims one at a grid square with the cast's "point": [x, y] (characterAreaAtPoint), as
//     the GM aims a monster's with monster_action "point". A Cone's or Line's starts at the caster; the point gives its direction.
//     A Cube aimed at a square has it on its near face (cubeAt, area_geometry_2024.go); naming creatures places it to hold them.
//   - SRD-GL-AreaOfEffect-6, -7: a location isn't in the area when every straight line from the point of origin to it is blocked,
//     and only Total Cover blocks a line. On the battle map that is a wall or a closed door, the map's line of sight (areaReaches),
//     checked from the origin for every creature the area could hold: a character's cast (areaFilter) and a monster's
//     (monsterSpellArea, monsterAreaFilter).
//   - SRD-GL-AreaOfEffect-8: a point the caster aims at through a wall it can't see past comes into being on the near side of the
//     wall (nearSideOf).
//
// Before Dec 5 a character's Sphere had to be centred on a creature (the first target), and no area checked walls between its
// origin and the creatures in it.

import (
	"fmt"
	"strings"
	"sync"
)

// characterAreaPoint: the grid square a character's area spell is aimed at, for one cast request (the action's "point").
var characterAreaPoint sync.Map // character id -> mapSquare

// areaReaches: a straight line from the area's point of origin reaches some square of the creature (no wall or closed door blocks
// every line: Total Cover).
func areaReaches(m encounterMap, origin, t mapToken) bool {
	return m.canSee(origin, t)
}

// areaOrigin: where an area aimed at aim starts: the caster for a Cone, Line or Emanation, the aimed point otherwise.
func areaOrigin(shape string, caster, aim mapToken) mapToken {
	switch shape {
	case "cone", "line", "emanation":
		return caster
	}
	return aim
}

// areaOriginOf: areaOrigin for a spell, where a Cube "originating from you" (Thunderwave) starts at the caster too.
func areaOriginOf(sp SRDSpell, caster, aim mapToken) mapToken {
	if sp.AoEShape == "cube" && strings.Contains(strings.ToLower(sp.Description), "originating from you") {
		return caster
	}
	return areaOrigin(sp.AoEShape, caster, aim)
}

// nearSideOf: the last open square on the straight line from one square toward another before a wall or closed door (the other
// square itself when nothing is in the way).
func nearSideOf(m encounterMap, from, to mapSquare) mapSquare {
	dx, dy := to.X-from.X, to.Y-from.Y
	steps := max(dx, -dx, dy, -dy)
	last := from
	for i := 1; i <= steps; i++ {
		p := mapSquare{X: from.X + roundDiv(dx*i, steps), Y: from.Y + roundDiv(dy*i, steps)}
		if blockedTile(m.tile(p)) {
			return last
		}
		last = p
	}
	return to
}

// areaAimBehindWall: a Sphere or Cylinder aimed at a creature the caster can't see through a wall is aimed at its square instead, so its
// point of origin comes into being on the near side of the wall (SRD 5.2.1 Area of Effect: "If the creator of an area of effect places
// it at an unseen point and an obstruction ... is between the creator and that point, the point of origin comes into being on the near
// side of the obstruction"; SRD-GL-AreaOfEffect-8). Not for a spell that needs a point the caster can see, nor a hidden target.
func areaAimBehindWall(lobbyID, charID int, sp SRDSpell, target int) (mapSquare, bool) {
	if (sp.AoEShape != "sphere" && sp.AoEShape != "cylinder") || spellNeedsSight(sp) || target == charID {
		return mapSquare{}, false
	}
	m, ok := activeEncounterMap(lobbyID)
	if !ok {
		return mapSquare{}, false
	}
	a, okA := m.token(charID)
	b, okB := m.token(target)
	if !okA || !okB || b.Hidden || m.canSee(a, b) {
		return mapSquare{}, false
	}
	return b.Position, true
}

// roundDiv: a/b rounded to the nearest whole number (b > 0).
func roundDiv(a, b int) int {
	if a >= 0 {
		return (2*a + b) / (2 * b)
	}
	return -((-2*a + b) / (2 * b))
}

// areaCreatureLiving: a creature on the map that an area can affect: a monster with Hit Points, a character that isn't dead (one at
// 0 Hit Points is still hit), an active companion.
func areaCreatureLiving(lobbyID, id int) bool {
	switch {
	case id < 0:
		return monsterAlive(lobbyID, id)
	case id >= companionIDBase:
		_, ok := activeCompanionInCampaign(lobbyID, id)
		return ok
	case id > 0:
		var dead bool
		db.QueryRow(`SELECT COALESCE(is_dead,false) FROM characters WHERE id = $1`, id).Scan(&dead)
		return !dead
	}
	return false
}

// characterAreaAtPoint: a character's area spell aimed at a grid square. It answers every creature in the area (an area affects
// everyone in it: allies, and the caster when it stands in it), the square its point of origin is at (the near side of a wall), a
// note for the reply, or why the spell can't be aimed there.
func characterAreaAtPoint(lobbyID, charID int, sp SRDSpell, point []int) (ids []int, at mapSquare, note, refusal string) {
	if len(point) != 2 {
		return nil, at, "", `"point" is a grid square: [x, y]. Nothing was spent.`
	}
	switch sp.AoEShape {
	case "":
		return nil, at, "", fmt.Sprintf("%s has no area of effect: name its target with target_id. Nothing was spent.", sp.Name)
	case "emanation":
		return nil, at, "", fmt.Sprintf("%s is an Emanation around you: it isn't aimed at a point. Nothing was spent.", sp.Name)
	}
	m, ok := activeEncounterMap(lobbyID)
	if !ok {
		return nil, at, "", "Aiming at a grid square needs the battle map: name the creatures in the area with target_ids instead. Nothing was spent."
	}
	caster, ok := m.token(charID)
	if !ok {
		return nil, at, "", "Your token isn't on the battle map: the GM places it first, or name the creatures with target_ids. Nothing was spent."
	}
	sq := mapSquare{X: point[0], Y: point[1]}
	if sq.Y < 0 || sq.Y >= len(m.Grid) || sq.X < 0 || sq.X >= len(m.Grid[sq.Y]) {
		return nil, at, "", fmt.Sprintf("The square (%d, %d) is outside the battle map. Nothing was spent.", sq.X, sq.Y)
	}
	aim := pointToken(sq)
	fromCaster := sp.AoEShape == "cone" || sp.AoEShape == "line" || sp.AoEShape == "cube" && spellRangeFeet(sp.Range) == 0
	if tokenDistanceFeet(caster, aim) == 0 && fromCaster {
		return nil, at, "", fmt.Sprintf("%s starts at you: aim it at another square to give its direction. Nothing was spent.", sp.Name)
	}
	if !fromCaster {
		limit := spellRangeFeet(sp.Range)
		if limit == 0 {
			return nil, at, "", fmt.Sprintf("%s has a range of Self: it isn't aimed at a point. Nothing was spent.", sp.Name)
		}
		if d := tokenDistanceFeet(caster, aim); limit > 0 && d > limit {
			return nil, at, "", fmt.Sprintf("The square (%d, %d) is %d ft away, beyond the %d ft range of %s. Nothing was spent.", sq.X, sq.Y, d, limit, sp.Name)
		}
		if !m.canSee(caster, aim) { // SRD-GL-AreaOfEffect-8: the point comes into being on the near side of the wall
			near := nearSideOf(m, caster.Position, sq)
			note = fmt.Sprintf(" A wall is between you and (%d, %d): the point of origin is on its near side, (%d, %d).", sq.X, sq.Y, near.X, near.Y)
			aim = pointToken(near)
		}
	}
	origin := areaOriginOf(sp, caster, aim)
	for _, t := range m.Tokens {
		if t.ID == 0 || !areaCreatureLiving(lobbyID, t.ID) {
			continue
		}
		if spellAreaContains(sp, caster, aim, t) && areaReaches(m, origin, t) {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return nil, at, "", fmt.Sprintf("No creature stands in the area of %s aimed at (%d, %d). Nothing was spent.", sp.Name, sq.X, sq.Y)
	}
	return ids, aim.Position, note, ""
}
