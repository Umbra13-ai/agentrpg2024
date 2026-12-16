package main

// GM commands on the rules of the SRD 5.2.1:
//	counterspell       the caster of the spell makes a Constitution save; on a failure the spell fails and its slot isn't expended
//	hurl-through-hell  Fiend Warlock 14: a Charisma save, 8d10 Psychic (not a Fiend), Incapacitated until the end of the Warlock's next turn
//	grapple, shove     Unarmed Strike options: the target makes a Strength or Dexterity save (its choice) against 8 + Strength + PB
//	escape-grapple     a Strength (Athletics) or Dexterity (Acrobatics) check against the grapple's escape DC (monsters; characters
//	                   use POST /api/conditions/escape)
//	release-grapple    the grappler lets go (no action required)
//	suffocation        out of breath: 1 Exhaustion level at the end of each of its turns; all of it goes when it can breathe again

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// creatureStats returns a creature's Strength and Dexterity scores, Proficiency Bonus, size and whether it is a Fiend.
func creatureStats(lobbyID, id int) (str, dex, pb int, size string, fiend bool) {
	if id > 0 {
		var level int
		var species string
		db.QueryRow(`SELECT str, dex, level, COALESCE(species,'') FROM characters WHERE id = $1`, id).Scan(&str, &dex, &level, &species)
		return str, dex, game.ProficiencyBonus(level), getSpeciesSize(species), false
	}
	key := monsterKeyOfCombatant(lobbyID, id)
	var mtype string
	monsterQueryRow(`SELECT COALESCE(str,10), COALESCE(dex,10), COALESCE(proficiency_bonus,2), COALESCE(size,'Medium'), COALESCE(type,'') FROM monsters WHERE slug = $1`, key).
		Scan(&str, &dex, &pb, &size, &mtype)
	if pb == 0 {
		pb = 2
	}
	// a reduced score reads less (ability_owner_2024.go: its open reductions)
	str, dex = creatureAbilityScore(lobbyID, id, "str"), creatureAbilityScore(lobbyID, id, "dex")
	return str, dex, pb, size, strings.Contains(strings.ToLower(mtype), "fiend")
}

// tooBigToGrab: a grapple or shove works only on a target no more than one size larger.
func tooBigToGrab(attackerSize, targetSize string) bool {
	a, okA := sizeOrder[strings.ToLower(attackerSize)]
	t, okT := sizeOrder[strings.ToLower(targetSize)]
	return okA && okT && t > a+1
}

// unarmedOptionSave: the target of a grapple or shove picks the better of its Strength and Dexterity saves.
func unarmedOptionSave(lobbyID, id, dc int) game.SaveResult {
	if savePeek(lobbyID, id, "dex") > savePeek(lobbyID, id, "str") {
		return creatureSave(lobbyID, id, "dex", dc)
	}
	return creatureSave(lobbyID, id, "str", dc)
}

// savePeek: how good a creature's saving throw looks before it rolls, as a sensible target compares them (an automatic failure
// is the worst, Advantage and Disadvantage count as 5). Nothing is used up: a Staggering Blow is left for the real save.
func savePeek(lobbyID, id int, short string) int {
	s := (&saveCtx{lobby: lobbyID, saver: id, ability: short, peek: true}).gather()
	switch {
	case s.AutoSucceed != "":
		return 100
	case s.AutoFail != "":
		return -100
	case s.HasAdvantage():
		return s.Modifier() + 5
	case s.HasDisadvantage():
		return s.Modifier() - 5
	}
	return s.Modifier()
}

func grappleSource(attackerID int) string { return fmt.Sprintf("Grapple #%d", attackerID) }

// @Summary Grapple (Unarmed Strike)
// @Description The attacker uses an Unarmed Strike to grapple a creature within 5 feet that is no more than one size larger. The target makes a Strength or Dexterity saving throw (the better one) against 8 + the attacker's Strength modifier + Proficiency Bonus; on a failure it has the Grappled condition, and the same DC is its escape DC (Strength (Athletics) or Dexterity (Acrobatics) check as an action). Ids: characters, or negative monster ids. Player's side: a character grapples with the grapple action (POST /api/action {"action": "grapple", "target_id": -1}); this route is for a monster grappling, or the GM acting for a character.
// @Tags GM
// @Body Grappler and target
// @Router /gm/grapple [post]
func handleGMGrapple2024(w http.ResponseWriter, r *http.Request) {
	unarmedOption(w, r, "grapple")
}

// @Summary Shove (Unarmed Strike)
// @Description The attacker uses an Unarmed Strike to shove a creature within 5 feet that is no more than one size larger. The target makes a Strength or Dexterity saving throw (the better one) against 8 + the attacker's Strength modifier + Proficiency Bonus; on a failure it is pushed 5 feet away (effect=push, moved on the battle map) or has the Prone condition (effect=prone). Player's side: a character shoves with the shove action (POST /api/action {"action": "shove", "target_id": -1}); this route is for a monster shoving, or the GM acting for a character.
// @Tags GM
// @Body Attacker, target and push or prone
// @Router /gm/shove [post]
func handleGMShove2024(w http.ResponseWriter, r *http.Request) {
	unarmedOption(w, r, "shove")
}

func unarmedOption(w http.ResponseWriter, r *http.Request, kind string) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		AttackerID int    `json:"attacker_id"` // the grappler or shover: a character's id, or a monster's negative id
		TargetID   int    `json:"target_id"`
		Effect     string `json:"effect"` // shove: push (5 feet away) or prone
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	if req.AttackerID == 0 || req.TargetID == 0 || req.AttackerID == req.TargetID {
		dmBadRequest(w, "ids_required", "Send attacker_id and target_id (characters, or negative monster ids).")
		return
	}
	effect := strings.ToLower(req.Effect)
	if kind == "shove" && effect != "push" && effect != "prone" {
		dmBadRequest(w, "effect_required", "effect must be push (5 feet away) or prone.")
		return
	}
	result, _, out := resolveUnarmedOption(lobby, req.AttackerID, req.TargetID, kind, effect) // shared with the player actions (F180, items_c6_2024.go)
	if out == nil {
		writeJSONStatus(w, 200, map[string]interface{}{"success": false, "result": result.String()})
		return
	}
	recordGMAction(db, lobby, kind, result.String(), result.String())
	writeJSONStatus(w, 200, out)
}

// distanceOrZero is creatureDistance, 0 when it isn't known (the sight helpers' unknown distance).
func distanceOrZero(lobbyID, a, b int) int {
	d, _ := creatureDistance(lobbyID, a, b)
	return d
}

// creatureDistance is the distance between two tokens on the battle map (known is false without one).
func creatureDistance(lobbyID, a, b int) (int, bool) {
	m, ok := activeEncounterMap(lobbyID)
	if !ok {
		return 0, false
	}
	ta, okA := m.token(a)
	tb, okB := m.token(b)
	if !okA || !okB {
		return 0, false
	}
	return tokenDistanceFeet(ta, tb), true
}

// @Summary Escape a grapple
// @Description The Grappled creature uses its action for a Strength (Athletics) or Dexterity (Acrobatics) check against the escape DC (the better of the two is used). Meant for monsters; a player's character uses POST /api/action {"action": "escape"}.
// @Tags GM
// @Body The Grappled creature
// @Router /gm/escape-grapple [post]
func handleGMEscapeGrapple2024(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		TargetID    int `json:"target_id"`
		CharacterID int `json:"character_id"`
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	if req.TargetID == 0 {
		req.TargetID = req.CharacterID
	}
	var rec *conditionRecord
	for _, c := range loadConditionRecords(lobby, req.TargetID) {
		if c.Condition == "grappled" {
			cc := c
			rec = &cc
			break
		}
	}
	if rec == nil {
		writeJSONStatus(w, 404, map[string]interface{}{"error": "not_grappled", "message": "That creature isn't Grappled."})
		return
	}
	dc := 10
	if len(rec.Escapes) > 0 && rec.Escapes[0].DC > 0 {
		dc = rec.Escapes[0].DC
	}
	// The escape is a Strength (Athletics) or Dexterity (Acrobatics) check, the better of the two. A character's bonus is checkBonus's (code
	// review R17: this route gave a character no proficiency) with Reliable Talent; a monster's is its stat block's listed skill, less what a
	// reduction took; a companion's its better modifier. The roll is the check owner's, with the skill chosen and the after-roll stage.
	ability, skill, reliable := "str", "athletics", false
	var bonus int
	switch {
	case req.TargetID > 0 && !isCompanionCombatID(req.TargetID):
		ath, _ := characterCheckBonus(req.TargetID, "athletics")
		acr, _ := characterCheckBonus(req.TargetID, "acrobatics")
		best := ath
		if acr.Bonus > ath.Bonus {
			best = acr
		}
		ability, skill, bonus, reliable = best.Ability, best.Skill, best.Bonus, best.Reliable
	default:
		str, dex, _, _, _ := creatureStats(lobby, req.TargetID)
		bonus = game.Modifier(str)
		if b := game.Modifier(dex); b > bonus {
			ability, skill, bonus = "dex", "acrobatics", b
		}
		if req.TargetID < 0 {
			for sk, ab := range map[string]string{"athletics": "str", "acrobatics": "dex"} { // a listed skill, less what a reduction took
				if m := monsterCheckBonus(lobby, req.TargetID, sk, ab); m > bonus {
					ability, skill, bonus = ab, sk, m
				}
			}
		}
	}
	// What gives the check Advantage or Disadvantage has one owner (check_2024.go): Poisoned, Frightened, riders, Sunlight Sensitivity, the
	// holder's own words (the Mimic), Large Form, Powerful Build
	res := checkCtx{lobby: lobby, who: req.TargetID, ability: ability, skill: skill, escape: true, holder: rec.SourceID}.
		rollWith(checkAfter{Bonus: bonus, DC: dc, Reliable: reliable})
	bonus -= res.Penalty // Exhaustion (-2 per level, any kind of creature) and a die subtracted from the check
	total, dice := res.Total, res.dice()
	name := creatureName(lobby, req.TargetID)
	result := fmt.Sprintf("%s tries to escape: %d (%s + %d) vs DC %d, ", name, total, dice, bonus, dc)
	if total >= dc {
		deleteConditionRecord(lobby, req.TargetID, rec.ID)
		result += "success. The Grappled condition ends."
	} else {
		result += "failure."
	}
	recordGMAction(db, lobby, "escape_grapple", result, result)
	writeJSONStatus(w, 200, map[string]interface{}{"success": total >= dc, "result": result})
}

// monsterCheckBonus: a monster's or a companion's bonus to an ability check with a skill: the skill's bonus in its stat block, less
// what a reduction of the ability took (monsterAbilityShift), or else the (reduced) ability's modifier. The one reading for Hide,
// escaping a grapple and any other check a monster makes with a skill.
func monsterCheckBonus(lobby, id int, skill, ability string) int {
	key := monsterKeyOfCombatant(lobby, id)
	if isCompanionCombatID(id) {
		if c, ok := loadCompanion(id - companionIDBase); ok {
			key = c.Form
		}
	}
	if m := monsterSkillBonus(key, skill); m > -99 {
		return m + monsterAbilityShift(lobby, id, ability)
	}
	return game.Modifier(creatureAbilityScore(lobby, id, ability))
}

// monsterSkillBonus reads the best of the given skills from a monster's stat block ("Athletics +5"); -99 when none is listed. The one
// parser of a stat block's skills (monsterCheckBonus, a Wild Shape form's: wildShapeBeastMod).
func monsterSkillBonus(slug string, skills ...string) int {
	var raw string
	monsterQueryRow(`SELECT COALESCE(skills::text,'') FROM monsters WHERE slug = $1`, slug).Scan(&raw)
	best := -99
	l := strings.ToLower(raw)
	for _, s := range skills {
		if i := strings.Index(l, s); i >= 0 {
			var n int
			rest := strings.TrimLeft(l[i+len(s):], "\": ")
			if _, err := fmt.Sscanf(rest, "%d", &n); err == nil && n > best {
				best = n
			}
		}
	}
	return best
}

// @Summary Release a grapple
// @Description The grappler releases the target at any time (no action required).
// @Tags GM
// @Body Grappler and target
// @Router /gm/release-grapple [post]
func handleGMReleaseGrapple2024(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		GrapplerID int `json:"grappler_id"` // the creature holding the grapple
		TargetID   int `json:"target_id"`
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	if req.TargetID == 0 || len(removeConditionsWhere(lobby, req.TargetID, func(r conditionRecord) bool { return grappledBy(r, req.GrapplerID) })) == 0 {
		writeJSONStatus(w, 404, map[string]interface{}{"error": "no_such_grapple", "message": "That creature doesn't grapple the target."})
		return
	}
	result := fmt.Sprintf("%s releases %s.", creatureName(lobby, req.GrapplerID), creatureName(lobby, req.TargetID))
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "result": result})
}

// @Summary Counterspell
// @Description Reaction, when the caster sees a creature within 60 feet casting a spell with Verbal, Somatic or Material components, using a level 3+ slot (slot_level, default 3). The creature makes a Constitution saving throw against the counterspeller's spell save DC. On a failure the spell dissipates with no effect, the action, Bonus Action or Reaction used to cast it is wasted, and a spell slot it used isn't expended.
// @Tags GM
// @Body The counterspelling character and the creature casting the spell
// @Router /gm/counterspell [post]
func handleGMCounterspell2024(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		CasterID  int `json:"caster_id"`
		TargetID  int `json:"target_id"`
		SlotLevel int `json:"slot_level"` // the level of the slot spent (3 to 9, default 3)
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	if req.CasterID <= 0 || req.TargetID == 0 {
		dmBadRequest(w, "ids_required", "Send caster_id (the character casting Counterspell) and target_id (the creature casting the spell).")
		return
	}
	if req.SlotLevel == 0 {
		req.SlotLevel = 3
	}
	if req.SlotLevel < 3 || req.SlotLevel > 9 {
		dmBadRequest(w, "invalid_slot", "Counterspell uses a spell slot of level 3 to 9.")
		return
	}
	var name, class string
	var level int
	var reactionUsed bool
	db.QueryRow(`SELECT name, class, level, COALESCE(reaction_used,false) FROM characters WHERE id = $1`, req.CasterID).Scan(&name, &class, &level, &reactionUsed)
	reactionUsed = reactionUsed || reactionBlocked(req.CasterID) != "" // the Reaction owner: conditions too
	if reactionUsed {
		writeJSONStatus(w, 409, map[string]interface{}{"error": "reaction_used", "message": name + " has already used their Reaction this round."})
		return
	}
	if d, known := creatureDistance(lobby, req.CasterID, req.TargetID); known && d > 60 {
		writeJSONStatus(w, 200, map[string]interface{}{"success": false, "message": fmt.Sprintf("The caster is %d feet away; Counterspell reaches 60 feet.", d)})
		return
	}
	if !spendSlot(req.CasterID, class, level, req.SlotLevel) {
		writeJSONStatus(w, 409, map[string]interface{}{"error": "no_spell_slot", "message": fmt.Sprintf("%s has no level %d spell slot left.", name, req.SlotLevel)})
		return
	}
	spendReaction(req.CasterID)
	dc := spellSaveDCOf(req.CasterID)
	tName := creatureName(lobby, req.TargetID)
	sv := creatureSave(lobby, req.TargetID, "con", dc)
	saved, total := sv.Success, sv.Total
	result := fmt.Sprintf("%s casts Counterspell (level %d slot). %s: ", name, req.SlotLevel, sv.Line(tName))
	if saved {
		result += "the spell is cast normally."
	} else {
		result += "the spell dissipates with no effect, and the action, Bonus Action or Reaction used to cast it is wasted. If that spell was cast with a spell slot, the slot isn't expended."
	}
	recordGMAction(db, lobby, "counterspell", result, result)
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "countered": !saved, "save": total, "dc": dc, "result": result})
}

// pactSlotLevel is the level of a Warlock's Pact Magic slots (Warlock Features table: level 1 at 1, ... level 5 from 9).
func pactSlotLevel(level int) int {
	n := (level + 1) / 2
	if n > 5 {
		n = 5
	}
	if n < 1 {
		n = 1
	}
	return n
}

// @Summary Fiend Warlock Hurl Through Hell (level 14)
// @Description Once per turn when the Warlock hits a creature with an attack roll. The target makes a Charisma saving throw against the spell save DC; on a failure it disappears and hurtles through the Lower Planes: 8d10 Psychic damage if it isn't a Fiend, and the Incapacitated condition until the end of the Warlock's next turn, when it returns. Once per Long Rest, unless the Warlock expends a Pact Magic spell slot (use_pact_slot=true). Player's side: there is no request of its own; the player asks for it in a declare or the party chat, naming the feature, and you apply it here (the server checks and spends the use).
// @Tags GM
// @Body The Warlock and the creature hit
// @Router /gm/hurl-through-hell [post]
func handleGMHurlThroughHell2024(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		CharacterID int  `json:"character_id"`
		TargetID    int  `json:"target_id"`
		UsePactSlot bool `json:"use_pact_slot"` // true: expend a Pact Magic slot when the once-per-Long-Rest use is spent
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	var name, class, subclass string
	var level int
	var used bool
	db.QueryRow(`SELECT name, class, COALESCE(subclass,''), level, COALESCE(hurl_through_hell_used,false) FROM characters WHERE id = $1`, req.CharacterID).
		Scan(&name, &class, &subclass, &level, &used)
	if !strings.EqualFold(class, "warlock") || !strings.EqualFold(subclass, "fiend") || level < 14 {
		dmBadRequest(w, "not_available", "Hurl Through Hell needs a Fiend Patron Warlock of level 14 or higher.")
		return
	}
	note := ""
	if used || !claimRestUse(req.CharacterID, "hurl_through_hell_used") { // the rest-use owner (resources_2024.go)
		if !req.UsePactSlot {
			writeJSONStatus(w, 409, map[string]interface{}{"error": "already_used", "message": name + " has used Hurl Through Hell since the last Long Rest. Send use_pact_slot=true to expend a Pact Magic slot instead."})
			return
		}
		if !spendSlot(req.CharacterID, class, level, pactSlotLevel(level)) {
			writeJSONStatus(w, 409, map[string]interface{}{"error": "no_pact_slot", "message": name + " has no Pact Magic slot left."})
			return
		}
		note = " (a Pact Magic slot is expended)"
	}
	dc := spellSaveDCOf(req.CharacterID)
	tName := creatureName(lobby, req.TargetID)
	_, _, _, _, fiend := creatureStats(lobby, req.TargetID)
	sv := creatureSave(lobby, req.TargetID, "cha", dc)
	result := fmt.Sprintf("%s uses Hurl Through Hell%s. %s: ", name, note, sv.Line(tName))
	if sv.Success {
		result += "nothing happens."
	} else {
		result += "it disappears and hurtles through a nightmare landscape"
		if fiend {
			result += " (a Fiend takes no damage)"
		} else {
			result += "; " + damageAny(lobby, req.TargetID, game.RollDamage("8d10", false), "psychic")
		}
		applyCondition(lobby, req.TargetID, "incapacitated", "Hurl Through Hell", 1, "", 0)
		result += ". It has the Incapacitated condition until the end of " + name + "'s next turn, when it returns to its space or the nearest unoccupied space."
	}
	recordGMAction(db, lobby, "hurl_through_hell", result, result)
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "result": result})
}

// @Summary Suffocation
// @Description A creature can hold its breath for 1 + its Constitution modifier minutes (minimum 30 seconds) before suffocation begins (action=hold reports it). When it runs out of breath or is choking, it gains 1 Exhaustion level at the end of each of its turns (action=turn). When it can breathe again it removes all levels of Exhaustion it gained from suffocating (action=breathe).
// @Tags GM
// @Body hold, turn or breathe; underwater: a creature with Water Breathing breathes
// @Router /gm/suffocation [post]
func handleGMSuffocation2024(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		CharacterID int    `json:"character_id"`
		Action      string `json:"action"`     // hold (default: how long it can hold its breath), turn (a turn without air) or breathe (it can breathe again)
		Underwater  bool   `json:"underwater"` // the creature is underwater (Water Breathing lets it breathe; spells_more_2024.go)
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	var name string
	var con, gained int
	if err := db.QueryRow(`SELECT name, con, COALESCE(suffocation_levels,0) FROM characters WHERE id = $1`, req.CharacterID).Scan(&name, &con, &gained); err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		dmBadRequest(w, "character_not_found", "Send character_id.")
		return
	}
	var result string
	switch strings.ToLower(req.Action) {
	case "hold", "":
		mins := 1 + game.Modifier(con)
		if mins < 1 {
			result = name + " can hold their breath for 30 seconds (5 rounds)."
		} else {
			result = fmt.Sprintf("%s can hold their breath for %d minutes (%d rounds).", name, mins, mins*10)
		}
	case "turn", "tick":
		if waterBreathing(req.CharacterID) && (req.Underwater || isUnderwaterCombat(lobby)) {
			result = name + " breathes underwater (Water Breathing): no suffocation."
			break
		}
		db.Exec(`UPDATE characters SET suffocation_levels = COALESCE(suffocation_levels,0) + 1 WHERE id = $1`, req.CharacterID)
		result = fmt.Sprintf("%s is out of breath and gains 1 Exhaustion level. %s", name, addExhaustion(req.CharacterID, 1))
	case "breathe", "end":
		db.Exec(`UPDATE characters SET suffocation_levels = 0 WHERE id = $1`, req.CharacterID)
		result = fmt.Sprintf("%s can breathe again and removes the %d Exhaustion levels gained from suffocating. %s", name, gained, addExhaustion(req.CharacterID, -gained))
	default:
		dmBadRequest(w, "invalid_action", "action must be hold, turn or breathe.")
		return
	}
	recordGMAction(db, lobby, "suffocation", result, result)
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "result": result})
}
