package main

// Ending your own Concentration (SRD-GL-Concentration-4; PHB 2024 p.363 Concentration, the same: "The creator can end Concentration at
// any time (no action required)"). The character's owner or its GM ends it with POST /api/characters/{id}/end-concentration; the
// Concentration owner (concentration_start_2024.go) clears it, and what the spell holds ends with it (concentrationHolds).
// Before Dec 5 nothing let a character end it: only damage, Incapacitation, a new Concentration cast, a Long Rest and the end of the
// spell did.

import (
	"fmt"
	"net/http"
	"strings"
)

// handleEndConcentration godoc
// @Summary End your character's Concentration (no action required)
// @Description Players: POST /api/action {"action": "end_concentration"} (the same act, by the same rules); called by a character's own player this request is an alias (its reply names moved_to), and the GM keeps it. The creator of a Concentration effect can end it at any time, no action required (SRD 5.2.1 Concentration): the spell or effect it holds ends now. Nothing is spent, in or out of a fight, on anyone's turn.
// @Tags Characters
// @Produce json
// @Param id path int true "Character ID"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "what Concentration ended"
// @Failure 400 {object} map[string]interface{} "wrong_state (not concentrating)"
// @Router /characters/{id}/end-concentration [post]
func handleEndConcentration(w http.ResponseWriter, r *http.Request, charID int) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	if ref := actionRefusal("end_concentration", charID); ref != nil { // who may: the action table's Who and While (action_types_2024.go)
		writeJSONStatus(w, http.StatusBadRequest, ref.reply())
		return
	}
	was := breakConcentration(charID)
	if was == "" { // it ended in the meantime
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "not_concentrating",
			"message": "Your character isn't concentrating on anything. Nothing was changed."})
		return
	}
	name, _, _ := strings.Cut(was, ":") // "Hex:12" is Hex on creature 12
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "character_id": charID, "ended": name,
		"message": fmt.Sprintf("Concentration on %s ends (no action required): what it held ends with it.", name)})
}
