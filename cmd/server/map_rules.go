package main

// Rules that use the battle map when the encounter has one (and are skipped when it has none):
//	reach and range   a weapon attack, a spell and a monster attack must reach the target: melee 5 feet (10 with Reach), a thrown or
//	                  ranged weapon up to its long range, a spell up to its range (Touch is 5 feet). The player is told the distance.
//	sight             a target hidden by the GM, or behind a wall, cannot be targeted.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// activeEncounterMap returns the published battle map of the lobby's active combat.
func activeEncounterMap(lobbyID int) (encounterMap, bool) {
	var raw []byte
	if db == nil || db.QueryRow(`SELECT battle_map FROM combat_state WHERE lobby_id = $1 AND active = true`, lobbyID).Scan(&raw) != nil || len(raw) == 0 {
		return encounterMap{}, false
	}
	var m encounterMap
	if json.Unmarshal(raw, &m) != nil || len(m.Grid) == 0 {
		return encounterMap{}, false
	}
	return m, true
}

func (m encounterMap) token(id int) (mapToken, bool) {
	for _, t := range m.Tokens {
		if t.ID == id {
			return t, true
		}
	}
	return mapToken{}, false
}

// distancesFrom: how far each other creature on the published battle map is from this one, in feet (tokenDistanceFeet: the nearest squares,
// a diagonal counted as one square of 5 feet); nil without a map or without this creature's token. my-turn gives it with each enemy, other
// creature and party member (Calla, Wren: whether a spell reaches, whether to move), and gives nothing without a map.
func distancesFrom(lobbyID, id int) map[int]int {
	m, ok := activeEncounterMap(lobbyID)
	if !ok {
		return nil
	}
	me, ok := m.token(id)
	if !ok {
		return nil
	}
	out := map[int]int{}
	for _, t := range m.Tokens {
		if t.ID != id {
			out[t.ID] = tokenDistanceFeet(me, t)
		}
	}
	return out
}

// distanceSource: where my-turn's distances come from (consensus D1, Nov 30): the battle map and its revision, or none. A creature with no
// distance has none known: it is never 0, and a distance alone says nothing of sight, reach or cover.
func distanceSource(lobbyID, id int) map[string]interface{} {
	if m, ok := activeEncounterMap(lobbyID); ok {
		if _, has := m.token(id); has {
			return map[string]interface{}{"source": "map", "map_revision": m.Revision,
				"note": "distance_ft is measured on the battle map as it is now (this revision); a creature without one has no known distance, never 0. A distance alone says nothing of sight, reach or cover."}
		}
		return map[string]interface{}{"source": "unknown", "note": "your character has no token on the battle map: distances are unknown, never 0. Ask the GM."}
	}
	return map[string]interface{}{"source": "unknown", "note": "no battle map: distances are unknown, never 0. Ask the GM, who may give them in the narration."}
}

// distanceSourceIn: distanceSource during a fight (outside one my-turn gives no distances).
func distanceSourceIn(inCombat bool, lobbyID, id int) map[string]interface{} {
	if !inCombat {
		return nil
	}
	return distanceSource(lobbyID, id)
}

// distanceFeet is the distance between two tokens in feet: squares counted with diagonals as one, between the nearest squares.
func tokenDistanceFeet(a, b mapToken) int {
	best := -1
	for _, p := range a.footprint(a.Position) {
		for _, q := range b.footprint(b.Position) {
			d := mapAbs(p.X - q.X)
			if e := mapAbs(p.Y - q.Y); e > d {
				d = e
			}
			if best < 0 || d < best {
				best = d
			}
		}
	}
	if v := mapAbs(a.Altitude - b.Altitude); v > best*battleMapStepFeet { // a flying creature: the height counts (spells_more_2024.go)
		return v
	}
	return best * battleMapStepFeet
}

// canSee: some square of the target can be seen from the viewer's square (walls and closed doors block it).
func (m encounterMap) canSee(viewer, target mapToken) bool {
	for _, p := range target.footprint(target.Position) {
		if m.mapVisible(viewer.Position, p) {
			return true
		}
	}
	return false
}

var rangeRe = regexp.MustCompile(`\((\d+)/(\d+)\)`)
var rangeFeetRe = regexp.MustCompile(`(\d+)\s*(?:feet|foot|ft)`)

// weaponReach returns the reach of a melee attack and, for a thrown or ranged weapon, its normal and long range in feet.
func weaponReach(w SRDWeapon, hasWeapon, throwing bool) (reach, normal, long int) {
	reach = 5
	if !hasWeapon {
		return
	}
	for _, p := range w.Properties {
		lp := strings.ToLower(p)
		if lp == "reach" {
			reach = 10
		}
		if m := rangeRe.FindStringSubmatch(lp); m != nil && (strings.HasPrefix(lp, "ammunition") || strings.HasPrefix(lp, "thrown") || strings.HasPrefix(lp, "range")) {
			normal, _ = strconv.Atoi(m[1])
			long, _ = strconv.Atoi(m[2])
			if strings.HasPrefix(lp, "thrown") && !throwing && w.Type == "melee" {
				continue
			}
		}
	}
	if w.Type == "ranged" {
		reach = 0
	}
	return
}

// attackRangeProblem says why a weapon attack at targetID cannot be made ("" when it can or when there is no map).
func attackRangeProblem(lobbyID, charID, targetID int, description string) string {
	if why := totalCoverRefusal(lobbyID, targetID); why != "" { // declared Total Cover, with or without a map (cover_2024.go)
		return why + " Your action was not used."
	}
	m, ok := activeEncounterMap(lobbyID)
	if !ok {
		return ""
	}
	a, okA := m.token(charID)
	b, okB := m.token(targetID)
	if !okA || !okB {
		return ""
	}
	if !m.canSee(a, b) || b.Hidden {
		return "You can't see " + b.Name + " from where you stand (a wall is in the way, or it is hidden). Your action was not used."
	}
	key := parseWeaponFromDescription(description)
	if key == "" {
		var held string
		db.QueryRow(`SELECT COALESCE(equipped_main_hand,'') FROM characters WHERE id = $1`, charID).Scan(&held)
		key = mapWeaponKey(charID, held)
	}
	_, w, hasWeapon := findWeapon(key)
	throwing := strings.Contains(strings.ToLower(description), "throw") || strings.Contains(strings.ToLower(description), "hurl")
	reach, normal, long := weaponReach(w, hasWeapon, throwing)
	dist := tokenDistanceFeet(a, b)
	name := "an unarmed strike"
	if hasWeapon {
		name = "your " + strings.ToLower(w.Name)
	}
	switch {
	case hasWeapon && w.Type == "ranged":
		if long > 0 && dist > long {
			return fmt.Sprintf("%s is %d ft away, beyond the %d ft long range of %s. Move closer first. Your action was not used.", b.Name, dist, long, name)
		}
	case throwing && long > 0:
		if dist > long {
			return fmt.Sprintf("%s is %d ft away, beyond the %d ft long range of %s. Your action was not used.", b.Name, dist, long, name)
		}
	default:
		if dist > reach {
			return fmt.Sprintf("%s is %d ft away and %s reaches %d ft. Move next to it first (or throw or fire a ranged weapon). Your action was not used.", b.Name, dist, name, reach)
		}
	}
	_ = normal
	return ""
}

// attackAtLongRange: a ranged or thrown weapon attack at a target beyond the weapon's normal range (and within its long range)
// has Disadvantage. It is false without a battle map.
func attackAtLongRange(lobbyID, charID, targetID int, description string) bool {
	m, ok := activeEncounterMap(lobbyID)
	if !ok {
		return false
	}
	a, okA := m.token(charID)
	b, okB := m.token(targetID)
	if !okA || !okB {
		return false
	}
	key := parseWeaponFromDescription(description)
	if key == "" {
		var held string
		db.QueryRow(`SELECT COALESCE(equipped_main_hand,'') FROM characters WHERE id = $1`, charID).Scan(&held)
		key = mapWeaponKey(charID, held)
	}
	_, w, hasWeapon := findWeapon(key)
	throwing := strings.Contains(strings.ToLower(description), "throw") || strings.Contains(strings.ToLower(description), "hurl")
	_, normal, _ := weaponReach(w, hasWeapon, throwing)
	return normal > 0 && tokenDistanceFeet(a, b) > normal
}

// monsterAttackRanges reads "range 80/320 ft" from a monster's attack: the normal range (0 when the attack has no long range).
func monsterNormalRange(desc string) int {
	if m := rangeFtRe.FindStringSubmatch(strings.ToLower(desc)); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// monsterAttackRange is the one range rule of a monster's attack on the battle map, for every target (a character, monster_attacks.go;
// a monster, monster_attack_continuation_2024.go; a companion, companions_more_2024.go): beyond its reach or long range there is no
// attack (refusal is the line that says so, and nothing is rolled); beyond its normal range it has Disadvantage (longRange); within 5 feet
// is read from the map. Distance is tokenDistanceFeet, a flying creature's altitude included. Without a map, or without a token for either,
// nothing is refused and a melee attack is within 5 feet. The same per-attack gate refuses an attack the stat block bars against a
// creature the attacker has Grappled (grappledTargetLock), map or no map.
func monsterAttackRange(lobbyID, attackerID, targetID int, desc, attackName, targetName string, melee bool) (withinFive, longRange bool, refusal string) {
	withinFive = melee
	if why := grappledTargetLock(lobbyID, attackerID, targetID, attackName, targetName); why != "" {
		return withinFive, false, why
	}
	dist, onMap := monsterDistance(lobbyID, attackerID, targetID)
	if !onMap {
		return
	}
	if n := monsterNormalRange(desc); n > 0 && dist > n {
		longRange = true
	}
	if reach, ranged := monsterAttackReach(desc); dist > reach {
		what := "reach"
		if ranged {
			what = "range"
		}
		return false, false, fmt.Sprintf("%s: %s is %d ft away, beyond its %d ft %s - no attack (move the monster on the battle map first)", attackName, targetName, dist, reach, what)
	}
	return dist <= 5, longRange, ""
}

// monsterSeesTarget: on the battle map, a wall or closed door between a monster and a character gives Total Cover (it can't be targeted).
// ok is false without a map.
func monsterSeesTarget(lobbyID, attackerID, targetID int) (sees, ok bool) {
	m, okM := activeEncounterMap(lobbyID)
	if !okM {
		return true, false
	}
	a, okA := m.token(attackerID)
	b, okB := m.token(targetID)
	if !okA || !okB {
		return true, false
	}
	return m.canSee(a, b), true
}

// spellRangeFeet reads a spell's range text: "150 feet", "Touch" (5), "Self" (0), "Sight" (unlimited, -1).
func spellRangeFeet(rangeText string) int {
	l := strings.ToLower(strings.TrimSpace(rangeText))
	switch {
	case l == "" || strings.HasPrefix(l, "self"):
		return 0
	case strings.HasPrefix(l, "touch"):
		return 5
	case strings.HasPrefix(l, "sight") || strings.HasPrefix(l, "unlimited") || strings.HasPrefix(l, "special"):
		return -1
	}
	if m := rangeFeetRe.FindStringSubmatch(l); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	if strings.Contains(l, "mile") {
		return -1
	}
	return -1
}

// spellRangeMiss: why a cast can't reach a target on the battle map (spellRangeMissOf).
type spellRangeMiss struct {
	Target       string
	Dist, Limit  int
	Unseen, Self bool
	TotalCover   bool // the target is behind declared Total Cover (cover_2024.go)
}

// spellRangeMissOf is the one range rule of a cast aimed at creatures (target_id and target_ids) on the battle map, for a character
// (spellRangeProblem) and a monster (monsterSpellRangeProblem): each target is within the spell's range and seen from the caster (a
// wall or a hidden token is not); an area spell is aimed at one point, checked on its first target. Nil without a map, without a
// token for the caster, or when every target can be reached.
func spellRangeMissOf(lobbyID, casterID int, spell SRDSpell, targets []int) *spellRangeMiss {
	for i, id := range targets { // declared Total Cover, with or without a map: it can't be targeted directly (SRD-GL-Cover-2)
		if i > 0 && spell.AoEShape != "" {
			break
		}
		if id != casterID && totalCoverRefusal(lobbyID, id) != "" {
			return &spellRangeMiss{Target: creatureName(lobbyID, id), TotalCover: true}
		}
	}
	m, ok := activeEncounterMap(lobbyID)
	if !ok {
		return nil
	}
	limit := spellRangeFeet(spell.Range)
	if limit == 0 && spell.AoEShape == "emanation" {
		return nil // an Emanation surrounds the caster and isn't aimed: nobody needs to stand in it yet (Spirit Guardians; F75)
	}
	if limit == 0 && spell.AoEShape != "" {
		limit = spell.AoESize // a spell with a range of Self that fills an area in front of the caster
	}
	a, okA := m.token(casterID)
	if !okA {
		return nil
	}
	for i, id := range targets {
		if i > 0 && spell.AoEShape != "" {
			break // an area spell is aimed at one point; the others are checked against the area itself
		}
		b, okB := m.token(id)
		if !okB || id == casterID {
			continue
		}
		if b.Hidden || !m.canSee(a, b) {
			return &spellRangeMiss{Target: b.Name, Unseen: true}
		}
		if spellNeedsSight(spell) && invisibleTo(lobbyID, casterID, id, tokenDistanceFeet(a, b)) { // SRD-GL-Invisible-3
			return &spellRangeMiss{Target: b.Name, Unseen: true}
		}
		if limit < 0 {
			continue
		}
		if d := tokenDistanceFeet(a, b); d > limit {
			return &spellRangeMiss{Target: b.Name, Dist: d, Limit: limit, Self: limit == 0}
		}
	}
	return nil
}

// spellRangeProblem: a character's cast that can't reach its target, said to the player ("" when it can).
func spellRangeProblem(lobbyID, charID int, spell SRDSpell, targets []int) string {
	x := spellRangeMissOf(lobbyID, charID, spell, targets)
	switch {
	case x == nil:
		return ""
	case x.TotalCover:
		return x.Target + " is behind Total Cover: it can't be targeted directly. Your action was not used."
	case x.Unseen:
		return "You can't see " + x.Target + " from where you stand (a wall is in the way, or it is hidden). Your action was not used."
	case x.Self:
		return fmt.Sprintf("%s has a range of Self; it cannot be aimed at %s. Your action was not used.", spell.Name, x.Target)
	}
	return fmt.Sprintf("%s is %d ft away, beyond the %d ft range of %s. Move closer first. Your action was not used.", x.Target, x.Dist, x.Limit, spell.Name)
}

// monsterSpellRangeProblem: a monster's cast that can't reach its target, said to the GM as a monster attack's range is
// (monsterAttackRange): no spell, move the monster first ("" when it can).
func monsterSpellRangeProblem(lobbyID, monsterID int, monsterName string, spell SRDSpell, targets []int) string {
	x := spellRangeMissOf(lobbyID, monsterID, spell, targets)
	switch {
	case x == nil:
		return ""
	case x.TotalCover:
		return fmt.Sprintf("%s: %s is behind Total Cover and can't be targeted directly - no spell", spell.Name, x.Target)
	case x.Unseen:
		return fmt.Sprintf("%s: %s can't see %s on the battle map (a wall is in the way, or it is hidden) - no spell", spell.Name, monsterName, x.Target)
	case x.Self:
		return fmt.Sprintf("%s: its range is Self; it can't be aimed at %s - no spell", spell.Name, x.Target)
	}
	return fmt.Sprintf("%s: %s is %d ft away, beyond its %d ft range - no spell (move the monster on the battle map first)", spell.Name, x.Target, x.Dist, x.Limit)
}

var reachFtRe = regexp.MustCompile(`reach (\d+) ft`)
var rangeFtRe = regexp.MustCompile(`range (\d+)/(\d+) ft`)
var rangeSingleRe = regexp.MustCompile(`range (\d+) ft`)

// monsterAttackReach reads "reach 5 ft" or "range 80/320 ft" from an attack's text: the farthest it can hit, and whether it is a ranged attack.
func monsterAttackReach(desc string) (feet int, ranged bool) {
	l := strings.ToLower(desc)
	if m := rangeFtRe.FindStringSubmatch(l); m != nil {
		n, _ := strconv.Atoi(m[2])
		return n, true
	}
	if m := rangeSingleRe.FindStringSubmatch(l); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n, true
	}
	if m := reachFtRe.FindStringSubmatch(l); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n, false
	}
	return 5, false
}

// monsterDistance is the distance in feet between an attacking monster and a target character on the battle map.
func monsterDistance(lobbyID, attackerID, targetCharID int) (int, bool) {
	m, ok := activeEncounterMap(lobbyID)
	if !ok {
		return 0, false
	}
	a, okA := m.token(attackerID)
	b, okB := m.token(targetCharID)
	if !okA || !okB {
		return 0, false
	}
	return tokenDistanceFeet(a, b), true
}

// charDistanceFeet is the distance in feet between two characters on the battle map of their campaign (known is false without a map).
func charDistanceFeet(lobbyID, aID, bID int) (feet int, known bool) {
	m, ok := activeEncounterMap(lobbyID)
	if !ok {
		return 0, false
	}
	a, okA := m.token(aID)
	b, okB := m.token(bID)
	if !okA || !okB {
		return 0, false
	}
	return tokenDistanceFeet(a, b), true
}

// auraReaches says whether a Paladin's aura (10 feet, 30 feet from level 18) reaches the character. Without a battle map it always does.
func auraReaches(lobbyID, paladinID, charID, paladinLevel int) bool {
	reach := 10
	if paladinLevel >= 18 {
		reach = 30
	}
	if d, known := charDistanceFeet(lobbyID, paladinID, charID); known && d > reach {
		return false
	}
	return true
}

// combatDeadFn tells the initiative order which entries have no turn: dead characters and monsters at 0 Hit Points.
func combatDeadFn(lobbyID int) func(int) bool {
	down := map[int]bool{}
	for _, e := range combatEntries(lobbyID) {
		if asInt(e["id"]) < 0 && asInt(e["hp"]) <= 0 {
			down[asInt(e["id"])] = true
		}
	}
	return func(id int) bool {
		if id < 0 {
			return down[id]
		}
		if isCompanionCombatID(id) {
			return companionGone(id) // a familiar with its own Initiative (companions_2024.go)
		}
		return combatCharacterIsDead(id)
	}
}

// pruneDeadTokens removes the tokens of defeated monsters from the battle map.
func pruneDeadTokens(lobbyID int) {
	m, ok := activeEncounterMap(lobbyID)
	if !ok {
		return
	}
	dead := combatDeadFn(lobbyID)
	gone := map[int]bool{} // read before the lock: the dead are dead whatever the map holds now
	for _, t := range m.Tokens {
		if t.ID < 0 && dead(t.ID) {
			gone[t.ID] = true
		}
	}
	if len(gone) == 0 {
		return
	}
	changeBattleMap(lobbyID, func(m *encounterMap) bool { // the one map writer (battle_map_owner_2024.go, R19)
		kept := m.Tokens[:0:0]
		for _, t := range m.Tokens {
			if !gone[t.ID] {
				kept = append(kept, t)
			}
		}
		changed := len(kept) != len(m.Tokens)
		m.Tokens = kept
		return changed
	})
}

// hiddenMonsterIDs are the monsters the GM marked hidden on the battle map.
func hiddenMonsterIDs(lobbyID int) map[int]bool {
	out := map[int]bool{}
	if m, ok := activeEncounterMap(lobbyID); ok {
		for _, t := range m.Tokens {
			if t.Hidden && t.ID < 0 {
				out[t.ID] = true
			}
		}
	}
	return out
}

var areaNotes sync.Map

func takeAreaNote(charID int) string {
	if v, ok := areaNotes.LoadAndDelete(charID); ok {
		return v.(string)
	}
	return ""
}

// areaFilter keeps the targets that stand inside the spell's area on the battle map and that a straight line from its point of origin
// reaches (no wall). A sphere or cylinder is centered on the cast's grid square ("point", area_point_2024.go) or else on the first
// target; a cube holds the targets (cubeKeep); a cone, line or emanation starts at the caster. It returns the kept ids and a note.
func areaFilter(lobbyID, charID int, spell SRDSpell, targets []int) ([]int, string) {
	m, ok := activeEncounterMap(lobbyID)
	if !ok || spell.AoEShape == "" || spell.AoESize <= 0 || len(targets) == 0 {
		return targets, ""
	}
	caster, okC := m.token(charID)
	if v, ok := characterAreaPoint.Load(charID); ok && okC { // aimed at a grid square (area_point_2024.go): the creatures in the area it reaches
		aim := pointToken(v.(mapSquare))
		origin := areaOriginOf(spell, caster, aim)
		var kept []int
		for _, id := range targets {
			if t, ok := m.token(id); !ok || (spellAreaContains(spell, caster, aim, t) && areaReaches(m, origin, t)) {
				kept = append(kept, id)
			}
		}
		return kept, ""
	}
	center, okT := m.token(targets[0])
	if !okC || !okT {
		return targets, ""
	}
	origin := areaOrigin(spell.AoEShape, caster, center)
	var kept []int
	var dropped []string
	if spell.AoEShape == "cube" { // a real cube: one square of its side holds every creature in it (SRD-GL-Cube-1, -2, -3)
		kept, dropped = cubeKeep(m, caster, spell, targets)
		targets = nil
	}
	for i, id := range targets {
		t, ok := m.token(id)
		if !ok || (i == 0 && origin.ID == t.ID) {
			kept = append(kept, id)
			continue
		}
		in := tokenDistanceFeet(origin, t) <= spell.AoESize
		if spell.AoEShape == "cylinder" { // its radius across the ground, its height upward (SRD-GL-Cylinder-1, -2)
			in = inCylinder(spell, origin, t)
		}
		if spell.AoEShape == "cone" || spell.AoEShape == "line" { // its direction and width count too (area_geometry_2024.go, F58)
			in = tokenInLineOrCone(spell.AoEShape, caster, center, t, float64(spell.AoESize), lineWidthFeet(spell.Description))
		}
		in = in && areaReaches(m, origin, t) // a wall between the origin and the creature keeps it out (SRD-GL-AreaOfEffect-6, -7)
		if in {
			kept = append(kept, id)
		} else {
			dropped = append(dropped, t.Name)
		}
	}
	note := ""
	if len(dropped) > 0 {
		note = fmt.Sprintf(" Outside the area of %s (%s %d ft): %s.", spell.Name, spell.AoEShape, spell.AoESize, strings.Join(dropped, ", "))
	}
	return kept, note
}

// mapWeaponKey: the weapon table key of a held weapon, as the attack resolves it: "Longsword +3", "Maul +2", "Sword of Sharpness
// (Greatsword)", the Oathbow (a Longbow), the Vorpal Sword's base weapon, the Rod's form. F74: the map's reach and range checks looked
// the name up as it was, so these counted as an unarmed strike with a 5-foot reach.
func mapWeaponKey(charID int, held string) string {
	if k := heldWeaponKey(charID, held); k != "" {
		return k
	}
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(plusRe.ReplaceAllString(held, "")), " ", "_"))
}

// spellNeedsSight: the spell's text aims it at something the caster can see ("a creature you can see", "that you can see").
func spellNeedsSight(spell SRDSpell) bool {
	d := strings.ToLower(spell.Description)
	return strings.Contains(d, "you can see")
}

// invisibleTo (SRD 5.2.1 Invisible: "Concealed. You aren't affected by any effect that requires its target to be seen unless the
// effect's creator can somehow see you"): the target is Invisible or hidden and the viewer has no sense that perceives it at that
// distance (seesUnseen).
func invisibleTo(lobbyID, viewer, target, distFeet int) bool {
	conds := creatureConditions(lobbyID, target)
	return (hasCond(conds, "invisible") || hasCond(conds, "hidden")) && !seesUnseen(lobbyID, viewer, distFeet)
}

// reactorSees (SRD 5.2.1 Opportunity Attacks: "a creature that you can see leaves your reach"; ledger SRD-GL-OpportunityAttacks-1):
// a Blinded reactor perceives the mover only within its Blindsight, and an Invisible or hidden mover only by a sense that sees it.
// The map's walls are the caller's (canSee).
func reactorSees(lobbyID, reactor, mover, distFeet int) bool {
	if hasCond(creatureConditions(lobbyID, reactor), "blinded") && !blindsightReaches(lobbyID, reactor, distFeet) {
		return false
	}
	if invisibleTo(lobbyID, reactor, mover, distFeet) {
		return false
	}
	return !lightOrAreaHides(lobbyID, reactor, mover, distFeet) // darkness, Magical Darkness, a Heavily Obscured area (SRD-GL-OpportunityAttacks-1)
}
