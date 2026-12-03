package main

// Short effects that weapon Mastery properties and Barbarian Brutal Strike put on a creature in combat:
//	sap        Disadvantage on its next attack roll (Sap mastery)
//	slow       Speed reduced by 10 feet (Slow mastery); hamstring: by 15 feet (Hamstring Blow)
//	staggering Disadvantage on the next saving throw, and no Opportunity Attacks (Staggering Blow)
//	sundering  the next attack roll by another creature against it gets +5 (Sundering Blow)
// All of them end at the start of the turn of the creature that caused them (a Sap, Slow, Hamstring, Staggering or
// Sundering effect lasts "until the start of your next turn" / "before the start of your next turn"). Sap, Staggering
// and Sundering are also used up by the roll they change. Slow and Hamstring do not stack: the newest replaces the old.
// Players and the GM see the effect names on a monster; the GM also sees what each does.

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/lib/pq"
)

type combatEffect struct {
	ID       int    `json:"id"`
	TargetID int    `json:"target_id"`
	SourceID int    `json:"source_id"`
	Kind     string `json:"kind"`
	Text     string `json:"text"`
}

var effectText = map[string]string{
	"sap":         "Disadvantage on its next attack roll",
	"slow":        "Speed reduced by 10 feet",
	"hamstring":   "Speed reduced by 15 feet",
	"staggering":  "Disadvantage on the next saving throw; can't make Opportunity Attacks",
	"sundering":   "The next attack roll against it by another creature gets a +5 bonus",
	"halved":      "Speed halved",
	"exposed":     "The next attack roll against it has Advantage",
	"addled":      "It can't make Opportunity Attacks until the start of its next turn",
	"dazed":       "On its next turn it can do only one of these: move, take an action, or take a Bonus Action",
	"half_cover":  "Half Cover (Smite of Protection): +2 to AC and Dexterity saving throws",
	"chilled":     "Speed reduced by 10 feet (Frost's Chill)",
	"no_healing":  "Can't regain Hit Points (Chill Touch)",
	"mind_sliver": "Subtracts 1d4 from its next saving throw (Mind Sliver)",
	"wisp_lit":    "Can't benefit from the Invisible condition; sheds Dim Light (Starry Wisp)",
	"disengaged":  "Took the Disengage action: its movement doesn't provoke Opportunity Attacks this turn",
}

// ---- The one writer of a combat effect row, and each kind's lifetime (TestNoOtherCombatEffectWriter)

const (
	lifeTurnStart = "turn_start" // ends at the start of its source's next turn, unless the row's ends names another moment or a gate_condition holds it
	lifeOwned     = "owned"      // its owner ends it: its gate (the grapple, the attach, the swallow), its duration, its Concentration, its creature
)

// combatEffectLives: how each kind of combat effect ends. The turn-start expiry reads it (expireCombatEffectsOf); a kind not listed can't be
// written (the guard test reads every insertCombatEffect). Before Dec 2 this was a hand-kept exclusion list in the expiry's query, which left
// out the obscured areas and Magical Darkness: a Fog Cloud ended at the start of its caster's next turn.
var combatEffectLives = map[string]string{
	"sap": lifeTurnStart, "slow": lifeTurnStart, "hamstring": lifeTurnStart, "staggering": lifeTurnStart, "sundering": lifeTurnStart,
	"halved": lifeTurnStart, "exposed": lifeTurnStart, "addled": lifeTurnStart, "dazed": lifeTurnStart, "half_cover": lifeTurnStart,
	"chilled": lifeTurnStart, "no_healing": lifeTurnStart, "mind_sliver": lifeTurnStart, "wisp_lit": lifeTurnStart, "disengaged": lifeTurnStart,
	"assisted": lifeTurnStart, "gm_advantage": lifeTurnStart, "gm_disadvantage": lifeTurnStart,
	"recurring_damage": lifeOwned, "attached": lifeOwned, "suffocating": lifeOwned, "swallowed": lifeOwned, "shape_form": lifeOwned,
	"ablaze": lifeOwned, "later_damage": lifeOwned, "obscured_area": lifeOwned, "magical_darkness": lifeOwned,
}

// ownedCombatEffectKinds: the kinds whose owners end them (the turn-start expiry leaves them).
func ownedCombatEffectKinds() []string {
	var out []string
	for k, life := range combatEffectLives {
		if life == lifeOwned {
			out = append(out, k)
		}
	}
	return out
}

// combatEffectRow is one row to write: what it is (Kind, declared in combatEffectLives), on whom, from whom, and how it ends where the kind
// alone doesn't say (Ends: target_start, source_end, target_end ...; Gate: the condition that holds it).
type combatEffectRow struct {
	Target, Source   int
	Kind, Text, Ends string
	Origin, Gate     string
}

// insertCombatEffect writes a combat effect row: the only INSERT into combat_effects. It returns the row's id.
func insertCombatEffect(q rowQuerier, lobbyID int, r combatEffectRow) (int, error) {
	if _, ok := combatEffectLives[r.Kind]; !ok {
		log.Printf("combat effect kind %q has no lifetime in combatEffectLives: it ends at its source's next turn start", r.Kind)
	}
	var id int
	err := q.QueryRow(`INSERT INTO combat_effects (lobby_id, target_id, source_id, kind, text, ends, origin, gate_condition) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`,
		lobbyID, r.Target, r.Source, r.Kind, r.Text, r.Ends, r.Origin, r.Gate).Scan(&id)
	return id, err
}

// addCombatEffect puts an effect on a creature; slow and hamstring replace each other (only the newest applies).
func addCombatEffect(lobbyID, targetID, sourceID int, kind string) {
	addCombatEffectUntil(lobbyID, targetID, sourceID, kind, "")
}

// addCombatEffectUntil adds an effect that ends at a turn boundary its text names (ends): "" the start of the source's next turn (the default),
// "source_end" the end of the source's next turn, "target_start" / "target_end" the start or end of the target's next turn. A turn end named while
// that creature's own turn is running is its next one, not this one (the "_next" form, moved on at this turn's end by expireCombatEffectsAtTurnEnd).
func addCombatEffectUntil(lobbyID, targetID, sourceID int, kind, ends string) {
	addCombatEffectFrom(lobbyID, targetID, sourceID, kind, ends, "")
}

// addCombatEffectFrom is addCombatEffectUntil with what gave the effect (origin: "Vicious Mockery", "Sap", "the GM's rider"), which the
// roll that uses it names (takeCombatEffectFrom); "" names the effect itself.
func addCombatEffectFrom(lobbyID, targetID, sourceID int, kind, ends, origin string) {
	switch {
	case ends == "source_end" && currentTurnID(lobbyID) == sourceID:
		ends = "source_end_next"
	case ends == "target_end" && currentTurnID(lobbyID) == targetID:
		ends = "target_end_next"
	}
	if kind == "slow" || kind == "hamstring" {
		db.Exec(`DELETE FROM combat_effects WHERE lobby_id = $1 AND target_id = $2 AND kind IN ('slow','hamstring')`, lobbyID, targetID)
	} else {
		db.Exec(`DELETE FROM combat_effects WHERE lobby_id = $1 AND target_id = $2 AND kind = $3`, lobbyID, targetID, kind)
	}
	insertCombatEffect(db, lobbyID, combatEffectRow{Target: targetID, Source: sourceID, Kind: kind, Text: effectText[kind], Ends: ends, Origin: origin})
}

func combatEffectsOn(lobbyID, targetID int) []combatEffect {
	if db == nil {
		return nil
	}
	rows, err := db.Query(`SELECT id, target_id, source_id, kind, text FROM combat_effects WHERE lobby_id = $1 AND target_id = $2 ORDER BY id`, lobbyID, targetID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []combatEffect
	for rows.Next() {
		var e combatEffect
		if rows.Scan(&e.ID, &e.TargetID, &e.SourceID, &e.Kind, &e.Text) == nil {
			out = append(out, e)
		}
	}
	return out
}

// takeCombatEffect uses up an effect on a creature. fromOther, when set, only takes an effect caused by someone else.
func takeCombatEffect(lobbyID, targetID int, kind string, notFromSource int) bool {
	took, _ := takeCombatEffectFrom(lobbyID, targetID, kind, notFromSource)
	return took
}

// takeCombatEffectFrom uses up an effect as takeCombatEffect does and says what gave it (its origin; "" when its writer named none).
func takeCombatEffectFrom(lobbyID, targetID int, kind string, notFromSource int) (bool, string) {
	if db == nil {
		return false, ""
	}
	var origin string
	err := db.QueryRow(`DELETE FROM combat_effects WHERE id = (SELECT id FROM combat_effects WHERE lobby_id = $1 AND target_id = $2 AND kind = $3 AND source_id <> $4 ORDER BY id LIMIT 1) RETURNING origin`,
		lobbyID, targetID, kind, notFromSource).Scan(&origin)
	return err == nil, origin
}

// effectReason: the reason a roll gives for an effect it used up: what gave it, else the effect's own words.
func effectReason(origin, otherwise string) string {
	if origin != "" {
		return origin
	}
	return otherwise
}

// expireCombatEffectsOf ends the effects a creature caused, at the start of its turn. The exceptions have
// their own lifetimes: recurring_damage and attached last while their gate (the grapple or the attach)
// lasts, and their owner removes them when the gate ends (monster_recurring_damage_2024.go).
func expireCombatEffectsOf(lobbyID, sourceID int) {
	if db == nil {
		return
	}
	// a kind its owner ends (combatEffectLives) and a condition's lasting effects (gate_condition) outlive a turn boundary
	db.Exec(`DELETE FROM combat_effects WHERE lobby_id = $1 AND source_id = $2 AND kind <> ALL($3) AND gate_condition = '' AND ends = ''`, lobbyID, sourceID, pq.Array(ownedCombatEffectKinds()))
	db.Exec(`DELETE FROM combat_effects WHERE lobby_id = $1 AND target_id = $2 AND ends = 'target_start'`, lobbyID, sourceID) // "until the start of its next turn" (Shocking Grasp)
	endConditionsFromSource(lobbyID, fmt.Sprintf("Stunning Strike #%d", sourceID))                                            // Stunned until the start of the Monk's next turn
}

// expireCombatEffectsAtTurnEnd ends the effects that last to the end of this creature's next turn (as source or as target), and makes the ones named
// during this turn ("_next") last to the end of its next one (a turn-end hook, turn_advance_2024.go).
func expireCombatEffectsAtTurnEnd(lobbyID, id int) {
	if db == nil || id == 0 {
		return
	}
	db.Exec(`DELETE FROM combat_effects WHERE lobby_id = $1 AND ((source_id = $2 AND ends = 'source_end') OR (target_id = $2 AND ends = 'target_end'))`, lobbyID, id)
	db.Exec(`UPDATE combat_effects SET ends = 'source_end' WHERE lobby_id = $1 AND source_id = $2 AND ends = 'source_end_next'`, lobbyID, id)
	db.Exec(`UPDATE combat_effects SET ends = 'target_end' WHERE lobby_id = $1 AND target_id = $2 AND ends = 'target_end_next'`, lobbyID, id)
}

func clearCombatEffectsIn(ex execer, lobbyID int) error {
	_, err := ex.Exec(`DELETE FROM combat_effects WHERE lobby_id = $1`, lobbyID)
	return err
}

// combatEffectNames are the effect names everyone can see on a creature.
func combatEffectNames(lobbyID, targetID int) []string {
	var out []string
	for _, e := range combatEffectsOn(lobbyID, targetID) {
		out = append(out, e.Kind)
	}
	return out
}

// combatEffectViews are the effects with their meaning, for the GM.
func combatEffectViews(lobbyID, targetID int) []map[string]interface{} {
	var out []map[string]interface{}
	for _, e := range combatEffectsOn(lobbyID, targetID) {
		out = append(out, map[string]interface{}{"effect": e.Kind, "text": e.Text, "caused_by": e.SourceID})
	}
	return out
}

// monsterIDsByKeyOrName finds the combat ids of monsters that match a name or key given by the GM. A blank name matches none (it began every
// name, so a request that named no monster acted as one: I-ALDENQA-INV-1).
func monsterIDsByKeyOrName(lobbyID int, monster string) []int {
	var out []int
	for _, r := range monsterNameRanks(lobbyID, monster) {
		out = append(out, r...)
	}
	return out
}

// monsterNameRanks: the monsters a name matches, best rank first (F208, below). "#-3" is one rank of that one monster.
func monsterNameRanks(lobbyID int, monster string) [][]int {
	if strings.TrimSpace(monster) == "" {
		return nil
	}
	if n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(monster), "#")); err == nil && strings.HasPrefix(strings.TrimSpace(monster), "#") {
		for _, c := range combatEntries(lobbyID) { // "#-3": one particular monster of the fight, by its combat id (every caller reads it)
			if m, _ := c["is_monster"].(bool); m && asInt(c["id"]) == n {
				return [][]int{{n}}
			}
		}
		return nil
	}
	// F208: the best match first: the exact name, then the monster kind, then numbered copies ("Bandit 2"), then other names that begin
	// with it ("Bandit Captain"); before, the turn order decided and "Bandit" could be the Bandit Captain
	var ranked [4][]int
	key := strings.ToLower(strings.ReplaceAll(monster, " ", "-"))
	for _, c := range combatEntries(lobbyID) {
		if m, _ := c["is_monster"].(bool); !m {
			continue
		}
		name := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(sprintAny(c["name"])), " ", "-"))
		mk := strings.ToLower(sprintAny(c["monster_key"]))
		id := asInt(c["id"])
		switch {
		case key == name:
			ranked[0] = append(ranked[0], id)
		case key == mk:
			ranked[1] = append(ranked[1], id)
		case strings.HasPrefix(name, key+"-") && strings.Trim(name[len(key)+1:], "0123456789") == "":
			ranked[2] = append(ranked[2], id)
		case strings.HasPrefix(name, key):
			ranked[3] = append(ranked[3], id)
		}
	}
	return ranked[:]
}

// ambiguousMonsterName: the monsters with Hit Points a GM's name could mean, when it means more than one (nil when it means one or
// none). The owner's decision (one-owner map #13, Dec 3 2026): "#-3", or a name exactly one monster has, is that monster; otherwise
// the best rank of monsterIDsByKeyOrName that holds a living monster must hold just one. "Bandit" with Bandit 1 and Bandit 2 alive is
// ambiguous; "Bandit" with a monster named Bandit and a Bandit Captain is the Bandit. Every route that takes a monster's name from the
// GM refuses an ambiguous one before it changes anything (refuseAmbiguousMonster).
func ambiguousMonsterName(lobbyID int, name string) []map[string]interface{} {
	alive := livingMonsterIDs(lobbyID)
	for _, rank := range monsterNameRanks(lobbyID, name) {
		var live []int
		for _, id := range rank {
			if alive[id] {
				live = append(live, id)
			}
		}
		switch len(live) {
		case 0:
			continue
		case 1:
			return nil
		}
		out := []map[string]interface{}{}
		for _, id := range live {
			out = append(out, map[string]interface{}{"id": id, "ref": fmt.Sprintf("#%d", id), "name": monsterName(lobbyID, id)})
		}
		return out
	}
	return nil
}

// refuseAmbiguousMonster answers 409 ambiguous_monster when name means more than one living monster (ambiguousMonsterName): the reply
// lists them (matches: id, ref, name). It reports whether it refused.
func refuseAmbiguousMonster(w http.ResponseWriter, lobbyID int, name string, extra map[string]interface{}) bool {
	m := ambiguousMonsterName(lobbyID, name)
	if m == nil {
		return false
	}
	reply := map[string]interface{}{"success": false, "error": "ambiguous_monster", "message": ambiguousMonsterMessage(name, m), "matches": m}
	for k, v := range extra {
		reply[k] = v
	}
	writeJSONStatus(w, http.StatusConflict, reply)
	return true
}

// ambiguousMonsterMessage says which monsters a name could mean and how to name one.
func ambiguousMonsterMessage(name string, m []map[string]interface{}) string {
	var names []string
	for _, x := range m {
		names = append(names, fmt.Sprintf("%v (%v)", x["name"], x["ref"]))
	}
	return fmt.Sprintf("%q could mean more than one monster: %s. Name one exactly, or by its combat id (%v). Nothing was changed.",
		name, strings.Join(names, ", "), m[0]["ref"])
}

func combatEntries(lobbyID int) []map[string]interface{} {
	if db == nil {
		return nil
	}
	var raw []byte
	if db.QueryRow(`SELECT turn_order FROM combat_state WHERE lobby_id = $1`, lobbyID).Scan(&raw) != nil {
		return nil
	}
	var entries []map[string]interface{}
	json.Unmarshal(raw, &entries)
	return entries
}

func sprintAny(v interface{}) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// pushToken moves the target's token up to feet feet straight away from the pusher on the encounter's battle map (forceToken,
// creature_movement_2024.go). It returns how many feet it moved and whether there was a map with both tokens.
func pushToken(lobbyID, pusherID, targetID, feet int) (int, bool) {
	return forceToken(lobbyID, pusherID, targetID, feet, false)
}

// Damage riders: extra damage of another type that an attack carries (Radiant Strikes and Divine Smite are Radiant,
// Primal Strike is Cold, Fire, Lightning or Thunder). They are part of the damage total of the attack roll code; against a
// monster they are split off so the monster's resistances and immunities apply to each type on its own.
var riderDamage sync.Map // character id -> map[type]amount

func addRider(charID int, dtype string, amount int) {
	if amount <= 0 {
		return
	}
	m := map[string]int{}
	if v, ok := riderDamage.Load(charID); ok {
		for k, n := range v.(map[string]int) {
			m[k] = n
		}
	}
	m[strings.ToLower(dtype)] += amount
	riderDamage.Store(charID, m)
}

func takeRiders(charID int) map[string]int {
	v, ok := riderDamage.LoadAndDelete(charID)
	if !ok {
		return nil
	}
	return v.(map[string]int)
}

// adjustRiders applies a monster's resistances to each rider and says what they did.
func adjustRiders(at monsterAt, riders map[string]int) (int, string, map[string]int) {
	total := 0
	amounts := make(map[string]int, len(riders)+2)
	var parts []string
	for dtype, amount := range riders {
		d, how := monsterDefendedDamage(at, dtype, amount) // the monster defense owner (monster_hp_2024.go)
		amounts[dtype] = d
		total += d
		switch how {
		case "immune":
			absorbs := false
			if amount > 0 { // an absorption trait turns the rider's damage into Hit Points, unless the form forbids regaining them
				heals, aerr := absorptionHealsHP(db, at.Key, dtype)
				absorbs = aerr == nil && heals // an unreadable catalog answers "not absorbed" (never a silent regain)
			}
			if absorbs {
				total -= amount // negative: the caller's hp -= total heals; the caller caps at the maximum
				parts = append(parts, fmt.Sprintf("it absorbs the extra %d %s damage and regains that many Hit Points", amount, dtype))
				break
			}
			parts = append(parts, fmt.Sprintf("immune to the extra %s damage", dtype))
		case "resistant":
			parts = append(parts, fmt.Sprintf("%d extra %s damage (it resists)", d, dtype))
		default:
			parts = append(parts, fmt.Sprintf("%d extra %s damage", d, dtype))
		}
	}
	if len(parts) == 0 {
		return 0, "", amounts
	}
	return total, " Plus " + strings.Join(parts, ", ") + ".", amounts
}
