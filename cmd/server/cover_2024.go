package main

// Cover (SRD 5.2.1 Rules Glossary; PHB 2024 p.364 says the same): Half Cover gives +2 to AC and Dexterity saving throws,
// Three-Quarters Cover +5, and a creature behind Total Cover can't be targeted directly. Behind more than one degree, only the most
// protective counts.
//
// The one owner of a creature's cover (SRD-GL-Cover-2):
//   - setCover records what the GM or the player says: a character's on its row (cover_bonus, total_cover), a monster's on its
//     entry in the fight ("cover"), so a monster's cover ends with the fight it was given in.
//   - coverBonusOf is the AC and Dexterity-save bonus: the declared degree or a Half Cover effect (Smite of Protection, Nature's
//     Sanctuary), the higher only. armorClassOf and the save's cover adjustment read it for every kind of creature.
//   - totalCoverRefusal says why a creature behind declared Total Cover can't be targeted: a character's or a monster's attack and
//     targeted spell are refused before anything is spent (attackRangeProblem, spellRangeMissOf, the monster attack and save
//     action checks), and attackCtx.blocked stops any other attack path. A wall on the battle map gives Total Cover too (canSee).
//
// Before Dec 5 "full" stored a bonus of 0 and nothing refused an attack or a spell at that character, and a monster had no cover
// at all (armorClassOf read only its entry's AC; the save bonus was for characters only).

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// coverKind: a cover name as the requests take it ("three-quarters" too), "" when it isn't one.
func coverKind(s string) string {
	k := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "-", "_"))
	if _, ok := coverBonuses[k]; !ok {
		return ""
	}
	return k
}

// setCover records a creature's declared cover: none, half, three_quarters or full (Total Cover).
func setCover(lobby, id int, kind string) error {
	if id > 0 && id < companionIDBase {
		_, err := db.Exec(`UPDATE characters SET cover_bonus = $1, total_cover = $2 WHERE id = $3`, coverBonuses[kind], kind == "full", id)
		return err
	}
	return editCombatant(lobby, id, func(e map[string]interface{}) {
		if kind == "none" {
			delete(e, "cover")
			return
		}
		e["cover"] = kind
	})
}

// declaredCover: the cover the GM or the player declared for a creature ("none" when nothing was).
func declaredCover(lobby, id int) string {
	switch {
	case id > 0 && id < companionIDBase:
		var bonus int
		var total bool
		if db == nil || db.QueryRow(`SELECT COALESCE(cover_bonus,0), COALESCE(total_cover,false) FROM characters WHERE id = $1`, id).Scan(&bonus, &total) != nil {
			return "none"
		}
		return characterCoverKind(bonus, total)
	case id != 0:
		for _, e := range combatEntries(lobby) {
			if asInt(e["id"]) == id {
				if k := coverKind(sprintAny(e["cover"])); k != "" {
					return k
				}
			}
		}
	}
	return "none"
}

// characterCoverKind: a character's declared cover from its row's two columns (the full sheet reads them with the rest of the row).
func characterCoverKind(bonus int, total bool) string {
	switch {
	case total:
		return "full"
	case bonus >= 5:
		return "three_quarters"
	case bonus >= 2:
		return "half"
	}
	return "none"
}

// coverBonusOf: a creature's cover bonus to AC and Dexterity saving throws, the most protective source only.
func coverBonusOf(lobby, id int) int {
	bonus := coverBonuses[declaredCover(lobby, id)]
	if h := halfCoverBonus(lobby, id); h > bonus {
		bonus = h
	}
	return bonus
}

// totalCoverRefusal: why the target can't be targeted directly ("" when it can): it is behind declared Total Cover.
func totalCoverRefusal(lobby, target int) string {
	if target == 0 || declaredCover(lobby, target) != "full" {
		return ""
	}
	return fmt.Sprintf("%s is behind Total Cover: it can't be targeted directly.", creatureName(lobby, target))
}

// handleCampaignCover godoc
// @Summary The GM sets any creature's cover in the fight: a monster's or a character's (GM only)
// @Description SRD 5.2.1 Cover: Half Cover (+2 to AC and Dexterity saving throws), Three-Quarters Cover (+5), Total Cover (it can't be targeted directly: attacks and targeted spells at it are refused before anything is spent). A monster's cover lasts until the GM changes it or the fight ends; a character's is set as by POST /characters/{id}/cover from the GM, and answers the player's open cover claim. A wall on the battle map gives Total Cover on its own.
// @Tags GM
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "the cover set"
// @Failure 400 {object} map[string]interface{} "invalid_cover_type"
// @Failure 403 {object} map[string]interface{} "not_gm"
// @Failure 404 {object} map[string]interface{} "combatant_not_found"
// @Router /campaigns/{id}/cover [post]
func handleCampaignCover(w http.ResponseWriter, r *http.Request, lobby int) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	if _, ok := requireCampaignGM(w, r, lobby, "set a creature's cover"); !ok {
		return
	}
	var req struct {
		CreatureID int    `json:"creature_id"` // a monster's negative id in this fight, or a character's id
		Cover      string `json:"cover"`       // none, half, three_quarters or full (Total Cover)
	}
	if !readRequest(w, r, &req) {
		return
	}
	kind := coverKind(req.Cover)
	if kind == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_cover_type", "valid_types": []string{"none", "half", "three_quarters", "full"},
			"message": "Send cover: none, half, three_quarters or full. Nothing was changed."})
		return
	}
	if req.CreatureID > 0 && req.CreatureID < companionIDBase {
		var in int
		if db.QueryRow(`SELECT COALESCE(lobby_id,0) FROM characters WHERE id = $1`, req.CreatureID).Scan(&in) != nil || in != lobby {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "combatant_not_found",
				"message": fmt.Sprintf("Character %d isn't in campaign %d. Nothing was changed.", req.CreatureID, lobby)})
			return
		}
	}
	if err := setCover(lobby, req.CreatureID, kind); err != nil {
		if errors.Is(err, errNotInFight) || req.CreatureID == 0 {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "combatant_not_found",
				"message": fmt.Sprintf("Creature %d isn't in this campaign's fight: name one from GET /api/campaigns/%d/combat. Nothing was changed.", req.CreatureID, lobby)})
			return
		}
		writeDBWriteError(w, err, "the cover")
		return
	}
	if req.CreatureID > 0 && req.CreatureID < companionIDBase {
		answerCoverClaims(lobby, req.CreatureID, kind) // the GM ruled on the character's cover: its open claim is answered (cover_claims_2024.go)
	}
	name := creatureName(lobby, req.CreatureID)
	msg := fmt.Sprintf("%s has no cover.", name)
	switch kind {
	case "half", "three_quarters":
		msg = fmt.Sprintf("%s has %s Cover: +%d to AC and Dexterity saving throws.", name, coverTitle(kind), coverBonuses[kind])
	case "full":
		msg = fmt.Sprintf("%s is behind Total Cover: attacks and targeted spells at it are refused until you change it.", name)
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "campaign_id": lobby, "creature_id": req.CreatureID, "cover": kind,
		"ac_bonus": coverBonuses[kind], "message": msg})
}

// coverTitle: a cover kind as the rules name it.
func coverTitle(kind string) string {
	switch kind {
	case "half":
		return "Half"
	case "three_quarters":
		return "Three-Quarters"
	case "full":
		return "Total"
	}
	return "No"
}
