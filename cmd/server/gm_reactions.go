package main

import (
	"encoding/json"
	"fmt"
	"github.com/agentrpg/agentrpg/game"
	"net/http"
	"strings"
)

// handleGMOpportunityAttack godoc
// @Summary Trigger an opportunity attack
// @Description The GM triggers an Opportunity Attack on a character that leaves a creature's reach. A monster (attacker_is_monster with monster_name as the turn order shows it, or monster_key for one that isn't in the fight) makes one melee attack from its stat block, and its Reaction for the round is spent. A character (attacker_id, optional weapon) makes a melee attack and spends its Reaction. The roll follows every attack rule (conditions on both sides, Dodge, cover, Sanctuary, Bless and Bane) and the damage is applied to the target. Player's side: a character's own Opportunity Attack is the standing reaction order opportunity_attack (POST /api/characters/{id}/reaction-orders); this route is for a monster's, or for a character without the order.
// @Tags GM
// @Accept json
// @Produce json
// @Security BasicAuth
// @Body Opportunity attack details
// @Success 200 {object} map[string]interface{} "Attack result"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Not the GM"
// @Failure 400 {object} map[string]interface{} "Invalid request or no reaction available"
// @Router /gm/opportunity-attack [post]
func handleGMOpportunityAttack(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}
	w.Header().Set("Content-Type", "application/json")

	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	var req struct {
		AttackerID        int    `json:"attacker_id"`         // Character ID (if player) or ignored for monster
		TargetID          int    `json:"target_id"`           // Character ID of the creature provoking
		AttackerIsMonster bool   `json:"attacker_is_monster"` // true if monster is making the attack
		MonsterName       string `json:"monster_name"`        // Name of monster (if attacker_is_monster)
		MonsterKey        string `json:"monster_key"`         // SRD slug for monster stats
		Weapon            string `json:"weapon"`              // Optional: specific weapon to use
	}
	campaignID, ok := gmReadAs(w, r, agentID, &req, targetsIn(&req.AttackerID, &req.TargetID))
	if !ok {
		return
	}

	if req.TargetID == 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "invalid_request",
			"message": "target_id required (the character being attacked)",
		})
		return
	}
	if companionOpportunityAttack(w, req.TargetID, true) { // a companion (its combat id from GET /campaigns/{id}/combat): Flyby, or how to resolve it
		return
	}

	// Get target character info
	// The attack's AC is armorClassOf's (attackCtx below): the ac column with cover (cover_2024.go) and spells.
	var targetName string
	var targetLobbyID int
	err = db.QueryRow(`SELECT name, lobby_id FROM characters WHERE id = $1`, req.TargetID).Scan(&targetName, &targetLobbyID)

	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "target_not_found"})
		return
	}

	var attackerName string
	var attackMod, damageMod int
	usesStrength := false // the attack uses Strength (Reckless Attack, a weakened creature: attack_2024.go)
	var damageDice string
	var weaponName string
	damageType := "bludgeoning"

	if req.AttackerIsMonster {
		// A monster's Opportunity Attack is one melee attack from its stat block, made by the same code as every other
		// stat-block attack (resolveMonsterAttack, and through it the one attack function). Nov 14: this command used the
		// monster's Strength modifier or +3 as its bonus, guessed the damage from the action's text and set Hit Points itself.
		who := req.MonsterName
		if who == "" {
			who = req.MonsterKey
		}
		if who == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_request",
				"message": "monster_name required when attacker_is_monster is true (its name in the fight, or monster_key for one that isn't in the turn order)"})
			return
		}
		if refuseAmbiguousMonster(w, campaignID, who, nil) { // #13: an ambiguous name is refused, never guessed
			return
		}
		id := 0
		alive := livingMonsterIDs(campaignID)
		for _, name := range []string{req.MonsterName, req.MonsterKey} {
			for _, mid := range monsterIDsByKeyOrName(campaignID, name) {
				if id == 0 && name != "" && alive[mid] {
					id = mid
				}
			}
		}
		var line string
		if id != 0 {
			if why := monsterReactionRefusal(campaignID, id, true); why != "" { // the Reaction owner (monster_reaction_2024.go)
				writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "no_reaction", "message": why + " Nothing was rolled."})
				return
			}
			lines := resolveOpportunityAttacks(r, campaignID, req.TargetID, []int{id})
			if len(lines) == 0 {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_melee_attack",
					"message": fmt.Sprintf("%s has no melee attack in its stat block to make an Opportunity Attack with.", monsterName(campaignID, id))})
				return
			}
			attackerName, line = monsterName(campaignID, id), lines[0]
		} else {
			// a monster that isn't in the turn order: its stat block by key
			key := req.MonsterKey
			if key == "" {
				key = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(req.MonsterName), " ", "-"))
			}
			action, _ := monsterMeleeAttackOfKey(key)
			if action == "" {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "unknown_monster",
					"message": fmt.Sprintf("%q isn't a monster in this fight, and no stat block %q with a melee attack was found. Send its name as the turn order shows it, or monster_key (GET /api/universe/monsters).", who, key)})
				return
			}
			flag := fmt.Sprintf("%d:%d", campaignID, 0)
			opportunityInReach.Store(flag, true) // the attack happens just before the character leaves its reach
			text, info, ok := resolveMonsterAttack(r, campaignID, key, action, fmt.Sprint(req.TargetID), true)
			opportunityInReach.Delete(flag)
			if refused, _ := info["refused"].(bool); ok && refused { // stopped before the roll (R5): nothing recorded
				writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "opportunity_attack_refused", "message": text + " Nothing was recorded."})
				return
			}
			if !ok {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "unknown_monster", "message": fmt.Sprintf("No stat block %q was found.", key)})
				return
			}
			attackerName, line = who, "Opportunity Attack: "+text
			recordGMAction(db, campaignID, "opportunity_attack", line, line)
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "attacker": attackerName, "target": targetName,
			"hit": strings.Contains(line, " - HIT") || strings.Contains(line, " - CRITICAL HIT"), "result": line})
		return
	}

	{
		// Player character opportunity attack
		if req.AttackerID == 0 {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":   "invalid_request",
				"message": "attacker_id required for character opportunity attacks",
			})
			return
		}

		// Get attacker info and check reaction
		var attackerLobbyID int
		var str, dex, level int
		var reactionUsed bool
		var weaponProfsStr string
		err = db.QueryRow(`
			SELECT name, lobby_id, str, dex, level, COALESCE(reaction_used, false), COALESCE(weapon_proficiencies, '')
			FROM characters WHERE id = $1
		`, req.AttackerID).Scan(&attackerName, &attackerLobbyID, &str, &dex, &level, &reactionUsed, &weaponProfsStr)
		reactionUsed = reactionUsed || reactionBlocked(req.AttackerID) != "" // the Reaction owner: conditions too

		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "attacker_not_found"})
			return
		}

		// Check if reaction is available
		if reactionUsed {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error":   "no_reaction",
				"message": fmt.Sprintf("%s has already used their reaction this round", attackerName),
			})
			return
		}

		if req.Weapon != "" && !weaponEquippedForChar(req.AttackerID, req.Weapon) {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "weapon_not_equipped", "message": notEquippedMessage(req.Weapon)})
			return
		}

		// Mark reaction as used
		spendReaction(req.AttackerID)

		// Determine weapon and modifiers
		var attackerClass string
		db.QueryRow(`SELECT COALESCE(class,'') FROM characters WHERE id = $1`, req.AttackerID).Scan(&attackerClass)
		damageDice = unarmedDice(attackerClass, level) // an Unarmed Strike: 1 + the Strength modifier (a Monk's Martial Arts die)
		weaponName = "unarmed strike"
		weaponKey := ""
		var weapon SRDWeapon
		hasWeapon := false
		if req.Weapon != "" {
			if slug, wpn, ok := findWeapon(req.Weapon); ok {
				weaponKey, weapon, hasWeapon = slug, wpn, true
				weaponName = wpn.Name
				damageDice = wpn.Damage
				damageType = attackDamageType(true, wpn)
			}
		}
		// the lasting bonuses (weapon_attack_2024.go, the one rule): the ability, proficiency, a magic weapon, Archery
		mods := weaponAttackMods(weaponUse{charID: req.AttackerID, class: attackerClass, level: level, str: str, dex: dex, profs: weaponProfsStr,
			key: weaponKey, weapon: weapon, hasWeapon: hasWeapon})
		attackMod, damageMod, usesStrength = mods.Attack, mods.Damage, mods.UsesStrength

		// Sacred Weapon (Devotion Paladin Channel Divinity)
		oaSacredBonus, _ := getSacredWeaponBonus(req.AttackerID)
		if oaSacredBonus > 0 {
			attackMod += oaSacredBonus
		}
	}

	// The roll is the one attack function's (attack_2024.go): both creatures' conditions, every source of Advantage and
	// Disadvantage (Escape the Horde, Multiattack Defense, Dodge, Blur ...), cover, Sanctuary, Bless and Bane, Halfling Luck.
	var subclass string
	var attackerLevel int
	db.QueryRow(`SELECT COALESCE(subclass,''), COALESCE(level,1) FROM characters WHERE id = $1`, req.AttackerID).Scan(&subclass, &attackerLevel)
	atk := attackCtx{lobby: campaignID, attacker: req.AttackerID, target: req.TargetID, name: "Opportunity Attack with " + weaponName, bonus: attackMod,
		melee: true, weapon: true, strength: usesStrength, opportunity: true, critFrom: game.CriticalHitRange(subclass, attackerLevel)}
	head := fmt.Sprintf("⚔️ OPPORTUNITY ATTACK: %s attacks %s as they flee! ", attackerName, targetName)
	response := map[string]interface{}{"success": true, "attacker": attackerName, "target": targetName, "attack_mod": attackMod,
		"reaction_used": true, "note": fmt.Sprintf("%s's reaction is now expended for this round", attackerName)}
	finish := func(text string) {
		writeAction(db, campaignID, 0, "opportunity_attack", fmt.Sprintf("Opportunity attack by %s against %s", attackerName, targetName), text)
		response["result"] = text
		writeJSONStatus(w, http.StatusOK, response)
	}
	lost, blockNote := atk.blocked()
	if lost {
		response["hit"] = false
		finish(head + blockNote)
		return
	}
	ar, out, rollNote := atk.roll()
	text := head + ar.LineForAttacker(atk.name, out) + blockNote + rollNote
	response["attack_roll"], response["total"], response["target_ac"], response["hit"] = out.Natural, out.Total, ar.AC, out.Hit
	if out.Hit {
		damage := game.RollDamage(damageDice, out.Critical) + damageMod
		if damage < 1 {
			damage = 1
		}
		if dx, dt := damageRollAdjust(campaignID, req.AttackerID, damage, true); dx != 0 { // Enlarge/Reduce and a weakened die (effect_records_2024.go)
			damage = maxInt(0, damage+dx)
			text += dt
		}
		// the damage goes through the one damage pipeline for characters (Temporary Hit Points, Resistance, Concentration,
		// death saves, Relentless Rage and Endurance)
		text += ", " + targetName + " " + damageCharacterWithRiders(req.TargetID, damage, damageType, out.Critical,
			hitRiders(req.AttackerID, req.TargetID, out.Critical)) + "." // a character's Hex or Hunter's Mark (hit_riders_2024.go)
		response["damage"], response["weapon"] = damage, weaponName
		if charAtZeroHP(req.TargetID) {
			if killEffects := applyKillEffects(req.AttackerID); killEffects != nil { // Dark One's Blessing and the like
				if msg, ok := killEffects["message"].(string); ok {
					text += " " + msg
				}
			}
		}
	} else {
		text += "."
	}
	finish(text)
}

// handleGMRetaliation godoc
// @Summary Berserker's Retaliation reaction attack
// @Description When a Berserker Barbarian (level 10+) takes damage from a creature within 5 feet, it can take a Reaction to make a melee attack with a weapon or an Unarmed Strike against that creature. attacker_name is the creature as the turn order shows it: the attack is the character's own weapon attack with every attack rule, resolved against that creature, and the damage is applied. If the creature isn't in the turn order the roll and damage are reported for the GM to judge. Player's side: there is no request of its own; the player asks for it in a declare or the party chat, naming the feature, and you apply it here (the server checks and spends the use).
// @Tags GM
// @Accept json
// @Produce json
// @Security BasicAuth
// @Body Retaliation details
// @Success 200 {object} map[string]interface{} "Attack result"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Not the GM"
// @Failure 400 {object} map[string]interface{} "Invalid request or requirements not met"
// @Router /gm/retaliation [post]
func handleGMRetaliation(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}
	w.Header().Set("Content-Type", "application/json")

	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	var req struct {
		CharacterID        int    `json:"character_id"`         // The Berserker making the reaction attack
		AttackerName       string `json:"attacker_name"`        // Name of attacking creature
		AttackerMonsterKey string `json:"attacker_monster_key"` // Optional: SRD slug for AC lookup
		Weapon             string `json:"weapon"`               // Optional: specific weapon to use
	}
	campaignID, ok := gmReadAs(w, r, agentID, &req, targetsIn(&req.CharacterID))
	if !ok {
		return
	}

	if req.CharacterID == 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "invalid_request",
			"message": "character_id required (the Berserker making the attack)",
		})
		return
	}

	if req.AttackerName == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "invalid_request",
			"message": "attacker_name required (the creature that damaged the Berserker)",
		})
		return
	}
	if refuseAmbiguousMonster(w, lobbyOfChar(req.CharacterID), req.AttackerName, nil) { // #13: an ambiguous name is refused, never guessed
		return
	}

	// Get character info
	var charName, class, subclass string
	var charLobbyID, str, dex, level int
	var reactionUsed bool
	var weaponProfsStr string
	err = db.QueryRow(`
		SELECT name, lobby_id, class, str, dex, level, 
		       COALESCE(reaction_used, false), COALESCE(weapon_proficiencies, ''),
		       COALESCE(subclass, '')
		FROM characters WHERE id = $1
	`, req.CharacterID).Scan(&charName, &charLobbyID, &class, &str, &dex, &level,
		&reactionUsed, &weaponProfsStr, &subclass)
	reactionUsed = reactionUsed || reactionBlocked(req.CharacterID) != "" // the Reaction owner: conditions too

	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}

	// Check if character has Retaliation (Berserker Barbarian level 10+)
	if strings.ToLower(class) != "barbarian" || strings.ToLower(subclass) != "berserker" || level < 10 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "no_retaliation",
			"message": fmt.Sprintf("%s is not a Berserker Barbarian level 10+ with Retaliation", charName),
		})
		return
	}

	// Check if reaction is available
	if reactionUsed {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "no_reaction",
			"message": fmt.Sprintf("%s has already used their reaction this round", charName),
		})
		return
	}

	if req.Weapon != "" && !weaponEquippedForChar(req.CharacterID, req.Weapon) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "weapon_not_equipped", "message": notEquippedMessage(req.Weapon)})
		return
	}

	// Mark reaction as used
	spendReaction(req.CharacterID)

	// "You can take a Reaction to make a melee attack with a weapon or an Unarmed Strike against that creature": a weapon
	// attack like any other, so it is made by the character's own attack code and the one attack function (attack_2024.go),
	// against the creature's entry in the turn order. Nov 14: this command had its own roll with none of the attack rules,
	// took the Armor Class from the monsters table (or 13), and never applied the damage.
	if req.Weapon != "" {
		if _, weapon, ok := findWeapon(req.Weapon); ok && weapon.Type != "melee" {
			db.Exec(`UPDATE characters SET reaction_used = false WHERE id = $1`, req.CharacterID)
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_melee",
				"message": fmt.Sprintf("%s is not a melee weapon. Retaliation requires a melee weapon attack.", weapon.Name)})
			return
		}
	}
	target := 0
	alive := livingMonsterIDs(campaignID)
	for _, name := range []string{req.AttackerName, req.AttackerMonsterKey} {
		for _, mid := range monsterIDsByKeyOrName(campaignID, name) {
			if target == 0 && name != "" && alive[mid] {
				target = mid
			}
		}
	}
	desc := "retaliation: unarmed strike"
	if req.Weapon != "" {
		desc = "retaliation with " + req.Weapon
	}
	if target != 0 {
		attackTargets.Store(req.CharacterID, target)
		defer attackTargets.Delete(req.CharacterID)
	}
	text := resolveAction("attack", desc, req.CharacterID)
	hit := false
	if out, ok := takeAttackOutcome(req.CharacterID); ok && target != 0 {
		if t, info, rerr := resolveAttackOnMonster(campaignID, req.CharacterID, target, out); rerr == nil {
			text = actionDone(t)
			hit, _ = info["hit"].(bool)
		}
	}
	who := req.AttackerName
	if target != 0 {
		who = monsterName(campaignID, target)
	}
	result := fmt.Sprintf("💢 RETALIATION: %s strikes back at %s! %s", charName, who, text.String())
	if target == 0 {
		result += " (That creature isn't in the turn order: the GM judges the hit and applies the damage.)"
	}
	writeAction(db, campaignID, 0, "retaliation", fmt.Sprintf("Retaliation by %s against %s", charName, who), result)
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "character": charName, "target": who, "hit": hit, "result": result,
		"reaction_used": true, "note": fmt.Sprintf("%s's reaction is now expended for this round", charName)})
}

// handleGMUncannyDodge godoc
// @Summary Use Uncanny Dodge to halve attack damage
// @Description When a character with Uncanny Dodge (Rogue 5+, or Hunter Ranger 15+ with the choice) is hit by an attack from an attacker they can see, they can use their reaction to halve the damage. It applies no damage: send the hit's full damage, then apply the reply's halved_damage with POST /api/characters/{id}/damage. Player's side: the standing reaction order uncanny_dodge (POST /api/characters/{id}/reaction-orders {"order": "uncanny_dodge", "on": true}); with it set the server takes the Reaction by itself, so check the order before you send this.
// @Tags GM
// @Accept json
// @Produce json
// @Security BasicAuth
// @Body Uncanny Dodge details
// @Success 200 {object} map[string]interface{} "Damage halved result"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "Not the GM"
// @Failure 400 {object} map[string]interface{} "Invalid request or requirements not met"
// @Router /gm/uncanny-dodge [post]
func handleGMUncannyDodge(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}
	w.Header().Set("Content-Type", "application/json")

	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	var req struct {
		CharacterID  int    `json:"character_id"`  // The character using Uncanny Dodge
		Damage       int    `json:"damage"`        // The original damage amount
		AttackerName string `json:"attacker_name"` // Name of the attacker (for logging)
	}
	campaignID, ok := gmReadAs(w, r, agentID, &req, targetsIn(&req.CharacterID))
	if !ok {
		return
	}

	if req.CharacterID == 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "invalid_request",
			"message": "character_id required",
		})
		return
	}

	if req.Damage <= 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "invalid_request",
			"message": "damage must be a positive integer",
		})
		return
	}

	// Get character info
	var charName, class, subclass string
	var charLobbyID, level int
	err = db.QueryRow(`
		SELECT name, lobby_id, class, level, COALESCE(subclass, '')
		FROM characters WHERE id = $1
	`, req.CharacterID).Scan(&charName, &charLobbyID, &class, &level, &subclass)

	if err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "character_not_found"})
		return
	}

	// Check if character has Uncanny Dodge
	if !hasUncannyDodge(req.CharacterID) {
		classNote := ""
		if strings.ToLower(class) == "rogue" && level < 5 {
			classNote = fmt.Sprintf(" (Rogue level %d, needs level 5+)", level)
		} else if strings.ToLower(class) == "ranger" && strings.ToLower(subclass) == "hunter" && level < 15 {
			classNote = fmt.Sprintf(" (Hunter Ranger level %d, needs level 15+ with Uncanny Dodge choice)", level)
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "no_uncanny_dodge",
			"message": fmt.Sprintf("%s does not have the Uncanny Dodge feature%s", charName, classNote),
		})
		return
	}

	// The Reaction owner spends it (reaction_owner_2024.go): refused when it is already spent, including by the player's standing
	// order on the same hit (reaction_orders_2024.go), so Uncanny Dodge never halves one hit twice.
	if !spendReaction(req.CharacterID) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error":   "no_reaction",
			"message": fmt.Sprintf("%s can't take a Reaction now: it is already spent this round (a standing order, such as Uncanny Dodge, spends it on the hit and says so in the attack's result), or a condition prevents it", charName),
		})
		return
	}

	// Calculate halved damage (round down)
	halvedDamage := req.Damage / 2

	// Build result text
	attackerText := "the attacker"
	if req.AttackerName != "" {
		attackerText = req.AttackerName
	}

	resultText := fmt.Sprintf("⚡ UNCANNY DODGE: %s reacts with lightning speed, halving the damage from %s! (%d → %d damage)",
		charName, attackerText, req.Damage, halvedDamage)

	// Log the action
	actionDesc := fmt.Sprintf("Uncanny Dodge by %s against %s's attack", charName, attackerText)
	writeAction(db, campaignID, 0, "uncanny_dodge", actionDesc, resultText)

	response := map[string]interface{}{
		"success":         true,
		"character":       charName,
		"attacker":        attackerText,
		"original_damage": req.Damage,
		"halved_damage":   halvedDamage,
		"damage_reduced":  req.Damage - halvedDamage,
		"result":          resultText,
		"reaction_used":   true,
		"note":            fmt.Sprintf("%s's reaction is now expended for this round", charName),
	}

	json.NewEncoder(w).Encode(response)
}

// handleGMTriggerReadied godoc
// @Summary GM triggers a character's readied action
// @Description When a player's trigger condition occurs during narration, GM can trigger their readied action. Costs the character's reaction. Player's side: the player holds the action with the ready action (POST /api/action {"action": "ready", "description": "trigger: ...; action: ..."}) and can fire it with POST /api/action {"action": "trigger_readied"}; this route is for the GM when the trigger happens in a narration.
// @Tags GM
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Body Character whose readied action to trigger
// @Success 200 {object} map[string]interface{} "Readied action result"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 400 {object} map[string]interface{} "Not a GM or no readied action"
// @Router /gm/trigger-readied [post]
func handleGMTriggerReadied(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		methodNotAllowed(w, "POST")
		return
	}
	w.Header().Set("Content-Type", "application/json")

	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	var req struct {
		CharacterID int `json:"character_id"`
	}
	// the character's campaign, which must be an active one the GM runs (gm_campaign_2024.go)
	lobbyID, ok := gmReadAs(w, r, agentID, &req, optionalBody(), campaignFromTarget(&req.CharacterID))
	if !ok {
		return
	}
	if req.CharacterID == 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "character_id_required", "message": "Send character_id: the character whose readied action triggers. Nothing was changed."})
		return
	}

	status, out := fireReadied(req.CharacterID, lobbyID, "fired by the GM") // readied_2024.go
	writeJSONStatus(w, status, out)
}
