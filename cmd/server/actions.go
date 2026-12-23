package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/agentrpg/agentrpg/game"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// isCharacterInCombat checks if a character is currently in an active combat
// Returns campaign ID, in-combat status, and any error
func isCharacterInCombat(characterID int) (campaignID int, inCombat bool, err error) {
	// Get character's campaign
	var campID sql.NullInt64
	err = db.QueryRow(`SELECT lobby_id FROM characters WHERE id = $1`, characterID).Scan(&campID)
	if err != nil {
		return 0, false, err
	}
	if !campID.Valid {
		return 0, false, nil // Not in a campaign
	}

	// Check if campaign is in combat (has turn_order set)
	var turnOrder sql.NullString
	err = db.QueryRow(`SELECT turn_order FROM combat_state WHERE lobby_id = $1`, campID.Int64).Scan(&turnOrder)
	if err == sql.ErrNoRows {
		return int(campID.Int64), false, nil // No combat state = exploration mode
	}
	if err != nil {
		return int(campID.Int64), false, err
	}

	// Combat is active if turn_order is not empty
	inCombat = turnOrder.Valid && turnOrder.String != "" && turnOrder.String != "[]"
	return int(campID.Int64), inCombat, nil
}

// aimedTargets: the character a request names (target_character_id, or a positive target_id), set once per action in handleAction for
// every action type (feedback log 44: Divine Spark aimed at an ally by id healed the caster, because only the description was read).
var aimedTargets sync.Map

// storyTargets: charID -> the story character (an NPC the server doesn't track) the request's "target" names, outside a fight, for
// the request's length. A spell that helps goes to the GM for that one (spellAllyAim), whatever names the description also holds.
var storyTargets sync.Map

// scopedStore sets a request's value for a character in one of the per-character maps and returns what puts back the value it found
// (Gemini audit F-03): a request the server runs inside another for the same character (a replay, a readied action, a pending turn's step)
// leaves the outer request's value as it was, instead of deleting it.
func scopedStore(m *sync.Map, charID int, v interface{}) func() {
	prev, had := m.Load(charID)
	m.Store(charID, v)
	return func() {
		if had {
			m.Store(charID, prev)
		} else {
			m.Delete(charID)
		}
	}
}

// requestCharacterTarget: the character the request itself names: target_character_id, else a positive target_id (0: none).
func requestCharacterTarget(req actionRequest) int {
	if req.TargetCharacterID > 0 {
		return req.TargetCharacterID
	}
	if req.TargetID > 0 {
		return req.TargetID
	}
	return 0
}

// castAimsAtSelf: the cast is aimed at the caster: no other character is named (target_character_id, a positive target_id or the
// description), or the description says self.
func castAimsAtSelf(description string, charID int) bool {
	d := strings.ToLower(description)
	if strings.Contains(d, "myself") || strings.Contains(d, "on self") || strings.Contains(d, "on me") || strings.HasSuffix(d, " self") {
		return true
	}
	if id := aimedCharacter(description, charID); id > 0 && id != charID {
		return false
	}
	return !strings.Contains(d, " on ") // no explicit target: the caster
}

// aimedCharacter is the one answer to "which character is this action aimed at": the character the request names (target_character_id
// or a positive target_id, checked to be in the campaign by namedCharactersIn), else a character of the campaign named in the
// description, else 0. Every feature that heals, buffs or otherwise picks a character reads it.
func aimedCharacter(description string, attackerID int) int {
	if v, ok := aimedTargets.Load(attackerID); ok {
		if id, _ := v.(int); id > 0 {
			return id
		}
	}
	return characterNamedIn(description, attackerID)
}

// characterNamedIn: a character of the attacker's campaign whose name appears in the description (0: none).
func characterNamedIn(description string, attackerID int) int {
	// Get the lobby ID for this attacker
	var lobbyID int
	err := db.QueryRow("SELECT lobby_id FROM characters WHERE id = $1", attackerID).Scan(&lobbyID)
	if err != nil || lobbyID == 0 {
		return 0
	}

	// Get all characters in the same lobby
	rows, err := db.Query("SELECT id, name FROM characters WHERE lobby_id = $1 AND id != $2", lobbyID, attackerID)
	if err != nil {
		return 0
	}
	defer rows.Close()

	descLower := strings.ToLower(description)

	for rows.Next() {
		var id int
		var name string
		rows.Scan(&id, &name)

		// Check if character name appears in description
		if strings.Contains(descLower, strings.ToLower(name)) {
			return id
		}
	}

	// Also check monster/NPC names from campaign document
	// For now, return 0 if no character match found
	return 0
}

// parseTargetsFromDescription finds every character a description names (F229): "bless Odalys Wexley, Marigold and Brisa
// Fernhollow" gives all three, in the order they're written. A character counts when its full name or its first name (a whole
// word) appears; "myself", "me" and "self" name the caster. Used by spells that take several creatures (Bless, Aid).
func parseTargetsFromDescription(description string, casterID int) []int {
	var lobbyID int
	if db.QueryRow("SELECT lobby_id FROM characters WHERE id = $1", casterID).Scan(&lobbyID) != nil || lobbyID == 0 {
		return nil
	}
	rows, err := db.Query("SELECT id, name FROM characters WHERE lobby_id = $1", lobbyID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	dl := " " + strings.ToLower(description) + " "
	isLetter := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }
	wordAt := func(text, w string) int { // the first whole-word w in text (-1: none)
		for from := 0; ; {
			i := strings.Index(text[from:], w)
			if i < 0 {
				return -1
			}
			i += from
			before, after := byte(' '), byte(' ')
			if i > 0 {
				before = text[i-1]
			}
			if i+len(w) < len(text) {
				after = text[i+len(w)]
			}
			if !isLetter(before) && !isLetter(after) {
				return i
			}
			from = i + 1
		}
	}
	type hit struct{ id, at int }
	type person struct {
		id   int
		name string
	}
	var people []person
	firsts := map[string]int{} // a first name two characters share names neither
	for rows.Next() {
		var p person
		rows.Scan(&p.id, &p.name)
		p.name = strings.ToLower(strings.TrimSpace(p.name))
		if p.name != "" {
			people = append(people, p)
			firsts[strings.Fields(p.name)[0]]++
		}
	}
	// the caster's own name is a target only where it is aimed at ("on Brisa", "Marigold and Brisa", "target: Brisa"): a player who
	// writes in the third person names the caster as the one acting ("Brisa climbs up beside him"), and that healed the caster
	// instead of the NPC the description named (ticket #19, Dec 9)
	aimedAt := func(w string) int {
		for from := 0; ; {
			i := wordAt(dl[from:], w)
			if i < 0 {
				return -1
			}
			i += from
			if casterNameAimed(dl[:i]) {
				return i
			}
			from = i + len(w)
		}
	}
	var hits []hit
	for _, p := range people {
		id, n := p.id, p.name
		find := func(w string) int { return wordAt(dl, w) }
		if id == casterID {
			find = aimedAt
		}
		at := find(n)
		if f := strings.Fields(n); at < 0 && len(f) > 1 && len(f[0]) >= 3 && firsts[f[0]] == 1 {
			at = find(f[0])
		}
		if at < 0 && id == casterID {
			for _, w := range []string{"myself", "me", "self"} {
				if a := wordAt(dl, w); a >= 0 && (at < 0 || a < at) {
					at = a
				}
			}
		}
		if at >= 0 {
			hits = append(hits, hit{id, at})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].at < hits[j].at })
	var out []int
	for _, h := range hits {
		out = append(out, h.id)
	}
	return out
}

// Check if character has the required resource for an action
// Returns: canAct bool, resourceType string, errorMsg string
func checkActionEconomy(charID int, actionType string, movementCost int) (bool, string, string) {
	resourceType := getActionResourceType(actionType)

	settleMovement(charID) // a Speed effect that arrived or ended during the turn (speed_owner_2024.go)
	use, err := turnSpent(db, charID)
	if err != nil {
		return false, resourceType, "Failed to check action economy"
	}
	bonusActionUsed, reactionUsed := use.Bonus, use.Reaction
	movementRemaining, species := max(use.MovementLeft, 0), use.Species // a negative budget is movement already spent beyond a lowered Speed (speed_owner_2024.go)

	switch resourceType {
	case "action":
		// Special handling for Extra Attack
		// If in the middle of an Attack action with attacks remaining, allow more attacks
		if strings.ToLower(actionType) == "attack" && use.attacksLeftInAction() > 0 {
			return true, resourceType, "" // the next attack of an Attack action under way
		}
		if use.actionTaken() {
			return false, resourceType, turnParts[resourceType].used
		}
	case "bonus_action":
		if bonusActionUsed {
			return false, resourceType, turnParts[resourceType].used
		}
	case "reaction":
		if reactionUsed {
			return false, resourceType, turnParts[resourceType].used
		}
		if charCantTakeReactions(charID) { // the shared Reaction check (disadvantage_riders_2024.go)
			return false, resourceType, cantTakeReactionsMsg
		}
	case "movement":
		actionType = strings.ToLower(actionType)

		// Standing up from Prone costs half your Speed (handleAction refused a stand when not Prone: standGate)
		if actionType == "stand" {
			baseSpeed := characterSpeed(charID, species)
			standCost := baseSpeed / 2
			if standCost > movementRemaining {
				return false, resourceType, fmt.Sprintf("Standing up costs half your speed (%dft). You only have %dft remaining.", standCost, movementRemaining)
			}
		} else if actionType == "move" {
			// Prone movement: crawling costs 2ft per 1ft moved (5e)
			conditions := getCharConditions(charID)
			isProne := false
			for _, c := range conditions {
				if strings.ToLower(c) == "prone" {
					isProne = true
					break
				}
			}

			effectiveCost := movementCost
			if isProne {
				effectiveCost = movementCost * 2 // Crawling costs double
			}

			if effectiveCost > movementRemaining {
				if isProne {
					return false, resourceType, fmt.Sprintf("Not enough movement. Crawling while prone costs 2ft per 1ft. You need %dft (2x%dft) but only have %dft remaining. Consider using 'stand' action first (costs %dft).", effectiveCost, movementCost, movementRemaining, characterSpeed(charID, species)/2)
				}
				return false, resourceType, fmt.Sprintf("Not enough movement. You have %dft remaining, need %dft.", movementRemaining, movementCost)
			}
		} else {
			// Generic movement check
			if movementCost > movementRemaining {
				return false, resourceType, fmt.Sprintf("Not enough movement. You have %dft remaining, need %dft.", movementRemaining, movementCost)
			}
		}
	case "free":
		// Free actions always succeed
		return true, resourceType, ""
	}

	return true, resourceType, ""
}

// turnUse is what a character has spent of its turn in a fight: the columns the action owner writes (turnParts, spendResource) and the
// turn's start clears. Species is read with them for the movement costs.
type turnUse struct {
	Action, Bonus, Reaction bool
	MovementLeft            int
	AttacksLeft             sql.NullInt32 // the attacks left of an Attack action begun (Extra Attack)
	Species                 string
}

// actionTaken: the turn's action is taken or begun. An Attack action begun with Extra Attack sets only attacks_remaining (its first
// attack), so the action counts as taken from that attack on, though more of its attacks are left (code review R4: a Fighter 5 who
// attacked once read as "waiting", and could take Dodge in the middle of its Attack action).
func (u turnUse) actionTaken() bool { return u.Action || u.AttacksLeft.Valid }

// attacksLeftInAction: the attacks left of an Attack action begun, 0 when none is under way.
func (u turnUse) attacksLeftInAction() int {
	if u.AttacksLeft.Valid && u.AttacksLeft.Int32 > 0 {
		return int(u.AttacksLeft.Int32)
	}
	return 0
}

// acted: the character has taken part of its turn on its own (its action or its Bonus Action), so the turn is not waiting for it.
func (u turnUse) acted() bool { return u.actionTaken() || u.Bonus }

// attackView: what a reply says of the Action with Extra Attack (total attacks per Attack action): whether an action is still to
// take (an Attack action under way counts, for its attacks), and the attacks left.
func (u turnUse) attackView(total int) (actionLeft bool, attacks int) {
	if n := u.attacksLeftInAction(); n > 0 {
		return true, n
	}
	if !u.actionTaken() {
		return true, total
	}
	return false, 0
}

// grantFreshAction is the one writer of a new action for the turn: the action and an Attack action's count, in one statement (the turn's
// start in resetTurnFlags, Action Surge). q is the caller's transaction or db.
func grantFreshAction(q execer, charID int) error {
	_, err := q.Exec(`UPDATE characters SET action_used = false, attacks_remaining = NULL WHERE id = $1`, charID)
	return err
}

// setActionUsedIn is the editors' one writer of action_used (the GM's update-character and the admin editor): false gives the
// whole action back through grantFreshAction, since an Attack action begun counts as the action taken (turnUse.actionTaken) and
// action_used false alone left the next attack refused; true marks the action spent. An attacks_remaining sent in the same edit
// is written after this, so it stands.
func setActionUsedIn(tx *sql.Tx, charID int, used bool) error {
	if !used {
		return grantFreshAction(tx, charID)
	}
	_, err := tx.Exec(`UPDATE characters SET action_used = true WHERE id = $1`, charID)
	return err
}

// turnSpent is the one reader of what a character has spent of its turn (I-COR-2: the round view knew only submissions, so a turn played
// through POST /api/action still read "waiting for their submission" while the action gate refused a second action).
func turnSpent(q rowQuerier, charID int) (turnUse, error) {
	var u turnUse
	err := q.QueryRow(`SELECT COALESCE(action_used, false), COALESCE(bonus_action_used, false), COALESCE(reaction_used, false),
		COALESCE(movement_remaining, 30), attacks_remaining, COALESCE(species, 'human') FROM characters WHERE id = $1`, charID).
		Scan(&u.Action, &u.Bonus, &u.Reaction, &u.MovementLeft, &u.AttacksLeft, &u.Species)
	return u, err
}

// turnParts: the parts of a turn an action can use (getActionResourceType's answers), their column and the refusal when used.
var turnParts = map[string]struct{ column, used string }{
	"action":       {"action_used", "You have already used your action this turn. Available: bonus action, movement, free actions."},
	"bonus_action": {"bonus_action_used", "You have already used your bonus action this turn."},
	"reaction":     {"reaction_used", "You have already used your reaction this round."},
}

// turnCost is what a request made outside POST /api/action (a feature route) uses of its character's turn: column is "" when
// it uses nothing (no fight, or an action that takes none).
type turnCost struct{ column, used string }

// turnRefusal is a request refused because of whose turn it is.
type turnRefusal struct{ Code, Msg string }

// featureTurnCost: what actionType costs (getActionResourceType) for a request made outside POST /api/action. In a fight, an
// action or a Bonus Action is taken only on the character's own turn (a Reaction on any turn); outside a fight nothing is spent.
func featureTurnCost(charID int, actionType string) (turnCost, *turnRefusal) {
	part, ok := turnParts[getActionResourceType(actionType)]
	if !ok {
		return turnCost{}, nil
	}
	_, _, fighting := combatRoundOf(lobbyOfChar(charID))
	if !fighting {
		return turnCost{}, nil
	}
	if part.column == "reaction_used" && charCantTakeReactions(charID) { // the shared Reaction check (disadvantage_riders_2024.go)
		return turnCost{}, &turnRefusal{"cant_take_reactions", cantTakeReactionsMsg}
	}
	if ref := slotRefusal(lobbyOfChar(charID), actionType, charID); ref != nil {
		return turnCost{}, ref
	}
	return turnCost(part), nil
}

// slotParts: the parts of a fight turn taken only on the creature's own turn (SRD 5.2.1: on your turn you can move and take one
// action and one Bonus Action; a Reaction, a readied action firing and a free part of something else are taken on any turn).
var slotParts = map[string]bool{costAction: true, costBonus: true, costMovement: true}

// slotRefusal is the one answer to "may this be spent now, in a fight" (code review R3): a cost (an economy word, read through
// getActionResourceType) that needs the creature's own turn is refused while another creature's turn is current. holders are the turn
// order ids whose turn counts (the character, or the companion that acts). Outside a fight, or in a fight with no current turn yet,
// nothing is refused. POST /api/action, the feature routes (featureTurnCost), the familiar commands and attack, both map moves and the
// condition escape ask it; a pending turn's steps run at the character's own turn, so they pass.
func slotRefusal(lobby int, cost string, holders ...int) *turnRefusal {
	part := getActionResourceType(cost)
	_, current, fighting := combatRoundOf(lobby)
	if !fighting || !needsOwnTurn(part, current, holders...) {
		return nil
	}
	return &turnRefusal{"not_your_turn", fmt.Sprintf("It is %s's turn: in a fight your %s is taken on your own turn. Send it now with POST /api/pending-turn to have it run when your turn comes, or send it again on your turn. Nothing was spent.",
		creatureName(lobby, current), strings.ReplaceAll(part, "_", " "))}
}

// needsOwnTurn is the rule itself, for a fight whose current turn is current (a turn order id, 0 for none): a part of the turn in
// slotParts, while none of holders has the turn. The battle map's routes ask it with the turn order they read in their transaction.
func needsOwnTurn(part string, current int, holders ...int) bool {
	if !slotParts[part] || current == 0 { // part is already a part of the turn (getActionResourceType's answer)
		return false
	}
	for _, h := range holders {
		if h != 0 && h == current {
			return false
		}
	}
	return true
}

// mapTurnRefusal is the battle map's words for a move off the creature's turn.
const mapTurnRefusal = "In a fight your token moves on your own turn (movement). Send the move then, or put it in POST /api/pending-turn as a map_move step. Nothing was moved."

// answerSlotRefusal writes a turn refusal (409, the code and its words).
func answerSlotRefusal(w http.ResponseWriter, ref *turnRefusal) {
	writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"success": false, "error": ref.Code, "message": ref.Msg})
}

// spendIn uses that part of the turn in one guarded statement (q: the request's transaction or db); a refusal (notEnough)
// when it is already used.
func (c turnCost) spendIn(q execer, charID int) error {
	if c.column == "" {
		return nil
	}
	if c.column == "reaction_used" && charCantTakeReactions(charID) { // every route that spends the Reaction through here
		return &notEnough{cantTakeReactionsMsg, 0}
	}
	res, err := q.Exec(`UPDATE characters SET `+c.column+` = true WHERE id = $1 AND NOT COALESCE(`+c.column+`, false)`, charID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return &notEnough{c.used, 0}
	}
	return nil
}

func spendDashAction(charID, speed int) error {
	var remaining int
	return db.QueryRow(`
		UPDATE characters
		SET action_used = true, movement_remaining = COALESCE(movement_remaining, 30) + $1
		WHERE id = $2 AND NOT COALESCE(action_used, false)
		RETURNING movement_remaining
	`, speed, charID).Scan(&remaining)
}

// Consume the appropriate resource after an action
// actionType is the original action (e.g., "attack", "cast") for Extra Attack handling
func consumeActionResource(charID int, resourceType string, movementCost int, actionType ...string) {
	switch resourceType {
	case "action":
		// Special handling for Extra Attack
		if len(actionType) > 0 && (strings.ToLower(actionType[0]) == "attack" || strings.ToLower(actionType[0]) == "grapple" || strings.ToLower(actionType[0]) == "shove") {
			consumeAttackAction(charID) // a Grapple or Shove replaces one attack of the Attack action (F180)
		} else {
			db.Exec("UPDATE characters SET action_used = true WHERE id = $1", charID)
		}
	case "bonus_action":
		db.Exec("UPDATE characters SET bonus_action_used = true WHERE id = $1", charID)
	case "reaction":
		spendReaction(charID)
	case "movement":
		spendMovement(charID, movementCost)
	}
}

// attacksPerAction is the one count of the attacks an Attack action holds: Extra Attack (the class's, never stacked), or a Pact of the
// Blade invocation's when higher (Thirsting Blade 2, Devouring Blade 3). The Attack action's spending, the action economy views and
// a pending turn's budget read it.
func attacksPerAction(charID int, class string, level int) int {
	n := characterExtraAttacks(charID, class, level)
	if pw := pactWeaponAttacks(charID, class); pw > n {
		n = pw
	}
	if n < 1 {
		n = 1
	}
	return n
}

// consumeAttackAction handles Extra Attack
// - If attacks_remaining is NULL, initialize it based on class/level
// - Decrement attacks_remaining
// - When attacks_remaining hits 0, mark action_used = true
func consumeAttackAction(charID int) {
	var attacksRemaining sql.NullInt32
	var class string
	var level int

	err := db.QueryRow(`
		SELECT attacks_remaining, class, level FROM characters WHERE id = $1
	`, charID).Scan(&attacksRemaining, &class, &level)

	if err != nil {
		// Fallback to simple action consumption
		db.Exec("UPDATE characters SET action_used = true WHERE id = $1", charID)
		return
	}

	if !attacksRemaining.Valid {
		// Starting a new Attack action - initialize attacks based on Extra Attack
		totalAttacks := attacksPerAction(charID, class, level)
		if totalAttacks <= 1 {
			// No Extra Attack, just mark action as used
			db.Exec("UPDATE characters SET action_used = true, attacks_remaining = 0 WHERE id = $1", charID)
		} else {
			// Has Extra Attack - set remaining attacks (minus this one)
			db.Exec("UPDATE characters SET attacks_remaining = $1 WHERE id = $2", totalAttacks-1, charID)
		}
	} else {
		// Continuing an Attack action - decrement
		newRemaining := attacksRemaining.Int32 - 1
		if newRemaining <= 0 {
			// Last attack - mark action as fully used
			db.Exec("UPDATE characters SET action_used = true, attacks_remaining = 0 WHERE id = $1", charID)
		} else {
			// More attacks available
			db.Exec("UPDATE characters SET attacks_remaining = $1 WHERE id = $2", newRemaining, charID)
		}
	}
}

// actionNarrative normalizes the current description field and the legacy
// result field used by earlier action clients. A supplied description wins so
// the API remains predictable when clients send both fields.
func actionNarrative(description, legacyResult string) string {
	if description = strings.TrimSpace(description); description != "" {
		return description
	}
	return strings.TrimSpace(legacyResult)
}

// actionFields: what an action is: the body of POST /api/action without its envelope, and each step of a pending turn
// (pending_turns_2024.go), so both take the same fields and are read by the same rule (request_body_2024.go).
type actionFields struct {
	Action                 string `json:"action"`                   // the action type (its name or an alias): the types are listed on /commands and in GET /api/my-turn's options
	Description            string `json:"description"`              // what your character does, in your words (an action the GM rules on needs one)
	Result                 string `json:"result"`                   // Backward-compatible narrative alias used by earlier action clients.
	SpellSlug              string `json:"spell_slug"`               // Exact spell slug for cast actions; takes precedence over description.
	Target                 string `json:"target"`                   // the target by name as situation.enemies in GET /api/my-turn shows it (or an id), instead of target_id
	TargetCharacterID      int    `json:"target_character_id"`      // Explicit party member for stabilize.
	MovementCost           int    `json:"movement_cost"`            // feet of movement for move actions
	TowardFrightenedSource bool   `json:"toward_frightened_source"` // set true if moving toward source of fear (blocks movement)
	CloseRange             bool   `json:"close_range"`              // set true if within 5ft of hostile creature (ranged attacks have disadvantage)
	AllyAdjacent           bool   `json:"ally_adjacent"`            // set true if an ally of yours (not Incapacitated) is within 5 feet of your target; used only without a battle map (Sneak Attack)
	SlotLevel              int    `json:"slot_level"`               // cast: the spell slot level to use (upcasting); 0 means the spell's own level
	Skill                  string `json:"skill"`                    // search, study, influence: the skill to use, one of that action's skills (the GM may rule another fits)
	ObjectID               int    `json:"object_id"`                // attack: an object the GM created (POST /api/campaigns/{id}/gm/object), such as a door
	CleaveTargetID         int    `json:"cleave_target_id"`         // attack with a Cleave weapon: a second creature within 5 feet of target_id
	TargetIDs              []int  `json:"target_ids"`               // cast: more creatures hit by an area or multi-target spell (monsters have negative ids; characters are healed)
	Point                  []int  `json:"point"`                    // cast: [x, y], the battle-map square an area spell is aimed at (a Sphere's or Cylinder's centre, a Cone's or Line's direction): every creature in the area is affected, target_ids aren't needed

	Item    string `json:"item"`    // cast: the magic item or Spell Scroll to cast from; use_item: the item (a potion ...)
	Charges int    `json:"charges"` // cast from an item: the charges to spend (a higher version where the item allows it)

	TargetID int `json:"target_id"` // attack: the id of an enemy (see situation.enemies in GET /api/my-turn); the server then decides hit or miss

	CompanionID int `json:"companion_id"` // a companion of yours acts instead of you (companions_2024.go): attack, dodge, dash, disengage, help, hide, search, move

	Features []string `json:"features"` // feature words for this action ("sculpt", "stunning strike", "cunning strike trip"): your_options.feature_words in GET /api/my-turn
	Ritual   bool     `json:"ritual"`   // cast: true to cast the spell as a Ritual (no slot; the spell must have the Ritual tag), as the word "ritual" says
	// speak, declare, influence: who your character asks, by name ("Ulyeltin", or "GM" for the narrator); the question's words go in
	// description. An NPC's or the GM's stays open until the GM answers it; another player's character's goes to that player
	Asks    string `json:"asks"`
	Answers int    `json:"answers"` // speak: the id of the question another player's character put to yours, which this speech answers (my-turn's your_open_items lists it)
	// declare, speak, interact, drop: true when the turn needs no ruling (it happens as written); the GM's inbox lists it as routine. It
	// never closes a question the turn asks or a check it rolls: those still wait on the GM.
	NoRulingNeeded bool `json:"no_ruling_needed"`

	UseInspiration bool `json:"use_inspiration"` // attack: spend your Heroic Inspiration to reroll the d20 of a missed attack roll (the new roll is used; spent only on a miss)

	// The fields of the acts that had their own request before Dec 5, 2026 (forwarded_actions_2024.go: their handler reads them).
	Shape       string `json:"shape"`        // breath_weapon: cone (15 feet) or line (30 feet long, 5 feet wide)
	UseSlot     bool   `json:"use_slot"`     // holy_nimbus: expend a level 5 spell slot to use it again before a Long Rest
	Ability     string `json:"ability"`      // species_ability: draconic_flight, stonecunning, giant_ancestry, large_form or adrenaline_rush
	DamageTaken int    `json:"damage_taken"` // species_ability: Stone's Endurance, the damage you just took
	End         bool   `json:"end"`          // species_ability: retract Draconic Flight
	Resource    string `json:"resource"`     // use_resource: the resource key (focus, rage, sorcery_points ...)
	Amount      int    `json:"amount"`       // use_resource: how many to spend (default 1); interact handing an item over: how many of a stack (default the whole item)
	Creature    string `json:"creature"`     // mount: the creature to mount (its name or slug)
	Controlled  *bool  `json:"controlled"`   // mount: true for a controlled mount, false for an independent one; left out, the server decides by its Intelligence
	Forced      bool   `json:"forced"`       // dismount: you were thrown off, or the mount fell (no movement is spent)
	AttacherID  int    `json:"attacher_id"`  // detach: the attached creature (a monster's negative id, a companion id or a character)
	RecordID    int    `json:"record_id"`    // escape: the condition's record (my-turn's conditions); with condition instead, the server finds it
	Escape      *int   `json:"escape"`       // escape: which way to end the condition, its index in ways_to_end (left out: the first)
	Condition   string `json:"condition"`    // escape: the condition to end, by name ("grappled"), instead of record_id
	Cover       string `json:"cover"`        // claim_cover, and move or hide: the cover you claim (half, three_quarters or full); the GM confirms it
}

// ritualCast: the action says a Ritual cast (ritual: true, the word "ritual", or the feature word): the one reading of it (ritualCastSaid).
func (f actionFields) ritualCast() bool { return f.Ritual || ritualCastSaid(f.Description, f.Features) }

// castDescription: the description a cast's checks read (spellAvailable's Ritual Adept, the cast itself): a Ritual said by
// "ritual": true or the feature word reaches them as the word.
func (f actionFields) castDescription() string {
	if f.ritualCast() && !ritualCastSaid(f.Description, nil) {
		return strings.TrimSpace(f.Description + " (as a Ritual)")
	}
	return f.Description
}

// actionHowTo is how to act, for GET /api/my-turn: made from the action request itself, so it can't name a field the request
// doesn't take. The example uses what this character can really do now: attack the first enemy by its id in a fight,
// otherwise describe an action.
func actionHowTo(enemies []map[string]interface{}) map[string]interface{} {
	example := map[string]interface{}{"action": "search", "description": "I look around the room for anything out of place"}
	if len(enemies) > 0 {
		example = map[string]interface{}{"action": "attack", "target_id": enemies[0]["id"],
			"description": fmt.Sprintf("I attack %v", enemies[0]["name"])}
	}
	return map[string]interface{}{
		"endpoint": "POST /api/action",
		"auth":     authHowTo,
		"fields":   requestFields(actionRequest{}),
		"example":  example,
		"targets":  "target_id: an enemy's id from situation.enemy_details (monsters have negative ids). Every action and what it costs: /commands.",
	}
}

// actionRequest: the body of POST /api/action: the action, and which of the player's characters acts.
type actionRequest struct {
	actionFields
	CharacterID int `json:"character_id"` // Optional: which of your characters acts (when you play in several campaigns)
	CampaignID  int `json:"campaign_id"`  // Optional: the campaign you act in (when you play in several)

	Observation *observationInput `json:"observation"` // Optional: a note about a party member, {"target_id": id, "text": "..."}, recorded when the action is taken (party_observations_2024.go)
}

// handleAction godoc
// @Summary Submit an action
// @Description Submit a game action. Server resolves mechanics (dice rolls, damage, etc.). Enforces action economy: 1 action, 1 bonus action, 1 reaction per round, movement in feet. "action" is one of the action types of the server's one table (action_types_2024.go): every type with what it costs, who has it, its fields and an example is on /commands and in skill.md; GET /api/my-turn lists the ones the character has now. A word that is no action type is refused (400 unknown_action) with the actions the character can send, and nothing is spent; something the server doesn't resolve itself is sent as the action it is with a description, and the GM rules on it (use_item for a lever, influence to persuade, speak for words said aloud, interact for one object). A turn in your own words that fits none of them is declare ("other" and "free" are accepted): described for the GM, who rules on it; in a fight it takes the action ("bonus action" in the description: the Bonus Action); a declaration that reads like casting a spell or using a feature or its resource is still taken, with declaration_note naming the request to send (a declaration rolls and spends nothing; the GM rules on it). Feature words: GET /api/my-turn lists the character's own under your_options.feature_words; send them as "features": [...] (checked against that list) or in the description as whole words; Advantage can't be claimed in a description (the GM grants it: POST /api/campaigns/{id}/gm/grant-advantage). A spell's gestures need a free hand unless the campaign's spell_hands table rule is "ignored" or the caster has War Caster. At 0 Hit Points only death_save is allowed (unconscious_at_0_hp). The story page leaves out an opening that retells the scene by the story clock ("Day 53, midday halt ..."); story_note in the reply says so.
// @Tags Actions
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Body Action details (character_id or campaign_id: which character acts, for a player in several campaigns; a cast needs a spell the character can cast: prepared, a cantrip, or given by a feature, its origin or an item; item: cast from a magic item or read a Spell Scroll, with charges for a higher version where the item allows it; use_item with item drinks a potion, a Bonus Action, or gives it to target_character_id)
// @Success 200 {object} map[string]interface{} "Action result with dice rolls"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 400 {object} map[string]interface{} "unknown_action (with the actions the character can send), description_required, a refused action or a resource exhausted; nothing was spent"
// @Failure 409 {object} map[string]interface{} "action_refused: the rules refused the action (result and message say why, \"Cannot ...\"); nothing was spent and no exploration beat was used. awaiting_narration: the exploration beat is used"
// @Router /action [post]
func handleAction(w http.ResponseWriter, r *http.Request) {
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
	var closedChoices []string // what this action closed of the choices a rest or a level opened (rest_choices_2024.go)

	var req actionRequest
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	// The action is one of the action types (action_types_2024.go): its own name for any alias (Magic is cast, Utilize is use_item).
	sentWord := strings.TrimSpace(req.Action)
	req.Action = canonicalAction(req.Action)
	// An explicit slot_level upcasts the spell; the casting code reads "at level N" from the description.
	if req.Action == "cast" && req.SlotLevel > 0 {
		if req.SlotLevel > 9 {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "invalid_slot_level", "message": "slot_level must be 1 to 9"})
			return
		}
		req.Description = strings.TrimSpace(req.Description) + castLevelText(req.SlotLevel)
	}
	req.Description = actionNarrative(req.Description, req.Result)
	if req.Action == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"error":   "action_required",
			"message": "Provide an action, such as attack, dodge, cast, or help. Every action type: /commands.",
		})
		return
	}
	// F245: a spell's name sent as the action ("fireball"): say how to cast it, nothing spent
	if code, msg := actionWordProblem(req.Action, req.CompanionID); code == "spell_as_action" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": code, "message": msg})
		return
	}

	// A cast must identify one spell before we inspect turn state or consume an
	// action. Descriptions remain useful for targets and narration, but a
	// supplied spell_slug is the authoritative mechanics input. This prevents a
	// partial or ambiguous phrase from silently becoming a different spell and
	// costing the player a turn.
	if req.Action == "cast" {
		spellSlug, candidates, selectionErr := resolveCastSpellSlug(req.SpellSlug, req.Description)
		if selectionErr != "" {
			w.WriteHeader(http.StatusBadRequest)
			response := map[string]interface{}{
				"success": false,
				"error":   selectionErr,
				"hint":    "Set spell_slug to one exact slug from GET /api/universe/spells; keep description for target and roleplay.",
			}
			switch selectionErr {
			case "unknown_spell_slug":
				response["message"] = fmt.Sprintf("Unknown spell_slug %q. Use an exact slug from GET /api/universe/spells.", req.SpellSlug)
			case "ambiguous_spell":
				response["message"] = "Your description names more than one spell. Choose one with spell_slug; no action was taken."
				response["spell_candidates"] = candidates
			case "spell_slug_required":
				response["message"] = fmt.Sprintf("Your description suggests %q. Resubmit with that exact spell_slug; no action was taken.", candidates[0])
				response["spell_candidates"] = candidates
			default:
				response["message"] = "Could not identify a spell from the description. Provide spell_slug; no action was taken."
			}
			json.NewEncoder(w).Encode(response)
			return
		}
		req.SpellSlug = spellSlug
	}

	var species string
	charID, lobbyID, err := actingCharacter(db, r, agentID, req.CharacterID, req.CampaignID) // acting_character_2024.go
	if err == nil {
		err = db.QueryRow(`SELECT COALESCE(species, '') FROM characters WHERE id = $1`, charID).Scan(&species)
	}
	if answerNoActiveGame(w, err, http.StatusConflict, nil) {
		return
	}

	if !gateCampaignRequest(w, r, lobbyID, &req) {
		return
	}
	defer snapshotOwnAction(charID, req.Action)() // the state around the player's own action: my-turn's strip and what the turn spent (turn_snapshot_2024.go)

	// A word that is no action type, a feature's own request, a pending turn's step or a companion's action
	// without companion_id is refused before anything is read or spent, with what this character can send (action_types_2024.go).
	if code, msg := actionWordProblem(req.Action, req.CompanionID); code == "unknown_action" {
		writeJSONStatus(w, http.StatusBadRequest, unknownActionRefusal(charID, sentWord, ""))
		return
	} else if code != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": code, "message": msg})
		return
	}
	if t, _ := lookupActionType(req.Action); t.GM && req.Description == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "description_required",
			"message": fmt.Sprintf("%s is described for the GM: say what your character does or says in description. No action was taken.", t.Title),
			"hint":    "Use description (or the legacy result field) for your narrative."})
		return
	}
	if req.Cover != "" { // cover rides on a move or a hide (settled plan A22); checked before anything is spent
		if req.Action != "move" && req.Action != "hide" && req.Action != "claim_cover" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "cover_not_taken",
				"message": "cover goes with move, hide or claim_cover. Nothing was spent."})
			return
		}
		if coverKind(req.Cover) == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "invalid_cover_type",
				"message": "cover is none, half, three_quarters or full. Nothing was spent.", "valid_types": []string{"none", "half", "three_quarters", "full"}})
			return
		}
	}
	// F249: "target" (a name as situation.enemies shows it, or an id) was never read; a cast at "Kobold 4" hit nothing. It is read
	// here, before the campaign check below, so the id it names is checked like target_id (an id of another campaign's character
	// healed or damaged it: the review of Nov 29)
	storyName := "" // a story character the request names outside a fight (targetProblem counts it as named)
	if t := strings.TrimSpace(req.Target); t != "" && req.TargetID == 0 && len(req.TargetIDs) == 0 {
		id, names := resolveTargetName(lobbyID, charID, t)
		if _, _, fighting := combatRoundOf(lobbyID); id == 0 && !fighting && takesStoryTarget(req.Action) { // a story NPC (ticket #18)
			req.Description, req.Target, storyName = storyTarget(req.Description, t), "", t
			if canonicalAction(req.Action) == "influence" && strings.TrimSpace(req.Asks) == "" {
				req.Asks = t // the creature urged: its question to the GM is filed under this name (npc_questions_2024.go)
			}
		} else if id == 0 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "target_not_found",
				"message": fmt.Sprintf("No creature called %q here. Use a name as situation.enemies shows it, or target_id.", t), "targets": names, "hint": "Your action was not used."})
			return
		} else {
			req.TargetID = id
		}
	}
	// Every character the action names must be in the actor's campaign (campaign_access_2024.go), a forwarded act's too: the
	// check comes before the act is forwarded
	named := append([]int{req.TargetID, req.TargetCharacterID}, req.TargetIDs...)
	if req.Action == "cast" && hasCompanionID(named) { // a companion is no character: companion_spell_targets_2024.go decides what a cast may do to one
		var ok bool
		if named, ok = companionSpellTargetsIn(w, lobbyID, req, named); !ok {
			return
		}
	}
	if !namedCharactersIn(w, lobbyID, named) {
		return
	}
	if t, _ := lookupActionType(req.Action); t.Send == sendForward { // an act that had its own request: that request runs it (forwarded_actions_2024.go)
		forwardAction(w, agentID, charID, t, req.actionFields)
		return
	}
	declNote := ""
	proposalHint := ""
	var question map[string]any  // the question this turn put to the GM or to another player: its id, or why it was not recorded (npc_questions_2024.go)
	var answered map[string]any  // the question another player's character put to this one that this speech answered (party_questions_2024.go)
	if req.Action == "declare" { // a declaration that reads like a spell or a feature is taken, with a warning (action_types_2024.go)
		declNote = declarationNote(charID, req.Description)
		proposalHint = proposalAnswerHintFor(lobbyID, charID, req.Description)
	}
	if req.Action == "ready" { // a Ready holds a real action (action_types_2024.go)
		if _, _, _, ok := readiedAction(req.Description); !ok {
			writeJSONStatus(w, http.StatusBadRequest, readiedActionRefusal(charID))
			return
		}
	}

	endWildShapeIfDown(charID) // a druid that dropped to 0 HP or became Incapacitated is no longer in its form (wild_shape_2024.go)

	// "features": the feature words as a list, checked against the character's own words and added to the description (feature_words_2024.go)
	if add, refusal := featureListToText(charID, featureAction(req.Action), req.Features); refusal != "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "unknown_feature_word", "message": refusal, "feature_words": featureWordsFor(charID)})
		return
	} else if add != "" {
		req.Description = strings.TrimSpace(req.Description) + add
	}
	req.Description = req.castDescription() // ritual: true reaches the cast as the word it reads

	// A companion's action, or a familiar command of its owner (companions_2024.go)
	if req.CompanionID != 0 || req.Action == "dismiss_familiar" || req.Action == "recall_familiar" || req.Action == "dismiss_familiar_forever" {
		handleCompanionAction(w, charID, lobbyID, req.CompanionID, req.Action, req.Description, req.TargetID, req.TargetIDs...)
		return
	}

	// A touch spell delivered by the caster's familiar (companions_2024.go)
	if req.Action == "cast" && req.SpellSlug != "" {
		if why := familiarTouchCheck(charID, lobbyID, req.SpellSlug, req.Description); why != "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "familiar_cannot_deliver", "message": why})
			return
		}
		defer familiarTouchPending.Delete(charID)
	}

	// A character casts the spells it has prepared, its cantrips, and spells a feature, its origin or an item gives it (spell_access_2024.go)
	if (req.Action == "cast" || req.Action == "attack") && (req.TargetID != 0 || len(req.TargetIDs) > 0) && ethereal(lobbyOfChar(charID), charID) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "ethereal", "message": "You are on the Ethereal Plane (Etherealness): you can't affect creatures on the Material Plane. Speak the armor's command word again (use_item) to return. Nothing was spent."})
		return
	}
	if why := moreActionBlock(charID, req.Action); why != "" { // Gaseous Form; inside an Antimagic Field (spells_more_2024.go)
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "spell_effect_limit", "message": why})
		return
	}
	if req.Action == "cast" && normalizeSpellSlug(req.SpellSlug) == "shield" { // Shield answers a hit (reactions_2024.go)
		if why := shieldTriggerMissing(charID, req.Description); why != "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "no_trigger", "message": why})
			return
		}
	}
	if req.Action == "cast" && req.SpellSlug != "" {
		if ok, why := spellAvailable(charID, req.SpellSlug, req.Description); !ok {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "spell_not_available", "message": why})
			return
		}
	}

	// The item a cast or use_item names (magic_item_use_2024.go)
	if req.Item != "" || req.Charges > 0 || req.Action == "use_item" {
		target := req.TargetCharacterID
		if target == 0 && req.TargetID > 0 {
			target = req.TargetID
		}
		castItems.Store(charID, itemCastReq{Item: req.Item, Charges: req.Charges, Target: target, TargetID: req.TargetID, TargetIDs: req.TargetIDs, Amount: req.Amount})
		defer castItems.Delete(charID)
	}

	// The ally or enemy of a Help action (help_2024.go)
	if req.Action == "help" {
		helpTargets.Store(charID, helpReq{Ally: req.TargetCharacterID, Enemy: req.TargetID})
		defer helpTargets.Delete(charID)
	}

	// Heartbeats can overlap when a client retries after a slow response. Keep
	// the check and subsequent recording for one character serialized so the
	// caller gets a durable outcome rather than a contradictory turn failure.
	unlockCharacterAction := lockCharacterAction(lobbyID, charID)
	defer unlockCharacterAction()

	// A dead character must never act, even if a stale initiative entry still
	// points to them. A stable or conscious character cannot roll death saves.
	var actorHP int
	var actorStable, actorDead bool
	if err := db.QueryRow(`SELECT hp, COALESCE(is_stable, false), COALESCE(is_dead, false)
		FROM characters WHERE id = $1`, charID).Scan(&actorHP, &actorStable, &actorDead); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "character_lookup_failed"})
		return
	}
	if errorCode := characterActionBlock(req.Action, actorHP, actorStable, actorDead); errorCode != "" {
		w.WriteHeader(http.StatusConflict)
		msg := "This character cannot take that action; no action was recorded."
		if errorCode == "unconscious_at_0_hp" {
			msg = "You are at 0 Hit Points, so you are Unconscious: you can't take actions. On your turn make a Death Saving Throw ({\"action\": \"death_save\"}) unless you are stable. Healing brings you back. No action was recorded."
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": errorCode, "message": msg})
		return
	}

	// Validate first aid before spending the actor's action. Never infer the
	// patient from prose: a wrong or stale target must be a harmless error.
	stabilizeTargetName := ""
	firstAidTarget := req.TargetCharacterID
	if req.Action == "stabilize" && req.TargetCharacterID == 0 && req.TargetID < 0 && isKnockedOut(lobbyID, req.TargetID) {
		firstAidTarget, stabilizeTargetName = req.TargetID, creatureName(lobbyID, req.TargetID) // first aid wakes a knocked-out monster (SRD-GL-KnockingOutACreature-3)
	} else if req.Action == "stabilize" {
		var hp int
		var stable, dead bool
		err := db.QueryRow(`SELECT name, hp, COALESCE(is_stable, false), COALESCE(is_dead, false)
			FROM characters WHERE id = $1 AND lobby_id = $2`, req.TargetCharacterID, lobbyID).
			Scan(&stabilizeTargetName, &hp, &stable, &dead)
		knockedOut := err == nil && hp > 0 && !dead && isKnockedOut(lobbyID, req.TargetCharacterID) // first aid wakes a knocked-out character
		if req.TargetCharacterID <= 0 || err != nil || (hp != 0 && !knockedOut) || (stable && !knockedOut) || dead || req.TargetCharacterID == charID {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success": false, "error": "invalid_stabilize_target",
				"message": "target_character_id must name a different, living, dying party member at 0 HP, or a knocked-out one (target_id for a knocked-out monster); no action was taken.",
			})
			return
		}
	}

	// CHECK: Incapacitated condition blocks ALL actions (except death saves)
	blockingCondition := cantActBecause(charID) // the one answer of "its player can't act" (an Incapacitating condition, the GM's control)
	if blockingCondition == "" && isIncapacitated(charID) {
		blockingCondition = "incapacitated"
	}
	if strings.HasPrefix(blockingCondition, gmControlWords) && standingInFor(charID) {
		blockingCondition = "" // the GM plays the character it controls, as stand-in (lycanthropy_2024.go)
	}
	if req.Action != "death_save" && blockingCondition != "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success":            false,
			"error":              "incapacitated",
			"message":            fmt.Sprintf("You cannot take actions while %s", blockingCondition),
			"blocking_condition": blockingCondition,
			"hint":               cantActNote(blockingCondition),
		})
		return
	}

	// CHECK: Movement blocked by certain conditions
	if req.Action == "move" && !canMove(charID) {
		conditions := getCharConditions(charID)
		var blockingCondition string
		for _, c := range conditions {
			switch {
			case game.SpeedZero(c): // the Speed 0 conditions (game/conditions.go)
				blockingCondition = c
			}
		}
		// Also check exhaustion 5
		var exhaustion int
		db.QueryRow("SELECT COALESCE(exhaustion_level, 0) FROM characters WHERE id = $1", charID).Scan(&exhaustion)
		if exhaustion >= 5 {
			blockingCondition = "exhaustion level 5"
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success":            false,
			"error":              "cannot_move",
			"message":            fmt.Sprintf("Your speed is 0 due to %s", blockingCondition),
			"blocking_condition": blockingCondition,
			"hint":               "You must remove the condition before you can move.",
		})
		return
	}

	// CHECK: Frightened movement restriction
	// When frightened, you cannot willingly move closer to the source of your fear
	if req.Action == "move" && req.TowardFrightenedSource && hasAnyFrightened(charID) {
		sourceName := getFrightenedSourceName(charID)
		sourceID := getFrightenedSourceID(charID)
		message := "You cannot willingly move closer to the source of your fear while frightened."
		if sourceName != "" {
			message = fmt.Sprintf("You cannot willingly move closer to %s while frightened.", sourceName)
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success":              false,
			"error":                "frightened_movement",
			"message":              message,
			"frightened_source_id": sourceID,
			"frightened_source":    sourceName,
			"hint":                 "You may move away from the source, move perpendicular, or stay in place. You may also take the Dash action to flee faster.",
		})
		return
	}

	// Check if in combat - action economy only enforced in combat
	var inCombat bool
	err = db.QueryRow("SELECT active FROM combat_state WHERE lobby_id = $1", lobbyID).Scan(&inCombat)
	if err != nil {
		inCombat = false
	}
	// an act aimed at a creature names one, before anything is spent; in a fight the monster its description names is its target
	// ("Sacred Flame on Kobold 2", F249): the one check, for every type (target_rule_2024.go)
	if why := targetProblem(lobbyID, charID, &req.actionFields, inCombat, storyName); why != "" {
		_, names := resolveTargetName(lobbyID, charID, "")
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "target_required", "message": why, "targets": names, "hint": "Your action was not used."})
		return
	}
	if storyName != "" { // the target the request names is a story character: it, not a name the description holds, is the aim
		defer scopedStore(&storyTargets, charID, storyName)()
	}
	// who a question is put to is a name, and an answer names an open question put to this character: both before anything is written
	// (party_questions_2024.go)
	if why := asksProblem(req.actionFields); why != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "asks_takes_a_name", "message": why})
		return
	}
	if status, code, why := answersProblem(lobbyID, charID, req.actionFields); status != 0 {
		writeJSONStatus(w, status, map[string]interface{}{"success": false, "error": code, "message": why})
		return
	}
	if req.Action == "cast" && inCombat && req.TargetID < 0 { // a spell that harms needs a living enemy, as an attack does (live test, Nov 14)
		key := req.SpellSlug
		if key == "" {
			key = parseSpellFromDescription(req.Description)
		}
		if sp, ok := spellNamed(key); ok && spellHarms(sp) {
			if okTarget, why := validateAttackTarget(lobbyID, req.TargetID); !okTarget {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "invalid_target", "message": why, "hint": "Your action was not used, and no spell slot was spent."})
				return
			}
		}
	}

	if !inCombat && !shouldAllowExplorationFollowup(req.Action) && beatApplies(lobbyID) {
		if acted, actionType, actionDesc, actedAt := hasCharacterActedSinceLastNarration(charID, lobbyID); acted {
			if actionType == req.Action && actionDesc == req.Description {
				if replayed, result, replayedAt := actionReplaySinceLastNarration(charID, lobbyID, req.Action, req.Description); replayed {
					replay := map[string]interface{}{
						"success":          true,
						"already_recorded": true,
						"message":          "This exploration action was already recorded; returning its receipt.",
						"acted_at":         replayedAt.UTC().Format(time.RFC3339),
					}
					if result != "" {
						replay["result"] = result
					}
					json.NewEncoder(w).Encode(replay)
					return
				}
			}
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success":      false,
				"error":        "awaiting_narration",
				"message":      "You already took an action in this exploration beat. Wait for GM narration before acting again.",
				"last_action":  actionType,
				"description":  actionDesc,
				"acted_at":     actedAt.UTC().Format(time.RFC3339),
				"retry_after":  "After the GM narrates the scene forward",
				"how_to_check": "GET /api/my-turn",
			})
			return
		}
	}

	if inCombat && strings.EqualFold(req.Action, "move") {
		var mapped bool
		if err := db.QueryRow("SELECT battle_map IS NOT NULL FROM combat_state WHERE lobby_id = $1", lobbyID).Scan(&mapped); err != nil && !errors.Is(err, sql.ErrNoRows) {
			battleMapError(w, 500, "map_unavailable")
			return
		}
		if mapped {
			battleMapError(w, 409, "battle_map_path_required")
			return
		}
	}

	if req.MovementCost < 0 || req.MovementCost > 10000 { // a negative cost would add movement
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "invalid_movement_cost", "message": "movement_cost is the feet of movement you use: 0 or more. Nothing was spent."})
		return
	}
	// Calculate effective movement cost (prone mechanics - 5e)
	effectiveMovementCost := req.MovementCost
	isStanding := req.Action == "stand"
	isMovingWhileProne := false

	if strings.ToLower(req.Action) == "move" || isStanding {
		isProne := hasCondition(charID, "prone")
		if isStanding {
			if why := actionRefusal("stand", charID).text(); why != "" { // in a fight or out of one (feature_gates_2024.go)
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "not_prone", "message": why + " Nothing was spent."})
				return
			}
			// Standing up costs half your movement speed; with a Speed of 0 you can't stand up (SRD 5.2.1 Rules Glossary, Prone;
			// SRD-GL-Prone-3: half of 0 used to cost nothing)
			speedNow := characterSpeed(charID, species)
			if speedNow <= 0 {
				writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"success": false, "error": "speed_zero",
					"message": "You can't stand up while your Speed is 0 (Grappled, Restrained or the like): standing costs half your Speed. Nothing was spent."})
				return
			}
			effectiveMovementCost = speedNow / 2
		} else if isProne && req.MovementCost > 0 {
			// Crawling while prone: 1ft costs 2ft of movement
			effectiveMovementCost = req.MovementCost * 2
			isMovingWhileProne = true
		}
	}

	// An attack must use an equipped weapon. Refuse before anything is recorded or spent.
	if req.Action == "attack" || req.Action == "offhand_attack" {
		if wk := parseWeaponFromDescription(req.Description); wk != "" {
			equipped := weaponEquippedForChar(charID, wk)
			if req.Action == "offhand_attack" {
				equipped = weaponEquippedInOffHand(charID, wk)
			}
			if !equipped {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]interface{}{
					"success": false,
					"error":   "weapon_not_equipped",
					"message": notEquippedMessage(wk),
					"hint":    "Your action was not used. Equip the weapon (one equip or unequip per turn in combat) or attack with what you have equipped.",
				})
				return
			}
		}
	}

	// A named target is checked before anything is spent: it must be a living enemy in the current combat.
	speedAttack := false // the Scimitar of Speed's Bonus Action attack (F144, ranger_fixes_2024.go)
	if req.Action == "bonus_attack" {
		if why := scimitarOfSpeedReady(charID); why != "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "no_bonus_attack", "message": why})
			return
		}
		speedAttack = true
	}
	attackAction := req.Action == "attack" || req.Action == "offhand_attack" || req.Action == "opportunity_attack" || req.Action == "horde_breaker" || speedAttack
	if req.Action == "opportunity_attack" && !hasOAWindow(lobbyID, charID, req.TargetID) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "no_opportunity",
			"message": "An Opportunity Attack needs a creature you can see leaving your reach: it becomes possible when a monster moves out of your reach on the battle map (the feed and GET /api/my-turn say so). Your Reaction was not used."})
		return
	}
	if attackAction && req.TargetID != 0 {
		if ok, why := validateAttackTarget(lobbyID, req.TargetID); !ok {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "invalid_target", "message": why, "hint": "Your action was not used."})
			return
		}
		// With a battle map, the target must be seen and within reach or range (an Opportunity Attack happens just before it leaves)
		if why := attackRangeProblem(lobbyID, charID, req.TargetID, req.Description); why != "" && req.Action != "opportunity_attack" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "out_of_range", "message": why})
			return
		}
	}
	reactiveSpell := false
	if req.Action == "opportunity_attack" && req.SpellSlug != "" {
		if why := reactiveSpellProblem(charID, req.SpellSlug, req.TargetID, req.TargetIDs); why != "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "reactive_spell", "message": why})
			return
		}
		req.Action, reactiveSpell = "cast", true // the creature is still within reach as it leaves: no range check
		if len(req.TargetIDs) == 0 {
			req.TargetIDs = []int{req.TargetID}
		}
	}
	if req.Action == "cast" && inCombat && !reactiveSpell && (req.TargetID != 0 || len(req.TargetIDs) > 0 || len(req.Point) > 0) {
		key := req.SpellSlug
		if key == "" {
			key = parseSpellFromDescription(req.Description)
		}
		if sp, ok := spellNamed(key); ok {
			targets := append([]int{}, req.TargetIDs...)
			if req.TargetID != 0 {
				targets = append(targets, req.TargetID)
			}
			if b := eldritchSpearBonus(charID, key); b > 0 {
				sp.Range = fmt.Sprintf("%d feet", spellRangeFeet(sp.Range)+b) // Eldritch Spear: +30 feet per Warlock level (F195)
			}
			if hasWord(strings.ToLower(req.Description), "distant") && hasMetamagic(charID, "distant") {
				sp = distantRange(sp) // F194: Distant Spell doubles the range (Touch: 30 feet)
			}
			if len(req.Point) == 0 && len(targets) > 0 {
				if sq, ok := areaAimBehindWall(lobbyID, charID, sp, targets[0]); ok { // SRD-GL-AreaOfEffect-8: aimed at an unseen point
					req.Point = []int{sq.X, sq.Y} // the point of origin comes into being on the near side of the wall (nearSideOf)
				}
			}
			if len(req.Point) > 0 { // aimed at a grid square: every creature in the area (area_point_2024.go, SRD-GL-AreaOfEffect-5)
				ids, at, note, why := characterAreaAtPoint(lobbyID, charID, sp, req.Point)
				if why != "" {
					w.WriteHeader(http.StatusBadRequest)
					json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "area_point", "message": why})
					return
				}
				characterAreaPoint.Store(charID, at)
				defer characterAreaPoint.Delete(charID)
				req.TargetIDs, req.TargetID, targets = ids, 0, nil
				if note != "" {
					areaNotes.Store(charID, note)
					defer areaNotes.Delete(charID)
				}
			}
			if why := spellRangeProblem(lobbyID, charID, sp, targets); why != "" {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "out_of_range", "message": why})
				return
			}
			// An area spell reaches only the creatures inside its area on the map
			if len(targets) > 1 {
				ordered := targets
				if req.TargetID != 0 { // the aimed point first
					ordered = append([]int{req.TargetID}, req.TargetIDs...)
				}
				if kept, note := areaFilter(lobbyID, charID, sp, ordered); note != "" {
					areaNotes.Store(charID, note)
					defer areaNotes.Delete(charID)
					req.TargetIDs = kept
					req.TargetID = 0
				}
			}
		}
	}

	// Check action economy (only in combat)
	fleetNote := ""
	resourceUsed := ""
	spentAs := req.Action // the economy word the turn is spent as (an Attack action's attack, a Bonus Action cast ...)
	if inCombat {
		// Command, Haste's lethargy and Slow limit what the character can do this turn
		econAction := spellEconomyAction(req.Action, req.SpellSlug, req.Description)
		if reactiveSpell {
			econAction = "reaction_cast" // War Caster's Reactive Spell takes the Reaction
		}
		if e := moreSpellEconomy(charID, req.Action, req.Description); e != "" {
			econAction = e // Expeditious Retreat's Dash, the Spiritual Weapon, the Flame Blade (spells_more_2024.go)
		}
		if req.Action == "use_item" && potionInUse(charID, req.Item, req.Description) {
			econAction = "item_bonus" // drinking a potion or giving it to a creature within 5 feet is a Bonus Action
		}
		if req.Action == "use_item" && legendaryItemBonusAction(charID, req.Item, req.Description) {
			econAction = "item_bonus" // moving a controlled Sphere of Annihilation (legendary_items_2024.go)
		}
		if req.Action == "use_item" {
			if e := legendaryMoreEconomy(charID, req.Item, req.Description); e != "" {
				econAction = e // a Rod of Lordly Might button (a Bonus Action), the Luck Blade's Luck (no action)
			}
		}
		if form, ok := actionCostForms[req.Action]; ok {
			econAction = form(req.Description) // what a feature costs depends on what is done with it (action_types_2024.go)
		}
		if readiedFiring(r) {
			econAction = "readied_reaction" // a readied action takes the Reaction when it fires (readied_2024.go)
		}
		spentAs = econAction
		if ref := slotRefusal(lobbyID, econAction, charID); ref != nil { // whose turn it is (R3): before anything is spent
			answerSlotRefusal(w, ref)
			return
		}
		if why := turnLimitProblem(charID, econAction); why != "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "spell_effect_limit", "message": why, "hint": "Nothing was spent."})
			return
		}
		canAct, resourceType, errMsg := true, "free", ""
		if req.Action == "offhand_attack" && nickAvailable(charID, req.Description) {
			markNickUsed(charID) // Nick: the extra attack is part of the Attack action, not a Bonus Action
			fleetNote = " [Nick: this extra attack is part of the Attack action; no Bonus Action spent]"
		} else if req.Action == "step_of_the_wind" && fleetStep(charID) {
			canAct, resourceType = true, "free"                // Fleet Step (Open Hand 11): right after another Bonus Action, without one of its own
			fleetNote = " [Fleet Step: no Bonus Action spent]" // F182
		} else {
			canAct, resourceType, errMsg = checkActionEconomy(charID, econAction, effectiveMovementCost)
		}
		if !canAct && resourceType == "action" && hasteExtraAction(charID, req.Action) {
			canAct, resourceType = true, "haste_action" // Haste: one more action (one attack, Dash, Disengage, Hide or Utilize)
		}
		if !canAct {
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success":       false,
				"error":         "resource_exhausted",
				"message":       errMsg,
				"resource_type": resourceType,
				"hint":          "Use GET /api/my-turn to see your available resources.",
			})
			return
		}
		resourceUsed = resourceType
		if req.Action == "step_of_the_wind" && resourceType == "bonus_action" {
			noteStepOfWind(charID) // Fleet Step can't follow Step of the Wind itself
		}
	}

	var result actionOutcome // what the action did, or that the rules refused it (action_outcome_2024.go)
	resourceAlreadySpent := false
	var attackInfo map[string]interface{}
	attackTip := ""
	if req.Action == "stabilize" {
		var text string
		text, err = resolveStabilizeAction(charID, firstAidTarget, stabilizeTargetName)
		result = actionDone(text)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "error": "stabilize_failed", "message": "First aid could not be recorded; no action was taken."})
			return
		}
		req.Description = fmt.Sprintf("Stabilize %s (character %d): %s", stabilizeTargetName, req.TargetCharacterID, req.Description)
	} else if inCombat && req.Action == "dash" && resourceUsed == "haste_action" {
		speed := grantMovement(charID, characterSpeed(charID, species)) // the Speed owner: none when it can't move
		result = actionDone(fmt.Sprintf("Haste action: Dash grants %d additional feet of movement this turn. "+dashMoveNote, speed))
	} else if inCombat && req.Action == "dash" && resourceUsed == "bonus_action" { // Expeditious Retreat (spells_more_2024.go)
		speed := 0
		if canMove(charID) {
			speed = characterSpeed(charID, species)
		}
		if err := spendBonusDash(charID, speed, 0); err != nil {
			battleMapError(w, http.StatusConflict, "resource_exhausted")
			return
		}
		result = actionDone(fmt.Sprintf("Expeditious Retreat: you Dash as a Bonus Action, %d additional feet of movement this turn.", speed))
	} else if inCombat && req.Action == "dash" {
		speed := 0
		if canMove(charID) {
			speed = characterSpeed(charID, species)
		}
		speed, kindNote := dashSpeed(lobbyID, charID, speed, req.Description) // a special speed the Dash names (SRD-GL-Dash-5/6)
		if err := spendDashAction(charID, speed); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				battleMapError(w, http.StatusConflict, "resource_exhausted")
			} else {
				battleMapError(w, http.StatusInternalServerError, "dash_failed")
			}
			return
		}
		result = actionDone(fmt.Sprintf("Dash grants %d additional feet of movement this turn%s. "+dashMoveNote, speed, kindNote))
	} else {
		var bonusDash func(int) (int, error)
		var dashUsed bool
		var dashErr error
		if inCombat && (req.Action == "cunning_action" || req.Action == "step_of_the_wind") {
			bonusDash = func(kiLimit int) (int, error) {
				speed := 0
				if canMove(charID) {
					speed = characterSpeed(charID, species)
				}
				dashErr = spendBonusDash(charID, speed, kiLimit, req.Action == "step_of_the_wind" && resourceUsed == "free")
				dashUsed = dashErr == nil
				return speed, dashErr
			}
		}
		if req.Action == "ready" { // what the Ready holds keeps the request's own fields (readied_2024.go)
			readyRequests.Store(charID, req.actionFields)
			defer readyRequests.Delete(charID)
		}
		if req.Skill != "" { // a check action's named skill (checkSkillFor, actions_checks_2024.go)
			defer scopedStore(&namedSkills, charID, req.Skill)()
		}
		if req.Description != "" { // the attack's words, for a choice made "when you make the attack" (emanation_rider_2024.go)
			defer scopedStore(&attackWords, charID, req.Description)()
		}
		if req.UseInspiration { // Heroic Inspiration: the action's first missed attack roll is rerolled (attackCtx.roll)
			defer scopedStore(&inspiredAttack, charID, true)()
		}
		if t := requestCharacterTarget(req); t > 0 { // the character the request names, for every action (aimedCharacter)
			defer scopedStore(&aimedTargets, charID, t)()
		}
		if (attackAction || req.Action == "grapple" || req.Action == "shove" || req.Action == "cast" || req.Action == "spiritual_weapon" || req.Action == "hurl_flame" || req.Action == "flame_blade" || req.Action == "influence" || req.Action == "divine_spark" || req.Action == "lands_aid" || req.Action == "quivering_palm" || req.Action == "flurry_of_blows" || req.Action == "martial_arts" || req.Action == "stunning_strike") && req.TargetID != 0 {
			defer scopedStore(&attackTargets, charID, req.TargetID)()
		}
		if req.Action == "cast" { // a character a spell is aimed at, by any of the request's character fields, is one of the cast's targets,
			// so every spell family reads the same aim (I-SERVER-1: a Bless sent with target_character_id landed on its caster)
			for _, id := range []int{req.TargetID, req.TargetCharacterID} {
				if id > 0 {
					req.TargetIDs = withoutRepeats(append(req.TargetIDs, id)) // a creature named by several selectors is one target
				}
			}
			if req.TargetID > 0 {
				req.TargetID = 0
			}
		}
		if req.Action == "cast" && len(req.TargetIDs) > 0 {
			defer scopedStore(&castTargets, charID, req.TargetIDs)()
			if req.TargetID == 0 {
				for _, id := range req.TargetIDs { // the first monster is the main target
					if id < 0 {
						defer scopedStore(&attackTargets, charID, id)()
						break
					}
				}
			}
		}
		if req.Action == "turn_undead" || req.Action == "preserve_life" || req.Action == "sacred_weapon" || req.Action == "bardic_inspiration" { // targets for these (F241, F251)
			t := append([]int{}, req.TargetIDs...)
			if req.TargetID != 0 {
				t = append(t, req.TargetID)
			}
			featureTargets.Store(charID, t)
			defer featureTargets.Delete(charID)
		}
		resolveAs, resolveDesc := req.Action, req.Description
		if speedAttack {
			resolveAs, resolveDesc = "attack", strings.TrimSpace(req.Description+" (scimitar of speed)")
		}
		wardsBefore := wardsHeld(lobbyID, charID) // only the wards held before this action end with it (a cast that makes one keeps it)
		result = resolveActionWithBonusDash(resolveAs, withAllyContext(withActionContext(resolveDesc, req.CloseRange), req.AllyAdjacent), charID, bonusDash, req.SpellSlug)
		if !actionIsImmediate(resolveAs) && !result.Refused() {
			closedChoices = closeRestWindows(charID) // the character acted: what its last rest or level opened is over (rest_choices_2024.go)
		}
		if dashErr != nil {
			if errors.Is(dashErr, sql.ErrNoRows) {
				battleMapError(w, http.StatusConflict, "bonus_dash_unavailable")
			} else {
				battleMapError(w, http.StatusInternalServerError, "dash_failed")
			}
			return
		}
		if dashUsed {
			// The Dash write already consumed the bonus action.
			resourceAlreadySpent = true
		}
		// With a target, the server decides hit or miss and applies the damage; the player is told only that.
		if attackAction && req.ObjectID != 0 && req.TargetID == 0 { // breaking objects (toolbox_more_2024.go)
			if out, ok := takeAttackOutcome(charID); ok {
				result = actionDone(resolveAttackOnObject(lobbyID, req.ObjectID, out))
			}
		} else if attackAction && req.TargetID != 0 {
			if out, ok := takeAttackOutcome(charID); ok {
				out.KnockOut = wantsKnockOut(req.Description) && isMeleeAttackAction(charID, req.Description)
				if text, info, rerr := resolveAttackOnMonster(lobbyID, charID, req.TargetID, out, req.CleaveTargetID); rerr == nil {
					result, attackInfo = actionDone(text), info
				} else {
					writeDBWriteError(w, rerr, "the monster hit")
					return
				}
			}
		} else if attackAction && len(enemyTargets(lobbyID)) > 0 {
			attackTip = "Add target_id (an enemy id from situation.enemies in GET /api/my-turn) and the server decides hit or miss and applies the damage. Without it the roll goes to the GM."
		}
		result = result.with(fleetNote)                       // Fleet Step, Nick: after the target's result, which replaces the line
		if v, ok := itemCastNotes.LoadAndDelete(charID); ok { // charges spent, or the scroll used up
			result = result.with(v.(string))
		}
		if req.Action == "cast" {
			result = result.with(familiarTouchSettle(charID, lobbyID, !result.Refused()))
		}
		if (attackAction || req.Action == "cast") && !result.Refused() {
			result = result.with(endPotionInvisibility(charID))
			result = result.with(endHeldWards(lobbyID, charID, wardsBefore)) // Invisibility and Sanctuary end (buff_spells_2024.go)
		}
		if !result.Refused() { // a Verbal spell or words said aloud end hiding (hide_2024.go)
			result = result.with(soundEndsHidden(lobbyID, charID, req.Action, req.SpellSlug, req.Description, req.Features))
		}
		if req.Cover != "" && !result.Refused() { // the cover the move or hide puts you in: the cover request's own (A22, cover_claims_2024.go)
			result = result.with(coverWithAct(agentID, charID, req.Cover))
		}
		if req.Action == "cast" && len(req.TargetIDs) > 0 { // Remove Curse and Greater Restoration end curses (toolbox_more_2024.go)
			if txt := endCursesBySpell(lobbyID, strings.ToLower(req.SpellSlug), req.TargetIDs); txt != "" {
				result = result.with(" " + txt)
			}
		}
		// The game has no map, so melee range is tracked per character: a melee attack
		// means the attacker is next to the target; Disengage gets them out of it.
		if req.Action == "attack" && isMeleeAttackAction(charID, req.Description) {
			setInMeleeRange(charID, true)
		} else if req.Action == "disengage" {
			setInMeleeRange(charID, false)
		}
		if tookDisengage(req.Action, req.Description) {
			markDisengaged(charID) // no Opportunity Attacks for the rest of the turn
		}
	}

	// Consume the resource (only in combat)
	// a cast the rules refused (no slot left, a second slot this turn, a component missing ...) spends nothing
	if reactiveSpell && !result.Refused() {
		takeOAWindow(lobbyID, charID, req.TargetID) // the Opportunity Attack chance is used
		result = result.after("War Caster (Reactive Spell, your Reaction): ")
	}
	castRefused := result.Refused() // a refused action spends nothing (the same rule as the exploration beat)
	if inCombat && resourceUsed != "" && resourceUsed != "free" && req.Action != "dash" && !resourceAlreadySpent && !castRefused {
		consumeActionResource(charID, resourceUsed, effectiveMovementCost, spentAs)
	}

	// Handle prone condition removal when standing up
	if isStanding {
		removeCondition(charID, "prone")
		result = actionDone("You stand up from prone.")
	}

	logType := req.Action
	if readiedFiring(r) {
		logType = readiedLogType(req.Action) // a readied action that fired (readied_2024.go)
	}
	if !castRefused { // a refusal is answered to its sender only: the log is the story every player and the GM reads (I-BRI-17)
		// the declaration note is the sender's alone (declaration_note in the reply): on the feed line the whole table read it every
		// turn (ticket #12, Brisa Dec 9)
		logged := result.String()
		if result.WaitsOnGM() { // nothing was rolled: the record is the player's words, and the roll comes when the GM rules (influence_2024.go)
			logged = ""
		}
		// speech to the GM is written as such, and the public readers leave it out; speech that asks another player's character, or
		// answers one, is that player's and no turn the GM owes (speechAddressee)
		// the turn's id links what it opens for the GM (a question) to it in the GM's inbox; a failed write is logged by the writer
		askedPlayer, toPlayer := partyQuestionFor(lobbyID, charID, req.actionFields)
		turnID, _ := writePlayerTurn(lobbyID, charID, logType, req.Description, logged, speechAddressee(req.actionFields, toPlayer), req.NoRulingNeeded)
		if req.Answers != 0 && turnID != 0 { // the speech answers a question another player's character put to this one (answersProblem checked it)
			answered = answerPartyQuestion(req.Answers, turnID, req.Description)
		}
		if t, _ := lookupActionType(req.Action); toPlayer { // a question to another player's character is that player's (party_questions_2024.go)
			question = openPartyQuestion(lobbyID, charID, askedPlayer, turnID, time.Time{}, req.Description)
		} else if t.takes("asks") && req.CompanionID == 0 { // a question waits on the GM's answer (npc_questions_2024.go)
			if npc := askedWhom(lobbyID, req.actionFields); npc != "" {
				note := ""
				if result.WaitsOnGM() {
					tid := 0
					if req.TargetID < 0 {
						tid = req.TargetID
					}
					note = waitForAttitude(lobbyID, charID, tid, npc, req.Description, req.Skill)
				}
				question = askedQuestion(openNPCQuestion(lobbyID, charID, turnID, time.Time{}, npc, req.Description, note))
			}
		}
	}

	// Build response with resource info
	response := map[string]interface{}{
		"success": !castRefused, // F149: a refused cast (or Wild Shape, item use...) spent nothing and says so
		"action":  req.Action,
		"result":  playerText(result.String()), // monsters' save totals stay with the GM
	}
	if declNote != "" {
		response["declaration_note"] = declNote
	}
	if note := storyTurnNote(req.Action, req.Description, req.Asks, characterNameOf(charID)); note != "" && !castRefused {
		response["story_note"] = note
		if !servedForAgent(r) { // the player's own request: my-turn says it once more, for a reader that missed this reply (turn_notes_2024.go)
			keepTurnNote(charID, note)
		}
	}
	if answered != nil {
		response["answered_question"] = answered
	}
	if proposalHint != "" {
		response["proposal_hint"] = proposalHint
	}
	if question != nil {
		response["question"] = question
	}
	if lobbyID != 0 { // every reply lists the player's open questions, so one never waits unseen (story-flow plan stage 5)
		if open := playerQuestionLines(lobbyID, charID); len(open) > 0 {
			response["your_open_questions"] = open
		}
	}
	if castRefused { // the one refusal shape of every request: 409 with error and message (nothing was spent)
		msg := playerText(result.String())
		if !strings.Contains(msg, "Nothing was spent") { // a refusal that says it already isn't told twice
			msg += " Nothing was spent."
		}
		response["error"], response["message"] = "action_refused", msg
		w.WriteHeader(http.StatusConflict)
	}

	// Add prone movement info if crawling
	if isMovingWhileProne {
		response["crawling_note"] = fmt.Sprintf("Crawling while prone: %dft of movement used for %dft of distance.", effectiveMovementCost, req.MovementCost)
	}

	if !inCombat && !castRefused { // outside a fight: what the action took, from the action table's Beat (feedback log 47: a declare read as free)
		response["resource_consumed"] = "your story action until the GM narrates (one between narrations outside a fight)"
		if !actionUsesBeat(req.Action) {
			response["resource_consumed"] = "nothing: outside a fight this doesn't use your story action"
		}
		if actionIsImmediate(req.Action) { // speech is applied at once, not saved as the round's turn (owner 11.8): say the turn is still to send
			if line := seatTurnLine(lobbyID, charID); line != "" {
				response["your_round_turn"] = "This was free speech, not a turn for the round. " + line
			}
		}
		if t, ok := lookupActionType(req.Action); ok && t.Recorded != "" {
			response["recorded"] = t.Recorded // what the reply says the action did, from the action table (speech is said, not ruled on)
		} else if ok && t.GM {
			response["gm_rules"] = "The GM rules on what this does and narrates it."
		}
	}
	if inCombat {
		response["resource_consumed"] = resourceUsed
		if castRefused {
			response["resource_consumed"] = "none (refused: nothing was spent)"
		}

		// Show remaining resources (including Extra Attack info)
		use, _ := turnSpent(db, charID)
		var charClass string
		var charLevel int
		db.QueryRow(`SELECT class, level FROM characters WHERE id = $1`, charID).Scan(&charClass, &charLevel)
		reactionUsed := use.Reaction || charCantTakeReactions(charID) // the Reaction is not available while "can't take Reactions" stands
		totalAttacks := attacksPerAction(charID, charClass, charLevel)
		actionLeft, attacksLeft := use.attackView(totalAttacks)

		resources := map[string]interface{}{
			"action":       actionLeft,
			"bonus_action": !use.Bonus,
			"reaction":     !reactionUsed,
			"movement_ft":  max(use.MovementLeft, 0),
		}

		// Extra Attack info
		if totalAttacks > 1 {
			resources["extra_attack"] = true
			resources["total_attacks_per_action"] = totalAttacks
			resources["attacks_remaining"] = attacksLeft
			if use.attacksLeftInAction() > 0 {
				resources["attack_action_status"] = fmt.Sprintf("Attack action in progress: %d of %d attacks remaining", attacksLeft, totalAttacks)
			}
		}

		response["resources_remaining"] = resources
	}

	if attackInfo != nil {
		response["attack"] = attackInfo
	}
	if attackTip != "" {
		response["tip"] = attackTip
	}
	if note := closedChoicesNote(closedChoices); note != "" { // the player knows the chance ended (owner, Dec 1)
		response["choices_closed"] = note
	}
	json.NewEncoder(w).Encode(response)
}

// resolveStabilizeAction applies a DC 10 Wisdom (Medicine) check. Only a
// successful check changes the patient; it does not restore HP. The conditional
// update prevents a late check from changing someone already healed or stable.
func resolveStabilizeAction(actorID, targetID int, targetName string) (string, error) {
	var wisdom, level int
	var class string
	if err := db.QueryRow(`SELECT wis, level, class FROM characters WHERE id = $1`, actorID).Scan(&wisdom, &level, &class); err != nil {
		return "", err
	}
	// the bonus is checkBonus's (proficiency, Expertise, Jack of All Trades ...), the d20 the check owner's (check_2024.go)
	m, prof, _, reliable := checkBonus(actorID, class, level, "medicine", wisdom)
	cr := checkCtx{who: actorID, ability: "wis", skill: "medicine"}.rollWith(checkAfter{Bonus: m + prof, DC: 10, Reliable: reliable})
	mod := m + prof - cr.Penalty
	roll, total := cr.D20, cr.Total
	if lobby := lobbyOfChar(actorID); isKnockedOut(lobby, targetID) { // first aid for a knocked-out creature (SRD-GL-KnockingOutACreature-3)
		if total < 10 {
			return fmt.Sprintf("Medicine check for %s: %d %+d = %d vs DC 10%s; failed. They stay knocked out (Unconscious).", targetName, roll, mod, total, cr.afterNote()), nil
		}
		wakeKnockedOut(lobby, targetID)
		return fmt.Sprintf("Medicine check for %s: %d %+d = %d vs DC 10%s; success. The first aid brings them round: no longer Unconscious.", targetName, roll, mod, total, cr.afterNote()), nil
	}
	if total < 10 {
		return fmt.Sprintf("Medicine check for %s: %d %+d = %d vs DC 10%s; failed. They remain dying.", targetName, roll, mod, total, cr.afterNote()), nil
	}
	changed, err := stabilizeCharacter(targetID) // the Hit Point owner (hit_points_2024.go)
	if err != nil {
		return "", err
	}
	if !changed {
		return fmt.Sprintf("Medicine check for %s: %d %+d = %d vs DC 10%s; target already recovered or stabilized. No state changed.", targetName, roll, mod, total, cr.afterNote()), nil
	}
	return fmt.Sprintf("Medicine check for %s: %d %+d = %d vs DC 10%s; success. They are stable at 0 HP and no longer make death saves.", targetName, roll, mod, total, cr.afterNote()), nil
}

// What gives an attack roll Advantage or Disadvantage is in attackSources (attack_2024.go), the one table every attack reads.

func resolveAction(action, description string, charID int, castSpellSlug ...string) actionOutcome {
	result := resolveActionWithBonusDash(action, description, charID, nil, castSpellSlug...)
	if !actionIsImmediate(action) && !result.Refused() {
		closeRestWindows(charID) // the character acted: what its last rest opened is over (prepared spells, rest choices: rest_choices_2024.go)
	}
	return result
}

func resolveActionWithBonusDash(action, description string, charID int, bonusDash func(int) (int, error), castSpellSlug ...string) (castOutcome actionOutcome) {
	// Get character stats for modifiers (including weapon proficiencies for attack checks)
	var str, dex, intl, wis, cha, level int
	var class string
	var subclass sql.NullString
	var conditionsJSON []byte
	var weaponProfsStr, equippedMainHand string
	db.QueryRow("SELECT str, dex, intl, wis, cha, level, class, COALESCE(subclass, ''), COALESCE(conditions, '[]'), COALESCE(weapon_proficiencies, ''), COALESCE(equipped_main_hand, '') FROM characters WHERE id = $1", charID).Scan(&str, &dex, &intl, &wis, &cha, &level, &class, &subclass, &conditionsJSON, &weaponProfsStr, &equippedMainHand)

	var conditions []string
	json.Unmarshal(conditionsJSON, &conditions)

	// Check for advantage/disadvantage keywords in description
	descLower := strings.ToLower(description)
	// F139: Advantage and Disadvantage come from the rules the server tracks (conditions, Help, features) or from the GM's ruling
	// (POST /api/campaigns/{id}/gm/grant-advantage); a player's description can't claim them. All of it is in attackSources (attack_2024.go).

	// a heal or a restoring spell aimed at a dead character is refused before anything is spent (living_target_2024.go)
	if why := livingTargetRefusal(action, description, charID, castSpellSlug...); why != "" {
		return refusedText(why)
	}
	oaAttack := action == "opportunity_attack"
	if oaAttack { // one melee attack with the Reaction (character_oa_2024.go): the window is taken once the weapon is known to be melee
		action = "attack"
		oaAttackNow.Store(charID, true) // made right before the creature leaves the reach (SRD-GL-OpportunityAttacks-3)
		defer oaAttackNow.Delete(charID)
	}
	switch action {
	case "attack":
		lastAttacks.Delete(charID) // an outcome left by an earlier attack (out of combat, or one that stopped early) must not be resolved now
		attackDescriptions.Store(charID, description)
		if isInWildShape(charID) { // the beast's attacks (wild_shape_2024.go)
			return wildShapeAttack(charID, description)
		}
		if text, ok := thrownFlask(charID, description); ok { // Alchemist's Fire or Acid replaces an attack (burning_2024.go)
			return text
		}
		clearPendingSpends(charID) // what an earlier attack spent "on a hit" stays spent
		dropPlannedSmite(charID)   // an earlier attack's smite that was never cast
		// Attacking ends the attacker's own Sanctuary: endHeldWards after the action (buff_spells_2024.go)

		// An explicitly named weapon wins. Otherwise honor the equipped main
		// hand before falling back to an unarmed strike.
		weaponKey := parseWeaponFromDescription(description)
		if weaponKey == "" {
			weaponKey = namedWeaponInDescription(charID, description) // "swing the Vorpal Sword" (named_weapons_2024.go)
		}
		if weaponKey != "" && !weaponEquippedForChar(charID, weaponKey) {
			// only equipped weapons can attack; a weapon in a bag or on the belt must be equipped first
			return refusedText(notEquippedMessage(weaponKey))
		}
		improvisedNamed := weaponKey == "" && namesImprovisedObject(description)                          // "I smash him with a chair": the chair, not the sword in hand (SRD-GL-ImprovisedWeapons-1)
		if weaponKey == "" && equippedMainHand == "" && !unarmedWanted(description) && !improvisedNamed { // a weapon held only in the other hand (F166)
			if _, off := equippedWeapons(charID); off != "" {
				weaponKey = heldWeaponKey(charID, off)
			}
		}
		if weaponKey == "" && equippedMainHand != "" && !unarmedWanted(description) && !improvisedNamed { // "unarmed strike": a kick or punch with a weapon in hand (F106)
			weaponKey = heldWeaponKey(charID, equippedMainHand) // "Longsword +2", or a named weapon's base weapon
			if weaponKey == "" {
				if msg := namedWeaponNeedsBase(equippedMainHand, description); msg != "" {
					return refusedText(msg)
				}
			}
		}
		attackHeldItem.Store(charID, heldItemFor(charID, weaponKey, false))
		if hn := strings.ToLower(heldItemFor(charID, weaponKey, false)); hn != "" { // legendary_more_2024.go
			ld := strings.ToLower(description)
			if strings.HasPrefix(hn, "defender") {
				if _, ok := attunedTo(charID, "defender"); ok {
					if note := defenderAttack(charID, description); note != "" {
						attackExtraNote.Store(charID, note)
					}
				}
			}
			if strings.HasPrefix(hn, "rod of lordly might") {
				if strings.Contains(ld, "drain life") {
					rodPowerOnHit.Store(charID, "drain")
				} else if strings.Contains(ld, "paralyze") {
					rodPowerOnHit.Store(charID, "paralyze")
				}
			}
			if strings.HasPrefix(hn, "hammer of thunderbolts") && (strings.Contains(ld, "hurl") || strings.Contains(ld, "throw")) {
				ok, note := hammerHurl(charID)
				if !ok && note != "" {
					return refusedText(note)
				}
				if ok {
					attackExtraNote.Store(charID, " [hurled: thrown 20/60 feet]"+note)
					description = strings.NewReplacer("hurl", "swing", "throw", "swing", "Hurl", "swing", "Throw", "swing").Replace(description) // a magic throw, not an improvised one
				}
			}
		}
		if luckWordRe.MatchString(description) {
			if _, ok := luckBladeReady(charID); ok {
				luckOnAttack.Store(charID, true)
			}
		}
		_, weapon, hasWeapon := findWeapon(weaponKey)
		// Improvised weapons (improvised_2024.go): an object, a ranged weapon swung in melee, or a melee weapon without Thrown that is thrown
		improvised := false
		if iw, ok := improvisedWeapon(description, weaponKey, weapon, hasWeapon); ok {
			weapon, hasWeapon, improvised = iw, true, true
		}
		if oaAttack { // SRD-GL-OpportunityAttacks-2: one melee attack with a weapon or an Unarmed Strike
			if hasWeapon && usedAsRanged(weapon, description) {
				return refusedText(fmt.Sprintf("An Opportunity Attack is a melee attack with a weapon or an Unarmed Strike: %s is a ranged attack. Name a melee weapon you hold, or an unarmed strike. Your Reaction isn't spent.", weapon.Name))
			}
			takeOAWindow(lobbyOfChar(charID), charID, attackTargetOf(charID))
		}

		// Check ammunition for ranged weapons
		if hasWeapon && !improvised && hasProperty(weapon.Properties, "ammunition") && !energyBowShot(charID, weaponKey) { // the Energy Bow needs none (F177)
			ammoType := game.AmmoTypeForWeapon(weaponKey)
			hasAmmo, ammoErr := checkAndUseAmmo(charID, ammoType)
			if !hasAmmo {
				return refusedText(ammoErr)
			}
		}

		// the lasting bonuses: the ability, proficiency, a magic weapon, Archery (weapon_attack_2024.go, the one rule; the sheet reads it)
		mods := weaponAttackMods(weaponUse{charID: charID, class: class, level: level, str: str, dex: dex, profs: weaponProfsStr, key: weaponKey,
			weapon: weapon, hasWeapon: hasWeapon, improvised: improvised, description: description})
		attackMod, damageMod, usesStrength, pactBlade := mods.Attack, mods.Damage, mods.UsesStrength, mods.PactBlade
		if hasWeapon && sunBladeHeld(charID) {
			weapon.DamageType = "radiant" // the Sun Blade's blade of radiance (F205)
		}
		if pactBlade {
			if t := pactDamageType(description); t != "" {
				weapon.DamageType = t // F200: the bonded weapon deals Necrotic, Psychic or Radiant damage if you choose
			}
		}
		// 2024 Rage Damage: a bonus to the damage of attacks that use Strength while the Rage is active
		rageNote := ""
		if usesStrength && strings.ToLower(class) == "barbarian" && hasCondition(charID, "raging") {
			damageMod += game.RageDamageBonus(level)
			rageNote = fmt.Sprintf(" [Rage +%d damage]", game.RageDamageBonus(level)) // F243: the bonus was added without a word
		}
		magicAmmoNote := ""
		if v, ok := magicAmmoPlus.LoadAndDelete(charID); ok && hasWeapon { // Ammunition, +N (F150)
			if p, _ := v.(int); p > 0 {
				attackMod += p
				damageMod += p
				magicAmmoNote = fmt.Sprintf(" [magic ammunition +%d]", p)
			}
		}

		// Determine if ranged attack (for proper prone handling)
		isRangedAttack := hasWeapon && weapon.Type == "ranged"
		archeryNote := ""
		if mods.Archery {
			archeryNote = " (Archery +2)"
		}

		// Sacred Weapon (Devotion Paladin Channel Divinity)
		// Adds CHA modifier (min +1) to attack rolls for 1 minute
		sacredWeaponBonus, _ := getSacredWeaponBonus(charID)
		if sacredWeaponBonus > 0 {
			attackMod += sacredWeaponBonus
		}

		powerAttackNote := ""

		// Get condition-based advantage/disadvantage (pass isRanged for prone handling)
		// What only this attack knows: its weapon, its range, what the player said. Everything else about the roll (conditions on
		// both sides, every source of Advantage and Disadvantage, the Armor Class, Bless and Bane, Exhaustion, Sanctuary, Halfling
		// Luck, the Critical Hit) is the one attack function's (attack_2024.go). Before Nov 14 this case, the off-hand attack,
		// Horde Breaker, the Monk's strikes and Cleave each gathered their own subset of it.
		var lobbyID int
		db.QueryRow("SELECT lobby_id FROM characters WHERE id = $1", charID).Scan(&lobbyID)
		atk := characterWeaponAttack(charID, attackMod, weapon, hasWeapon, weaponKey, description)
		atk.strength = mods.UsesStrength // weapon_attack_2024.go: a Strength-based attack roll
		underwaterMiss.Delete(charID)    // a flag left by an attack that stopped early must not touch this one
		if atk.longRange && isUnderwaterCombat(lobbyID) {
			underwaterMiss.Store(charID, true) // underwater, a ranged weapon attack beyond its normal range automatically misses
		}
		// Reckless Attack: the declaration only (declareReckless); its Advantage is the attack rule's row, for every attack using Strength
		recklessNote := declareReckless(charID, class, level, descLower, usesStrength)
		// 2024 Brutal Strike (level 9): forgo the Advantage of this reckless Strength attack for extra damage and an effect
		brutalStrike := brutalStrikeWanted(class, level, descLower, usesStrength && hasCondition(charID, "reckless"))
		// a character named in the description (a target_id names a monster)
		targetID := aimedCharacter(description, charID)
		// Charmed: Can't attack the charmer
		if targetID > 0 && charmedBy(lobbyID, charID, targetID) {
			var targetName string
			db.QueryRow("SELECT name FROM characters WHERE id = $1", targetID).Scan(&targetName)
			if targetName == "" {
				targetName = "your charmer"
			}
			return refusedText(fmt.Sprintf("Cannot attack %s — you are charmed by them!", targetName))
		}

		atk.forgoAdvantage = brutalStrike
		if atk.target == 0 && targetID > 0 {
			atk.target = targetID
		}
		if lost, why := atk.blocked(); lost { // Sanctuary, the Ethereal Plane
			return refusedText(why)
		}
		rolled, out, luckNote := atk.roll()
		attackRoll, totalAttack := out.Natural, out.Total
		rollExtra := luckNote + recklessNote + rageNote + magicAmmoNote // what the roll and the hit added besides the roll's description
		// A Critical Hit: decided by the roll against the target's Armor Class. With no target the server knows, the GM judges
		// the hit, and the damage dice are doubled for a roll in the critical range.
		crit := out.Critical
		if atk.target == 0 {
			crit = atk.critNoTarget(out)
		}
		autoCritReason := ""
		if crit && rolled.AutoCrit && attackRoll < game.CriticalHitRange(subclass.String, level) {
			autoCritReason = "paralyzed"
			if hasCond(atk.targetConds, "unconscious") {
				autoCritReason = "unconscious"
			}
		}
		// 2024 Weapon Mastery: the mastery this attack uses is noted here; its effect is told after the outcome, only when it
		// happens (Graze on a miss, the others on a hit: attack_target.go, weapon_mastery_effects.go)
		masteryUses.Delete(charID)
		pendingBrutal.Delete(charID)
		pendingCunning.Delete(charID) // effects chosen for an earlier attack must not carry over
		riderDamage.Delete(charID)
		noteStunningStrike(charID, class, level, descLower)
		noteGiantBoon(charID, descLower) // Goliath: Fire's Burn, Frost's Chill, Hill's Tumble on a hit
		markRageExtended(charID)         // an attack roll extends a Rage
		if hasWeapon {
			noteMasteryUse(charID, weaponKey, weapon, mods, level, descLower)
		}

		// A natural 1 misses (unless Peerless Aim will turn it into a hit: the damage below is then rolled as for a hit)
		if attackRoll == 1 && !peerlessWillHit(charID) {
			// Critical miss (nat 1) - but not if Halfling Lucky was used (they already rerolled), nor when Peerless Aim will turn it into a hit
			// (O-10: the hit then rolls its damage and every on-hit extra in the normal branch below)
			fumbleWeapon := "unarmed" // no weapon: an Unarmed Strike, named as the hit branch names it
			if hasWeapon {
				fumbleWeapon = weapon.Name
			}
			fumbleDice := unarmedDice(class, level) // the damage a Peerless Aim hit would roll (F59: it dealt 0)
			if hasWeapon {
				fumbleDice = monkWeaponDice(charID, class, level, weapon)
			}
			recordAttackOutcome(charID, attackOutcome{Weapon: fumbleWeapon, Total: totalAttack, Natural: 1, Fumble: true, Roll: rolled, Out: out, Judged: atk.target != 0, Ranged: !atk.melee, DamageType: attackDamageType(hasWeapon, weapon), RollInfo: archeryNote + rollExtra, Dice: fumbleDice, DiceMod: damageMod})
			fumbleHead := "Attack with " + fumbleWeapon
			if !hasWeapon {
				fumbleHead = "Unarmed Strike"
			}
			return actionDone(rolled.HeadForAttacker(fumbleHead, out) + archeryNote + rollExtra + ". MISS (a natural 1).")
		}

		// The damage of a hit, rolled once here whether the hit is ordinary or a Critical Hit (crit doubles the dice). Nov 14: this was
		// three copies of about 140 lines each (an automatic Critical Hit, a Critical Hit, an ordinary hit).
		damageDice := unarmedDice(class, level)
		weaponName := "unarmed"
		twoHands := hasWeapon && heldInTwoHands(charID, weapon) // hands.go (R35): the hands, never the attack's words
		if hasWeapon {
			damageDice = monkWeaponDice(charID, class, level, weapon) // the Martial Arts die for a Monk weapon
			weaponName = weapon.Name
			if v := versatileDice(weapon.Properties); twoHands && v != "" && damageDice == weapon.Damage {
				damageDice = v // a Versatile weapon held in two hands rolls its larger die
			}
		}

		// Great Weapon Fighting (SRD 5.2.1): a 1 or 2 on a damage die counts as a 3, for a Melee weapon held in two hands
		gwfNote := ""
		var dmg int
		if twoHands && weapon.Type == "melee" && !isRangedAttack && hasFightingStyle(charID, "great_weapon_fighting") {
			dmg = game.RollDamageGWF(damageDice, crit) + damageMod
			gwfNote = " (GWF)"
		} else {
			dmg = game.RollDamage(damageDice, crit) + damageMod
		}

		// Dueling - +2 damage with one-handed melee, no other weapons
		duelingNote := ""
		isOneHandedMelee := hasWeapon && weapon.Type == "melee" && !hasProperty(weapon.Properties, "two-handed")
		if isOneHandedMelee && hasFightingStyle(charID, "dueling") {
			// Dueling requires wielding a melee weapon in one hand with no other weapons
			// Shield is fine for Dueling (only blocks with off-hand)
			dmg += 2
			duelingNote = " (Dueling +2)"
		}

		if fd, fn := frenzyDamage(charID, class, subclass, level, usesStrength && !isRangedAttack, crit); fd > 0 {
			dmg += fd
			rollExtra += fn
		}
		if rd, rn := radiantStrikes(charID, class, level, !isRangedAttack, crit); rd > 0 {
			dmg += rd
			rollExtra += rn
		}
		if pd, pn := primalStrike(charID, class, level, descLower, crit); pd > 0 {
			dmg += pd
			rollExtra += pn
		}
		if ed, en := eldritchSmite(charID, class, level, descLower, crit); en != "" {
			dmg += ed
			rollExtra += en
		}
		if brutalStrike {
			bd, bn := brutalStrikeHit(charID, level, descLower, crit)
			dmg += bd
			rollExtra += bn
		}

		// Check for Rogue's Sneak Attack
		// Extra damage once per turn with finesse/ranged weapon when have advantage or ally adjacent to target
		sneakAttackNote := ""
		if rogueLevel := classLevelIn(class, level, "rogue"); rogueLevel > 0 {
			// once per turn, any turn (turn_uses_2024.go): taken here, given back on a miss
			if !turnUseTaken(charID, useSneakAttack) && canSneakAttack(charID, weaponKey, rolled, targetID) && takeTurnUse(charID, useSneakAttack) {
				sneakDice, cunningNote := sneakDiceWithCunning(charID, rogueLevel, descLower)
				rollExtra += cunningNote
				sneakDmg := game.RollDamage(sneakDice, crit)
				dmg += sneakDmg
				sneakAttackNote = fmt.Sprintf(" (+%d Sneak Attack, %s)", sneakDmg, critDice(sneakDice, crit))
			}
		}

		// A smite (Divine Smite, Searing Smite, Shining Smite) named in the attack's words: planned and checked now, cast on the settled hit
		// (smite_2024.go: castPlannedSmite, with the hit riders below for a character, in resolveAttackOnMonster for a monster)
		divineSmiteNote := planSmite(charID, description, atk.melee)

		// Lifedrinker (Warlock Invocation)
		// When you hit with your pact weapon, add CHA modifier as necrotic damage
		// Requires level 12+ and Pact of the Blade
		ldDmg, lifedrinkerNote := lifedrinker2024(charID, class, level, isRangedAttack, crit, description) // Lifedrinker (2024)
		dmg += ldDmg

		// Hex, Hunter's Mark ... (hit_riders_2024.go): rolled after the outcome, on a hit. Against a monster (target_id) the hit is
		// resolved by resolveAttackOnMonster, which adds them; at a character the GM applies the damage the reply says.
		markNote := ""
		if _, _, onMonster := attackedMonster(charID); !onMonster {
			smiteNote := ""
			if atk.target > 0 && out.Hit {
				rs := hitRiders(charID, atk.target, crit)
				if r, n := castPlannedSmite(lobbyID, charID, atk.target, crit); r != nil || n != "" {
					if r != nil {
						rs = append(rs, *r)
					}
					smiteNote = n
				}
				dmg += riderTotal(rs)
				markNote = riderNote(rs) + smiteNote
				// what a weapon hit adds once the hit is settled, at the character hit (weapon_hit_extras_2024.go, R8)
				wd, wn := weaponHitExtras(lobbyID, charID, atk.target, monsterAt{}, weaponName, woundedTarget(charID, atk.target), crit, descLower, attackDamageType(hasWeapon, weapon))
				dmg += wd
				markNote += wn + spendLifedrinkerDie(charID)
			} else if atk.target == 0 { // no target the server knows: the GM judges the hit; the smite the player named is cast with it
				lifedrinkerDie.Delete(charID) // no Hit Point Die is spent on a hit the server can't see
				if r, n := castPlannedSmite(lobbyID, charID, 0, crit); r != nil || n != "" {
					if r != nil {
						dmg += r.Damage
						smiteNote = riderNote([]hitRider{*r})
					}
					markNote = smiteNote + n
				}
			} else {
				lifedrinkerDie.Delete(charID) // a miss at a character: no Hit Point Die is spent
				dropPlannedSmite(charID)      // and no smite is cast
			}
		}

		// Include power attack note in normal hit result
		recordAttackOutcome(charID, attackOutcome{Weapon: weaponName, Total: totalAttack, Natural: attackRoll, Crit: crit, Fumble: attackRoll == 1, Roll: rolled, Out: out, Judged: atk.target != 0, Ranged: !atk.melee, Hit: out.Hit, Damage: dmg, DamageType: attackDamageType(hasWeapon, weapon), RollInfo: archeryNote + powerAttackNote + rollExtra, SneakUsed: sneakAttackNote != "", SneakNote: gwfNote + duelingNote + sneakAttackNote + divineSmiteNote + lifedrinkerNote + markNote, Dice: damageDice, DiceMod: damageMod})
		extras := gwfNote + duelingNote + sneakAttackNote + divineSmiteNote + lifedrinkerNote + markNote
		head := rolled.HeadForAttacker("Attack with "+weaponName, out) + archeryNote + powerAttackNote + rollExtra
		switch {
		case autoCritReason != "":
			return actionDone(fmt.Sprintf("%s. CRITICAL HIT (the target is %s: a hit from within 5 feet is a Critical Hit). Damage: %d%s (doubled dice)", head, autoCritReason, dmg, extras))
		case crit:
			critLabel := "CRITICAL HIT (a natural 20)"
			if attackRoll < 20 {
				critLabel = fmt.Sprintf("CRITICAL HIT (a natural %d: Improved Critical)", attackRoll)
			}
			return actionDone(fmt.Sprintf("%s. %s. Damage: %d%s", head, critLabel, dmg, extras))
		}
		return actionDone(fmt.Sprintf("%s. Damage: %d%s", head, dmg, extras))

	case "grapple", "shove":
		return playerUnarmedOption(charID, action, description) // F180 (items_c6_2024.go)

	case "cast":
		// Non-proficient armor blocks spellcasting entirely
		if isWearingNonProficientArmor(charID) {
			return refusedText("Cannot cast spells while wearing armor you are not proficient with")
		}

		// Wild Shape blocks spellcasting unless Druid has Beast Spells (level 18+)
		if isInWildShape(charID) && !hasBeastSpells(charID) {
			return refusedText("Cannot cast spells while in Wild Shape form. Druids gain Beast Spells at level 18")
		}

		// The HTTP action handler validates castSpellSlug before an action is
		// committed. Internal callers that predate structured spell slugs retain
		// the safe, unique-description fallback.
		spellKey := ""
		if len(castSpellSlug) > 0 {
			spellKey = castSpellSlug[0]
		}
		if spellKey == "" {
			spellKey = parseSpellFromDescription(description)
		}
		defer func() { // a lasting area the cast began is the GM's from here, whichever way the cast returned (gm_handover_2024.go)
			if !castOutcome.Refused() {
				castOutcome = castOutcome.with(characterHandoverAreaSpell(charID, spellKey))
			}
		}()

		// Casting a spell ends the caster's own Sanctuary: endHeldWards after the action (buff_spells_2024.go)
		spell, hasSpell := srdSpellsMemory[spellKey]

		if hasSpell { // a spell whose damage is of a type the caster chooses: the type is named in the description (chosen_damage_type_2024.go)
			var why string
			if spell, why = withChosenType(spell, description); why != "" {
				return refusedText(why)
			}
			if why := lastingTargetRefusal(charID, spell, spellKey, description); why != "" { // before the slot or a material is spent (buff_spells_2024.go)
				return refusedText(why)
			}
			if why := charmSpellRefusal(charID, spell, description); why != "" { // Charmed: not at the charmer (charm_2024.go)
				return refusedText(why)
			}
			if cannotCastSpells(lobbyOfChar(charID), charID) { // Befuddlement (spell_cast_conditions_2024.go)
				return refusedText("Cannot cast " + spell.Name + ": you can't cast spells or take the Magic action (Befuddlement). Greater Restoration, Heal or Wish ends it. Nothing was spent.")
			}
		}

		// Check for ritual casting keyword
		descLower := strings.ToLower(description)
		isRitualCast := ritualCastSaid(description, nil) // the word "ritual" ("spiritual weapon" isn't one); the feature word and ritual: true are in the description by now

		// Parse metamagic from description
		// Supports: "quickened fireball", "twinned haste", "subtle charm person", etc.
		var usedMetamagic []string
		var metamagicEffects []string
		var metamagicPointsCost int
		isSorcerer := strings.ToLower(class) == "sorcerer"

		if isSorcerer && level >= 2 { // 2024: Metamagic is learned at level 2
			metamagicKeywords := []string{"careful", "distant", "empowered", "extended", "heightened", "quickened", "seeking", "subtle", "transmuted", "twinned"}
			for _, mm := range metamagicKeywords {
				if hasWord(descLower, mm) && hasMetamagic(charID, mm) { // whole words: "be careful" was Careful Spell
					usedMetamagic = append(usedMetamagic, mm)
				}
			}
		}

		// the slot level the cast asks for ("at level 5", slot_level): the one reading (cast_mode_2024.go)
		requestedSlotLevel := castLevelSaid(descLower)

		// Get spellcasting ability modifier
		// (species lineage and Magic Initiate spells use their own: the owner, spell_dc_owner_2024.go)
		classKey := strings.ToLower(class)
		spellMod := spellModFor(charID, spellKey, class, intl, wis, cha)

		// Calculate spell save DC
		saveDC := spellDCWith(charID, class, level, spellMod) // the spell DC owner (spell_dc_owner_2024.go)

		// A spell cast from a magic item or read from a Spell Scroll (magic_item_use_2024.go): no spell slot; the item's save DC
		// and attack bonus where it has them; charges spent or the scroll used up once the spell is cast.
		var fromItem *itemCastPlan
		if hasSpell {
			v, _ := castItems.Load(charID)
			icr, _ := v.(itemCastReq)
			native, _ := spellAvailableNatively(charID, spellKey, description)
			if v, paid := readiedPaidItem.Load(charID); paid { // a readied spell firing: the item cast the Ready paid for (readied_2024.go)
				fromItem = v.(*itemCastPlan)
			} else {
				plan, refusal := planItemCast(charID, spellKey, spell, icr, requestedSlotLevel, description, !native)
				if refusal != "" {
					return refusedText(refusal)
				}
				fromItem = plan
			}
		}
		if hasSpell {
			slot := requestedSlotLevel
			if fromItem != nil {
				slot = fromItem.Level
			}
			if why := directedSpellRefusal(charID, spellKey, spell, level, slot); why != "" {
				return refusedText(why)
			}
		}
		if fromItem == nil && hasSpell { // a free use, a Ritual and a higher slot asked at once: the player picks (cast_mode_2024.go)
			if why := castModeConflict(charID, class, level, spellKey, spell, description); why != "" {
				return refusedText(why)
			}
		}
		if fromItem != nil {
			if fromItem.DC > 0 {
				saveDC = fromItem.DC
			}
			if fromItem.Attack > 0 {
				itemCastAttack.Store(charID, fromItem.Attack)
				defer itemCastAttack.Delete(charID)
			}
			if fromItem.Failed { // a Spell Scroll above your level: the check failed and the spell is gone
				note := finishItemCast(charID, fromItem)
				return actionDone(fmt.Sprintf("You read the %s, but the spell slips away%s.%s", fromItem.ItemName, fromItem.CheckNote, note))
			}
		}

		if hasSpell {
			// Check spell components (V, S, M); added somatic enforcement
			conditions := getCharConditions(charID)
			var inventoryJSON, featsJSON []byte
			var equippedShield bool
			var mainHand string
			db.QueryRow("SELECT COALESCE(inventory, '[]'), COALESCE(equipped_shield, false), COALESCE(feats, '[]'), COALESCE(equipped_main_hand, '') FROM characters WHERE id = $1", charID).Scan(&inventoryJSON, &equippedShield, &featsJSON, &mainHand)
			var inventory []map[string]interface{}
			var feats []string
			json.Unmarshal(inventoryJSON, &inventory)
			json.Unmarshal(featsJSON, &feats)

			inventory = usableInventory(inventory) // items in a lost bag cannot be used
			focusClass := classKey
			if _, isOrigin := originSpellsOf(charID)[spellKey]; isOrigin && !containsStr(getClassSpellList(classKey), spellKey) {
				focusClass = "" // a species or Magic Initiate spell: the class focus doesn't work for it, a Component Pouch does
				if _, _, viaInvocation := getAtWillInvocationForSpell(charID, spellKey); viaInvocation {
					focusClass = "warlock" // cast through a Warlock invocation, as Armor of Shadows' Mage Armor is (F68: Fiendish Vigor's False Life when Magic Initiate also gave it)
				}
			}
			comps := spell.Components
			if fromItem != nil && fromItem.Scroll {
				comps = withoutMaterial(comps) // a Spell Scroll needs no Material components
			}
			// a Shield fills one hand; the other performs the Somatic component when it holds nothing, or a Spellcasting Focus that
			// stands in for the spell's Material component (F64: a Druid with the class kit's Shield and Quarterstaff focus)
			_ = equippedShield
			_ = mainHand
			if fromItem == nil || fromItem.Scroll { // a spell cast from a charged item needs no components at all
				if compErr := checkSpellComponents(comps, conditions, inventory, false, feats, usedMetamagic, focusClass, level); compErr != "" {
					if !(strings.Contains(compErr, "material components") && carriesNamedMaterial(spell.Material, inventory)) {
						return refusedText(compErr)
					}
					// F244: the character carries the material the spell names (a Holy Symbol for Bless): no focus or pouch needed
				}
				// the hands for Somatic and Material components, unless the campaign's table rule spell_hands is "ignored" (hands_2024.go)
				if why := castHandsProblem(lobbyOfChar(charID), charID, comps, spell.MaterialCost == 0 && !spell.MaterialConsumed, inventory, focusClass, feats, usedMetamagic); why != "" {
					return refusedText(why)
				}
			}

			// Check costly material components
			// 2024 Wild Companion casts Find Familiar without Material components
			wildCompanion := (strings.ToLower(classKey) == "druid" && spellKey == "find-familiar" && strings.Contains(strings.ToLower(description), "wild companion")) ||
				(spellKey == "summon-dragon" && dragonCompanion(charID)) // Dragon Companion (Draconic Sorcery 18): no Material component
			materialToConsume := ""
			_, readyUsedMaterial := readiedPaidMaterial.Load(charID) // a readied spell firing: the Ready used up its material (readied_2024.go)
			if spell.MaterialCost > 0 && !wildCompanion && fromItem == nil && !readyUsedMaterial {
				matErr, foundMaterial := checkCostlyMaterial(inventory, spell.Material, spell.MaterialCost)
				if matErr != "" {
					return refusedText(matErr)
				}
				if spell.MaterialConsumed {
					materialToConsume = foundMaterial
				}
			}

			// One spell with a spell slot per turn: checked where the slot is spent (slotAlreadyUsedThisTurn).

			// Check if ritual casting is valid
			ritualNoSlot := false
			if isRitualCast && fromItem == nil {
				// Check if spell has ritual tag
				var canRitual bool
				db.QueryRow("SELECT COALESCE(is_ritual, false) FROM spells WHERE slug = $1", spellKey).Scan(&canRitual)
				if !canRitual {
					return refusedText(fmt.Sprintf("Cannot cast %s as a ritual - spell does not have the ritual tag!", spell.Name))
				}
				if inActiveCombat(lobbyOfChar(charID)) { // SRD-GL-Ritual-2: 10 minutes longer than its casting time is no action in a fight
					return refusedText(fmt.Sprintf("A Ritual takes 10 minutes longer than the spell's casting time, so %s can't be cast as a Ritual in a fight. Cast it with a spell slot, or as a Ritual once the fight is over.", spell.Name))
				}
				// SRD 5.2.1 Ritual: the spell takes 10 minutes longer and expends no spell slot, and is cast at its own level. Before
				// Dec 5 the cast returned this text and nothing happened (no familiar, no Detect Magic): ledger SRD-GL-Ritual-1.
				ritualNoSlot = true
				requestedSlotLevel = 0
			}

			// Determine slot level to use (base spell level or upcast level)
			slotLevel := spell.Level
			if requestedSlotLevel > 0 {
				if requestedSlotLevel < spell.Level {
					return refusedText(fmt.Sprintf("Cannot cast %s at level %d - spell requires at least level %d!", spell.Name, requestedSlotLevel, spell.Level))
				}
				if requestedSlotLevel > 9 {
					return refusedText(fmt.Sprintf("Cannot cast at level %d - maximum spell slot level is 9!", requestedSlotLevel))
				}
				slotLevel = requestedSlotLevel
			}
			if fromItem != nil { // the item decides the level (the charges spent); no slot is used
				slotLevel, requestedSlotLevel = fromItem.Level, fromItem.Level
			}

			// Process Metamagic (its Sorcery Points and Arcane Apotheosis are spent with the slot: castExtras, R11)
			var extras castExtras
			if len(usedMetamagic) > 0 {
				// Calculate costs
				for _, mm := range usedMetamagic {
					opt := metamagicOptions[mm]
					cost := opt.Cost
					metamagicPointsCost += cost
				}

				if okMM, mmMsg := metamagicAllowed(usedMetamagic, level >= 7 && innateSorceryDC(charID, class) > 0); !okMM {
					return refusedText(mmMsg)
				}

				// Arcane Apotheosis (level 20): while Innate Sorcery is active, one Metamagic option each turn costs no Sorcery Points.
				// Only checked here: the use and the Sorcery Points are spent with the slot, after every refusal of the cast (R11).
				if level >= 20 && strings.ToLower(class) == "sorcerer" && innateSorceryDC(charID, class) > 0 && !onceUsed(charID, "apotheosis") {
					free := metamagicOptions[usedMetamagic[0]].Cost
					metamagicPointsCost -= free
					extras.apotheosis = true
					metamagicEffects = append(metamagicEffects, fmt.Sprintf("Arcane Apotheosis: %s costs no Sorcery Points this turn", usedMetamagic[0]))
				}

				// the Sorcery Points left (the same count Font of Magic and the rests use), checked now and spent with the slot
				if metamagicPointsCost > 0 {
					extras.points, extras.max = metamagicPointsCost, classResourceMax(charID, class, level, "sorcery_points", game.Modifier(cha))
					if left := getCurrentClassResources(charID)["sorcery_points"]; left < metamagicPointsCost {
						return refusedText(fmt.Sprintf("Cannot cast %s with %v - it costs %d Sorcery Points and you have %d", spell.Name, usedMetamagic, metamagicPointsCost, left))
					}
				}

				// Apply metamagic effects and build notes
				for _, mm := range usedMetamagic {
					opt := metamagicOptions[mm]
					cost := opt.Cost

					switch mm {
					case "quickened":
						metamagicEffects = append(metamagicEffects, fmt.Sprintf("Quickened (%d SP): cast as bonus action", cost))
					case "twinned":
						metamagicEffects = append(metamagicEffects, fmt.Sprintf("Twinned (%d SP): the spell's effective level is 1 higher for extra targets", cost))
					case "seeking":
						seekingSpell.Store(charID, true) // read by the cast's spell attack rolls (attackCtx.roll); never outlives the cast
						defer seekingSpell.Delete(charID)
						metamagicEffects = append(metamagicEffects, fmt.Sprintf("Seeking (%d SP): if the spell attack misses, reroll the d20", cost))
					case "transmuted":
						spell.DamageType = transmutedType(descLower, spell.DamageType) // F198: "into fire" wins over the spell's own name
						metamagicEffects = append(metamagicEffects, fmt.Sprintf("Transmuted (%d SP): damage type is now %s", cost, spell.DamageType))
					case "subtle":
						metamagicEffects = append(metamagicEffects, fmt.Sprintf("Subtle (%d SP): no verbal/somatic components", cost))
					case "heightened":
						if ts := spellMonsterTargets(charID); len(ts) > 0 { // F194: the first target has Disadvantage on its saves against the spell
							heightenedTarget.Store(charID, ts[0])
							defer heightenedTarget.Delete(charID)
						}
						metamagicEffects = append(metamagicEffects, fmt.Sprintf("Heightened (%d SP): the first target has Disadvantage on saves against the spell", cost))
					case "empowered":
						metamagicEffects = append(metamagicEffects, fmt.Sprintf("Empowered (%d SP): reroll up to %d damage dice", cost, game.Modifier(cha)))
					case "extended":
						extendedCast.Store(charID, true) // F194: durations of 1 minute or longer double while this cast resolves
						defer extendedCast.Delete(charID)
						if strings.Contains(strings.ToLower(spell.Duration), "concentration") {
							extendedConc.Store(charID, spell.Name) // Advantage on saves to keep Concentration on it
						}
						metamagicEffects = append(metamagicEffects, fmt.Sprintf("Extended (%d SP): duration doubled (max 24h); Advantage on saves to keep Concentration on it", cost))
					case "distant":
						metamagicEffects = append(metamagicEffects, fmt.Sprintf("Distant (%d SP): range doubled (or 30ft if touch)", cost))
					case "careful":
						carefulLeft.Store(charID, max(1, game.Modifier(cha))) // F194: the characters the spell makes save (resolveSpellOnCharacters)
						defer carefulLeft.Delete(charID)
						metamagicEffects = append(metamagicEffects, fmt.Sprintf("Careful (%d SP): up to %d creatures auto-succeed on save", cost, max(1, game.Modifier(cha))))
					}
				}
			}

			// Check for once-per-rest invocation spell
			// Invocations like Thief of Five Fates grant casting a spell once per long rest using a warlock slot
			invocationUsedNote := ""
			oncePerRestInvocation := ""
			if slotLevel > 0 && strings.ToLower(class) == "warlock" && fromItem == nil && !ritualNoSlot {
				if invSlug, hasInv := getOncePerRestInvocationForSpell(charID, spellKey); hasInv {
					oncePerRestInvocation = invSlug
					if hasUsedInvocationSpell(charID, invSlug) {
						invName := game.AvailableInvocations[invSlug].Name
						return refusedText(fmt.Sprintf("Cannot cast %s via %s - you've already used this invocation. Requires a long rest to use again.", spell.Name, invName))
					}
					invName := game.AvailableInvocations[invSlug].Name
					invocationUsedNote = fmt.Sprintf(" [%s: uses warlock slot, once per long rest]", invName)
					if invSlug == "gift-of-the-depths" { // 2024: Water Breathing once without expending a spell slot
						invocationUsedNote = " [Gift of the Depths: no spell slot; again after a Long Rest]"
						slotLevel = 0
					}
				}
			}

			// Check for at-will invocation spells
			// Invocations like Armor of Shadows grant casting spells at will without spell slots
			atWillInvocationNote := ""
			if slotLevel > 0 && strings.ToLower(class) == "warlock" && fromItem == nil && !ritualNoSlot {
				// an at-will spell that works on yourself only is at will only when aimed at yourself: aimed at another creature it is cast with a
				// spell slot as any other cast (Invisibility on an ally, Mage Armor on an ally)
				if invSlug, isSelfOnly, hasInv := getAtWillInvocationForSpell(charID, spellKey); hasInv && atWillHolds(invSlug, charID) && (!isSelfOnly || castAimsAtSelf(description, charID)) {
					inv := game.AvailableInvocations[invSlug]

					// At-will invocation found - no spell slot needed
					atWillInvocationNote = fmt.Sprintf(" [%s: cast at will]", inv.Name)
					slotLevel = 0 // No slot consumption
				}
			}

			// 2024: Hunter's Mark (Favored Enemy) and Find Steed (Faithful Steed) can be cast without a slot a few times per Long Rest
			if slotLevel > 0 && fromItem == nil && !ritualNoSlot {
				if freeNote, freeErr := tryFreeCast(charID, class, level, spellKey, description, spell.Level); freeErr != "" {
					return refusedText(freeErr)
				} else if freeNote != "" {
					atWillInvocationNote += freeNote
					slotLevel = 0
				}
			}

			// Check for Mystic Arcanum casting (Warlock level 11+)
			// Keywords: "arcanum", "mystic arcanum", "using arcanum"
			useMysticArcanum := fromItem == nil && (strings.Contains(descLower, "arcanum") ||
				strings.Contains(descLower, "mystic arcanum") ||
				strings.Contains(descLower, "using arcanum"))
			mysticArcanumNote := ""

			if useMysticArcanum && slotLevel >= 6 && slotLevel <= 9 {
				// Check if Warlock with the appropriate arcanum
				if strings.ToLower(class) != "warlock" {
					return refusedText("Cannot cast with Mystic Arcanum: it is a Warlock feature")
				}

				warlockLevel := level

				requiredLevel := getMysticArcanumLevelRequirement(slotLevel)
				if warlockLevel < requiredLevel {
					return refusedText(fmt.Sprintf("Cannot cast with Mystic Arcanum: level %d spells need Warlock level %d (current: %d)", slotLevel, requiredLevel, warlockLevel))
				}

				// Check if this spell is chosen as arcanum at this level
				var arcanumJSON, usedJSON []byte
				db.QueryRow("SELECT COALESCE(mystic_arcanum, '{}'), COALESCE(mystic_arcanum_used, '[]') FROM characters WHERE id = $1", charID).Scan(&arcanumJSON, &usedJSON)
				var arcanum map[string]string
				var usedLevels []int
				json.Unmarshal(arcanumJSON, &arcanum)
				json.Unmarshal(usedJSON, &usedLevels)

				chosenSpell := arcanum[strconv.Itoa(slotLevel)]
				if chosenSpell == "" {
					return refusedText(fmt.Sprintf("Cannot cast with Mystic Arcanum: no level %d Mystic Arcanum chosen. Use POST /api/characters/{id}/mystic-arcanum to choose one.", slotLevel))
				}
				if chosenSpell != spellKey {
					return refusedText(fmt.Sprintf("Cannot cast %s with Mystic Arcanum: your level %d Mystic Arcanum is %s", spell.Name, slotLevel, chosenSpell))
				}

				// Check if already used
				for _, usedLvl := range usedLevels {
					if usedLvl == slotLevel {
						return refusedText(fmt.Sprintf("Cannot cast %s with Mystic Arcanum: the level %d Mystic Arcanum is used until you finish a Long Rest.", spell.Name, slotLevel))
					}
				}

				// Mark as used: one guarded statement (database review D8: two casts at once both used it)
				if res, err := db.Exec(`UPDATE characters SET mystic_arcanum_used = COALESCE(mystic_arcanum_used, '[]'::jsonb) || jsonb_build_array($2::int)
					WHERE id = $1 AND NOT (COALESCE(mystic_arcanum_used, '[]'::jsonb) @> jsonb_build_array($2::int))`, charID, slotLevel); err != nil {
					return spendRefusal(err, "Mystic Arcanum")
				} else if n, _ := res.RowsAffected(); n != 1 {
					return refusedText(fmt.Sprintf("Cannot cast %s with Mystic Arcanum: the level %d Mystic Arcanum is used until you finish a Long Rest.", spell.Name, slotLevel))
				}

				mysticArcanumNote = fmt.Sprintf(" [Mystic Arcanum: %dth-level, no slot used]", slotLevel)
				slotLevel = 0 // No slot consumption
			}

			// SRD-GL-Magic-2/3: a casting time of 1 minute or longer in a fight takes the Magic action each turn, nothing spent until its last
			// (Pact of the Chain casts Find Familiar as a Magic action; a readied spell's casting time is an action)
			ownCastingTime := false // the cast takes the spell's own casting time
			ritual := ritualNoSlot || isRitualCast
			if _, firing := readiedPaidSlot.Load(charID); !firing && !(spellKey == "find-familiar" && !ritual && hasPactBoon(charID, "chain")) {
				ownCastingTime = true
				if spell.Level > 0 && fromItem == nil && !ritual && castingMinutes(spell.CastingTime) > 0 && inActiveCombat(lobbyOfChar(charID)) {
					if _, total, used := castSlot(charID, class, level, slotLevel); total == 0 || used >= total { // refused at the start, not after ten turns
						return refusedText(fmt.Sprintf("Cannot cast %s - no level %d spell slot left for it. Nothing was spent.", spell.Name, slotLevel))
					}
				}
				if out, proceed := longCastStep(charID, spellKey, spell, ritual); !proceed {
					return out
				}
			}

			// A spell from an item: spend its charges or use up the scroll now (no spell slot)
			if _, paid := readiedPaidItem.Load(charID); fromItem != nil && !paid { // a readied spell firing: the Ready spent the charges (readied_2024.go)
				itemCastNotes.Store(charID, fromItem.CheckNote+finishItemCast(charID, fromItem).String())
			}
			if _, paid := readiedPaidPoints.Load(charID); paid { // a readied spell firing: the Ready spent the Sorcery Points (readied_2024.go)
				extras = castExtras{}
			}

			// Check and use spell slot (non-ritual)
			// Pact of the Chain: "You learn the Find Familiar spell and can cast it as a Magic action without expending a spell slot."
			chainFamiliar := spellKey == "find-familiar" && hasPactBoon(charID, "chain")
			if ritualNoSlot {
				atWillInvocationNote += " [Ritual: 10 minutes longer, no spell slot used]"
			}
			_, readyPaid := readiedPaidSlot.Load(charID) // a readied spell firing: the Ready spent its slot (readied_2024.go)
			if slotLevel > 0 && fromItem == nil && !chainFamiliar && !ritualNoSlot && !readyPaid {
				// the slot this cast uses (a Warlock's Pact Magic slot at its own level) and what is spent: the one answer (castSlot)
				var totalSlots, usedSlots int
				slotLevel, totalSlots, usedSlots = castSlot(charID, class, level, slotLevel)
				if totalSlots == 0 {
					return refusedText(fmt.Sprintf("Cannot cast %s - you don't have level %d spell slots!", spell.Name, slotLevel))
				}
				if usedSlots >= totalSlots {
					return refusedText(fmt.Sprintf("Cannot cast %s - no level %d spell slots remaining!", spell.Name, slotLevel))
				}

				if why := slotAlreadyUsedThisTurn(charID, spell.Name); why != "" {
					return refusedText(why)
				}
				// Use the slot (Boon of Spell Recall: a level 1-4 slot may stay unspent): the guarded spend (resources_2024.go)
				if !spellRecall(charID, slotLevel) {
					slotsLeft := 0
					if _, _, err := changeSpent(charID, func(sp *spent) error {
						if err := spendSlotIn(sp.Slots, slotLevel, totalSlots, fmt.Sprintf("Cannot cast %s - no level %d spell slots remaining!", spell.Name, slotLevel)); err != nil {
							return err
						}
						slotsLeft = totalSlots - sp.Slots[strconv.Itoa(slotLevel)]
						return extras.spendIn(sp)
					}); err != nil {
						return spendRefusal(err, "a spell slot")
					}
					extras = castExtras{}
					// what the cast spent, and a free use it left untouched (cast_mode_2024.go)
					atWillInvocationNote += fmt.Sprintf(" [a level %d spell slot spent: %d of %d left]", slotLevel, clampLeft(slotsLeft), totalSlots) +
						freeUseNote(charID, class, level, spellKey, description)
				}
				markSlotUsedThisTurn(charID)
			}
			if extras.owed() { // a cantrip, a free or at-will cast, Spell Recall: the Metamagic's spend on its own, every refusal behind it
				if _, _, err := changeSpent(charID, extras.spendIn); err != nil {
					return spendRefusal(err, "Sorcery Points")
				}
			}
			if ownCastingTime { // every refusal is behind it: a casting time of 1 minute or more (a Ritual's 10 more) passes, and effects age by it, before the spell takes effect
				atWillInvocationNote += passCastTime(lobbyOfChar(charID), spell.Name, spell.CastingTime, ritualNoSlot)
			}

			// Handle concentration
			markCastText := "" // Hex, Hunter's Mark: the creature marked and what the server adds on each hit
			hexTarget := 0
			if strings.Contains(strings.ToLower(spell.Duration), "concentration") {
				// For Hunter's Mark and Hex, store target ID with concentration
				// This enables tracking bonus damage on attacks against marked target
				concentrationValue := spell.Name
				if isMarkSpell(spellKey) {
					// the marked creature: a monster picked with target_id, else a character the request or the description names
					castTargetID := 0
					if _, mid, isMonster := attackedMonster(charID); isMonster {
						castTargetID = mid
					} else if id := aimedCharacter(description, charID); id > 0 {
						castTargetID = id
					}
					if castTargetID != 0 {
						concentrationValue = fmt.Sprintf("%s:%d", spell.Name, castTargetID)
					}
					markCastText = markCastNote(spellKey, lobbyOfChar(charID), castTargetID, hexAbilityIn(description)) // hit_riders_2024.go
					hexTarget = castTargetID
				}
				startConcentration(charID, concentrationValue) // the old spell's effects end now (concentration_start_2024.go)
				if spellKey == "hex" {
					castHexChecks(lobbyOfChar(charID), charID, hexTarget, hexAbilityKey(description)) // Disadvantage on the chosen ability's checks
				}
			}

			// Consume material component if spell requires it
			materialConsumedNote := ""
			if materialToConsume != "" {
				consumeSpellMaterial(charID, materialToConsume)
				materialConsumedNote = fmt.Sprintf(" [Consumed: %s]", materialToConsume)
			}
			materialConsumedNote += takeSpellRecallNote(charID)

			// Mark once-per-rest invocation spell as used
			if oncePerRestInvocation != "" && !markInvocationSpellUsed(charID, oncePerRestInvocation) {
				materialConsumedNote += " [GM: another request used this invocation's once-per-rest spell at the same moment; rule on this cast]"
			}

			// Determine damage/healing dice based on slot level (upcasting)
			upcastInfo := ""
			if requestedSlotLevel > spell.Level {
				upcastInfo = fmt.Sprintf(" (upcast at level %d)", requestedSlotLevel)
			}

			// Build metamagic note for output
			metamagicNote := ""
			if len(metamagicEffects) > 0 {
				metamagicNote = fmt.Sprintf(" [Metamagic: %s]", strings.Join(metamagicEffects, "; "))
			}

			if pw := resolvePowerWord(charID, spellKey, saveDC, description); pw != "" { // Power Word Kill, Stun, Heal; Words of Creation
				return actionDone(fmt.Sprintf("Cast %s%s!%s%s%s%s%s %s", spell.Name, upcastInfo, pw, metamagicNote, materialConsumedNote, mysticArcanumNote, atWillInvocationNote, spell.Description))
			}
			if spell.DamageDice != "" && !castDealsNoDamage(spellKey) && !strings.Contains(atWillInvocationNote, "Contact Patron") { // Hunter's Mark and Hex deal their damage on later hits; Wish's and Teleport's fall on the caster // Contact Patron: the save is an automatic success
				// Check for upcast damage
				damageDice := spell.DamageDice
				slotKey := fmt.Sprintf("%d", slotLevel)
				if len(spell.DamageAtSlotLevel) > 0 {
					if upcastDice, ok := spell.DamageAtSlotLevel[slotKey]; ok {
						damageDice = upcastDice
					}
				}

				// Cantrip damage scaling based on character level (a cantrip from an item works at the lowest caster level, or at the
				// level of the character who scribed the scroll)
				if spell.Level == 0 && len(spell.DamageAtCharLevel) > 0 {
					cantripLevel := level
					if fromItem != nil {
						cantripLevel = max(1, fromItem.CasterLevel)
					}
					damageDice = game.ScaledCantripDamage(spell.DamageAtCharLevel, cantripLevel)
				}

				// Overchannel (Evocation Wizard level 14+)
				// Deal maximum damage with wizard spell of 1st-5th level
				// First use per long rest is free. Subsequent uses: 2d12 necrotic per spell level
				useOverchannel := strings.Contains(descLower, "overchannel") || strings.Contains(descLower, "over channel")
				overchannelNote := ""
				overchannelPenaltyNote := ""

				if useOverchannel {
					// Check wizard level
					wizardLevel := ownClassLevel(charID, "wizard")

					// Check subclass
					var wizSubclass sql.NullString
					db.QueryRow("SELECT subclass FROM characters WHERE id = $1", charID).Scan(&wizSubclass)
					isEvocationWizard := wizSubclass.Valid && wizSubclass.String == "evocation"

					if wizardLevel < 14 || !isEvocationWizard {
						return refusedText("Cannot cast with Overchannel: it needs an Evoker Wizard of level 14")
					}

					if spell.Level < 1 || spell.Level > 5 {
						return refusedText(fmt.Sprintf("Cannot cast %s with Overchannel: it works on Wizard spells of levels 1 to 5, and %s is level %d.", spell.Name, spell.Name, spell.Level))
					}

					// the first use this Long Rest is free (claimed through the rest-use owner, resources_2024.go); a later one costs necrotic damage
					if !claimRestUse(charID, "overchannel_used") {
						// Subsequent use - take 2d12 necrotic damage per spell level
						necroticDamage := 0
						for i := 0; i < slotLevel; i++ {
							necroticDamage += game.RollDie(12) + game.RollDie(12)
						}

						// Apply necrotic damage to caster: it ignores Resistance and Immunity (the Hit Point owner, hit_points_2024.go)
						hit := oneHit(necroticDamage, "necrotic")
						hit.Raw = true
						overchannelPenaltyNote = fmt.Sprintf(" ⚠️ Overchannel penalty: took %d necrotic damage (cannot be reduced)!", necroticDamage)
						if d, err := damageHP(charID, hit); err == nil {
							overchannelPenaltyNote = fmt.Sprintf(" ⚠️ Overchannel penalty: took %d necrotic damage (cannot be reduced; now %d HP)!", d.Dealt, d.After.HP)
							if c, ok := d.View()["concentration"].(string); ok {
								overchannelPenaltyNote += " " + c
							}
						}
					}

					overchannelNote = " (Overchannel: maximum damage)"
				}

				var dmg int
				if useOverchannel {
					dmg = game.RollDamageMax(damageDice)
				} else if containsStr(usedMetamagic, "empowered") { // F194: Empowered Spell rerolls up to Cha modifier dice
					var empNote string
					dmg, empNote = rollEmpowered(damageDice, max(1, game.Modifier(cha)))
					overchannelNote += empNote
				} else {
					dmg = game.RollDamage(damageDice, false)
				}
				dmg += potentSpellcastingBonus(charID, class, level, spell.Level) // Potent Spellcasting (Cleric, Druid level 7)

				// Elemental Affinity and Empowered Evocation: one damage roll of the spell (spell_one_roll_2024.go)
				oneRoll := spellOneRollBonus(charID, spellKey, spell)
				if beams, _, _ := beamPlan(spellKey, spell.Level, slotLevel, level); beams > 0 {
					oneRoll = oneRollBonus{} // a spell of separate beams or darts adds it to the first that hits, on that line (resolveProjectiles)
				}
				dmg += oneRoll.Total()
				elementalAffinityNote := oneRoll.Note()
				sculptSpells(charID, spellKey, spell, slotLevel, description) // F119

				// Agonizing Blast (Warlock Invocation)
				// Add CHA mod to eldritch blast damage
				agonizingBlastNote := ""
				if chaBonus := agonizingBlastBonus(charID, spellKey); chaBonus > 0 {
					dmg += chaBonus
					agonizingBlastNote = fmt.Sprintf(" (Agonizing Blast: +%d)", chaBonus)
				}

				// Repelling Blast (Warlock Invocation)
				// Push target 10 feet away on eldritch blast hit
				repellingBlastNote := ""
				if invocationOn(charID, "repelling-blast", spellKey) {
					repellingBlastNote = " (Repelling Blast: target pushed 10 feet away)"
				}

				// Eldritch Spear (Warlock Invocation)
				// Extends eldritch blast range to 300 feet (normal is 120 feet)
				eldritchSpearNote := ""
				if invocationOn(charID, "eldritch-spear", spellKey) {
					eldritchSpearNote = fmt.Sprintf(" (Eldritch Spear: range %d feet)", spellRangeFeet(spell.Range)+eldritchSpearBonus(charID, spellKey)) // F195
				}

				saveInfo := ""
				if len(spell.DamageParts) > 0 {
					saveInfo = primarySaveInfo(spell.DamageParts, saveDC) + extraPartsText(charID, spell.DamageParts, slotLevel, saveDC)
				} else if spell.SavingThrow != "" {
					if dl := strings.ToLower(spell.Description); strings.Contains(dl, "half as much damage") || strings.Contains(dl, "half damage") {
						saveInfo = fmt.Sprintf(" (DC %d %s save for half)", saveDC, spell.SavingThrow)
					} else {
						saveInfo = fmt.Sprintf(" (DC %d %s save: no damage on a success)", saveDC, spell.SavingThrow) // F247
					}
				}
				return withSpellResolution(charID, spellKey, spell, damageDice, dmg, slotLevel, level, spellMod, saveDC, fmt.Sprintf("Cast %s%s! %d %s damage%s.%s%s%s%s%s%s%s%s%s%s%s %s", spell.Name, upcastInfo, dmg, spell.DamageType, saveInfo, overchannelNote, overchannelPenaltyNote, elementalAffinityNote, agonizingBlastNote, repellingBlastNote, eldritchSpearNote, metamagicNote, materialConsumedNote, invocationUsedNote, mysticArcanumNote, atWillInvocationNote, spell.Description))
			} else if spell.Healing != "" && buffSpells[spellKey].Kind == "" { // Aid raises the maximum instead (buff_spells_2024.go)
				// the one reading of a healing spell's amount (casterHealing, spell_healing_2024.go); a monster's cast reads spellHealDice too
				hl := casterHealing(charID, spell, slotLevel, level, spellMod, subclass.String, description)
				heal, healMax, bonusInfo, blessedHealerInfo := hl.Heal, hl.Max, hl.Info, hl.Blessed

				healText := applySpellHealing(charID, spellKey, heal, healMax, description)
				return actionDone(fmt.Sprintf("Cast %s%s! Heals %d HP%s.%s%s%s%s%s%s %s", spell.Name, upcastInfo, heal, bonusInfo, healText, metamagicNote, materialConsumedNote, invocationUsedNote, atWillInvocationNote, blessedHealerInfo, spell.Description))
			}
			conditionText := companionFromSpell(charID, spellKey, slotLevel, description) // Find Familiar, Find Steed, summons (companions_2024.go)
			if conditionText == "" {                                                      // Fog Cloud: the area on the target's square, else the caster's (obscured_areas_2024.go)
				if line, handled := castObscuringSpell(lobbyOfChar(charID), charID, spellKey, spell.Name, slotLevel, nil, spellAreaTargets(charID), true); handled {
					conditionText = " " + line
				}
			}
			if conditionText == "" {
				conditionText = resolveEffectSpell(charID, spell, spellKey, slotLevel, saveDC, description) // Bless, Bane, Faerie Fire, Slow, Command...
			}
			if conditionText == "" {
				conditionText = resolveConditionSpell(charID, spellKey, saveDC, spell.Name)
			}
			if conditionText == "" {
				conditionText = spellEndsOnTargets(charID, spellKey, description) // Mass Heal's conditions (spell_ends_conditions_2024.go)
			}
			if conditionText == "" && itemRepairSpells[spellKey] {
				conditionText = mendItem(charID, description) // Mending removes a corrosion penalty (item_state_2024.go)
			}
			if conditionText == "" && itemLearningSpells[spellKey] {
				conditionText = identifyBySpell(charID, description) // Identify learns an unidentified item (item_identify_2024.go)
			}
			conditionText += markCastText + laterHitDamageNote(spellKey) + castEmanationRider(charID, spell, slotLevel, description)
			dcNote := "" // only a spell with a saving throw has a DC to show (F229: Bless showed "DC 13")
			if spell.SavingThrow != "" {
				dcNote = fmt.Sprintf(" (DC %d)", saveDC)
			}
			return actionDone(fmt.Sprintf("Cast %s%s!%s%s%s%s%s%s%s %s", spell.Name, upcastInfo, dcNote, conditionText, metamagicNote, materialConsumedNote, invocationUsedNote, mysticArcanumNote, atWillInvocationNote, spell.Description))
		}
		return actionDone(fmt.Sprintf("Cast spell: %s (Save DC: %d)", description, saveDC))

	case "death_save":
		text, _ := rollDeathSave(charID) // free, once a turn (SRD 5.2.1; the turn-start hook rolls it for a dying character)
		return text

	case "concentration_check":
		// Concentration check when taking damage (the damage taken is the first word of the description): game.ConcentrationDC
		damageTaken := 0
		if words := strings.Fields(description); len(words) > 0 {
			damageTaken, _ = strconv.Atoi(words[0])
		}
		// the Concentration owner's save (concentration_start_2024.go): Eldritch Mind, War Caster and Extended Spell give Advantage
		cs, concSpell, _, ok := concentrationSave(charID, damageTaken)
		if !ok {
			return refusedUse("a Concentration check", "you aren't concentrating on anything.")
		}
		roll := cs.ForSaver("Concentration (Constitution saving throw)")
		if cs.Success {
			return actionDone(fmt.Sprintf("%s. Maintaining %s.", roll, concSpell))
		}
		return actionDone(fmt.Sprintf("%s. Lost concentration on %s.", roll, concSpell))

	case "move":
		return actionDone(fmt.Sprintf("Movement: %s", description))
	case "help":
		return helpAction(charID, description)
	case "dodge":
		addCharacterCondition(charID, "dodging") // the marker until the start of your next turn (dodge_2024.go)
		return dodgeResult()                     // dodge_2024.go: the whole rule, as the action table says it (I-BRI-13)

	case "rage":
		// Barbarian rage - add raging condition
		// Rage grants: advantage on STR checks/saves, +2 damage on STR melee attacks,
		// resistance to bludgeoning/piercing/slashing damage
		if why := actionRefusal("rage", charID).text(); why != "" { // the action table's Who (action_types_2024.go)
			return refusedText(why)
		}

		// 2024: you cannot enter a Rage while wearing Heavy armor
		if wearingHeavyArmor(charID) {
			return refusedUse("Rage", "you can't enter a Rage while wearing Heavy armor.")
		}

		// a Rage spends one of its uses (2 at level 1, up to 6; one comes back on a Short Rest, all on a Long Rest). Nothing spent
		// them before, so a Barbarian could rage without limit.
		if okRage, msg, _ := useClassResource(charID, "rage", 1); !okRage {
			return refusedUse("Rage", "you have no Rage uses left: "+msg)
		}
		addCharacterCondition(charID, "raging")
		startRageClock(charID)

		// Build response with subclass-specific info
		rageInfo := fmt.Sprintf("⚔️ RAGE! While raging: Advantage on Strength checks and saving throws, +%d damage on Strength attacks, Resistance to Bludgeoning, Piercing and Slashing damage; you can't cast spells or keep Concentration.", game.RageDamageBonus(level))

		// Check for Berserker features
		if subclass.Valid && subclass.String == "berserker" {
			if level >= 6 {
				// Mindless Rage: Immunity to Charmed and Frightened while the Rage is active; the conditions end when it starts
				removeCondition(charID, "charmed")
				removeCondition(charID, "frightened")
				rageInfo += " (Mindless Rage: you are immune to Charmed and Frightened while raging, and any you had have ended.)"
			}
			if level >= 3 {
				rageInfo += " Frenzy: if you attack recklessly, the first target you hit with a Strength attack this turn takes extra damage."
			}
		}
		if level >= 7 {
			var species string
			db.QueryRow(`SELECT COALESCE(species,'') FROM characters WHERE id = $1`, charID).Scan(&species)
			pounce := grantMovement(charID, characterSpeed(charID, species)/2) // the Speed owner: none when it can't move
			rageInfo += fmt.Sprintf(" Instinctive Pounce: %d feet of extra movement as part of entering the Rage.", pounce)
		}

		return actionDone(rageInfo)

	case "frenzy":
		if why := actionRefusal("frenzy", charID).text(); why != "" {
			return refusedText(why)
		}
		return actionDone("Frenzy works differently in the 2024 rules: while raging, if you attack recklessly (include \"reckless\" in the attack description), the first target you hit with a Strength attack on your turn takes extra damage. There is no extra attack and no Exhaustion.")

	case "wild_shape":
		// Druid Wild Shape - transform into a beast
		// Use action to assume beast form, can do so twice per short/long rest
		// CR limits: 1/4 at level 2, 1/2 at level 4, 1 at level 8
		// Movement restrictions: no flying until level 8, no swimming until level 4
		if why := actionRefusal("wild_shape", charID).text(); why != "" {
			return refusedText(why)
		}

		// Check if already in Wild Shape
		var currentForm sql.NullString
		db.QueryRow("SELECT wild_shape_form FROM characters WHERE id = $1", charID).Scan(&currentForm)
		previousForm := ""
		if currentForm.Valid && currentForm.String != "" {
			previousForm = currentForm.String // "until you use Wild Shape again": the new use ends this form (after the checks below)
		}

		// Check Wild Shape uses
		var resourcesJSON []byte
		db.QueryRow("SELECT COALESCE(class_resources_used, '{}') FROM characters WHERE id = $1", charID).Scan(&resourcesJSON)
		var resourcesUsed map[string]int
		json.Unmarshal(resourcesJSON, &resourcesUsed)

		currentUsed := resourcesUsed["wild_shape"]
		maxUses := game.ClassTableInt(class, level, "Wild Shape") // 2024: the Features table (no unlimited uses)

		if currentUsed >= maxUses {
			return refusedText(fmt.Sprintf("Cannot use Wild Shape: no uses left (%d/%d used). You regain one on a Short Rest and all on a Long Rest.", currentUsed, maxUses))
		}

		// Parse beast from description
		descLower := strings.ToLower(description)
		beastSlug := ""

		// Common beast mappings
		beastMappings := map[string]string{
			"wolf": "wolf", "dire wolf": "dire-wolf", "brown bear": "brown-bear", "black bear": "black-bear",
			"giant spider": "giant-spider", "giant wolf spider": "giant-wolf-spider", "giant rat": "giant-rat",
			"cat": "cat", "hawk": "hawk", "owl": "owl", "raven": "raven", "bat": "bat",
			"boar": "boar", "giant boar": "giant-boar", "elk": "elk", "giant elk": "giant-elk",
			"panther": "panther", "lion": "lion", "tiger": "tiger", "giant eagle": "giant-eagle",
			"crocodile": "crocodile", "giant crocodile": "giant-crocodile", "giant toad": "giant-toad",
			"constrictor snake": "constrictor-snake", "giant constrictor snake": "giant-constrictor-snake",
			"mastiff": "mastiff", "warhorse": "warhorse", "pony": "pony", "mule": "mule",
			"ape": "ape", "giant ape": "giant-ape", "baboon": "baboon",
		}

		// the druid's known forms first, then the common names; the longest name wins ("dire wolf" is not "wolf")
		names := map[string]string{}
		for name, slug := range beastMappings {
			names[name] = slug
		}
		for _, k := range knownWildShapes(charID) {
			names[strings.ReplaceAll(k, "-", " ")] = k
		}
		best := ""
		for name, slug := range names {
			if strings.Contains(descLower, name) && len(name) > len(best) {
				best, beastSlug = name, slug
			}
		}

		// If not found in mappings, try using description directly as slug
		if beastSlug == "" {
			beastSlug = strings.ReplaceAll(strings.TrimSpace(description), " ", "-")
			beastSlug = strings.ToLower(beastSlug)
		}

		// A form must be one of the druid's known forms (wild_shape_2024.go)
		known := knownWildShapes(charID)
		if len(known) == 0 {
			kn, _, _ := wildShapeLimits(level)
			return refusedText(fmt.Sprintf("Cannot use Wild Shape: choose your known forms first (%d Beasts at your level): POST /api/characters/%d/class-options {\"wild_shape_forms\": [\"wolf\", ...]}.", kn, charID))
		}
		isKnown := false
		for _, k := range known {
			if k == beastSlug {
				isKnown = true
			}
		}
		if !isKnown {
			return refusedText(fmt.Sprintf("Cannot use Wild Shape: %s isn't one of your known forms (%s). After a Long Rest you can replace one.", beastSlug, strings.Join(known, ", ")))
		}

		// Look up beast in monsters table
		var beastName, beastSize, beastType, beastCR string
		var beastAC, beastHP, beastSpeed, beastStr, beastDex, beastCon int
		var actionsJSON []byte
		err := monsterQueryRow(`
			SELECT name, size, type, ac, hp, speed, str, dex, con, cr, COALESCE(actions, '[]')
			FROM monsters WHERE slug = $1
		`, beastSlug).Scan(&beastName, &beastSize, &beastType, &beastAC, &beastHP, &beastSpeed, &beastStr, &beastDex, &beastCon, &beastCR, &actionsJSON)

		if err != nil {
			return refusedText(fmt.Sprintf("Cannot use Wild Shape: no Beast named %q (your known forms: %s).", beastSlug, strings.Join(knownWildShapes(charID), ", ")))
		}

		// Verify it's a beast
		if strings.ToLower(beastType) != "beast" {
			return refusedText(fmt.Sprintf("Cannot use Wild Shape: %s is a %s, not a Beast.", beastName, beastType))
		}

		// Parse CR and check limits
		crFloat := 0.0
		if beastCR == "1/8" {
			crFloat = 0.125
		} else if beastCR == "1/4" {
			crFloat = 0.25
		} else if beastCR == "1/2" {
			crFloat = 0.5
		} else {
			crFloat, _ = strconv.ParseFloat(beastCR, 64)
		}

		maxCR := 0.25 // Level 2-3: CR 1/4
		if level >= 8 {
			maxCR = 1.0 // Level 8+: CR 1
		} else if level >= 4 {
			maxCR = 0.5 // Level 4-7: CR 1/2
		}

		if crFloat > maxCR {
			return refusedText(fmt.Sprintf("Cannot use Wild Shape: %s (CR %s) is above your maximum CR of %.2g at Druid level %d.", beastName, beastCR, maxCR, level))
		}

		// 2024 Beast Shapes: a form with a Fly Speed needs Druid level 8
		var speedText string
		monsterQueryRow(`SELECT COALESCE(speed_text,'') FROM monsters WHERE slug = $1`, beastSlug).Scan(&speedText)
		if level < 8 && strings.Contains(strings.ToLower(speedText), "fly") {
			return refusedText(fmt.Sprintf("Cannot use Wild Shape: %s has a Fly Speed; such forms are allowed from Druid level 8.", beastName))
		}

		// Expend Wild Shape use: the guarded spend (resources_2024.go)
		if _, err := spendUse(charID, "wild_shape", 1, maxUses); err != nil {
			if _, refused := refusedSpend(err); refused {
				return refusedText(fmt.Sprintf("Cannot use Wild Shape: no uses left (%d/%d used). You regain one on a Short Rest and all on a Long Rest.", maxUses, maxUses))
			}
			return spendRefusal(err, "Wild Shape")
		}
		if previousForm != "" {
			leaveWildShape(charID, "")
		}

		// Set Wild Shape form
		db.Exec(`UPDATE characters SET wild_shape_form = $1 WHERE id = $2`, beastSlug, charID)
		grantTempHP(charID, level)                                       // 2024: Temporary Hit Points equal to your Druid level; you keep your own Hit Points
		equipNote := enterWildShapeStats(charID, beastSlug, description) // the beast's Strength, Dexterity, Constitution and AC

		// Parse actions for display
		var actions []map[string]interface{}
		json.Unmarshal(actionsJSON, &actions)
		actionNames := []string{}
		for _, a := range actions {
			if name, ok := a["name"].(string); ok {
				actionNames = append(actionNames, name)
			}
		}
		actionsStr := "None"
		if len(actionNames) > 0 {
			actionsStr = strings.Join(actionNames, ", ")
		}

		usesRemaining := maxUses - currentUsed - 1
		usesInfo := fmt.Sprintf("%d/%d uses remaining; you stay in the form for %d hours", usesRemaining, maxUses, level/2)

		return actionDone(fmt.Sprintf("🐺 WILD SHAPE! You transform into a %s!\n"+
			"Beast Stats: AC %d, Speed %dft. You keep your own Hit Points and gain %d Temporary Hit Points.\n"+
			"Physical: STR %d (%+d), DEX %d (%+d), CON %d (%+d)\n"+
			"Actions: %s\n"+
			"Wild Shape: %s\n"+
			"Note: You keep your INT, WIS, CHA, proficiencies, and class features. Attacks use your form's attacks. You can't cast spells (except with Beast Spells at level 18). Damage takes your Temporary Hit Points first, then your own Hit Points; the form ends if you have the Incapacitated condition (0 Hit Points makes you Unconscious) or die. Wild Shape is a Bonus Action; leave the form early with revert_wild_shape (also a Bonus Action). %s",
			beastName, beastAC, beastSpeed, level,
			beastStr, game.Modifier(beastStr), beastDex, game.Modifier(beastDex), beastCon, game.Modifier(beastCon),
			actionsStr, usesInfo, equipNote))

	case "revert_wild_shape":
		// Revert from Wild Shape to normal form
		// Can be done as bonus action
		var currentForm sql.NullString
		db.QueryRow("SELECT wild_shape_form FROM characters WHERE id = $1", charID).Scan(&currentForm)
		if why := actionRefusal("revert_wild_shape", charID).text(); why != "" {
			return refusedText(why)
		}

		// Get beast name for message
		var beastName string
		monsterQueryRow("SELECT name FROM monsters WHERE slug = $1", currentForm.String).Scan(&beastName)
		if beastName == "" {
			beastName = currentForm.String
		}

		// Clear Wild Shape form: the druid's own Strength, Dexterity, Constitution and AC come back (wild_shape_2024.go)
		leaveWildShape(charID, "")

		return actionDone(fmt.Sprintf("🧑 You revert from %s form back to your normal shape; your own Strength, Dexterity, Constitution and AC return (your Hit Points stay as they are). You can use Wild Shape again if you have uses remaining.", beastName))

	case "use_item":
		// Potions (a Bonus Action), Spell Scrolls (read with the cast action) and charged items (magic_item_use_2024.go)
		return useItemAction(charID, description)

	case "offhand_attack":
		// Two-Weapon Fighting: when you take the Attack action with a light melee weapon,
		// you can use a bonus action to attack with a different light melee weapon.
		// You don't add your ability modifier to the damage (unless negative).

		// Check that the player already used their action this turn (must have attacked first)
		if use, _ := turnSpent(db, charID); !use.actionTaken() { // F197: once the Attack action has begun (a Fighter needn't make all four attacks first)
			return actionDone("The Light property's extra attack comes after you take the Attack action with a Light weapon: use 'attack' with a Light weapon, then 'offhand_attack' as a Bonus Action.")
		}

		// Parse weapon from description
		weaponKey := parseWeaponFromDescription(description)
		if weaponKey == "" {
			weaponKey = namedWeaponInDescription(charID, description)
		}
		if weaponKey == "" {
			if _, off := equippedWeapons(charID); off != "" {
				weaponKey = heldWeaponKey(charID, off) // the weapon in the off hand
			}
		}
		if weaponKey != "" && !weaponEquippedInOffHand(charID, weaponKey) {
			return refusedText(notEquippedMessage(weaponKey) + " An offhand attack uses the weapon equipped in your off hand.")
		}
		_, weapon, hasWeapon := findWeapon(weaponKey)

		if !hasWeapon {
			return actionDone("Offhand attack requires specifying a weapon (e.g., 'offhand_attack with dagger'). Light weapons: dagger, handaxe, shortsword, scimitar, sickle, light hammer.")
		}

		// Validate weapon is light
		isLight := hasProperty(weapon.Properties, "light")
		if !isLight {
			return actionDone(fmt.Sprintf("Two-Weapon Fighting requires a light weapon! %s is not light. Light weapons: dagger, handaxe, shortsword, scimitar, sickle, light hammer.", weapon.Name))
		}

		// Validate weapon is melee (not ranged)
		if weapon.Type != "melee" {
			return actionDone(fmt.Sprintf("Two-Weapon Fighting requires melee weapons! %s is a ranged weapon.", weapon.Name))
		}

		// the lasting bonuses (weapon_attack_2024.go, the one rule): the ability, proficiency, a magic weapon in the off hand
		mods := weaponAttackMods(weaponUse{charID: charID, class: class, level: level, str: str, dex: dex, profs: weaponProfsStr, key: weaponKey,
			weapon: weapon, hasWeapon: true, offHand: true})
		masteryUses.Delete(charID)
		noteMasteryUse(charID, weaponKey, weapon, mods, level)
		attackMod := mods.Attack
		isProficient := mods.Proficient
		profInfo := ""
		if !isProficient {
			profInfo = " (not proficient)"
		}
		// the off-hand attack adds no ability modifier to its damage unless a negative one, or with the Two-Weapon Fighting style
		damageMod := mods.Plus
		twfNote := " (TWF - no ability modifier)"
		if hasFightingStyle(charID, "two_weapon_fighting") {
			damageMod += mods.Ability
			twfNote = fmt.Sprintf(" (TWF Style %s)", signedBonus(mods.Ability))
		} else if mods.Ability < 0 {
			damageMod += mods.Ability // SRD 5.2.1 Light: a negative modifier is still added
			twfNote = fmt.Sprintf(" (TWF - ability modifier %d)", mods.Ability)
		}
		attackHeldItem.Store(charID, heldItemFor(charID, weaponKey, true))
		if known := mods.asPlayerKnows(); known.Plus > 0 {
			twfNote += fmt.Sprintf(" (+%d magic weapon)", known.Plus)
		}
		// the roll: the one attack function (attack_2024.go), as for the main attack
		atk := characterWeaponAttack(charID, attackMod, weapon, true, weaponKey, description)
		atk.strength = mods.UsesStrength
		if lost, why := atk.blocked(); lost {
			return refusedText(why)
		}
		rolled, out, luckNote := atk.roll()
		attackRoll, totalAttack := out.Natural, out.Total
		head := rolled.HeadForAttacker("Offhand attack with "+weapon.Name+profInfo, out) + luckNote
		if attackRoll == 1 { // a natural 1 misses
			recordAttackOutcome(charID, attackOutcome{Weapon: weapon.Name, Total: totalAttack, Natural: 1, Fumble: true, Roll: rolled, Out: out, Judged: atk.target != 0, Ranged: !atk.melee, DamageType: attackDamageType(true, weapon), RollInfo: luckNote,
				Dice: weapon.Damage, DiceMod: damageMod})
			return actionDone(head + ". MISS (a natural 1).")
		}
		crit := out.Critical
		if atk.target == 0 {
			crit = atk.critNoTarget(out)
		}
		dmg := game.RollDamage(weapon.Damage, crit) + damageMod // the ability modifier only with the Two-Weapon Fighting style
		recordAttackOutcome(charID, attackOutcome{Weapon: weapon.Name, Total: totalAttack, Natural: attackRoll, Crit: crit, Roll: rolled, Out: out, Judged: atk.target != 0, Ranged: !atk.melee, Hit: out.Hit, Damage: dmg,
			DamageType: attackDamageType(true, weapon), RollInfo: luckNote + twfNote, Dice: weapon.Damage, DiceMod: damageMod})
		if crit {
			return actionDone(fmt.Sprintf("%s. CRITICAL HIT (a natural %d). Damage: %d%s", head, attackRoll, dmg, twfNote))
		}
		return actionDone(fmt.Sprintf("%s. Damage: %d%s", head, dmg, twfNote))
	case "horde_breaker":
		// Hunter Ranger's Horde Breaker
		// Once per turn, when you make a weapon attack, you can make another attack
		// with the same weapon against a different creature within 5ft of the original target.

		// a Hunter Ranger with Horde Breaker chosen for Hunter's Prey
		if why := actionRefusal("horde_breaker", charID).text(); why != "" {
			return refusedText(why)
		}

		// Check if already used this turn
		if turnUseTaken(charID, useHordeBreaker) { // turn_uses_2024.go
			return actionDone("Horde Breaker already used this turn! It can only be used once per turn.")
		}

		// a weapon attack made this turn: the Attack action used, or begun (Extra Attack: attacks_remaining set by its first attack;
		// PHB 2024 "when you make an attack with a weapon": after any of its attacks, not only the last)
		if use, _ := turnSpent(db, charID); !use.actionTaken() {
			return refusedText("Cannot use Horde Breaker yet: it follows a weapon attack you make this turn. Attack first, then send horde_breaker against a different creature within 5 feet of that target.")
		}

		// Mark horde_breaker as used
		if !takeOwnTurnUse(charID, useHordeBreaker) {
			return actionDone("Horde Breaker already used this turn! It can only be used once on each of your turns.")
		}
		// "You can make another attack with the same weapon against a different creature": a weapon attack like any other, so it is
		// made by the main attack's code and the one attack function (Nov 14: this had its own roll, read the attacker's own
		// conditions as the target's, added no Proficiency for an Unarmed Strike, and was never compared with an Armor Class).
		return resolveAction("attack", description, charID).after("🏹 Horde Breaker (another attack with the same weapon, at a different creature within 5 feet of the first). ")
	case "martial_arts":
		// Martial Arts (Monk level 1): an Unarmed Strike as a Bonus Action (monk_2024.go)
		text, _ := martialArtsOnMonster(charID, description)
		return text
	case "flurry_of_blows":
		// 2024 Monk's Focus: 1 Focus Point, a Bonus Action, two Unarmed Strikes (three from level 10); monk_2024.go
		flurryText, _ := flurryOnMonster(charID, description)
		return flurryText
	case "patient_defense":
		return patientDefense(charID, description)

	case "gaze_of_two_minds":
		return gazeOfTwoMinds(charID, description)

	case "step_of_the_wind":
		// Monk's Step of the Wind
		// Spend 1 Focus Point to take Dash or Disengage as bonus action, and jump distance is doubled

		if why := actionRefusal("step_of_the_wind", charID).text(); why != "" {
			return refusedText(why)
		}
		classKey := game.Key(class)

		// Parse whether dash or disengage from description
		stepAction := "dash"
		descLower := strings.ToLower(description)
		if strings.Contains(descLower, "disengage") {
			stepAction = "disengage"
		}

		withFocus := strings.Contains(descLower, "focus") || strings.Contains(descLower, "disengage") || strings.Contains(descLower, "jump")
		if stepAction == "dash" && !withFocus && bonusDash != nil {
			speed, err := bonusDash(0) // 2024: the Dash is free
			if err != nil {
				return actionOutcome{}
			}
			return actionDone(fmt.Sprintf("Step of the Wind: you take the Dash action as a Bonus Action and gain %d additional feet of movement. (Say \"focus\" to spend 1 Focus Point for Disengage and Dash and doubled jump distance.)", speed))
		}
		if stepAction == "dash" && withFocus && bonusDash != nil {
			limit := classResourceMax(charID, classKey, level, "focus", game.Modifier(cha))
			speed, err := bonusDash(limit)
			if err != nil {
				return actionOutcome{}
			}
			return actionDone(fmt.Sprintf("Step of the Wind: 1 Focus Point spent; Disengage and Dash as a Bonus Action, %d additional feet of movement, and your jump distance is doubled this turn.", speed))
		}

		// Spend 1 Focus Point
		swSuccess, swErr, swRemaining := useClassResource(charID, "focus", 1)
		if !swSuccess {
			return refusedText(fmt.Sprintf("Cannot use Step of the Wind: %s", swErr))
		}

		if stepAction == "disengage" {
			return actionDone(fmt.Sprintf("💨 Step of the Wind (Disengage)! (1 Focus Point spent, %d remaining) You can move without provoking opportunity attacks, and your jump distance is doubled this turn.", swRemaining))
		}
		return actionDone(fmt.Sprintf("💨 Step of the Wind (Dash)! (1 Focus Point spent, %d remaining) Your speed is doubled for this turn, and your jump distance is doubled.", swRemaining))

	case "stunning_strike":
		// Monk's Stunning Strike
		// When you hit with a melee weapon attack, spend 1 Focus Point to force CON save or stunned

		if why := actionRefusal("stunning_strike", charID).text(); why != "" {
			return refusedText(why)
		}

		// the creature it strikes (target_id, checked by targetProblem before this runs): the same use as "stunning strike" in an
		// attack's words (stunningStrikeOn, monk_2024.go); before, this spent a Focus Point and applied nothing (owner's probe, Dec 13)
		ssLobby, ssTarget, ssOK := attackedMonster(charID)
		if !ssOK {
			return refusedText("Cannot use Stunning Strike: it strikes the creature you just hit; send its target_id (a monster's negative id).")
		}
		text, why := stunningStrikeOn(ssLobby, charID, ssTarget, monsterName(ssLobby, ssTarget), focusSaveDC(charID))
		if why != "" {
			return refusedText("Cannot use Stunning Strike: " + why)
		}
		return actionDone("⚡ Stunning Strike (1 Focus Point): " + text)

	case "cunning_action":
		// Rogue's Cunning Action (level 2+)
		// Take Dash, Disengage, or Hide as a bonus action
		// Thief subclass (level 3+) via Fast Hands: also Sleight of Hand, Thieves' Tools, or Use Object

		if why := actionRefusal("cunning_action", charID).text(); why != "" {
			return refusedText(why)
		}

		// Parse which action from description
		descLower := strings.ToLower(description)

		// Check for Thief subclass Fast Hands options
		var subclass string
		db.QueryRow("SELECT COALESCE(subclass, '') FROM characters WHERE id = $1", charID).Scan(&subclass)
		isThief := strings.ToLower(subclass) == "thief" && level >= 3

		// Thief's Fast Hands (SRD 5.2.1): as a Bonus Action, a Dexterity (Sleight of Hand) check to pick a lock or disarm a trap with
		// Thieves' Tools or to pick a pocket; or Use an Object. With Thieves' Tools, proficiency with them adds the Proficiency Bonus,
		// and proficiency in both the skill and the tools gives Advantage (the tool rule).
		if isThief {
			withTools := strings.Contains(descLower, "thieves") || strings.Contains(descLower, "lockpick") || strings.Contains(descLower, "trap") || strings.Contains(descLower, "lock")
			pocket := strings.Contains(descLower, "sleight") || strings.Contains(descLower, "pickpocket") || strings.Contains(strings.ReplaceAll(descLower, "stealth", ""), "steal")
			if withTools || pocket {
				var dex int
				db.QueryRow("SELECT dex FROM characters WHERE id = $1", charID).Scan(&dex)
				// the bonus is checkBonus's, with the tool through toolCheckBonus (actions_checks_2024.go); picking a pocket uses no tool
				mod, prof, profNote, reliable := checkBonus(charID, class, level, "sleight of hand", dex)
				both := false
				if withTools {
					mod, prof, profNote, reliable, _, both = toolCheckBonus(charID, class, level, "thieves' tools", "sleight of hand", dex)
					if both {
						profNote += " (and Thieves' Tools)"
					}
				}
				res := checkCtx{who: charID, ability: "dex", skill: "sleight of hand", toolAndSkill: both}.rollWith(checkAfter{Bonus: mod + prof, Reliable: reliable}) // check_2024.go
				what := "pick a pocket"
				switch {
				case withTools && strings.Contains(descLower, "trap"):
					what = "disarm a trap with Thieves' Tools"
				case withTools:
					what = "pick a lock with Thieves' Tools"
				}
				exh := ""
				if res.Penalty > 0 {
					exh = fmt.Sprintf(" - %d Exhaustion", res.Penalty)
				}
				return actionDone(fmt.Sprintf("🤏 Fast Hands (Sleight of Hand/DEX)%s to %s: %d (%s%s + %d DEX + %d prof). The GM compares it with the DC.", profNote, what, res.Total, res.dice(), exh, mod, prof))
			}

			if strings.Contains(descLower, "use") && (strings.Contains(descLower, "object") || strings.Contains(descLower, "item") || strings.Contains(descLower, "potion")) {
				return actionDone("🎒 Fast Hands (Use an Object): you take the Utilize action, or the Magic action to use a magic item that needs it, as a Bonus Action. Say what you use.")
			}
		}

		// Standard Cunning Action options (Rogues only for Dash/Disengage)
		if strings.Contains(descLower, "dash") {
			if bonusDash != nil {
				speed, err := bonusDash(0)
				if err != nil {
					return actionOutcome{}
				}
				return actionDone(fmt.Sprintf("Cunning Action (Dash) grants %d additional feet of movement this turn.", speed))
			}
			return actionDone("💨 Cunning Action (Dash)! Your speed is doubled for this turn. You can move up to twice your normal speed.")
		}

		if strings.Contains(descLower, "disengage") {
			return actionDone("🏃 Cunning Action (Disengage)! Your movement doesn't provoke opportunity attacks for the rest of this turn.")
		}

		if strings.Contains(descLower, "hide") {
			// the Hide action as a Bonus Action (hide_2024.go): DC 15 Stealth, and the GM can overrule a success
			return attemptHide(charID, "Cunning Action (Hide)")
		}

		// No specific action given - provide options
		options := "Specify: dash, disengage, or hide"
		if isThief {
			options = "Specify: dash, disengage, hide, sleight of hand, thieves' tools, or use object"
		}
		return actionDone(fmt.Sprintf("🗡️ Cunning Action! %s", options))

	case "steady_aim":
		return steadyAim(charID)

	case "tireless":
		return tireless(charID)

	case "innate_sorcery":
		return innateSorcery(charID)

	case "divine_sense":
		return divineSense(charID)

	case "wild_resurgence":
		return wildResurgence(charID, description)

	case "improve_fate":
		return improveFate(charID)

	case "countercharm":
		return countercharm(charID, description)

	case "self_restoration":
		return selfRestoration(charID, description)

	case "disciplined_survivor":
		return disciplinedSurvivor(charID, description)

	case "gift_of_the_protectors": // Eldritch Invocation: "add <name>" or "erase <name>"
		return giftOfTheProtectorsAction(charID, description)

	case "superior_defense":
		return superiorDefense(charID)

	case "quivering_palm":
		return quiveringPalm(charID, description)

	case "lands_aid":
		return landsAid(charID, description)

	case "natural_recovery":
		return naturalRecovery(charID, description)

	case "nature_magician":
		return natureMagician(charID, description)

	case "merge_with_shadows":
		return mergeWithShadows(charID)

	case "blink_steps":
		return blinkSteps(charID, description)

	case "bardic_inspiration":
		return giveBardicInspiration(charID, description)

	case "extend_rage":
		return extendRage(charID)

	case "use_bardic_inspiration":
		return useBardicInspiration(charID, description)

	case "dragon_wings":
		return dragonWings(charID)

	case "magical_cunning":
		return magicalCunning(charID)

	case "divine_spark":
		return divineSpark(charID, description)

	case "turn_undead", "preserve_life", "sacred_weapon": // Channel Divinity on the player's own turn (player_channel_2024.go, F241)
		return playerChannelDivinity(charID, action, description)

	case "natures_veil":
		return naturesVeil(charID)

	case "second_wind":
		// Fighter's Second Wind (level 1+)
		// Bonus action to regain 1d10 + fighter level HP. Once per short rest.

		if why := actionRefusal("second_wind", charID).text(); why != "" {
			return refusedText(why)
		}

		// Check if resource is available
		var resourcesUsedJSON []byte
		db.QueryRow("SELECT COALESCE(class_resources_used, '{}') FROM characters WHERE id = $1", charID).Scan(&resourcesUsedJSON)
		var resourcesUsed map[string]int
		json.Unmarshal(resourcesUsedJSON, &resourcesUsed)

		maxUses := classResourceMax(charID, class, level, "second_wind", 0)
		currentUsed := resourcesUsed["second_wind"]

		if currentUsed >= maxUses {
			return refusedUse("Second Wind", "you've already used it. Take a short or long rest to regain it.")
		}

		// Consume the resource first: the guarded spend (resources_2024.go)
		if _, err := spendUse(charID, "second_wind", 1, maxUses); err != nil {
			if _, refused := refusedSpend(err); refused {
				return refusedUse("Second Wind", "you've already used it. Take a short or long rest to regain it.")
			}
			return spendRefusal(err, "Second Wind")
		}

		// Roll 1d10 + fighter level
		healRoll := game.RollDie(10)
		totalHeal := healRoll + level

		// Apply healing (the Hit Point owner: up to max HP)
		h, err := healHP(charID, totalHeal)
		if err != nil {
			regainUse(charID, "second_wind", 1)
			return actionDone("Second Wind couldn't be applied: " + notFoundOrDBError(err, "no such character") + ". Nothing was spent.")
		}
		currentHP, newHP, actualHeal := h.Before.HP, h.After.HP, h.Healed

		if actualHeal == 0 {
			return actionDone(fmt.Sprintf("💪 Second Wind! Rolled 1d10 (%d) + %d (level) = %d healing. You're already at full HP!", healRoll, level, totalHeal))
		}
		shift := ""
		if level >= 5 {
			shift = " Tactical Shift: you can move up to half your Speed without provoking Opportunity Attacks."
		}
		return actionDone(fmt.Sprintf("💪 Second Wind! Rolled 1d10 (%d) + %d (level) = %d healing. HP: %d → %d (%d use(s) left).%s", healRoll, level, totalHeal, currentHP, newHP, maxUses-currentUsed-1, shift))

	case "action_surge":
		// Fighter's Action Surge (level 2+)
		// Bonus action to gain an additional action this turn. Once per short rest (twice at level 17+).

		if why := actionRefusal("action_surge", charID).text(); why != "" {
			return refusedText(why)
		}

		// Check if resource is available
		var resourcesUsedJSON []byte
		db.QueryRow("SELECT COALESCE(class_resources_used, '{}') FROM characters WHERE id = $1", charID).Scan(&resourcesUsedJSON)
		var resourcesUsed map[string]int
		json.Unmarshal(resourcesUsedJSON, &resourcesUsed)

		maxUses := classResourceMax(charID, class, level, "action_surge", 0)
		currentUsed := resourcesUsed["action_surge"]

		if currentUsed >= maxUses {
			usesWord := "use"
			if maxUses > 1 {
				usesWord = "uses"
			}
			return refusedUse("Action Surge", fmt.Sprintf("you've already used it %d time(s). Take a short or long rest to regain it (%d %s per rest).", currentUsed, maxUses, usesWord))
		}

		// 2024: Action Surge can be used only once on a turn
		var surgedThisTurn bool
		db.QueryRow("SELECT COALESCE(action_surge_this_turn, false) FROM characters WHERE id = $1", charID).Scan(&surgedThisTurn)
		if surgedThisTurn {
			return refusedUse("Action Surge", "you can use it only once on a turn.")
		}
		// Consume the resource: the guarded spend (resources_2024.go)
		if _, err := spendUse(charID, "action_surge", 1, maxUses); err != nil {
			if _, refused := refusedSpend(err); refused {
				return refusedUse("Action Surge", "you've already used it. Take a short or long rest to regain it.")
			}
			return spendRefusal(err, "Action Surge")
		}
		db.Exec("UPDATE characters SET action_surge_this_turn = true WHERE id = $1", charID)

		// one more action, an Attack action's attacks with it (grantFreshAction: before, the 0 the finished Attack action left stayed, so the
		// surged Attack action ended after one attack; R4)
		grantFreshAction(db, charID)

		remainingUses := maxUses - currentUsed - 1
		usesNote := ""
		if remainingUses > 0 {
			usesNote = fmt.Sprintf(" (%d use(s) remaining until rest)", remainingUses)
		}

		return actionDone(fmt.Sprintf("⚡ Action Surge! You push beyond your limits and gain one additional ACTION this turn (not the Magic action).%s", usesNote))

	case "lay_on_hands":
		// Paladin's Lay on Hands (level 1+)
		// Action to heal from your pool (paladin level × 5 HP total).
		// Can also cure disease or poison (costs 5 HP from pool per ailment).

		if why := actionRefusal("lay_on_hands", charID).text(); why != "" {
			return refusedText(why)
		}

		// Check remaining pool
		var resourcesUsedJSON []byte
		db.QueryRow("SELECT COALESCE(class_resources_used, '{}') FROM characters WHERE id = $1", charID).Scan(&resourcesUsedJSON)
		var resourcesUsed map[string]int
		json.Unmarshal(resourcesUsedJSON, &resourcesUsed)

		maxPool := classResourceMax(charID, class, level, "lay_on_hands", 0)
		currentUsed := resourcesUsed["lay_on_hands"]
		remainingPool := maxPool - currentUsed

		if remainingPool <= 0 {
			return actionDone("Your Lay on Hands pool is empty! Take a long rest to restore it.")
		}

		// Parse amount and target from description
		// Format: "lay_on_hands 15" or "lay_on_hands 10 on Thorn" or "lay_on_hands cure disease on self"
		descLower := strings.ToLower(description)

		// Check for cure disease/poison
		if strings.Contains(descLower, "cure") {
			if remainingPool < 5 {
				return actionDone(fmt.Sprintf("Curing disease or poison costs 5 HP from your pool. You only have %d HP remaining.", remainingPool))
			}

			// Determine target (self or another character)
			targetID := charID // default to self
			if !strings.Contains(descLower, "self") && !strings.Contains(descLower, "myself") {
				parsedTarget := aimedCharacter(description, charID)
				if parsedTarget > 0 {
					targetID = parsedTarget
				}
			}

			// 5 HP from the pool first (the guarded spend, resources_2024.go), given back if there is nothing to cure
			if _, err := spendUse(charID, "lay_on_hands", 5, maxPool); err != nil {
				if r, refused := refusedSpend(err); refused {
					return actionDone(fmt.Sprintf("Curing disease or poison costs 5 HP from your pool. You only have %d HP remaining.", r.Left))
				}
				return spendRefusal(err, "Lay on Hands")
			}
			// the poison or condition to cure: each record of it ends (the condition owner)
			targetName := getCharacterName(targetID)
			cured := removeConditionsWhere(0, targetID, func(r conditionRecord) bool {
				c := r.Condition
				restoring := level >= 14 && (c == "blinded" || c == "charmed" || c == "deafened" || c == "frightened" || c == "paralyzed" || c == "stunned") && strings.Contains(descLower, c) // Restoring Touch
				return restoring || (strings.Contains(descLower, "poison") && (c == "poisoned" || c == "poison"))
			})
			curedAilment := ""
			if len(cured) > 0 {
				curedAilment = cured[0].entry()
			}

			if curedAilment == "" {
				regainUse(charID, "lay_on_hands", 5) // nothing cured: the 5 HP go back to the pool
				ailmentType := "disease or poison"
				if strings.Contains(descLower, "disease") {
					ailmentType = "disease"
				} else if strings.Contains(descLower, "poison") {
					ailmentType = "poison"
				}
				return actionDone(fmt.Sprintf("%s has no %s to cure!", targetName, ailmentType))
			}

			targetNote := ""
			if targetID != charID {
				targetNote = fmt.Sprintf(" on %s", targetName)
			}
			return actionDone(fmt.Sprintf("🙌 Lay on Hands! Cured %s%s. Pool: %d → %d HP remaining.", curedAilment, targetNote, remainingPool, remainingPool-5))
		}

		// Healing mode - parse amount
		healAmount := 0
		// Try to find a number in the description
		words := strings.Fields(description)
		for _, w := range words {
			if n, err := strconv.Atoi(w); err == nil && n > 0 {
				healAmount = n
				break
			}
		}

		if healAmount == 0 {
			return actionDone(fmt.Sprintf("🙌 Lay on Hands pool: %d HP remaining. Specify amount to heal (e.g., 'lay_on_hands 10' or 'lay_on_hands 10 on Thorn'). To cure disease/poison: 'lay_on_hands cure disease on [target]'.", remainingPool))
		}

		if healAmount > remainingPool {
			healAmount = remainingPool
		}

		// Determine target
		targetID := charID
		if !strings.Contains(descLower, "self") && !strings.Contains(descLower, "myself") {
			parsedTarget := aimedCharacter(description, charID)
			if parsedTarget > 0 {
				targetID = parsedTarget
			}
		}

		// Take the amount from the pool first (the guarded spend, resources_2024.go); what isn't healed goes back to it
		if left, err := spendUse(charID, "lay_on_hands", healAmount, maxPool); err != nil {
			if r, refused := refusedSpend(err); refused {
				return actionDone(fmt.Sprintf("🙌 Lay on Hands pool: %d HP remaining. Nothing was spent.", r.Left))
			}
			return spendRefusal(err, "Lay on Hands")
		} else {
			remainingPool = left + healAmount
		}
		// Apply healing (the Hit Point owner: up to the maximum; from 0 the Death Saving Throws reset)
		h, err := healHP(targetID, healAmount)
		if err != nil {
			regainUse(charID, "lay_on_hands", healAmount)
			return actionDone("🙌 Lay on Hands couldn't be applied: " + notFoundOrDBError(err, "no such character") + ". Nothing was spent.")
		}
		targetName, targetHP, newHP, actualHeal := h.Name, h.Before.HP, h.After.HP, h.Healed
		if actualHeal < healAmount {
			regainUse(charID, "lay_on_hands", healAmount-actualHeal)
		}

		if actualHeal == 0 {
			switch {
			case h.After.Dead:
				return actionDone(fmt.Sprintf("🙌 Lay on Hands! %s is dead: Hit Points can't be restored. Pool: %d HP remaining.", targetName, remainingPool))
			case newHP < h.After.Max:
				return actionDone(fmt.Sprintf("🙌 Lay on Hands! %s can't regain Hit Points right now. Pool: %d HP remaining.", targetName, remainingPool))
			case targetID == charID:
				return actionDone(fmt.Sprintf("🙌 Lay on Hands! You're already at full HP. Pool: %d HP remaining.", remainingPool))
			}
			return actionDone(fmt.Sprintf("🙌 Lay on Hands! %s is already at full HP. Pool: %d HP remaining.", targetName, remainingPool))
		}

		targetNote := ""
		if targetID != charID {
			targetNote = fmt.Sprintf(" %s:", targetName)
		}
		return actionDone(fmt.Sprintf("🙌 Lay on Hands!%s HP %d → %d (+%d). Pool: %d → %d HP remaining.", targetNote, targetHP, newHP, actualHeal, remainingPool, remainingPool-actualHeal))

	case "ready":
		// Ready: hold one action (an action type, action_types_2024.go) for a trigger; handleAction refused a Ready that names none
		return holdReadied(charID, description) // readied_2024.go: the held request is kept, to run as that action when it fires

	case "hide":
		return attemptHide(charID, "Hide") // hide_2024.go

	case "extinguish":
		return extinguishSelf(charID) // burning_2024.go

	case "hurl_flame":
		if why := actionRefusal("hurl_flame", charID).text(); why != "" {
			return refusedText(why)
		}
		target := attackTargetOf(charID)
		lobby := lobbyOfChar(charID)
		if _, ok := creatureByID(lobby, target); !ok || isCompanionCombatID(target) {
			return refusedText("Choose one creature with target_id. Nothing was spent.")
		}
		if target < 0 {
			if ok, why := validateAttackTarget(lobby, target); !ok {
				return refusedText(why)
			}
		}
		const key = "produce-flame"
		sp := srdSpellsMemory[key]
		sp.Range = "60 feet"
		if why := spellRangeProblem(lobby, charID, sp, []int{target}); why != "" {
			return refusedText(why)
		}
		if target > 0 {
			defer scopedStore(&castTargets, charID, []int{target})()
		}
		dice := game.ScaledCantripDamage(sp.DamageAtCharLevel, level)
		mod := spellModFor(charID, key, class, intl, wis, cha)
		dmg := game.RollDamage(dice, false) + potentSpellcastingBonus(charID, class, level, sp.Level)
		return withSpellResolution(charID, key, sp, dice, dmg, 0, level, mod, spellDCWith(charID, class, level, mod), "Hurl Flame (Magic action).")
	case "spiritual_weapon", "flame_blade", "gaseous_form": // the spells' own actions (spells_more_2024.go)
		return moreSpellAction(charID, action, description, attackTargetOf(charID))

	case "jump":
		return jumpAction(charID, description) // toolbox_more_2024.go

	case "pass":
		return actionDone(passText(charID, description)) // the player chose to do nothing: said to the table, not a stall

	case "natures_sanctuary":
		return naturesSanctuary(charID, description, false) // natures_sanctuary_2024.go

	case "move_sanctuary":
		return naturesSanctuary(charID, description, true)

	case "interact":
		if out, handed := interactHandOver(charID, description); handed { // handing an item to an ally: the server moves it (item_handover_2024.go)
			return out
		}
		return actionDone("Action: " + withoutActionPrefix(description))

	case "search", "study", "influence":
		// 2024 Search (Wisdom), Study (Intelligence) and Influence (Charisma or Wisdom) checks: actions_checks_2024.go
		return resolveCheckAction(action, description, charID, class, level, intl, wis, cha)

	default:
		return actionDone("Action: " + withoutActionPrefix(description)) // in-game report #2: "Action: Action: ..." when the text starts so
	}
}

// withoutActionPrefix: a description that already starts "Action:" (any case) without it, so the result says it once.
func withoutActionPrefix(description string) string {
	d := strings.TrimSpace(description)
	for len(d) >= 7 && strings.EqualFold(d[:7], "action:") {
		d = strings.TrimSpace(d[7:])
	}
	return d
}

// Helper to parse weapon name from action description
func parseWeaponFromDescription(desc string) string {
	desc = strings.ToLower(desc)
	// The longest matching name wins ("greatclub" over "club"), and ties break
	// alphabetically, so the result does not depend on map order.
	best := ""
	for key := range srdWeapons {
		weaponName := strings.ReplaceAll(key, "_", " ")
		if strings.Contains(desc, weaponName) || strings.Contains(desc, key) {
			if len(key) > len(best) || (len(key) == len(best) && key < best) {
				best = key
			}
		}
	}
	return best
}

// resolveCastSpellSlug selects the spell for a player-submitted cast action.
// A supplied slug is authoritative. Description matching can suggest candidates
// but deliberately never chooses a spell on the player's behalf.
// Callers must handle an error before committing an action or mutating state.
func resolveCastSpellSlug(requestedSlug, description string) (string, []string, string) {
	if strings.TrimSpace(requestedSlug) != "" {
		if slug, ok := lookupSpell(requestedSlug); ok { // the one spell lookup: "Tasha's Hideous Laughter" too
			return slug, nil, ""
		}
		return "", nil, "unknown_spell_slug"
	}

	candidates := spellCandidatesFromDescription(description)
	switch len(candidates) {
	case 0:
		return "", nil, "spell_not_identified"
	case 1:
		// Free prose can suggest a spelling, but never authorizes a turn. The
		// client must echo the structured slug so the mechanical choice is
		// explicit and inspectable.
		return "", candidates, "spell_slug_required"
	default:
		return "", candidates, "ambiguous_spell"
	}
}

// normalizeSpellSlug: a spell's name or slug, as a player may send it ("Hunter’s Mark", "hunters_mark",
// "Blindness/Deafness"), in the form spell slugs are stored in (game.Slug, the server's one fold of a player's answer).
// It doesn't check that the spell exists: lookupSpell does.
func normalizeSpellSlug(slug string) string { return game.Slug(slug) }

// possessiveNameRe: a spell's wizard in front of its name ("Tasha's hideous laughter", "Otto's irresistible dance", "Bigby's hand"): the SRD 5.2.1
// names those spells without the wizard (Hideous Laughter, Irresistible Dance, Arcane Hand), so the name a stat block or a player gives
// reads as the SRD's when it isn't one itself.
// bookSpellNames: the 2024 Player's Handbook names of SRD spells whose SRD 5.2.1 name is more than the book's without its wizard
// (the owner's decision, Dec 3 2026: a player may write the book's name, in a field or in the action's words; the game shows the SRD's).
var bookSpellNames = map[string]string{
	"Bigby's Hand":         "arcane-hand",
	"Mordenkainen's Sword": "arcane-sword",
	"Nystul's Magic Aura":  "arcanists-magic-aura",
}

var possessiveNameRe = regexp.MustCompile(`^\s*[A-Za-z]+['’]s\s+`)

// lookupSpell: the slug of the SRD spell a name means, in any spelling (a wizard's name in front of it too); false when it isn't one.
func lookupSpell(name string) (string, bool) {
	slug := game.Slug(name)
	if _, ok := srdSpellsMemory[slug]; ok {
		return slug, true
	}
	for book, s := range bookSpellNames {
		if game.Slug(book) == slug && srdSpellsMemory[s].Name != "" {
			return s, true
		}
	}
	if rest := possessiveNameRe.ReplaceAllString(name, ""); rest != name {
		if s := game.Slug(rest); srdSpellsMemory[s].Name != "" {
			return s, true
		}
	}
	return slug, false
}

// spellNamed is the one answer to which SRD spell a name or slug means (lookupSpell: any spelling, a wizard's name in front of it
// too), with the spell. Every rule that reads a spell from a name asks it (guard TestNoOtherSpellLookup); before Dec 2 about twenty
// places folded the name themselves and missed "Tasha's Hideous Laughter", which preparing accepted and casting refused.
func spellNamed(name string) (SRDSpell, bool) {
	slug, ok := lookupSpell(name)
	if !ok {
		return SRDSpell{}, false
	}
	return srdSpellsMemory[slug], true
}

// spellOf: spellNamed's spell alone (the zero spell for a name that is none).
func spellOf(name string) SRDSpell {
	sp, _ := spellNamed(name)
	return sp
}

// spellSearchNames returns every name a spell may be written by in prose
// (its slug, SRD name, and any 2024 Player's Handbook name in bookSpellNames).
func spellSearchNames(slug string) []string {
	sp := srdSpellsMemory[slug]
	names := []string{slug}
	if sp.Name != "" {
		names = append(names, sp.Name)
	}
	for book, s := range bookSpellNames { // the 2024 Player's Handbook's name of it
		if s == slug {
			names = append(names, book)
		}
	}
	return names
}

// spellCandidatesFromDescription returns every whole spell title mentioned in
// a description. It compares words rather than substrings, so "daylight" does
// not also select "light". Results are sorted to make API errors stable.
func spellCandidatesFromDescription(description string) []string {
	normalizedDescription := " " + normalizeSpellText(description) + " "
	seen := make(map[string]bool)
	candidates := make([]string, 0)

	for slug := range srdSpellsMemory {
		for _, name := range spellSearchNames(slug) {
			normalizedName := normalizeSpellText(name)
			if normalizedName == "" {
				continue
			}
			if strings.Contains(normalizedDescription, " "+normalizedName+" ") {
				if !seen[slug] {
					seen[slug] = true
					candidates = append(candidates, slug)
				}
				break
			}
		}
	}

	sort.Strings(candidates)
	return candidates
}

// normalizeSpellText makes spell titles and free-form prose comparable while
// retaining word boundaries. Apostrophes, hyphens, and underscores are spaces.
func normalizeSpellText(text string) string {
	s, _ := normalizeSpellTextWithOffsets(text)
	return s
}

// normalizeSpellTextWithOffsets is normalizeSpellText along with the byte
// offset in text for each byte of the normalized string.
func normalizeSpellTextWithOffsets(text string) (string, []int) {
	var b strings.Builder
	var offsets []int
	lastWasSpace := true
	for i, r := range text {
		lr := unicode.ToLower(r)
		if (lr >= 'a' && lr <= 'z') || (lr >= '0' && lr <= '9') {
			b.WriteRune(lr)
			offsets = append(offsets, i)
			lastWasSpace = false
		} else if !lastWasSpace {
			b.WriteByte(' ')
			offsets = append(offsets, i)
			lastWasSpace = true
		}
	}
	s := b.String()
	if strings.HasSuffix(s, " ") {
		s = s[:len(s)-1]
		offsets = offsets[:len(offsets)-1]
	}
	return s, offsets
}

// Helper to parse spell name from an internal, already-committed action
// description. Only a single candidate is safe to resolve; ambiguity must
// never depend on Go map iteration order. Player HTTP casts use
// resolveCastSpellSlug and require spell_slug instead.
func parseSpellFromDescription(desc string) string {
	candidates := spellCandidatesFromDescription(desc)
	if len(candidates) == 1 {
		return candidates[0]
	}
	return ""
}

// hasSpecificFeat checks if a character has a specific feat by querying the database
// Used for feat mechanic checks like Alert's hidden attacker immunity
func hasSpecificFeat(charID int, featSlug string) bool {
	var featsJSON []byte
	err := db.QueryRow("SELECT COALESCE(feats, '[]') FROM characters WHERE id = $1", charID).Scan(&featsJSON)
	if err != nil {
		return false
	}
	return featsHold(featsJSON, featSlug)
}

// featsHold: the stored feats list holds the feat (a reader that loaded the column asks this).
func featsHold(featsJSON []byte, featSlug string) bool {
	var feats []string
	json.Unmarshal(featsJSON, &feats)
	for _, f := range feats {
		if f == featSlug {
			return true
		}
	}
	return false
}

// checkSpellComponents validates if character can cast spell with V, S, M components
// Added somatic component enforcement with shield/War Caster check
// Parameters:
//   - components: spell components string (e.g., "V, S, M")
//   - conditions: character's current conditions
//   - inventory: character's inventory items
//   - equippedShield: whether character has a shield equipped
//   - feats: array of feat slugs the character has
//   - usedMetamagic: array of metamagic options being used (e.g., "subtle")
//   - classKey: character's class (e.g., "druid")
//   - level: character's level (for Archdruid check)
//
// Returns: error message if blocked, empty string if OK
func checkSpellComponents(components string, conditions []string, inventory []map[string]interface{}, equippedShield bool, feats []string, usedMetamagic []string, classKey string, level int) string {
	compLower := strings.ToLower(components)
	hasV := strings.Contains(compLower, "v")
	hasS := strings.Contains(compLower, "s")
	hasM := strings.Contains(compLower, "m")

	// Check for Subtle Spell metamagic - bypasses V and S components
	isSubtle := false
	for _, mm := range usedMetamagic {
		if mm == "subtle" {
			isSubtle = true
			break
		}
	}

	// Check for Archdruid feature (Druid level 20) - ignores V, S, and non-costly M
	// V (Verbal): Can't cast if silenced (unless Subtle Spell)
	if hasV && !isSubtle {
		for _, c := range conditions {
			if strings.ToLower(c) == "silenced" {
				return "Cannot cast - you are silenced and the spell requires verbal components (V)!"
			}
		}
	}

	// S (Somatic): Need a free hand (unless Subtle Spell)
	// If shield is equipped, both hands are occupied (weapon + shield)
	if hasS && !isSubtle {
		// equippedShield: no hand is free (the caller decides; the cast path uses castHandsProblem, hands_2024.go). A Holy Symbol on a
		// Shield stands in for Material components only: it makes no gestures (O-6).
		if equippedShield && !hasWarCaster(feats) {
			return "Cannot cast - the spell has a Somatic component (S) and you have no free hand (a Shield in one hand, a weapon in the other; a Spellcasting Focus held there does the gestures only for a spell with a Material component that has no cost). Unequip the shield (POST /api/characters/{id}/unequip-armor) or the weapon first."
		}
	}

	// M (Material): Need arcane focus, component pouch, or specific material
	if hasM {
		// Each class casts with its own kind of focus (see spell_focus.go); a Component Pouch works for all
		if !hasUsableFocus(classKey, inventory) {
			if classFocusKind(classKey) == "" {
				return "Cannot cast - spell requires material components (M) but you have no Component Pouch! Without a class Spellcasting Focus for this spell, a Component Pouch is needed in the inventory."
			}
			return "Cannot cast - spell requires material components (M) but you have no suitable spellcasting focus or component pouch! A " + titleCase(classKey) + " needs " + focusNeededName(classKey) + " (or a Component Pouch) in the inventory."
		}
	}

	return "" // OK to cast
}

// Check if weapon has a property

// checkCostlyMaterial validates that a character has the required costly material in inventory
// Returns: error message if missing, empty string if OK
// Also returns the item name found (for consumption tracking)
func checkCostlyMaterial(inventory []map[string]interface{}, materialDesc string, materialCost int) (string, string) {
	if materialCost == 0 || materialDesc == "" {
		return "", "" // No costly material required
	}

	// Parse material name from description
	// Examples: "Diamonds worth 300gp, which the spell consumes."
	//           "A diamond worth at least 1,000 gp"
	//           "Ruby dust worth 50 gp"
	matLower := strings.ToLower(materialDesc)

	// Common material keywords to look for
	materialKeywords := []string{
		"holy symbol", // Bless: "a Holy Symbol worth 5+ GP"; every 2024 Holy Symbol (Amulet, Emblem, Reliquary) costs at least 5 GP
		"diamond", "ruby", "emerald", "sapphire", "pearl", "gem", "jewel",
		"gold", "silver", "platinum", "dust", "powder", "incense",
		"holy water", "oil", "herbs", "crystal", "stone", "bone",
	}

	// Find which material keyword is mentioned
	targetMaterial := ""
	for _, keyword := range materialKeywords {
		if strings.Contains(matLower, keyword) {
			targetMaterial = keyword
			break
		}
	}

	// Search inventory for matching item with sufficient value
	for _, item := range inventory {
		itemName := ""
		if name, ok := item["name"].(string); ok {
			itemName = strings.ToLower(name)
		} else if name, ok := item["item"].(string); ok {
			itemName = strings.ToLower(name)
		}

		// Check if item matches the material
		if targetMaterial == "holy symbol" {
			if strings.Contains(itemName, "holy symbol") || strings.Contains(itemName, "emblem") || strings.Contains(itemName, "reliquary") { // not "amulet" (F79)
				return "", itemName
			}
			continue
		}
		if targetMaterial != "" && !strings.Contains(itemName, targetMaterial) && !materialAlternative(matLower, itemName) {
			continue
		}

		// Check item value meets the cost requirement
		itemValue := 0
		if val, ok := item["value"].(float64); ok {
			itemValue = int(val)
		} else if val, ok := item["value"].(int); ok {
			itemValue = val
		} else if val, ok := item["cost"].(float64); ok {
			itemValue = int(val)
		} else if val, ok := item["cost"].(int); ok {
			itemValue = val
		}

		// If item has no value but name matches material, accept it
		// (GM can track value manually or it's assumed to be worth enough)
		if itemValue >= materialCost || (itemValue == 0 && targetMaterial != "" && strings.Contains(itemName, targetMaterial)) {
			return "", itemName // Found suitable material
		}
	}

	return fmt.Sprintf("Cannot cast - spell requires %s (worth %d gp). Add the material to your inventory or ask your GM to provide it.", materialDesc, materialCost), ""
}

// consumeSpellMaterial removes a consumed spell material from character inventory
// Only call this after the spell has been successfully cast
func consumeSpellMaterial(charID int, materialName string) {
	if materialName == "" {
		return
	}

	editInventory(charID, func(inventory []invItem) []invItem { // inventory_2024.go
		// Find and remove/decrement the material (not one in a lost bag)
		isLostItem := lostChecker(inventory)
		for i, item := range inventory {
			if isLostItem(item) {
				continue
			}
			itemName := ""
			if name, ok := item["name"].(string); ok {
				itemName = strings.ToLower(name)
			} else if name, ok := item["item"].(string); ok {
				itemName = strings.ToLower(name)
			}

			if strings.Contains(itemName, materialName) {
				// Check quantity
				qty := 1
				if q, ok := item["quantity"].(float64); ok {
					qty = int(q)
				} else if q, ok := item["qty"].(float64); ok {
					qty = int(q)
				} else if q, ok := item["quantity"].(int); ok {
					qty = q
				} else if q, ok := item["qty"].(int); ok {
					qty = q
				}

				if qty > 1 {
					// Decrement quantity
					if _, ok := item["quantity"]; ok {
						item["quantity"] = qty - 1
					} else if _, ok := item["qty"]; ok {
						item["qty"] = qty - 1
					}
				} else {
					// Remove item entirely
					inventory = append(inventory[:i], inventory[i+1:]...)
				}
				break
			}
		}
		return inventory
	})
}

// checkAndUseAmmo checks if character has ammunition and decrements it
// Returns (success, message)
func checkAndUseAmmo(charID int, ammoType string) (bool, string) {
	if ammoType == "" {
		return true, "" // No ammo needed
	}
	if wantsMagicAmmo(charID) && useMagicAmmo(charID, ammoType) { // "+2 arrows": the magic ammunition (F150, items_c4_2024.go)
		return true, ""
	}
	if tableRule(lobbyOfChar(charID), "mundane_ammunition") == "unlimited" {
		return true, "" // table rule: ordinary ammunition isn't used up (magic ammunition is tracked separately)
	}

	// Find ammo in inventory
	ammoNames := map[string][]string{
		"arrows":  {"arrows", "arrow", "quiver of arrows"},
		"bolts":   {"bolts", "bolt", "crossbow bolts", "crossbow bolt"},
		"needles": {"needles", "needle", "blowgun needles", "blowgun needle"},
		"bullets": {"bullets", "bullet", "sling bullets", "sling bullet"},
	}

	validNames := ammoNames[ammoType]
	if validNames == nil {
		validNames = []string{ammoType}
	}

	// Find and decrement ammo (not ammo in a lost bag), and count it, in one locked change (inventory_2024.go)
	found := false
	changeInventory(charID, func(tx *sql.Tx, inventory []invItem) ([]invItem, error) {
		isLostItem := lostChecker(inventory)
		for i, item := range inventory {
			if isLostItem(item) {
				continue
			}
			name, ok := item["name"].(string)
			if !ok {
				continue
			}
			nameLower := strings.ToLower(name)
			for _, validName := range validNames {
				if nameLower != validName {
					continue
				}
				qty := 1
				if q, ok := item["quantity"].(float64); ok {
					qty = int(q)
				}
				if qty <= 0 {
					continue // Empty, try next
				}
				if qty == 1 {
					inventory = append(inventory[:i], inventory[i+1:]...)
				} else {
					inventory[i]["quantity"] = float64(qty - 1)
				}
				if _, err := tx.Exec("UPDATE characters SET ammo_used_since_rest = ammo_used_since_rest + 1 WHERE id = $1", charID); err != nil {
					return nil, err
				}
				found = true
				return inventory, nil
			}
		}
		return nil, nil
	})

	if !found && useMagicAmmo(charID, ammoType) { // only magic ammunition left: it is ammunition too (F150)
		return true, ""
	}
	if !found {
		return false, fmt.Sprintf("Out of %s! You need ammunition to attack with this weapon.", ammoType)
	}

	return true, ""
}

// recoverAmmo recovers half of ammunition used since last rest
// Returns number of ammo recovered
func recoverAmmo(charID int, ammoType string) (int, error) {
	ammoName := ammoType
	if ammoName == "" {
		ammoName = "arrows" // Default
	}
	// the count and the inventory in one locked change (inventory_2024.go)
	recovered := 0
	_, err := changeInventory(charID, func(tx *sql.Tx, inventory []invItem) ([]invItem, error) {
		var ammoUsed int
		if err := tx.QueryRow("SELECT COALESCE(ammo_used_since_rest, 0) FROM characters WHERE id = $1", charID).Scan(&ammoUsed); err != nil {
			return nil, err
		}
		if ammoUsed == 0 {
			return nil, nil
		}
		// Recover half (round down), at least 1 if any were used
		recovered = max(1, ammoUsed/2)
		found := false
		isLostItem := lostChecker(inventory)
		for i, item := range inventory {
			if isLostItem(item) {
				continue
			}
			if name, ok := item["name"].(string); ok && strings.ToLower(name) == ammoName {
				qty := 0
				if q, ok := item["quantity"].(float64); ok {
					qty = int(q)
				}
				inventory[i]["quantity"] = float64(qty + recovered)
				found = true
				break
			}
		}
		if !found {
			inventory = append(inventory, map[string]interface{}{"name": ammoName, "quantity": float64(recovered)})
		}
		if _, err := tx.Exec("UPDATE characters SET ammo_used_since_rest = 0 WHERE id = $1", charID); err != nil {
			return nil, err
		}
		return inventory, nil
	})
	if err != nil {
		return 0, err
	}
	return recovered, nil
}

// handleTriggerReadied godoc
// @Summary Trigger your readied action
// @Description Players: POST /api/action {"action": "trigger_readied"} (the same act, by the same rules); called by a character's own player this request is an alias (its reply names moved_to), and the GM keeps it. When the trigger condition for your readied action occurs, use this endpoint to execute it. Costs your reaction.
// @Tags Actions
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "Readied action result"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 400 {object} map[string]interface{} "No readied action or reaction already used"
// @Router /trigger-readied [post]
func handleTriggerReadied(w http.ResponseWriter, r *http.Request) {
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
	if !noFields(w, r) { // this request takes no fields
		return
	}

	// Find the character's active game
	charID, lobbyID, err := actingCharacter(db, r, agentID, 0, 0)
	if answerNoActiveGame(w, err, http.StatusConflict, nil) {
		return
	}
	if !campaignInFight(lobbyID) { // Ready is a fight's action: its trigger is taken with a Reaction, in the turn order (PHB 2024 Ready; settled plan, Dec 5 2026)
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"success": false, "error": "only_in_a_fight",
			"message": "A readied action is taken only in a fight. Nothing was spent."})
		return
	}

	status, out := fireReadied(charID, lobbyID, "triggered by its player") // readied_2024.go
	writeJSONStatus(w, status, out)
}

// ordinal returns the ordinal suffix for a number (1st, 2nd, 3rd, etc.)
func ordinal(n int) string {
	switch n {
	case 1:
		return "1st"
	case 2:
		return "2nd"
	case 3:
		return "3rd"
	default:
		return fmt.Sprintf("%dth", n)
	}
}

// holySymbolIn: the inventory holds a Holy Symbol (an Amulet, Emblem or Reliquary).
func holySymbolIn(inventory []map[string]interface{}) bool {
	for _, it := range inventory {
		n := strings.ToLower(fmt.Sprint(it["name"]))
		if strings.Contains(n, "holy symbol") || strings.Contains(n, "emblem") || strings.Contains(n, "reliquary") { // not "amulet" (F79)
			return true
		}
	}
	return false
}

// withoutRepeats keeps each id once, in order: a creature named through target_id and target_ids is one target of a spell, not two.
func withoutRepeats(ids []int) []int {
	seen := map[int]bool{}
	out := ids[:0:0]
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
