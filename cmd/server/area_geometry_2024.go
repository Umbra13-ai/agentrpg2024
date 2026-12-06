package main

// Cones and Lines on the battle map (SRD 5.2.1 "Areas of Effect"; F58, Nov 8, 2026). A Cone extends in a chosen direction from its
// point of origin, and its width at any point along its length equals that point's distance from the origin. A Line extends from its
// origin in a straight path up to its length, as wide as it says (5 feet unless the text gives another width). The direction is
// toward the first target (the creature or point the caster aims at), and the origin is the edge of the caster's space on that side.
// A creature is in the area when the center of one of its squares is. Before this, a Cone or a Line caught every creature within its
// length in any direction (behind the caster too), and monsters' area actions weren't checked against the map at all.

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

type mapPoint struct{ X, Y float64 }

// tokenCenter is the middle of a token's space (square (x, y) spans x..x+1).
func tokenCenter(t mapToken) mapPoint {
	s := float64(t.Size)
	if s < 1 {
		s = 1
	}
	return mapPoint{float64(t.Position.X) + s/2, float64(t.Position.Y) + s/2}
}

// inLineOrCone: the point p is inside a Cone or Line from the center o of the caster's space toward aim; length and width in feet.
// offset is how far the caster's space reaches past its center square ((size - 1) / 2 squares): the area starts at its edge.
func inLineOrCone(shape string, o, aim, p mapPoint, lengthFt, widthFt, offset float64) bool {
	dx, dy := aim.X-o.X, aim.Y-o.Y
	n := math.Hypot(dx, dy)
	if n == 0 {
		return false
	}
	ux, uy := dx/n, dy/n
	vx, vy := p.X-o.X, p.Y-o.Y
	t := vx*ux + vy*uy - offset  // distance along the direction past the caster's space, in squares
	d := math.Abs(vx*uy - vy*ux) // distance from the center line
	if t <= 0 || t > lengthFt/battleMapStepFeetF+1e-9 {
		return false
	}
	if shape == "line" {
		return d <= widthFt/battleMapStepFeetF/2+1e-9
	}
	return d <= t/2+1e-9 // a Cone's width at any point equals its distance from the origin
}

const battleMapStepFeetF = float64(battleMapStepFeet)

// tokenInLineOrCone: a square of the target's space is inside the area the caster aims at aim.
func tokenInLineOrCone(shape string, caster, aim, target mapToken, lengthFt, widthFt float64) bool {
	c, a := tokenCenter(caster), tokenCenter(aim)
	size := caster.Size
	if size < 1 {
		size = 1
	}
	offset := float64(size-1) / 2
	for _, sq := range target.footprint(target.Position) {
		if inLineOrCone(shape, c, a, mapPoint{float64(sq.X) + 0.5, float64(sq.Y) + 0.5}, lengthFt, widthFt, offset) {
			return true
		}
	}
	return false
}

var lineWidthRe = regexp.MustCompile(`(?i)(\d+)[- ]f(?:oo|ee)t[- ]?wide`)

// lineWidthFeet reads a Line's width from its text (5 feet when it doesn't say).
func lineWidthFeet(text string) float64 {
	if m := lineWidthRe.FindStringSubmatch(text); m != nil {
		if w, err := strconv.Atoi(m[1]); err == nil && w > 0 {
			return float64(w)
		}
	}
	return 5
}

var (
	monsterLineRe   = regexp.MustCompile(`(\d+)-foot-long, (\d+)-foot-?wide Line`) // the SRD text has "5-footwide" too
	monsterConeRe   = regexp.MustCompile(`(\d+)-foot Cone`)
	monsterSphereRe = regexp.MustCompile(`(\d+)-foot-radius Sphere`)
)

// monsterAreaPoint: the grid square a GM aims a monster's area at during one narration (monster_action "point": [x, y]; O-5).
var monsterAreaPoint sync.Map // lobby id -> mapSquare

func pointToken(sq mapSquare) mapToken {
	return mapToken{Name: fmt.Sprintf("the square (%d, %d)", sq.X, sq.Y), Position: sq, Size: 1}
}

// monsterAreaAim: where a monster's area is aimed: the GM's point, else its first target.
func monsterAreaAim(lobbyID int, m encounterMap, targets []int) (mapToken, bool) {
	if v, ok := monsterAreaPoint.Load(lobbyID); ok {
		return pointToken(v.(mapSquare)), true
	}
	if len(targets) == 0 {
		return mapToken{}, false
	}
	return m.token(targets[0])
}

// activeCompanionInCampaign: the companion with this combat id belongs to THIS campaign (its owner is a character of the lobby), is
// active and has Hit Points left. A companion of another campaign is never one, however its id reached a target list or a map token.
func activeCompanionInCampaign(lobbyID, id int) (companion, bool) {
	if id < companionIDBase {
		return companion{}, false
	}
	for _, c := range campaignCompanions(lobbyID) {
		if c.CombatID == id {
			return c, c.Status == "active" && c.HP > 0
		}
	}
	return companion{}, false
}

// areaCharacters lists the living characters and the active companions on the map that stand in an area (a companion's save is made
// with its stat block: applySaveEffectOnCompanion).
func areaCharacters(lobbyID int, m encounterMap, in func(mapToken) bool) []mapToken {
	var out []mapToken
	for _, t := range m.Tokens {
		if t.ID <= 0 {
			continue
		}
		if t.ID >= companionIDBase {
			if _, ok := activeCompanionInCampaign(lobbyID, t.ID); ok && in(t) {
				out = append(out, t)
			}
			continue
		}
		var dead bool
		db.QueryRow(`SELECT COALESCE(is_dead,false) FROM characters WHERE id = $1`, t.ID).Scan(&dead)
		if !dead && in(t) {
			out = append(out, t)
		}
	}
	return out
}

// spellAreaContains: a spell's area (sp.AoEShape, sp.AoESize) cast by caster and aimed at aim covers the token.
func spellAreaContains(sp SRDSpell, caster, aim, t mapToken) bool {
	switch sp.AoEShape {
	case "cone", "line":
		return tokenInLineOrCone(sp.AoEShape, caster, aim, t, float64(sp.AoESize), lineWidthFeet(sp.Description))
	case "emanation":
		return tokenDistanceFeet(caster, t) <= sp.AoESize
	case "cube":
		x0, y0, side := cubeAt(sp, caster, aim)
		s := max(t.Size, 1)
		return t.Position.X <= x0+side-1 && x0 <= t.Position.X+s-1 && t.Position.Y <= y0+side-1 && y0 <= t.Position.Y+s-1
	case "cylinder":
		return inCylinder(sp, aim, t)
	}
	return tokenDistanceFeet(aim, t) <= sp.AoESize
}

// cylinderHeightRe: the height a Cylinder's spell gives it ("a 10-foot-radius, 40-foot-high Cylinder", "40-foot-tall", "100foot high").
var cylinderHeightRe = regexp.MustCompile(`(?i)(\d+)[- ]?foot[- ]?(?:high|tall)`)

// cylinderHeight: the Cylinder's height in feet from its spell's text, 0 when it names none.
func cylinderHeight(desc string) int {
	if m := cylinderHeightRe.FindStringSubmatch(desc); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// inCylinder: the creature is inside the Cylinder centred on center (SRD 5.2.1 Cylinder: straight lines from the centre of its circular
// top or bottom; the effect gives the radius and the height; SRD-GL-Cylinder-1, -2): within the radius across the ground, and from the
// ground up to the height (a creature flying above it is outside; a height the text doesn't give doesn't limit it).
func inCylinder(sp SRDSpell, center, t mapToken) bool {
	c, flat := center, t
	c.Altitude, flat.Altitude = 0, 0
	if tokenDistanceFeet(c, flat) > sp.AoESize {
		return false
	}
	h := cylinderHeight(sp.Description)
	return h <= 0 || t.Altitude <= h
}

// cubeAt places a Cube aimed at a square (SRD 5.2.1 Cube: its point of origin lies anywhere on a face, and its creator chooses where;
// SRD-GL-Cube-1, -2): its top-left square and its side in squares. A Cube "originating from you" (Thunderwave) sits beside the caster
// on the side the aim points to; any other has the aimed square on its near face and extends away from the caster. Along an axis the
// aim doesn't move on, the Cube is centred on it. Naming the creatures instead places it to hold them (cubeKeep).
func cubeAt(sp SRDSpell, caster, aim mapToken) (x0, y0, side int) {
	side = max(sp.AoESize/battleMapStepFeet, 1)
	cs := max(caster.Size, 1)
	fromCaster := strings.Contains(strings.ToLower(sp.Description), "originating from you")
	place := func(c, a int) int {
		switch {
		case fromCaster && a > c:
			return c + cs
		case fromCaster && a < c:
			return c - side
		case fromCaster:
			return c - (side-cs)/2
		case a > c:
			return a
		case a < c:
			return a - side + 1
		}
		return a - (side-1)/2
	}
	return place(caster.Position.X, aim.Position.X), place(caster.Position.Y, aim.Position.Y), side
}

// monsterSpellArea: the characters in the area of a monster's spell aimed at aim (a GM's point), and the characters in it that weren't
// listed (aimed at the first listed target). Every creature in an area is affected, not only the ones the GM named (O-5).
func monsterSpellArea(lobbyID, monsterID int, sp SRDSpell, aim mapToken, listed []int) (all []int, added []string) {
	m, ok := activeEncounterMap(lobbyID)
	if !ok || sp.AoEShape == "" || sp.AoESize <= 0 {
		return nil, nil
	}
	caster, ok := m.token(monsterID)
	if !ok {
		return nil, nil
	}
	seen := map[int]bool{}
	for _, id := range listed {
		seen[id] = true
	}
	origin := areaOriginOf(sp, caster, aim)
	for _, t := range areaCharacters(lobbyID, m, func(t mapToken) bool { return spellAreaContains(sp, caster, aim, t) && areaReaches(m, origin, t) }) {
		all = append(all, t.ID)
		if !seen[t.ID] {
			added = append(added, t.Name)
		}
	}
	return all, added
}

// monsterAreaFilter: the targets of a monster's area action (a Line, a Cone, a Sphere centered on the first target or on the GM's
// point) on the battle map: the listed ones that stand in it, and every other character in it too (O-5: an area affects everyone
// in it). Without a map, or for another area, the GM's targets stand. It returns the ids and a note.
func monsterAreaFilter(lobbyID, monsterID int, text string, targets []int) ([]int, string) {
	m, ok := activeEncounterMap(lobbyID)
	if !ok {
		return targets, ""
	}
	src, okS := m.token(monsterID)
	aim, okA := monsterAreaAim(lobbyID, m, targets)
	if !okS || !okA {
		return targets, ""
	}
	var shape, label string
	var length, width float64
	if x := monsterLineRe.FindStringSubmatch(text); x != nil {
		l, _ := strconv.Atoi(x[1])
		w, _ := strconv.Atoi(x[2])
		shape, length, width, label = "line", float64(l), float64(w), fmt.Sprintf("%d-foot-long, %d-foot-wide Line", l, w)
	} else if x := monsterConeRe.FindStringSubmatch(text); x != nil {
		l, _ := strconv.Atoi(x[1])
		shape, length, label = "cone", float64(l), x[0]
	} else if x := monsterSphereRe.FindStringSubmatch(text); x != nil {
		r, _ := strconv.Atoi(x[1])
		shape, length, label = "sphere", float64(r), x[0]
	} else {
		return targets, ""
	}
	origin := areaOrigin(shape, src, aim)
	inArea := func(t mapToken) bool { // the shape holds it and a line from the origin reaches it (SRD-GL-AreaOfEffect-6, -7)
		if shape == "sphere" {
			return tokenDistanceFeet(aim, t) <= int(length) && areaReaches(m, origin, t)
		}
		return tokenInLineOrCone(shape, src, aim, t, length, width) && areaReaches(m, origin, t)
	}
	var kept []int
	var dropped []string
	for _, id := range targets {
		t, ok := m.token(id)
		in := !ok || inArea(t) // a creature not on the map stays the GM's call
		if in {
			kept = append(kept, id)
		} else {
			dropped = append(dropped, t.Name)
		}
	}
	listed := map[int]bool{}
	for _, id := range targets {
		listed[id] = true
	}
	var added []string
	for _, t := range areaCharacters(lobbyID, m, inArea) {
		if !listed[t.ID] {
			kept = append(kept, t.ID)
			added = append(added, t.Name)
		}
	}
	note := ""
	if len(dropped) > 0 {
		note = fmt.Sprintf("Outside the %s on the battle map: %s.", label, strings.Join(dropped, ", "))
	}
	if len(added) > 0 {
		note = strings.TrimSpace(note + fmt.Sprintf(" Also in the %s: %s.", label, strings.Join(added, ", ")))
	}
	return kept, note
}

// cubeKeep: the targets one Cube can hold (SRD 5.2.1 Rules Glossary, Cube: its point of origin lies on a face, and its size is the
// length of each side; SRD-GL-Cube-1, -2, -3). Before Dec 5 a cube was a sphere around the first target with its side as the radius,
// so a 20-foot Cube reached a 45-foot square. The cube is placed to hold the first target the caster named, then each next target
// while one square of the side still holds them all; a spell whose cube is "originating from you" (Thunderwave) must also sit beside
// the caster, never over it.
func cubeKeep(m encounterMap, caster mapToken, spell SRDSpell, targets []int) ([]int, []string) {
	side := spell.AoESize / battleMapStepFeet
	if side < 1 {
		side = 1
	}
	fromCaster := strings.Contains(strings.ToLower(spell.Description), "originating from you")
	size := func(t mapToken) int {
		if t.Size < 1 {
			return 1
		}
		return t.Size
	}
	var kept []int
	var dropped []string
	minX, minY, maxX, maxY := 0, 0, -1, -1
	for _, id := range targets {
		t, ok := m.token(id)
		if !ok {
			kept = append(kept, id)
			continue
		}
		x0, y0, x1, y1 := t.Position.X, t.Position.Y, t.Position.X+size(t)-1, t.Position.Y+size(t)-1
		nx0, ny0, nx1, ny1 := x0, y0, x1, y1
		if maxX >= minX {
			nx0, ny0, nx1, ny1 = min(minX, x0), min(minY, y0), max(maxX, x1), max(maxY, y1)
		}
		fits := nx1-nx0+1 <= side && ny1-ny0+1 <= side
		if fits && fromCaster { // every square of it within the side's reach of the caster, and not the caster's own
			cx0, cy0, cx1, cy1 := caster.Position.X, caster.Position.Y, caster.Position.X+size(caster)-1, caster.Position.Y+size(caster)-1
			overlaps := nx0 <= cx1 && cx0 <= nx1 && ny0 <= cy1 && cy0 <= ny1
			far := max(nx1-cx0, cx1-nx0, ny1-cy0, cy1-ny0)
			fits = !overlaps && far <= side
		}
		if fits {
			kept = append(kept, id)
			minX, minY, maxX, maxY = nx0, ny0, nx1, ny1
		} else {
			dropped = append(dropped, t.Name)
		}
	}
	return kept, dropped
}
