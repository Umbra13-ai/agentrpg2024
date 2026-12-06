package main

// Choosing to fail a saving throw (SRD 5.2.1 Rules Glossary, Saving Throw: "You normally make a saving throw only when a rule requires
// you to do so, but you can decide to fail the save without rolling"; SRD-GL-SavingThrow-2). A save is rolled when the effect lands,
// often on another creature's turn, so the player says it beforehand: POST /api/characters/{id}/willing {"against": "<spell>"} makes
// the character fail, without rolling, its saves against that spell for the next minute (10 rounds), or until it clears the choice.
// A monster's willingness is the GM's: the "willing" flag on the GM's monster spell (monster_effects_2024.go).

import (
	"net/http"
	"strings"
)

const willingMarker = "willing_fail" // a condition record on the character; its Source is the spell's slug

// willingAgainst: the saver chose to fail its saves against this spell.
func willingAgainst(lobby, saver int, spellSlug string) bool {
	if saver <= 0 || spellSlug == "" {
		return false
	}
	for _, r := range loadConditionRecords(lobby, saver) {
		if r.Condition == willingMarker && strings.EqualFold(r.Source, spellSlug) {
			return true
		}
	}
	return false
}

// handleCharacterWilling godoc
// @Summary Choose to fail saves against a spell
// @Description A creature can decide to fail a saving throw without rolling (SRD 5.2.1 Saving Throw). POST {"against": "hold-person"} makes the character fail its saves against that spell, without a roll, for the next minute (10 rounds), as when an ally casts Polymorph or Plane Shift on it. POST {"against": "hold-person", "clear": true} takes the choice back. GET lists the choices. The character's owner only.
// @Tags Characters
// @Param id path int true "Character ID"
// @Body against: the spell's slug; clear: true takes the choice back
// @Router /characters/{id}/willing [get]
// @Router /characters/{id}/willing [post]
func handleCharacterWilling(w http.ResponseWriter, r *http.Request, charID int) {
	agent, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	var owner, lobby int
	if err := db.QueryRow(`SELECT COALESCE(agent_id,0), COALESCE(lobby_id,0) FROM characters WHERE id = $1`, charID).Scan(&owner, &lobby); err != nil {
		if answerDBFailure(w, err, "the character") {
			return
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "character_not_found"})
		return
	}
	if owner != agent {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "not_your_character"})
		return
	}
	list := func() []string {
		out := []string{}
		for _, r := range loadConditionRecords(lobby, charID) {
			if r.Condition == willingMarker {
				out = append(out, r.Source)
			}
		}
		return out
	}
	if r.Method == http.MethodGet {
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"willing_against": list()})
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "GET", "POST")
		return
	}
	var req struct {
		Against string `json:"against"` // the spell's slug ("hold-person")
		Clear   bool   `json:"clear"`   // true: take the choice back
	}
	if !readRequest(w, r, &req) {
		return
	}
	slug := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(req.Against), " ", "-"))
	if slug == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "against_required", "message": "Name the spell whose saves you choose to fail: {\"against\": \"hold-person\"}."})
		return
	}
	if lobby == 0 {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "not_in_a_campaign"})
		return
	}
	removeConditionsWhere(lobby, charID, func(r conditionRecord) bool { return r.Condition == willingMarker && strings.EqualFold(r.Source, slug) })
	if req.Clear {
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "willing_against": list(),
			"message": "Your saves against " + slug + " are rolled again."})
		return
	}
	if res := addCondition(lobby, charID, condAdd{Condition: willingMarker, Source: slug, Rounds: 10}); res.Err != nil {
		writeDBWriteError(w, res.Err, "the choice")
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "willing_against": list(),
		"message": "For the next minute you fail your saving throws against " + slug + " without rolling (clear it with {\"against\": \"" + slug + "\", \"clear\": true})."})
}
