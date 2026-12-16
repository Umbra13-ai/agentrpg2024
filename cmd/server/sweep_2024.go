package main

// Player commands on the rules of the SRD 5.2.1:
//	POST /api/characters/breath-weapon      Dragonborn: replaces one attack; a 15-foot Cone or a 30-foot Line (shape: cone|line);
//	                                        Dexterity save (DC 8 + Constitution modifier + PB), 1d10 (2d10 at 5, 3d10 at 11, 4d10 at 17),
//	                                        half on a success; Proficiency Bonus uses per Long Rest
//	POST /api/characters/wholeness-of-body  Warrior of the Open Hand 6: a Bonus Action, Martial Arts die + Wisdom modifier Hit Points,
//	                                        Wisdom-modifier uses per Long Rest
//	POST /api/characters/holy-nimbus        Oath of Devotion 20: a Bonus Action, 10 minutes: enemies that start their turn in the aura
//	                                        take Radiant damage equal to the Charisma modifier + PB; once per Long Rest or a level 5 slot
//	POST /api/characters/one-with-shadows   Eldritch Invocation: in Dim Light or Darkness, cast Invisibility on yourself without a slot
//	POST /api/campaigns/{id}/gm/superior-hunters-defense   Hunter 15: a Reaction when the Ranger takes damage: Resistance to that damage
// Hunter's Defensive Tactics (2024): Escape the Horde (Opportunity Attacks have Disadvantage against you) and Multiattack Defense (after
// a creature hits you, its other attack rolls against you this turn have Disadvantage) are applied to monster attacks.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

var draconicDamage = map[string]string{"black": "acid", "blue": "lightning", "brass": "fire", "bronze": "lightning", "copper": "acid",
	"gold": "fire", "green": "poison", "red": "fire", "silver": "cold", "white": "cold"}

// @Summary Dragonborn Breath Weapon
// @Description Players: POST /api/action {"action": "breath_weapon"} (the same act, by the same rules); called by a character's own player this request is an alias (its reply names moved_to), and the GM keeps it. When you take the Attack action, you can replace one of your attacks with an exhalation of magical energy in either a 15-foot Cone or a 30-foot Line that is 5 feet wide (shape: cone or line). Each creature in the area (target_ids) makes a Dexterity saving throw (DC 8 + Constitution modifier + Proficiency Bonus): 1d10 damage of your Draconic Ancestry type on a failure (2d10 at level 5, 3d10 at 11, 4d10 at 17), half on a success. Proficiency Bonus uses per Long Rest.
// @Tags Characters
// @Body Breath Weapon
// @Router /characters/breath-weapon [post]
func handleBreathWeapon2024(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		CharacterID int    `json:"character_id"`
		TargetIDs   []int  `json:"target_ids"`
		Shape       string `json:"shape"` // cone (15 feet) or line (30 feet long, 5 feet wide)
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	if _, ok := requireCharacterOwner(w, r, req.CharacterID, "use its Breath Weapon"); !ok { // campaign_access_2024.go
		return
	}
	var name, species string
	var level, con, lobby int
	var originRaw []byte
	var ancestryCol *string
	db.QueryRow(`SELECT name, COALESCE(species,''), level, con, COALESCE(lobby_id,0), COALESCE(origin,'{}'), draconic_ancestry FROM characters WHERE id = $1`, req.CharacterID).
		Scan(&name, &species, &level, &con, &lobby, &originRaw, &ancestryCol)
	if ref := actionRefusal("breath_weapon", req.CharacterID); ref != nil { // who may: the action table's Who and While (action_types_2024.go)
		writeJSONStatus(w, http.StatusBadRequest, ref.reply())
		return
	}
	ancestry := ""
	if rec, ok := loadOriginRecord(originRaw); ok {
		ancestry = strings.ToLower(rec.Species.Choices["ancestry"])
	}
	if ancestry == "" && ancestryCol != nil {
		ancestry = strings.ToLower(*ancestryCol)
	}
	dtype := draconicDamage[ancestry]
	if dtype == "" {
		dtype = "fire"
	}
	shape := strings.ToLower(req.Shape)
	if shape != "line" {
		shape = "cone"
	}
	if used, max := breathWeaponUses(req.CharacterID, level); used >= max {
		writeJSONStatus(w, 409, map[string]interface{}{"error": "no_uses_left", "message": fmt.Sprintf("%s has used all %d Breath Weapon uses; they return on a Long Rest.", name, max)})
		return
	}
	_, inCombat, _ := isCharacterInCombat(req.CharacterID)
	if inCombat {
		if ok, _, msg := checkActionEconomy(req.CharacterID, "attack", 0); !ok {
			writeJSONStatus(w, 409, map[string]interface{}{"error": "resource_exhausted", "message": msg + " (Breath Weapon replaces one attack of the Attack action.)"})
			return
		}
	}
	size := 15
	if shape == "line" {
		size = 30
	}
	targets := req.TargetIDs
	if len(targets) == 0 { // the creatures in the area, before a use or the attack is spent (target_rule_2024.go)
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "target_required",
			"message": "Breath Weapon acts on the creatures in its area: name them in target_ids (a monster's negative id, a character's id). Nothing was spent."})
		return
	}
	note := ""
	if len(targets) > 0 {
		targets, note = areaFilter(lobby, req.CharacterID, SRDSpell{Name: "Breath Weapon", AoEShape: shape, AoESize: size}, targets)
	}
	if !spendBreathWeapon(req.CharacterID, level) { // claimed before it acts (D8)
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "no_uses_left", "message": "Breath Weapon has no uses left until a Long Rest. Nothing was rolled."})
		return
	}
	if inCombat {
		consumeAttackAction(req.CharacterID)
	}
	dc := featureSaveDC(req.CharacterID, "con")
	dmg := game.RollDamage(getBreathWeaponDamageDice(level), false)
	var lines []string
	for _, id := range targets {
		tn := creatureName(lobby, id)
		sv := creatureSave(lobby, id, "dex", dc)
		d, _ := saveDamageFor(lobby, id, "dex", dmg, sv.Success, true)
		lines = append(lines, fmt.Sprintf("%s: %s.", sv.Line(tn), damageAny(lobby, id, d, dtype)))
	}
	result := fmt.Sprintf("%s exhales %s in a %d-foot %s (DC %d Dexterity save, %d %s damage, half on a success). %s%s", name, dtype, size,
		map[string]string{"cone": "Cone", "line": "Line 5 feet wide"}[shape], dc, dmg, dtype, strings.Join(lines, " "), note)
	if lobby != 0 {
		writeAction(db, lobby, req.CharacterID, "breath_weapon", "Breath Weapon", result)
	}
	used, max := breathWeaponUses(req.CharacterID, level)
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "result": playerText(result), "uses_left": max - used})
}

// @Summary Warrior of the Open Hand Wholeness of Body (level 6)
// @Description Players: POST /api/action {"action": "wholeness_of_body"} (the same act, by the same rules); called by a character's own player this request is an alias (its reply names moved_to), and the GM keeps it. As a Bonus Action, roll your Martial Arts die and regain that many Hit Points plus your Wisdom modifier (minimum 1). Uses: the Wisdom modifier (minimum once) per Long Rest.
// @Tags Characters
// @Body The Monk
// @Router /characters/wholeness-of-body [post]
func handleWholenessOfBody2024(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		CharacterID int `json:"character_id"`
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	if _, ok := requireCharacterOwner(w, r, req.CharacterID, "use this feature"); !ok { // campaign_access_2024.go
		return
	}
	var class, subclass string
	var level, wis int
	db.QueryRow(`SELECT class, COALESCE(subclass,''), level, wis FROM characters WHERE id = $1`, req.CharacterID).Scan(&class, &subclass, &level, &wis)
	if why := actionRefusal("wholeness_of_body", req.CharacterID).text(); why != "" { // the action table's Who (action_types_2024.go)
		dmBadRequest(w, "not_available", why)
		return
	}
	uses := game.Modifier(wis)
	if uses < 1 {
		uses = 1
	}
	// the use and the Bonus Action in one step (resources_2024.go; the cost is the action economy's, featureTurnCost)
	cost, refusal := featureTurnCost(req.CharacterID, "wholeness_of_body")
	if refusal != nil {
		writeJSONStatus(w, 409, map[string]interface{}{"error": refusal.Code, "message": refusal.Msg})
		return
	}
	_, counts, err := spendWithTurn(req.CharacterID, cost, func(s *spent) error {
		if s.Uses["wholeness_of_body"] >= uses {
			return &notEnough{"no_uses_left", 0}
		}
		s.Uses["wholeness_of_body"]++
		return nil
	})
	if r, refused := refusedSpend(err); refused {
		if r.Msg == "no_uses_left" {
			writeJSONStatus(w, 409, map[string]interface{}{"error": "no_uses_left", "message": fmt.Sprintf("All %d uses are spent; they return on a Long Rest.", uses)})
		} else {
			writeJSONStatus(w, 409, map[string]interface{}{"error": "resource_exhausted", "message": r.Msg})
		}
		return
	}
	if answerDBFailure(w, err, "the character") {
		return
	}
	spent := counts.Uses["wholeness_of_body"] - 1
	die := getMonkDie(level)
	roll := game.RollDamage("1"+strings.TrimPrefix(die, "1"), false)
	heal := roll + game.Modifier(wis)
	if heal < 1 {
		heal = 1
	}
	n, before, after := healCharacter(req.CharacterID, heal)
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "result": fmt.Sprintf("Wholeness of Body: %s regains %d Hit Points (%s %d + Wisdom; %d -> %d).", n, after-before, die, roll, before, after), "uses_left": uses - spent - 1})
}

// @Summary Oath of Devotion Holy Nimbus (level 20)
// @Description Players: POST /api/action {"action": "holy_nimbus"} (the same act, by the same rules); called by a character's own player this request is an alias (its reply names moved_to), and the GM keeps it. As a Bonus Action, imbue your Aura of Protection with holy power for 10 minutes: Advantage on saving throws forced by a Fiend or an Undead (Holy Ward), enemies that start their turn in the aura take Radiant damage equal to your Charisma modifier plus Proficiency Bonus, and the aura is filled with sunlight. Once per Long Rest, or expend a level 5 spell slot (use_slot=true).
// @Tags Characters
// @Body The Paladin
// @Router /characters/holy-nimbus [post]
func handleHolyNimbus2024(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		CharacterID int  `json:"character_id"`
		UseSlot     bool `json:"use_slot"` // true: spend a spell slot when the once-per-Long-Rest use is spent
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	if _, ok := requireCharacterOwner(w, r, req.CharacterID, "use this feature"); !ok { // campaign_access_2024.go
		return
	}
	var name, class, subclass string
	var level, lobby int
	db.QueryRow(`SELECT name, class, COALESCE(subclass,''), level, COALESCE(lobby_id,0) FROM characters WHERE id = $1`, req.CharacterID).Scan(&name, &class, &subclass, &level, &lobby)
	if why := actionRefusal("holy_nimbus", req.CharacterID).text(); why != "" { // the action table's Who (action_types_2024.go)
		dmBadRequest(w, "not_available", why)
		return
	}
	// once per Long Rest, or a level 5 spell slot, with the Bonus Action, in one step (resources_2024.go; featureTurnCost)
	cost, refusal := featureTurnCost(req.CharacterID, "holy_nimbus")
	if refusal != nil {
		writeJSONStatus(w, 409, map[string]interface{}{"error": refusal.Code, "message": refusal.Msg})
		return
	}
	slots := characterSpellSlots(req.CharacterID, class, level)
	note := ""
	_, _, err := spendWithTurn(req.CharacterID, cost, func(s *spent) error {
		if s.Uses["holy_nimbus"] == 0 {
			s.Uses["holy_nimbus"] = 1
			return nil
		}
		if !req.UseSlot {
			return &notEnough{"already_used", 0}
		}
		if spendSlotIn(s.Slots, 5, slots[5], "") != nil {
			return &notEnough{"no_spell_slot", 0}
		}
		note = " (a level 5 spell slot is expended)"
		return nil
	})
	if r, refused := refusedSpend(err); refused {
		switch r.Msg {
		case "already_used":
			writeJSONStatus(w, 409, map[string]interface{}{"error": "already_used", "message": "Holy Nimbus returns on a Long Rest; send use_slot=true to expend a level 5 spell slot instead."})
		case "no_spell_slot":
			writeJSONStatus(w, 409, map[string]interface{}{"error": "no_spell_slot", "message": "No level 5 spell slot left."})
		default:
			writeJSONStatus(w, 409, map[string]interface{}{"error": "resource_exhausted", "message": r.Msg})
		}
		return
	}
	if answerDBFailure(w, err, "the character") {
		return
	}
	addSpellEffect(lobby, req.CharacterID, req.CharacterID, "Holy Nimbus", "holy_nimbus", "", 100, "", 0)
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "result": fmt.Sprintf("%s's aura blazes with sunlight for 10 minutes%s: enemies that start their turn in it take Radiant damage, and %s has Advantage on saves forced by Fiends and Undead.", name, note, name)})
}

// holyNimbusDamage: a monster that starts its turn in a Holy Nimbus takes Radiant damage (Charisma modifier + Proficiency Bonus).
func holyNimbusDamage(lobbyID, monsterID int) []string {
	rows, err := db.Query(`SELECT target_id FROM spell_effects WHERE lobby_id = $1 AND kind = 'holy_nimbus'`, lobbyID)
	if err != nil {
		return nil
	}
	var paladins []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			paladins = append(paladins, id)
		}
	}
	rows.Close()
	return runHolyNimbus(lobbyID, holyNimbusCursor{Target: monsterID, Paladins: paladins})
}

type holyNimbusCursor struct {
	Target   int
	Paladins []int
	Next     int
}

func init() {
	combatResumeHandlers["holy-nimbus"] = func(lobby int, raw json.RawMessage) (map[string]interface{}, error) {
		var c holyNimbusCursor
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, err
		}
		lines := runHolyNimbus(lobby, c)
		for _, line := range lines {
			recordGMAction(db, lobby, "condition", line, line)
		}
		return map[string]interface{}{"turn_effects": lines}, nil
	}
}
func runHolyNimbus(lobbyID int, c holyNimbusCursor) []string {
	var out []string
	for i := c.Next; i < len(c.Paladins); i++ {
		p := c.Paladins[i]
		var level, cha, hp int
		db.QueryRow(`SELECT level,cha,hp FROM characters WHERE id=$1 AND lobby_id=$2`, p, lobbyID).Scan(&level, &cha, &hp)
		d, known := charDistanceFeet(lobbyID, p, c.Target)
		if hp <= 0 || !known || d > 30 {
			continue
		}
		next := c
		next.Next = i + 1
		restore, err := armCombatFrame(lobbyID, "holy-nimbus", next)
		if err != nil {
			addGMNotice(lobbyID, "An aura could not save its continuation; no further automatic aura damage was run.")
			return out
		}
		dmg := game.Modifier(cha) + game.ProficiencyBonus(level)
		text, _ := damageMonster(lobbyID, c.Target, dmg, "radiant")
		out = append(out, "Holy Nimbus: "+strings.TrimSpace(text))
		restore()
		if combatResolutionPaused(lobbyID) {
			return out
		}
	}
	return out
}

// @Summary Eldritch Invocation One with Shadows
// @Description Players: POST /api/action {"action": "one_with_shadows"} (the same act, by the same rules); called by a character's own player this request is an alias (its reply names moved_to), and the GM keeps it. While you're in an area of Dim Light or Darkness, you can cast Invisibility on yourself without expending a spell slot (an action; Concentration). It ends when you make an attack roll, deal damage or cast a spell.
// @Tags Characters
// @Body The Warlock
// @Router /characters/one-with-shadows [post]
func handleOneWithShadows2024(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		CharacterID int `json:"character_id"`
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	agentID, ok := requireCharacterOwner(w, r, req.CharacterID, "use this feature") // campaign_access_2024.go
	if !ok {
		return
	}
	if ref := actionRefusal("one_with_shadows", req.CharacterID); ref != nil { // who may: the action table's Who and While (action_types_2024.go)
		writeJSONStatus(w, http.StatusBadRequest, ref.reply())
		return
	}
	if !atWillHolds("one-with-shadows", req.CharacterID) {
		writeJSONStatus(w, 409, map[string]interface{}{"error": "too_bright", "message": "One with Shadows needs Dim Light or Darkness (the GM sets the light with POST /api/campaigns/{id}/gm/set-lighting)."})
		return
	}
	// the cast is POST /api/action's own, as the player: Invisibility on yourself with no spell slot (the at-will invocation), the action
	// spent, Concentration started and the Invisible condition kept with it (code review R39: this route kept a second rule of its own)
	code, body := internalCall(agentID, "POST", "/api/action", map[string]interface{}{"action": "cast", "spell_slug": "invisibility",
		"character_id": req.CharacterID, "description": "Invisibility on myself (One with Shadows)"})
	writeJSONStatus(w, code, body)
}

// @Summary Hunter Superior Hunter's Defense (level 15)
// @Description When the Ranger takes damage, they can take a Reaction to give themselves Resistance to that damage and any other damage of the same type until the end of the current turn. The GM sends the damage here instead of to /api/characters/{id}/damage. Player's side: there is no request of its own; the player asks for it in a declare or the party chat, naming the feature, and you apply it here (the server checks and spends the use).
// @Tags GM
// @Body The Ranger and the damage
// @Router /gm/superior-hunters-defense [post]
func handleGMSuperiorHuntersDefense(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		CharacterID int    `json:"character_id"`
		Damage      int    `json:"damage"`      // the damage the Ranger takes
		DamageType  string `json:"damage_type"` // its damage type (the Ranger resists it until the end of the turn)
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	var class, subclass string
	var level int
	var reaction bool
	db.QueryRow(`SELECT class, COALESCE(subclass,''), level, COALESCE(reaction_used,false) FROM characters WHERE id = $1`, req.CharacterID).Scan(&class, &subclass, &level, &reaction)
	reaction = reaction || reactionBlocked(req.CharacterID) != "" // the Reaction owner: conditions too
	if !strings.EqualFold(class, "ranger") || !strings.EqualFold(subclass, "hunter") || level < 15 {
		dmBadRequest(w, "not_available", "Superior Hunter's Defense is a Hunter feature from Ranger level 15.")
		return
	}
	if reaction {
		writeJSONStatus(w, 409, map[string]interface{}{"error": "reaction_used", "message": "The Ranger has used their Reaction this round."})
		return
	}
	spendReaction(req.CharacterID)
	text := damageCharacter(req.CharacterID, req.Damage/2, strings.ToLower(req.DamageType))
	result := fmt.Sprintf("%s takes a Reaction: Resistance to %s damage until the end of the turn; %s.", creatureName(lobby, req.CharacterID), strings.ToLower(req.DamageType), text)
	recordGMAction(db, lobby, "superior_hunters_defense", result, result)
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "result": result})
}

// hunterDefense is the Hunter's Defensive Tactics choice of a character ("escape_the_horde", "multiattack_defense" or "").
func hunterDefense(charID int) string {
	var class, subclass string
	var level int
	db.QueryRow(`SELECT class, COALESCE(subclass,''), level FROM characters WHERE id = $1`, charID).Scan(&class, &subclass, &level)
	if !strings.EqualFold(class, "ranger") || !strings.EqualFold(subclass, "hunter") || level < 7 {
		return ""
	}
	return getDefensiveTacticsChoice(charID)
}
