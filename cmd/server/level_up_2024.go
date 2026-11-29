package main

// One level-up path for every way a character's level goes up: an XP award, the GM setting the level, starting at a higher level.
// It adds the Hit Points for each level (the fixed value of the Hit Die + Constitution modifier, with Draconic Resilience, Dwarven
// Toughness and Tough), the Ability Score Improvement points, sets XP to at least the level's minimum, and posts a public note in the
// campaign with the class features gained and the choices the character still has to make (subclass, Ability Score Improvement or a
// feat, Epic Boon, Fighting Style, Expertise, Metamagic, Eldritch Invocations, spells ...) and where to make them.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

var featureHeading = regexp.MustCompile(`^Level (\d+): (.+)$`)

// classFeaturesGained lists "Level N: Feature" for the class (and its subclass) for levels after `from` up to `to`, from the SRD.
func classFeaturesGained(class, subclass string, from, to int) []string {
	var out []string
	for _, c := range srdClassTexts() {
		if !strings.EqualFold(c.Name, class) {
			continue
		}
		inSub := false
		subMatches := false
		for _, s := range c.Sections {
			if strings.Contains(s.Heading, " Subclass: ") && s.Level == 2 {
				inSub = true
				subMatches = subclass != "" && strings.Contains(strings.ToLower(s.Heading), strings.ToLower(strings.ReplaceAll(subclass, "-", " ")))
				continue
			}
			m := featureHeading.FindStringSubmatch(s.Heading)
			if m == nil {
				continue
			}
			lvl, _ := strconv.Atoi(m[1])
			if lvl <= from || lvl > to || (inSub && !subMatches) {
				continue
			}
			out = append(out, fmt.Sprintf("level %d: %s", lvl, m[2]))
		}
	}
	return out
}

// levelGain: what a level gain gave: the Hit Points, the Ability Score Improvement points and the public note.
type levelGain struct {
	HP, ASI int
	Note    string
}

// The refusals of a level gain: the character's level changed meanwhile (another level-up, an XP award: the claim was lost), or it is
// at the highest level already.
const (
	levelChanged    = codeRefusal("level_changed")
	maxLevelReached = codeRefusal("max_level")
	invalidLevel    = codeRefusal("invalid_level")
)

// levelOutOfRange: a level no character can have (1 to game.MaxLevel).
func levelOutOfRange(level int) bool { return level < 1 || level > game.MaxLevel }

// setCharacterLevel is an editor's level (the GM's update-character, the admin page): a higher level is gained by applyLevelGain, a lower
// one is written with its class levels (Hit Points, spells and features stay for the editor to adjust); it answers the note. Either is
// claimed while the character is still at oldLevel.
func setCharacterLevel(charID, oldLevel, newLevel int, how string) (string, error) {
	if levelOutOfRange(newLevel) {
		return "", invalidLevel
	}
	if newLevel > oldLevel {
		g, err := applyLevelGain(charID, oldLevel, newLevel, how)
		return g.Note, err
	}
	if newLevel == oldLevel {
		return "", nil
	}
	res, err := db.Exec(`UPDATE characters SET level = $1 WHERE id = $2 AND COALESCE(level, 1) = $3`, newLevel, charID, oldLevel)
	if err != nil {
		return "", dbFailureError(err, "the level")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", levelChanged
	}
	var cls string
	db.QueryRow(`SELECT COALESCE(class,'') FROM characters WHERE id = $1`, charID).Scan(&cls)
	syncClassLevels(charID, cls, newLevel)
	refreshStoredAC(charID)
	return fmt.Sprintf("Level lowered from %d to %d. Hit Points, spells and features are not taken away automatically: adjust them with set (max_hp, hp, known_spells ...).", oldLevel, newLevel), nil
}

// answerLevelGainError answers a failed level gain: its refusal (409 level_changed, 400 max_level) or the database failure (500); false
// when err is nil.
func answerLevelGainError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, levelChanged):
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": string(levelChanged),
			"message": "The character's level changed meanwhile (another level-up or an XP award): check the sheet and try again. Nothing was changed."})
	case errors.Is(err, invalidLevel):
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": string(invalidLevel), "message": fmt.Sprintf("level must be 1 to %d", game.MaxLevel)})
	case errors.Is(err, maxLevelReached):
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": string(maxLevelReached),
			"message": fmt.Sprintf("Level %d is the highest level. There is no level to take. Nothing was changed.", game.MaxLevel)})
	default:
		answerHelperDBFailure(w, err)
	}
	return true
}

// applyLevelGain is the one way a character gains levels (the player's level-up, an XP award, a milestone, the GM's level, a start at a
// higher level): from oldLevel to newLevel (at most game.MaxLevel), Hit Points, Ability Score Improvement points, XP, its class levels,
// the spell changes, the capstones, the level-up notices and the public note, claimed in one guarded statement while the character is
// still at oldLevel. It refuses with levelChanged when the claim was lost and maxLevelReached at the top; a database failure is its
// error (dbFailureError).
func applyLevelGain(charID, oldLevel, newLevel int, how string) (levelGain, error) {
	if oldLevel >= game.MaxLevel {
		return levelGain{}, maxLevelReached
	}
	if newLevel > game.MaxLevel { // no level above the maximum, whoever asks
		newLevel = game.MaxLevel
	}
	if newLevel <= oldLevel || db == nil {
		return levelGain{}, nil
	}
	defer refreshStoredAC(charID)
	var name, class string
	var subclass *string
	var lobby, xp int
	db.QueryRow(`SELECT name, COALESCE(class,''), subclass, COALESCE(lobby_id,0), COALESCE(xp,0) FROM characters WHERE id = $1`, charID).Scan(&name, &class, &subclass, &lobby, &xp)
	sub := ""
	if subclass != nil {
		sub = *subclass
	}
	levels := newLevel - oldLevel
	hp := levelUpHitPoints(charID, class, levels)
	if sub != "" {
		if b, ok := getSubclassMechanic(sub, newLevel, "bonus_hp_per_level"); ok { // Draconic Resilience
			if n, err := strconv.Atoi(b); err == nil {
				hp += n * levels
			}
		}
	}
	asi := 0
	for _, l := range asiLevelsFor(class) {
		if oldLevel < l && newLevel >= l {
			asi += 2
		}
	}
	minXP := 0
	if newLevel > 1 {
		minXP = game.XPForNextLevel(newLevel - 1)
	}
	if xp < minXP {
		xp = minXP
	}
	// applied only while the character is still at oldLevel: two gains at once (an XP award and a level-up, two awards) give the
	// level once; XP is never lowered (audit B-18, D-2)
	res, err := db.Exec(`UPDATE characters SET level = $1, `+maxHPChange("$2", true)+`, pending_asi = COALESCE(pending_asi,0) + $3,
		xp = GREATEST(COALESCE(xp, 0), $4) WHERE id = $5 AND COALESCE(level, 1) = $6 AND $1::int <= $7::int`, newLevel, hp, asi, xp, charID, oldLevel, game.MaxLevel)
	if err != nil {
		return levelGain{}, dbFailureError(err, "the new level")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return levelGain{}, levelChanged
	}
	syncClassLevels(charID, class, newLevel)
	grantSpellChangesOnLevelUp(charID, class, levels) // a Bard, Sorcerer or Warlock replaces a spell; cantrips
	if newLevel >= 20 {
		classCapstones(charID, name, class, newLevel) // Primal Champion, Body and Mind: the +4 scores come with level 20
	}

	recordLevelUpNotices(charID, oldLevel, newLevel, hp) // the server's own notice to the player (level_up_notice_2024.go)
	features := classFeaturesGained(class, sub, oldLevel, newLevel)
	choices := levelChoicesFor(charID, class, sub, oldLevel, newLevel) // from the table of choices (choices_2024.go)
	note := fmt.Sprintf("🔔 Ding! %s reached level %d (from %d, %s): +%d Hit Points.", name, newLevel, oldLevel, how, hp)
	if len(features) > 0 {
		note += " New features: " + strings.Join(features, "; ") + "."
	}
	if added := grantSpeciesLevelSpells(charID, newLevel); len(added) > 0 { // Elf and Tiefling spells at levels 3 and 5
		var names []string
		for _, s := range added {
			if sp, ok := srdSpellsMemory[s]; ok {
				names = append(names, sp.Name)
			} else {
				names = append(names, s)
			}
		}
		note += " Species spells (always prepared, one free cast each per Long Rest): " + strings.Join(names, ", ") + "."
	}
	if len(choices) > 0 {
		note += " Choices to make: " + strings.Join(choices, "; ") + "."
	}
	if lobby > 0 {
		recordGMAction(db, lobby, "level_up", note, note)
	}
	return levelGain{hp, asi, note}, nil
}

// handleCharacterLevelUp godoc
// @Summary Take your next level
// @Description When you have the XP for the next level and it wasn't taken automatically (the GM awarded XP with auto_level false), take it. The level is in your class (multiclassing is not supported). The reply and the campaign feed list the choices the new level brings, each with its request.
// @Tags Characters
// @Param id path int true "Character ID"
// @Router /characters/{id}/level-up [post]
// handleCharacterLevelUp: POST /api/characters/{id}/level-up takes the next level when the character has the XP for it (the GM awards
// XP; with auto_level false the player chooses when). "class" may name the character's own class; any other is refused (multiclassing
// is not supported).
func handleCharacterLevelUp(w http.ResponseWriter, r *http.Request, charID int) {
	if r.Method != http.MethodPost {
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "POST required"})
		return
	}
	var req struct {
		Class string `json:"class"` // the character's own class (the default); another is refused
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	if _, ok := requireCharacterOwner(w, r, charID, "level up"); !ok {
		return
	}
	var name, class string
	var level, xp, lobby int
	err := db.QueryRow(`SELECT name, COALESCE(class,''), COALESCE(level,1), COALESCE(xp,0), COALESCE(lobby_id,0) FROM characters WHERE id = $1`, charID).
		Scan(&name, &class, &level, &xp, &lobby)
	if answerDBFailure(w, err, "the character") {
		return
	}
	// a level is only ever taken in the character's own class: multiclassing is not supported (multiclass_2024.go)
	if c := strings.ToLower(strings.TrimSpace(req.Class)); c != "" && c != strings.ToLower(class) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": multiclassRefusal, "message": multiclassOffMessage()})
		return
	}
	if level >= game.MaxLevel {
		answerLevelGainError(w, maxLevelReached)
		return
	}
	if need := game.XPForNextLevel(level); xp < need {
		if milestoneCampaign(lobby) {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_level_available", "current_level": level,
				"message": "This campaign uses milestones: you gain a level when the GM says the party has reached one. There is no level to take now."})
			return
		}
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_level_available", "current_level": level, "current_xp": xp, "xp_for_next_level": need,
			"message": fmt.Sprintf("Not enough XP to level up. Need %d XP, have %d", need, xp)})
		return
	}
	g, err := applyLevelGain(charID, level, level+1, "level-up")
	if answerLevelGainError(w, err) {
		return
	}
	var hp, maxHP int
	db.QueryRow(`SELECT COALESCE(hp,0), COALESCE(max_hp,0) FROM characters WHERE id = $1`, charID).Scan(&hp, &maxHP)
	reply := map[string]interface{}{"success": true, "character_id": charID, "character_name": name, "total_level": level + 1,
		"class_levels": map[string]int{strings.ToLower(class): level + 1}, "hp_gained": g.HP, "new_hp": hp, "new_max_hp": maxHP,
		"level_up_note": g.Note, "message": fmt.Sprintf("%s reached level %d.", name, level+1)}
	if g.ASI > 0 {
		reply["asi_earned"] = g.ASI
		reply["asi_message"] = fmt.Sprintf("You earned %d ability score improvement points! Use POST /api/characters/%d/asi to apply them.", g.ASI, charID)
	}
	writeJSONStatus(w, http.StatusOK, reply)
}

// classWithSubclass: a class change refused while the character has a subclass (it belongs to the old class).
const classWithSubclass = codeRefusal("subclass_set")

// setCharacterClass is an editor's class change: the class and its class levels (the one class at the character's level) together; it
// is refused while a subclass is set, which belongs to the old class (database review D9: the class alone was written, and the next
// level-up made a "Rogue 6/Warlock 1").
func setCharacterClass(charID int, class string) error {
	class = strings.ToLower(strings.TrimSpace(class))
	if _, ok := srdClasses[class]; !ok {
		return codeRefusal(fmt.Sprintf("class: %q is not a class", class))
	}
	var level int
	var subclass sql.NullString
	if err := db.QueryRow(`SELECT COALESCE(level,1), subclass FROM characters WHERE id = $1`, charID).Scan(&level, &subclass); err != nil {
		if err == sql.ErrNoRows {
			return codeRefusal("character_not_found")
		}
		return dbFailureError(err, "the character")
	}
	if subclass.Valid && strings.TrimSpace(subclass.String) != "" {
		return classWithSubclass
	}
	b, _ := json.Marshal(map[string]int{class: level})
	if _, err := db.Exec(`UPDATE characters SET class = $1, class_levels = $2 WHERE id = $3`, class, b, charID); err != nil {
		return dbFailureError(err, "the class")
	}
	refreshStoredAC(charID)
	return nil
}

// syncClassLevels keeps class_levels in step with the level: the one class at the character's level (database review D9: other classes'
// levels were kept, so an editor's class change made a "Rogue 6/Warlock 1").
func syncClassLevels(charID int, class string, total int) {
	if total < 1 {
		total = 1
	}
	b, _ := json.Marshal(map[string]int{strings.ToLower(class): total}) // one class at the character's level: multiclassing is not supported
	db.Exec(`UPDATE characters SET class_levels = $1 WHERE id = $2`, b, charID)
}

// missingCantrips: how many cantrips the character's classes give that it hasn't chosen (origin and feat cantrips don't fill them).
func missingCantrips(charID int, class string, level int) int {
	levels := classLevelsOf(charID)
	if len(levels) == 0 {
		levels = map[string]int{strings.ToLower(class): level}
	}
	want := 0
	for c, l := range levels {
		want += game.ClassTableInt(c, l, "Cantrips")
	}
	if want == 0 {
		return 0
	}
	want += orderExtraCantrips(charID)
	var known, prepared []byte
	db.QueryRow(`SELECT COALESCE(known_spells,'[]'), COALESCE(prepared_spells,'[]') FROM characters WHERE id = $1`, charID).Scan(&known, &prepared)
	origin := originSpellsOf(charID)
	seen := map[string]bool{}
	have := 0
	for _, k := range append(jsonList(known), jsonList(prepared)...) {
		if seen[k] {
			continue
		}
		seen[k] = true
		if _, isOrigin := origin[k]; isOrigin {
			continue
		}
		if sp, ok := srdSpellsMemory[k]; ok && sp.Level == 0 {
			have++
		}
	}
	if have >= want {
		return 0
	}
	// a class can't learn more cantrips than its list has: cantrips already known another way (Magic Initiate, lineage) leave fewer
	// (Nov 13: an Acolyte Thaumaturge Cleric with Guidance and Sacred Flame from Magic Initiate ran out of Cleric cantrips at level 10)
	left := 0
	for c := range levels {
		for _, k := range getClassSpellList(c) {
			if sp, ok := srdSpellsMemory[k]; ok && sp.Level == 0 && !seen[k] {
				left++
			}
		}
	}
	if left < want-have {
		return left
	}
	return want - have
}

// cantripsCappedNote: when the class list has run out of cantrips to learn, why the Cantrips column isn't met ("" otherwise).
func cantripsCappedNote(charID int, class string, level int) string {
	want := game.ClassTableInt(strings.ToLower(class), level, "Cantrips") + orderExtraCantrips(charID)
	if want == 0 {
		return ""
	}
	var known, prepared []byte
	db.QueryRow(`SELECT COALESCE(known_spells,'[]'), COALESCE(prepared_spells,'[]') FROM characters WHERE id = $1`, charID).Scan(&known, &prepared)
	origin := originSpellsOf(charID)
	have, onList := 0, 0
	all := map[string]bool{}
	for _, k := range append(jsonList(known), jsonList(prepared)...) {
		all[k] = true
	}
	for k := range all {
		if _, o := origin[k]; !o {
			if sp, ok := srdSpellsMemory[k]; ok && sp.Level == 0 {
				have++
			}
		}
	}
	for _, k := range getClassSpellList(strings.ToLower(class)) {
		if sp, ok := srdSpellsMemory[k]; ok && sp.Level == 0 {
			onList++
		}
	}
	if have < want && missingCantrips(charID, class, level) == 0 {
		return fmt.Sprintf("Your class table allows %d cantrips, but the %s list has only %d and you already know the rest another way (Magic Initiate or your species), so there are none left to learn. You know every %s cantrip.", want, titleCase(class), onList, titleCase(class))
	}
	return ""
}
