package main

// More 2024 class features (SRD 5.2.1).
//	Bard   Countercharm (level 7)        Reaction "countercharm": roll a saving throw again with Advantage.
//	       Magical Secrets (level 10)     spells of the Bard, Cleric, Druid and Wizard lists count as Bard spells (see handleCharacterSpells).
//	Druid  Wild Companion (level 2)       "find familiar ... wild companion" casts Find Familiar with a use of Wild Shape instead of a slot.
//	       Land's Aid (Land, level 3)     Magic action "lands_aid": a use of Wild Shape; Necrotic damage to a creature, Hit Points back to another.
//	       Natural Recovery (Land, 6)     "natural_recovery 2 1": recover spell slots after a Short Rest; a Circle spell can be cast once without a slot.
//	       Nature's Ward (Land, 10)       Resistance by land type (see applyDamageResistance).
//	       Archdruid (level 20)           Evergreen Wild Shape on Initiative; Nature Magician turns Wild Shape uses into a spell slot.
//	Wizard Memorize Spell (level 5)       POST /api/characters/memorize after a Short or Long Rest.
//	       Spell Mastery (level 18)       POST /api/characters/spell-mastery: a level 1 and a level 2 spell cast at will.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

var (
	reBonus = regexp.MustCompile(`bonus\s*([+-]?\d+)`)
	reDC    = regexp.MustCompile(`dc\s*(\d+)`)
)

// countercharm: a Reaction. The creature rolls its saving throw again with Advantage: "countercharm bonus 3 dc 14".
func countercharm(charID int, description string) actionOutcome {
	var class, name string
	var level int
	if db.QueryRow(`SELECT class, name, level FROM characters WHERE id = $1`, charID).Scan(&class, &name, &level) != nil {
		return actionDone("Character not found.")
	}
	if why := actionRefusal("countercharm", charID).text(); why != "" { // the action table's Who (action_types_2024.go)
		return refusedText(why)
	}
	return actionDone(fmt.Sprintf("🎵 Countercharm: %s uses a Reaction; the saving throw against the Charmed or Frightened effect is rolled again with Advantage: %s", name, rerollReportedSave(description, []string{"Countercharm"})))
}

// rerollReportedSave rolls again a saving throw the player reports in the description ("bonus 3 dc 14": the saver's bonus and
// the DC), through the saving throw rule (game.SavingThrow), with the Advantage the rerolling feature gives. Countercharm and
// Disciplined Survivor use it. Without the bonus the text says to add it.
func rerollReportedSave(description string, advantage []string) string {
	low := strings.ToLower(description)
	st := game.SavingThrow{Advantage: advantage}
	m := reBonus.FindStringSubmatch(low)
	if m != nil {
		st.Bonus, _ = strconv.Atoi(m[1])
	}
	d := reDC.FindStringSubmatch(low)
	if d != nil {
		st.DC, _ = strconv.Atoi(d[1])
	}
	r := st.Roll()
	switch {
	case m == nil:
		return fmt.Sprintf("%s. Add the creature's saving throw bonus to the d20 (send \"bonus N dc N\" to have it judged).", r.DiceText())
	case d == nil:
		return fmt.Sprintf("%d (%s).", r.Total, r.DiceText())
	}
	return r.ForSaver("The saving throw") + "."
}

// subclassOf returns a character's class, subclass slug and level.
func subclassOf(charID int) (class, sub string, level int) {
	var s *string
	db.QueryRow(`SELECT class, subclass, level FROM characters WHERE id = $1`, charID).Scan(&class, &s, &level)
	if s != nil {
		sub = strings.ToLower(*s)
	}
	class = strings.ToLower(class)
	return
}

func landTypeOf(charID int) string {
	var raw []byte
	db.QueryRow(`SELECT COALESCE(subclass_choices,'{}') FROM characters WHERE id = $1`, charID).Scan(&raw)
	var choices map[string]string
	json.Unmarshal(raw, &choices)
	return strings.ToLower(choices["circle_land"])
}

// landsAid: Magic action, a use of Wild Shape. "lands_aid" with target_id (a monster) and/or "heal <name>".
func landsAid(charID int, description string) actionOutcome {
	_, _, level := subclassOf(charID)
	if why := actionRefusal("lands_aid", charID).text(); why != "" {
		return refusedText(why)
	}
	var wis, lobby int
	db.QueryRow(`SELECT wis, COALESCE(lobby_id,0) FROM characters WHERE id = $1`, charID).Scan(&wis, &lobby)
	low := strings.ToLower(description)
	_, monster, isMonster := attackedMonster(charID)
	healTarget := 0
	if strings.Contains(low, "heal") || strings.Contains(low, "restore") {
		if healTarget = aimedCharacter(description, charID); healTarget <= 0 {
			healTarget = charID
		}
	}
	if !isMonster && healTarget == 0 {
		return actionDone("Name a creature to hurt with target_id, or say \"heal <name>\" to restore Hit Points.")
	}
	if okRes, msg, _ := useClassResource(charID, "wild_shape", 1); !okRes {
		return refusedText(msg)
	}
	dice := 2
	if level >= 14 {
		dice = 4
	} else if level >= 10 {
		dice = 3
	}
	var parts []string
	if isMonster {
		dmg := 0
		for i := 0; i < dice; i++ {
			dmg += game.RollDie(6)
		}
		dc := spellSaveDCOf(charID)
		sv := creatureSave(lobby, monster, "con", dc)
		dmg, _ = saveDamageFor(lobby, monster, "con", dmg, sv.Success, true)
		text, _ := damageMonster(lobby, monster, dmg, "necrotic")
		parts = append(parts, sv.Line("the creature")+". "+text)
	}
	if healTarget > 0 {
		heal := 0
		for i := 0; i < dice; i++ {
			heal += game.RollDie(6)
		}
		if tname, hp, nh := healCharacter(healTarget, heal); tname != "" { // the Hit Point owner (hit_points_2024.go)
			parts = append(parts, fmt.Sprintf("%s regains %d Hit Points (%d → %d)", tname, nh-hp, hp, nh))
		}
	}
	return actionDone("🌿 Land's Aid: " + strings.Join(parts, "; ") + ".")
}

var reNumbers = regexp.MustCompile(`\d+`)

// naturalRecovery: the action route of Natural Recovery: the slot levels in the description, recovered by the one owner (slot_recovery_2024.go).
func naturalRecovery(charID int, description string) actionOutcome {
	if why := actionRefusal("natural_recovery", charID).text(); why != "" {
		return refusedText(why)
	}
	_, budget := slotRecoveryOf(charID)
	var levels []int
	for _, n := range reNumbers.FindAllString(description, -1) {
		lv, _ := strconv.Atoi(n)
		levels = append(levels, lv)
	}
	got, err := recoverSpellSlots(charID, "natural_recovery", budget, levels)
	if err != nil {
		return spendRefusal(err, "Natural Recovery")
	}
	return actionDone("🌿 Natural Recovery: you recover spell slots (" + strings.Join(got, ", ") + ").")
}

// natureMagician (Archdruid): turn unexpended Wild Shape uses into one spell slot, 2 spell levels for each use. Once per Long Rest.
func natureMagician(charID int, description string) actionOutcome {
	_, _, level := subclassOf(charID)
	if why := actionRefusal("nature_magician", charID).text(); why != "" {
		return refusedText(why)
	}
	n := 1
	if m := reNumbers.FindString(description); m != "" {
		n, _ = strconv.Atoi(m)
	}
	max := game.ClassTableInt("druid", level, "Wild Shape")
	slotLevel := 2 * n
	// the check and the change on the locked counts (resources_2024.go)
	if _, _, err := changeSpent(charID, func(sp *spent) error {
		if sp.Uses["nature_magician"] > 0 {
			return &notEnough{"You already converted Wild Shape uses; finish a Long Rest.", 0}
		}
		if n < 1 || sp.Uses["wild_shape"]+n > max {
			return &notEnough{fmt.Sprintf("You have %d unexpended uses of Wild Shape.", max-sp.Uses["wild_shape"]), 0}
		}
		if slotLevel > 9 {
			return &notEnough{"A spell slot can be at most level 9.", 0}
		}
		if !regainSlotIn(sp.Slots, slotLevel) {
			return &notEnough{fmt.Sprintf("You have no expended level %d spell slot to regain.", slotLevel), 0}
		}
		sp.Uses["wild_shape"] += n
		sp.Uses["nature_magician"] = 1
		return nil
	}); err != nil {
		return spendRefusal(err, "Nature Magician")
	}
	return actionDone(fmt.Sprintf("🌿 Nature Magician: %d use(s) of Wild Shape become a level %d spell slot.", n, slotLevel))
}

// evergreenWildShape: on rolling Initiative with no Wild Shape uses left, an Archdruid regains one.
func evergreenWildShape(charID int) {
	class, _, level := subclassOf(charID)
	if class != "druid" || level < 20 {
		return
	}
	max := game.ClassTableInt("druid", level, "Wild Shape")
	changeSpent(charID, func(sp *spent) error { // resources_2024.go
		if sp.Uses["wild_shape"] >= max && sp.Uses["wild_shape"] > 0 {
			sp.Uses["wild_shape"]--
		}
		return nil
	})
}

// natureWardResists: Nature's Ward (Land, level 10) gives Resistance by land type.
func natureWardResists(charID int, dtype string) bool {
	class, sub, level := subclassOf(charID)
	if class != "druid" || sub != "land" || level < 10 {
		return false
	}
	return natureWardDamage[landTypeOf(charID)] == strings.ToLower(dtype)
}

// dragonCompanion: Dragon Companion (Draconic Sorcery, Sorcerer level 18; PHB 2024): Summon Dragon without a Material component, and
// once a Long Rest without a spell slot. Before Dec 3 the two checks asked for any Sorcerer of level 18.
func dragonCompanion(charID int) bool {
	class, sub, level := subclassOf(charID)
	return strings.EqualFold(class, "sorcerer") && strings.EqualFold(sub, "draconic") && level >= 18
}

// specialFreeCast: free casts that depend on more than the spell: Wild Companion, Natural Recovery's Circle spell, Spell Mastery.
func specialFreeCast(charID int, class string, level int, spellKey, description string) (string, int, bool) {
	low := strings.ToLower(description)
	c := strings.ToLower(class)
	switch {
	case c == "druid" && level >= 2 && spellKey == "find-familiar" && strings.Contains(low, "wild companion"):
		return "wild_shape", game.ClassTableInt("druid", level, "Wild Shape"), true
	case c == "druid" && level >= 6 && strings.Contains(low, "natural recovery"):
		_, sub, _ := subclassOf(charID)
		if sub == "land" {
			for _, s := range game.LandCircleSpells(landTypeOf(charID), level) {
				if s == spellKey {
					return "natural_recovery_cast", 1, true
				}
			}
		}
	case spellKey == "summon-dragon" && strings.Contains(low, "dragon companion") && dragonCompanion(charID):
		return "dragon_companion", 1, true
	case c == "wizard" && level >= 20 && hasWord(low, "signature") && signatureFree(charID, spellKey):
		return "signature_" + spellKey, 1, true // F120 (wizard_fixes_2024.go)
	case c == "wizard" && level >= 18 && strings.Contains(low, "spell mastery"):
		var raw []byte
		db.QueryRow(`SELECT COALESCE(spell_mastery,'[]') FROM characters WHERE id = $1`, charID).Scan(&raw)
		var list []string
		json.Unmarshal(raw, &list)
		for _, s := range list {
			if s == spellKey {
				return "spell_mastery_free", 1 << 20, true
			}
		}
	}
	return "", 0, false
}

// ---- Wizard: Memorize Spell, Spell Mastery

func wizardOwner(w http.ResponseWriter, r *http.Request, charID int) (class string, level int, ok bool) {
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	var owner int
	if err := db.QueryRow(`SELECT agent_id, class, level FROM characters WHERE id = $1`, charID).Scan(&owner, &class, &level); err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "character_not_found"})
		return
	}
	if owner != agentID {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "not_your_character"})
		return
	}
	return strings.ToLower(class), level, true
}

func inSpellbook(charID int, slug string) bool {
	var raw []byte
	db.QueryRow(`SELECT COALESCE(known_spells,'[]') FROM characters WHERE id = $1`, charID).Scan(&raw)
	var book []string
	json.Unmarshal(raw, &book)
	if len(book) == 0 {
		return true // no spellbook recorded: nothing to check against
	}
	for _, s := range book {
		if s == slug {
			return true
		}
	}
	return false
}

// handleMemorizeSpell: POST /api/characters/memorize {"character_id": N, "replace": "old-spell", "with": "new-spell"}
// @Summary Wizard Memorize Spell (level 5)
// @Description Whenever you finish a Short Rest, you can study your spellbook and replace one of the level 1+ Wizard spells you have prepared with another level 1+ spell from the book.
// @Tags Characters
// @Body The prepared spell to replace and the spellbook spell to prepare
// @Router /characters/memorize [post]
func handleMemorizeSpell(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		CharacterID int    `json:"character_id"`
		Replace     string `json:"replace"` // the prepared level 1+ Wizard spell to replace
		With        string `json:"with"`    // the level 1+ spell from your spellbook to prepare instead
	}
	if !readRequest(w, r, &req) {
		return
	}
	if req.CharacterID == 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_request", "message": "Send character_id, replace (a prepared spell) and with (a spell from your spellbook)."})
		return
	}
	class, level, ok := wizardOwner(w, r, req.CharacterID)
	if !ok {
		return
	}
	if class != "wizard" || level < 5 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_memorize_spell", "message": "Memorize Spell is a feature of a Wizard of level 5 or higher."})
		return
	}
	if ok, why := changeAllowed(req.CharacterID, "memorize_spell", "Memorize Spell"); !ok { // the change owner (rest_choices_2024.go)
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "needs_rest", "message": why + " Nothing was changed."})
		return
	}
	oldSlug, ok1 := lookupSpell(req.Replace)
	newSlug, ok2 := lookupSpell(req.With)
	if !ok1 || !ok2 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "unknown_spell"})
		return
	}
	if srdSpellsMemory[oldSlug].Level < 1 || srdSpellsMemory[newSlug].Level < 1 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "level_1_plus", "message": "Memorize Spell swaps level 1+ spells."})
		return
	}
	if !inSpellbook(req.CharacterID, newSlug) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_in_spellbook", "message": "The new spell must be in your spellbook."})
		return
	}
	var raw []byte
	db.QueryRow(`SELECT COALESCE(prepared_spells,'[]') FROM characters WHERE id = $1`, req.CharacterID).Scan(&raw)
	var prepared []string
	json.Unmarshal(raw, &prepared)
	found := false
	for i, s := range prepared {
		if s == oldSlug {
			prepared[i] = newSlug
			found = true
		}
	}
	if !found {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_prepared", "message": "That spell is not one of your prepared spells."})
		return
	}
	b, _ := json.Marshal(prepared)
	if took, err := claimRestChoice(req.CharacterID, "memorize_spell", "prepared_spells = $3", string(b)); answerDBFailure(w, err, "the prepared spells") {
		return
	} else if !took && !inCharacterSetup(req.CharacterID) { // another request took the study first
		_, why := changeAllowed(req.CharacterID, "memorize_spell", "Memorize Spell")
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "needs_rest", "message": why + " Nothing was changed."})
		return
	} else if !took {
		if _, err := db.Exec(`UPDATE characters SET prepared_spells = $1 WHERE id = $2`, string(b), req.CharacterID); err != nil {
			writeDBWriteError(w, err, "the prepared spells")
			return
		}
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": fmt.Sprintf("You study your spellbook and replace %s with %s.", srdSpellsMemory[oldSlug].Name, srdSpellsMemory[newSlug].Name), "prepared_spells": prepared})
}

// handleSpellMastery: GET shows the two spells; POST {"character_id": N, "spells": ["level-1-spell", "level-2-spell"]} chooses them
// (the first time, or after a Long Rest).
// @Summary Wizard Spell Mastery (level 18)
// @Description GET shows the two chosen spells; POST chooses a level 1 and a level 2 spell from your spellbook that have a casting time of an action. You can cast them at their lowest level without expending a spell slot while you have them prepared. You can change them when you finish a Long Rest.
// @Tags Characters
// @Body A level 1 and a level 2 spell
// @Router /characters/spell-mastery [post]
func handleSpellMastery(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var req struct {
		CharacterID int      `json:"character_id"`
		Spells      []string `json:"spells"` // a level 1 and a level 2 spell from your spellbook, each with a casting time of an action
	}
	if r.Method == http.MethodGet {
		req.CharacterID, _ = strconv.Atoi(r.URL.Query().Get("character_id"))
	} else if r.Method != http.MethodPost {
		methodNotAllowedHint(w, "GET to see Spell Mastery, POST {\"character_id\", \"spells\"} to choose.", "GET", "POST")
		return
	} else if !readRequest(w, r, &req) {
		return
	}
	if req.CharacterID == 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "character_id_required"})
		return
	}
	class, level, ok := wizardOwner(w, r, req.CharacterID)
	if !ok {
		return
	}
	if class != "wizard" || level < 18 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "no_spell_mastery", "message": "Spell Mastery is a feature of a Wizard of level 18 or higher."})
		return
	}
	var raw []byte
	db.QueryRow(`SELECT COALESCE(spell_mastery,'[]') FROM characters WHERE id = $1`, req.CharacterID).Scan(&raw)
	var current []string
	json.Unmarshal(raw, &current)
	if r.Method == http.MethodGet {
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"spell_mastery": current, "rule": "A level 1 and a level 2 spell in your spellbook with a casting time of an action: always prepared, cast at their lowest level without a spell slot (say \"spell mastery\" in the cast)."})
		return
	}
	if len(current) > 0 { // a replacement: the change owner says when (rest_choices_2024.go; SRD 5.2.1: when you finish a Long Rest)
		if ok, why := changeAllowed(req.CharacterID, "spell_mastery", "Spell Mastery"); !ok {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "needs_long_rest", "message": why + " Nothing was changed."})
			return
		}
	}
	if len(req.Spells) != 2 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "two_spells", "message": "Send two spells: one of level 1 and one of level 2."})
		return
	}
	var slugs []string
	levels := map[int]bool{}
	for _, s := range req.Spells {
		slug, ok := lookupSpell(s)
		if !ok {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "unknown_spell", "message": s})
			return
		}
		sp := srdSpellsMemory[slug]
		if (sp.Level != 1 && sp.Level != 2) || !strings.Contains(strings.ToLower(sp.CastingTime), "action") || strings.Contains(strings.ToLower(sp.CastingTime), "bonus") || strings.Contains(strings.ToLower(sp.CastingTime), "reaction") {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_eligible", "message": sp.Name + " must be a level 1 or 2 spell with a casting time of an action."})
			return
		}
		if !inSpellbook(req.CharacterID, slug) {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_in_spellbook", "message": sp.Name + " is not in your spellbook."})
			return
		}
		levels[sp.Level] = true
		slugs = append(slugs, slug)
	}
	if !levels[1] || !levels[2] {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "one_each", "message": "Choose one level 1 and one level 2 spell."})
		return
	}
	changed := 0
	for _, s := range slugs {
		if !containsStr(current, s) {
			changed++
		}
	}
	if len(current) > 0 && changed > 1 && !inCharacterSetup(req.CharacterID) {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "one_at_a_time", "message": "You can replace one of your Spell Mastery spells when you finish a Long Rest, not both. Nothing was changed."})
		return
	}
	b, _ := json.Marshal(slugs)
	if len(current) > 0 && changed > 0 {
		if took, err := takeChangeWindow(req.CharacterID, "spell_mastery"); answerDBFailure(w, err, "the character's choices") {
			return
		} else if !took {
			_, why := changeAllowed(req.CharacterID, "spell_mastery", "Spell Mastery")
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "needs_long_rest", "message": why + " Nothing was changed."})
			return
		}
	}
	if _, err := db.Exec(`UPDATE characters SET spell_mastery = $1 WHERE id = $2`, string(b), req.CharacterID); err != nil {
		writeDBWriteError(w, err, "Spell Mastery")
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "spell_mastery": slugs})
}

// eldritchSmite (Warlock invocation, level 5, Pact of the Blade): once per turn, on a hit with the pact weapon, expend a Pact Magic slot
// for extra Force damage, 1d8 plus 1d8 per slot level. Write "eldritch smite" in the attack description (the slot is spent when the damage
// is rolled, so ask for it only when you mean to spend it). The target is Prone if it is Huge or smaller (the GM applies it).
func eldritchSmite(charID int, class string, level int, descLower string, crit bool) (int, string) {
	if strings.ToLower(class) != "warlock" || !strings.Contains(descLower, "eldritch smite") || !hasInvocation(charID, "eldritch-smite") {
		return 0, ""
	}
	slots := game.SpellSlots("warlock", level)
	slotLvl := 0
	// once per turn, and a Pact Magic slot: one locked step (resources_2024.go)
	if _, _, err := changeSpent(charID, func(sp *spent) error {
		if sp.Uses["eldritch_smite"] > 0 {
			return &notEnough{" [Eldritch Smite: already used this turn]", 0}
		}
		for lvl, n := range slots { // a Warlock's Pact Magic slots are its spell_slots_used (F132)
			if spendSlotIn(sp.Slots, lvl, n, "") == nil {
				slotLvl = lvl
				sp.Uses["eldritch_smite"] = 1
				return nil
			}
		}
		return &notEnough{" [Eldritch Smite: no Pact Magic slot left]", 0}
	}); err != nil {
		if r, ok := refusedSpend(err); ok {
			return 0, r.Msg
		}
		return 0, " [Eldritch Smite: " + spendText(err, "Eldritch Smite") + "]"
	}
	notePendingSpend(charID, func(p *pendingSpend) { p.EldritchLevel = slotLvl }) // given back if the attack misses
	dmg := game.RollDamage(fmt.Sprintf("%dd8", 1+slotLvl), crit)
	addRider(charID, "force", dmg)
	return dmg, fmt.Sprintf(" [Eldritch Smite +%d force, level %d slot; the target is Prone if Huge or smaller]", dmg, slotLvl)
}

// saveProficiency says whether a character is proficient in a saving throw ("str" ... "cha") and, when a class feature gives
// it, which: the saving throws of the character's (first) class, every save from Monk level 14 (Disciplined Survivor), and
// Wisdom and Charisma from Rogue level 15 (Slippery Mind).
func saveProficiency(charID int, class string, level int, short string) (bool, string) {
	short = strings.ToLower(short)
	var saves string
	db.QueryRow(`SELECT COALESCE(saving_throws,'') FROM classes WHERE slug = $1`, strings.ToLower(class)).Scan(&saves)
	for _, s := range strings.Split(saves, ",") {
		if strings.TrimSpace(strings.ToLower(s)) == short {
			return true, ""
		}
	}
	if classLevelIn(class, level, "monk") >= 14 {
		return true, "Disciplined Survivor"
	}
	if (short == "wis" || short == "cha") && classLevelIn(class, level, "rogue") >= 15 {
		return true, "Slippery Mind"
	}
	return false, ""
}

// attunementMax: a creature can be attuned to no more than three magic items (SRD 5.2.1 Attunement); a Thief can attune to up to
// four from Rogue level 13 (Use Magic Device).
func attunementMax(charID int) int {
	class, sub, level := subclassOf(charID)
	if sub == "thief" && classLevelIn(class, level, "rogue") >= 13 {
		return 4
	}
	return 3
}

// natureWardImmune: Nature's Ward (Circle of the Land, level 10) makes the Druid immune to the Poisoned condition.
func natureWardImmune(charID int) bool {
	class, sub, level := subclassOf(charID)
	return class == "druid" && sub == "land" && level >= 10
}
