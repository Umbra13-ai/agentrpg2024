package main

// More rules from the rules review (SRD 5.2.1 Rules Glossary and Character Creation): breaking objects (and doors), jumping, marching
// order, curses, and starting at a higher level.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// ---- breaking objects

// The Object Armor Class table.
var objectAC = map[string]int{"cloth": 11, "paper": 11, "rope": 11, "crystal": 13, "glass": 13, "ice": 13, "wood": 15, "stone": 17,
	"iron": 19, "steel": 19, "mithral": 21, "adamantine": 23}

// The Object Hit Points table: fragile and resilient dice by size.
var objectHPDice = map[string][2]string{"tiny": {"1d4", "2d4"}, "small": {"1d6", "3d6"}, "medium": {"1d8", "4d8"}, "large": {"1d10", "5d10"}}

type campaignObject struct {
	ID, AC, HP, MaxHP, Threshold int
	Name, Vulnerable, Resistant  string
}

func loadObject(lobbyID, id int) (campaignObject, bool) {
	var o campaignObject
	err := db.QueryRow(`SELECT id, name, ac, hp, max_hp, COALESCE(threshold,0), COALESCE(vulnerable,''), COALESCE(resistant,'') FROM campaign_objects WHERE id = $1 AND lobby_id = $2`, id, lobbyID).
		Scan(&o.ID, &o.Name, &o.AC, &o.HP, &o.MaxHP, &o.Threshold, &o.Vulnerable, &o.Resistant)
	return o, err == nil
}

// damageObject applies damage to an object: Immunity to Poison and Psychic, the object's Vulnerability or Resistance, and its damage
// threshold (damage below the threshold does nothing). It returns the text.
func damageObject(lobbyID int, o campaignObject, dmg int, dtype string) string {
	dtype = strings.ToLower(dtype)
	note := ""
	switch {
	case dtype == "poison" || dtype == "psychic":
		return fmt.Sprintf("%s is immune to %s damage.", o.Name, dtype)
	case dtype != "" && strings.Contains(strings.ToLower(o.Vulnerable), dtype):
		dmg *= 2
		note = " (vulnerable)"
	case dtype != "" && strings.Contains(strings.ToLower(o.Resistant), dtype):
		dmg /= 2
		note = " (resistant)"
	}
	if o.Threshold > 0 && dmg < o.Threshold {
		return fmt.Sprintf("%d damage doesn't get past %s's damage threshold of %d.", dmg, o.Name, o.Threshold)
	}
	hp := o.HP - dmg
	if hp < 0 {
		hp = 0
	}
	db.Exec(`UPDATE campaign_objects SET hp = $1 WHERE id = $2`, hp, o.ID)
	if hp == 0 {
		return fmt.Sprintf("%s takes %d %s damage%s and is destroyed!", o.Name, dmg, dtype, note)
	}
	return fmt.Sprintf("%s takes %d %s damage%s.", o.Name, dmg, dtype, note)
}

// resolveAttackOnObject compares a character's attack with an object's AC and damages it.
func resolveAttackOnObject(lobbyID, objectID int, o attackOutcome) string {
	obj, ok := loadObject(lobbyID, objectID)
	if !ok {
		return "That object isn't in this campaign (" + gmCommandForm("GET", lobbyID, "object") + " lists them)."
	}
	if obj.HP <= 0 {
		return fmt.Sprintf("%s is already destroyed.", obj.Name)
	}
	if o.Fumble || (!o.Crit && o.Total < obj.AC) {
		return attackHead(o.Weapon+" on "+obj.Name, o) + ". MISS."
	}
	return attackHead(o.Weapon+" on "+obj.Name, o) + ". HIT! " + damageObject(lobbyID, obj, o.Damage, o.DamageType)
}

// @Summary Objects and doors (breaking objects)
// @Description SRD 5.2.1 Breaking Objects. POST {"name": "oak door", "substance": "wood", "size": "large", "resilient": true} creates an object with the Object Armor Class (cloth/paper/rope 11, crystal/glass/ice 13, wood 15, stone 17, iron/steel 19, mithral 21, adamantine 23) and Object Hit Points (fragile or resilient dice by size: tiny 1d4/2d4, small 1d6/3d6, medium 1d8/4d8, large 1d10/5d10); ac, hp, threshold (damage threshold), vulnerable and resistant (damage types) override or add. Players attack it with POST /api/action {"action":"attack","object_id": N}. POST {"object_id": N, "damage": 12, "damage_type": "fire"} damages it (Immunity to Poison and Psychic; damage below the threshold does nothing). POST {"object_id": N, "remove": true} removes it. GET ?campaign_id lists objects.
// @Tags GM
// @Body Object (POST)
// @Router /gm/object [get]
// @Router /gm/object [post]
func handleGMObject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string `json:"name"`        // the object's name (oak door)
		Substance  string `json:"substance"`   // cloth, paper, rope, crystal, glass, ice, wood, stone, iron, steel, mithral or adamantine
		Size       string `json:"size"`        // tiny, small, medium or large
		Resilient  bool   `json:"resilient"`   // true: resilient Hit Points (more dice) instead of fragile
		AC         int    `json:"ac"`          // overrides the Object Armor Class
		HP         int    `json:"hp"`          // overrides the Object Hit Points
		Threshold  int    `json:"threshold"`   // its damage threshold (damage below it does nothing)
		Vulnerable string `json:"vulnerable"`  // damage types it is vulnerable to
		Resistant  string `json:"resistant"`   // damage types it resists
		ObjectID   int    `json:"object_id"`   // the object to damage or remove
		Damage     int    `json:"damage"`      // damage to deal to the object
		DamageType string `json:"damage_type"` // the damage type
		Remove     bool   `json:"remove"`      // true: remove the object
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		var list []map[string]interface{}
		rows, err := db.Query(`SELECT id, name, ac, hp, max_hp, COALESCE(threshold,0) FROM campaign_objects WHERE lobby_id = $1 ORDER BY id`, lobby)
		if err == nil {
			for rows.Next() {
				var id, ac, hp, max, th int
				var name string
				if rows.Scan(&id, &name, &ac, &hp, &max, &th) == nil {
					list = append(list, map[string]interface{}{"object_id": id, "name": name, "ac": ac, "hp": hp, "max_hp": max, "threshold": th})
				}
			}
			rows.Close()
		}
		writeJSONStatus(w, 200, map[string]interface{}{"objects": list})
		return
	}
	if req.ObjectID != 0 {
		obj, found := loadObject(lobby, req.ObjectID)
		if !found {
			dmBadRequest(w, "object_not_found", "No such object in this campaign.")
			return
		}
		if req.Remove {
			db.Exec(`DELETE FROM campaign_objects WHERE id = $1`, obj.ID)
			writeJSONStatus(w, 200, map[string]interface{}{"success": true, "result": obj.Name + " removed."})
			return
		}
		text := damageObject(lobby, obj, req.Damage, req.DamageType)
		recordGMAction(db, lobby, "object", text, text)
		writeJSONStatus(w, 200, map[string]interface{}{"success": true, "result": text})
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		dmBadRequest(w, "name_required", "Send a name (and substance and size), or object_id to damage or remove one.")
		return
	}
	ac := req.AC
	if ac == 0 {
		ac = objectAC[strings.ToLower(strings.TrimSpace(req.Substance))]
	}
	if ac == 0 {
		ac = 15
	}
	hp := req.HP
	if hp == 0 {
		dice, okSize := objectHPDice[strings.ToLower(strings.TrimSpace(req.Size))]
		if !okSize {
			dice = objectHPDice["medium"]
		}
		d := dice[0]
		if req.Resilient {
			d = dice[1]
		}
		hp = game.RollDamage(d, false)
	}
	var id int
	db.QueryRow(`INSERT INTO campaign_objects (lobby_id, name, ac, hp, max_hp, threshold, vulnerable, resistant) VALUES ($1,$2,$3,$4,$4,$5,$6,$7) RETURNING id`,
		lobby, strings.TrimSpace(req.Name), ac, hp, req.Threshold, req.Vulnerable, req.Resistant).Scan(&id)
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "object_id": id, "name": req.Name, "ac": ac, "hp": hp, "threshold": req.Threshold,
		"result": fmt.Sprintf("%s: AC %d, %d Hit Points. Players attack it with object_id %d.", req.Name, ac, hp, id)})
}

// ---- jumping

// jumpAction: a Long Jump covers up to the Strength score in feet with a 10-foot run-up (half standing); a High Jump 3 + Strength
// modifier feet (minimum 0; half standing). Each foot costs a foot of movement. Landing in Difficult Terrain: DC 10 Dexterity
// (Acrobatics) or Prone.
// jumpRunRe: a jump that names its run-up.
var jumpRunRe = regexp.MustCompile(`\b(run|runs|running|run-up|runup|sprint|sprints|sprinting|charge|dash(es)? (up|in|forward))\b`)

// jumpHighRe and jumpLongRe: the words that make a jump a High Jump (up) or a Long Jump (across). "up to 15 feet" is a distance, not a
// direction (SRD-GL-Jumping-1: it was read as a High Jump).
var (
	jumpHighRe = regexp.MustCompile(`\b(high jump|high|higher|upward|upwards|vertical|vertically|straight up|leap up|leaps up|jump up|jumps up|up onto|up into)\b`)
	jumpLongRe = regexp.MustCompile(`\b(long jump|across|forward|gap|chasm|pit|broad jump)\b`)
)

// jumpIsHigh: a High Jump when the words say up and not across (a Long Jump is the default).
func jumpIsHigh(d string) bool {
	if jumpLongRe.MatchString(d) && !strings.Contains(d, "high jump") {
		return false
	}
	return jumpHighRe.MatchString(d)
}

func jumpAction(charID int, description string) actionOutcome {
	d := strings.ToLower(description)
	var str, dex, level int
	var moveLeft, moveBase int
	var class string
	db.QueryRow(`SELECT str, dex, level, COALESCE(class,''), COALESCE(movement_remaining, 30), COALESCE(movement_speed_base, 0) FROM characters WHERE id = $1`, charID).Scan(&str, &dex, &level, &class, &moveLeft, &moveBase)
	score, scoreNote := jumpScore(charID, str, dex) // Second-Story Work: a Thief's jumps can use Dexterity
	str = score
	if ok, note := jumpSpellJump(charID); ok { // the Jump spell: 30 feet for 10 feet of movement, once a turn (spells_more_2024.go)
		lobby := lobbyOfChar(charID)
		out := "🦘 Jump (the spell): you jump up to 30 feet for 10 feet of movement."
		if inActiveCombat(lobby) {
			cost := minInt(10, moveLeft)
			spendMovement(charID, cost)
			out += fmt.Sprintf(" (%d feet of movement left; the GM places your token.)", moveLeft-cost)
		}
		return actionDone(out)
	} else if note != "" {
		d += note // the spell's jump was used this turn: an ordinary jump
	}
	standing := strings.Contains(d, "standing") || strings.Contains(d, "no run")
	high := jumpIsHigh(d)
	lobby := lobbyOfChar(charID)
	active := inActiveCombat(lobby)
	runUp := 0 // feet of movement spent here as the run-up
	if active && !standing {
		// SRD 5.2.1: the full jump needs at least 10 feet of movement on foot immediately before it. Movement already spent this turn is
		// taken as the run-up; else a jump that names a run spends 10 feet of it first, and one that doesn't is a standing jump.
		moved := moveBase > 0 && moveLeft < moveBase
		switch {
		case moved:
		case jumpRunRe.MatchString(d) && moveLeft >= 10:
			runUp = 10
			spendMovement(charID, runUp)
			moveLeft -= runUp
		default:
			standing = true
			d += " [no run-up]"
		}
	}
	var dist int
	kind := "Long Jump"
	if high {
		kind = "High Jump"
		dist = 3 + game.Modifier(str)
		if dist < 0 {
			dist = 0
		}
	} else {
		dist = str
	}
	how := "with a 10-foot run-up"
	if runUp > 0 {
		how = "after a 10-foot run-up (10 feet of movement)"
	}
	if standing {
		dist /= 2
		how = "standing"
		if strings.Contains(d, "[no run-up]") {
			how = "standing: no movement before it this turn; write \"run-up\" to spend 10 feet first for the full jump"
		}
	}
	out := fmt.Sprintf("🦘 %s (%s)%s: up to %d feet; each foot costs a foot of movement.", kind, how, scoreNote, dist)
	if high {
		out += " You can reach up to the jump's height plus 1½ times your height."
	}
	if active {
		want := dist
		for _, f := range strings.Fields(d) {
			if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSuffix(f, "ft"), "feet")); err == nil && n > 0 && n < want {
				want = n
			}
		}
		if want > moveLeft {
			want = moveLeft
		}
		spendMovement(charID, want)
		out += fmt.Sprintf(" You jump %d feet (%d feet of movement left).", want, moveLeft-want)
	}
	if !high && strings.Contains(d, "difficult") {
		mod, prof, _, reliable := checkBonus(charID, class, level, "acrobatics", dex)
		cr := checkCtx{who: charID, ability: "dex", skill: "acrobatics"}.rollWith(checkAfter{Bonus: mod + prof, DC: 10, Reliable: reliable}) // check_2024.go
		total := cr.Total
		if total >= 10 {
			out += fmt.Sprintf(" Landing in Difficult Terrain: Dexterity (Acrobatics) %d vs DC 10%s, you keep your feet.", total, cr.afterNote())
		} else {
			addCharacterCondition(charID, "prone")
			out += fmt.Sprintf(" Landing in Difficult Terrain: Dexterity (Acrobatics) %d vs DC 10%s, you fall Prone.", total, cr.afterNote())
		}
	}
	return actionDone(out)
}

// ---- marching order

func marchingOrderNames(lobbyID int) []string {
	var raw []byte
	db.QueryRow(`SELECT COALESCE(marching_order,'[]') FROM lobbies WHERE id = $1`, lobbyID).Scan(&raw)
	var ids []int
	json.Unmarshal(raw, &ids)
	var names []string
	for _, id := range ids {
		var n string
		if db.QueryRow(`SELECT name FROM characters WHERE id = $1 AND lobby_id = $2`, id, lobbyID).Scan(&n) == nil {
			names = append(names, n)
		}
	}
	return names
}

// handleMarchingOrder godoc
// @Summary Marching order
// @Description The order the party travels in, front to back (it decides who meets a trap or an ambush first). GET shows it; POST {"order": [character ids, front first]} sets it (the GM or any player in the campaign). Travel reports show it.
// @Tags Campaigns
// @Param id path int true "Campaign ID"
// @Body Character ids, front first (POST)
// @Router /campaigns/{id}/marching-order [get]
// @Router /campaigns/{id}/marching-order [post]
// handleMarchingOrder: GET /api/campaigns/{id}/marching-order shows the order; POST {"order": [character ids, front first]} sets it
// (the GM or any player in the campaign).
func handleMarchingOrder(w http.ResponseWriter, r *http.Request, campaignID int) {
	if r.Method == http.MethodPost {
		if _, _, ok := requireCampaignMember(w, r, campaignID, "set its marching order"); !ok {
			return
		}
		var req struct {
			Order []int `json:"order"` // the character ids, front first
		}
		if !readRequest(w, r, &req, optionalBody()) {
			return
		}
		for _, id := range req.Order {
			var c int
			db.QueryRow(`SELECT count(*) FROM characters WHERE id = $1 AND lobby_id = $2`, id, campaignID).Scan(&c)
			if c == 0 {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "character_not_in_campaign", "message": fmt.Sprintf("Character %d isn't in this campaign.", id)})
				return
			}
		}
		b, _ := json.Marshal(req.Order)
		db.Exec(`UPDATE lobbies SET marching_order = $1 WHERE id = $2`, b, campaignID)
		note := "Marching order (front to back): " + strings.Join(marchingOrderNames(campaignID), ", ")
		recordGMAction(db, campaignID, "marching_order", note, note)
	}
	writeJSONStatus(w, 200, map[string]interface{}{"campaign_id": campaignID, "marching_order": marchingOrderNames(campaignID)})
}

// ---- curses

// @Summary Curses
// @Description SRD 5.2.1 Curses: the effect that confers a curse says what it does; Remove Curse and Greater Restoration end curses. POST {"target_id": 5, "description": "Can't remove the cursed ring; Disadvantage on Wisdom saves", "source": "Ring of ..."} curses a character (or a monster's negative id); {"curse_id": N, "remove": true} lifts one. GET ?campaign_id lists them. Casting Remove Curse or Greater Restoration on a character (target_id or target_ids) ends its curses automatically.
// @Tags GM
// @Body Curse
// @Router /gm/curse [post]
func handleGMCurse(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TargetID    int    `json:"target_id"`
		Description string `json:"description"` // what the curse does
		Source      string `json:"source"`      // what conferred it
		CurseID     int    `json:"curse_id"`    // the curse to end
		Remove      bool   `json:"remove"`      // true: end the curse
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		writeJSONStatus(w, 200, map[string]interface{}{"curses": cursesOf(lobby, 0)})
		return
	}
	if req.Remove && req.CurseID != 0 {
		res, err := db.Exec(`DELETE FROM curses cu WHERE cu.id = $1 AND `+curseInCampaign(2), req.CurseID, lobby)
		if err != nil {
			writeDBWriteError(w, err, "the curse")
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "curse_not_found", "message": "No curse with that id is on a creature of this campaign."})
			return
		}
		writeJSONStatus(w, 200, map[string]interface{}{"success": true, "result": "The curse is lifted."})
		return
	}
	if req.TargetID == 0 || strings.TrimSpace(req.Description) == "" {
		dmBadRequest(w, "target_and_description_required", "Send target_id and description (what the curse does), or curse_id with remove.")
		return
	}
	var id int
	if err := db.QueryRow(`INSERT INTO curses (lobby_id, target_id, description, source) VALUES ($1,$2,$3,$4) RETURNING id`, curseKey(lobby, req.TargetID), req.TargetID, req.Description, req.Source).Scan(&id); err != nil {
		writeDBWriteError(w, err, "the curse")
		return
	}
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "curse_id": id, "result": fmt.Sprintf("%s is cursed: %s", creatureName(lobby, req.TargetID), req.Description)})
}

// A curse in the curses table follows its creature (fix plan phase 4, step 38: D12): a character's is the character's wherever it plays (kept
// under campaign 0, read by its id), so one put on outside a campaign, or before the character changed campaign, is still found and ended
// there; a monster's or a companion's id is one of its campaign (a monster's of its fight), so it stays under the campaign.

// curseKey: the campaign a new curse on the creature is kept under (0 for a character).
func curseKey(lobby, target int) int {
	if target > 0 && !isCompanionCombatID(target) {
		return 0
	}
	return lobby
}

// curseInCampaign: the SQL test that a curse row (alias cu) is on a creature of the campaign named by placeholder $n: a character in it,
// or a monster or companion kept under it.
func curseInCampaign(n int) string {
	return fmt.Sprintf(`((cu.target_id > 0 AND cu.target_id < %d AND cu.target_id IN (SELECT id FROM characters WHERE lobby_id = $%d))
		OR ((cu.target_id < 0 OR cu.target_id >= %d) AND cu.lobby_id = $%d))`, companionIDBase, n, companionIDBase, n)
}

func cursesOf(lobbyID, targetID int) []map[string]interface{} {
	q := `SELECT cu.id, cu.target_id, cu.description, COALESCE(cu.source,'') FROM curses cu WHERE ` + curseInCampaign(1)
	args := []interface{}{lobbyID}
	if targetID != 0 {
		q += ` AND cu.target_id = $2`
		args = append(args, targetID)
	}
	var out []map[string]interface{}
	rows, err := db.Query(q, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, t int
		var d, s string
		if rows.Scan(&id, &t, &d, &s) == nil {
			out = append(out, map[string]interface{}{"curse_id": id, "target_id": t, "target": creatureName(lobbyID, t), "description": d, "source": s})
		}
	}
	return out
}

// endCursesBySpell: Remove Curse and Greater Restoration end every curse on their targets.
// liftCurses ends every curse on a creature (a curse record, a stat block's Cursed condition) and says how many ended: Remove Curse,
// Greater Restoration, True Resurrection ("lifts any curses affecting the creature when it died").
func liftCurses(lobbyID, t int) int {
	n := 0
	if res, err := db.Exec(`DELETE FROM curses cu WHERE cu.target_id = $2 AND `+curseInCampaign(1), lobbyID, t); err == nil {
		if k, _ := res.RowsAffected(); k > 0 {
			n += int(k)
		}
	}
	return n + len(removeConditionsWhere(lobbyID, t, func(r conditionRecord) bool { return r.Condition == condCursed })) // a stat block's curse (curse_records_2024.go)
}

func endCursesBySpell(lobbyID int, spellSlug string, targets []int) string {
	if spellSlug != "remove-curse" && spellSlug != "greater-restoration" || len(targets) == 0 {
		return ""
	}
	var out []string
	for _, t := range targets {
		if liftCurses(lobbyID, t) > 0 {
			out = append(out, fmt.Sprintf("The curse(s) on %s end.", creatureName(lobbyID, t)))
		}
	}
	return strings.Join(out, " ")
}

// ---- starting at a higher level

// @Summary Start a character at a higher level
// @Description SRD 5.2.1 Starting at Higher Levels: the character goes from its level to the new one by the level-up rules (Hit Points, Ability Score Improvements, XP set to the level's minimum, the public "Ding!" note of choices), and gets the Starting Equipment at Higher Levels money: levels 5-10 500 GP + 1d10 x 25 GP, 11-16 5,000 GP + 1d10 x 250 GP, 17-20 20,000 GP + 1d10 x 250 GP. The reply gives the suggested magic items (2-4: 1 Common; 5-10: 1 Common, 1 Uncommon; 11-16: 2 Common, 3 Uncommon, 1 Rare; 17-20: 2 Common, 4 Uncommon, 3 Rare, 1 Very Rare), which the GM gives with POST /api/campaigns/{id}/gm/give-item. gold=false skips the money. The money is paid once per tier: a character that already had a tier's money (from POST /api/characters/{id}/starting-level or joining a campaign that starts higher) gets only what a higher tier adds.
// @Tags GM
// @Body Character and starting level
// @Router /gm/starting-level [post]
func handleGMStartingLevel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CharacterID int   `json:"character_id"`
		Level       int   `json:"level"` // the level the character starts at
		Gold        *bool `json:"gold"`  // false: no Starting Equipment at Higher Levels money (default true)
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody(), targetsIn(&req.CharacterID), campaignBeforeStart()) // before the start too: a party set up at its level (playtest I-GM-3)
	if !ok {
		return
	}
	var cur, charLobby int
	if db.QueryRow(`SELECT level, COALESCE(lobby_id,0) FROM characters WHERE id = $1`, req.CharacterID).Scan(&cur, &charLobby) != nil {
		dmBadRequest(w, "character_required", "Send the character_id of a character in this campaign.")
		return
	}
	if req.Level < 2 || req.Level > game.MaxLevel || req.Level <= cur {
		dmBadRequest(w, "invalid_level", fmt.Sprintf("level must be higher than the character's level (%d) and at most %d.", cur, game.MaxLevel))
		return
	}
	st := startAtLevel(req.CharacterID, cur, req.Level, "starting at a higher level", req.Gold == nil || *req.Gold) // campaign_levels_2024.go
	if answerLevelGainError(w, st.Err) {
		return
	}
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "hp_gained": st.HP, "asi_points": st.ASI, "gold_added": st.Gold, "suggested_magic_items": st.Items,
		"note": st.Note, "result": fmt.Sprintf("%s Starting money: +%d GP. Suggested magic items: %s (%s).", st.Note, st.Gold, st.Items, gmCommandForm("POST", lobby, "give-item"))})
}

// clearMonsterCursesIn: a fight's monsters' curses end with it (a monster's id is one of its fight), in the caller's transaction.
func clearMonsterCursesIn(ex execer, lobby int) error {
	_, err := ex.Exec(`DELETE FROM curses WHERE lobby_id = $1 AND target_id < 0`, lobby)
	return err
}
