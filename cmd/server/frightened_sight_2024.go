package main

// Frightened (SRD 5.2.1 Rules Glossary): "Ability Checks and Attacks Affected. You have Disadvantage on ability checks and attack
// rolls while the source of fear is within line of sight."
//
// The battle map answers that when it can: both tokens placed and the source named on the condition's record. When it can't (no
// map, a token not placed, a source the server doesn't know) the GM decides (Matt, Dec 5): GM status lists the creature
// (an open item, "frightened_sight", from the first roll that had to assume) until the GM rules with POST /api/campaigns/{id}/frightened-sight {"creature_id": N, "in_sight": true|false}.
// Until then the server assumes the source is in sight, and the roll's note says it was assumed. A ruling holds for the fear it was
// made about: a new or ended source of fear (a different set of Frightened records) asks the GM again.

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// fearSight is what the server knows about a Frightened creature's source of fear.
type fearSight int

const (
	fearInSight    fearSight = iota // the map shows a source in sight, or the GM ruled it so
	fearOutOfSight                  // the map shows every source out of sight, or the GM ruled it so
	fearUnknown                     // the server can't tell and the GM hasn't ruled: assumed in sight
)

// frightenedRecordKey: the creature's Frightened records, as the ruling remembers them ("" for a list entry with no record).
func frightenedRecordKey(recs []conditionRecord) string {
	var ids []string
	for _, r := range recs {
		if r.Condition == "frightened" {
			ids = append(ids, strconv.Itoa(r.ID))
		}
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

// frightenSightOf: the map's answer when it has one, else the GM's ruling for this fear, else unknown.
func frightenSightOf(lobby, who int) fearSight {
	if lobby == 0 {
		return fearUnknown
	}
	recs := loadConditionRecords(lobby, who)
	if m, ok := activeEncounterMap(lobby); ok {
		if a, okA := m.token(who); okA {
			sources, placed, seen := 0, 0, false
			for _, r := range recs {
				if r.Condition != "frightened" {
					continue
				}
				sources++
				if r.SourceID == 0 {
					continue
				}
				if b, okB := m.token(r.SourceID); okB {
					placed++
					seen = seen || m.canSee(a, b)
				}
			}
			switch {
			case seen:
				return fearInSight
			case sources > 0 && placed == sources:
				return fearOutOfSight
			}
		}
	}
	var key string
	var inSight bool
	if db != nil && db.QueryRow(`SELECT record_ids, in_sight FROM frightened_sight_rulings WHERE lobby_id = $1 AND creature_id = $2`, lobby, who).
		Scan(&key, &inSight) == nil && key == frightenedRecordKey(recs) {
		if inSight {
			return fearInSight
		}
		return fearOutOfSight
	}
	return fearUnknown
}

// frightenedReason: the words a roll's note gives for Frightened's Disadvantage ("" when the source is out of sight: no Disadvantage).
func frightenedReason(lobby, who int) string {
	switch frightenSightOf(lobby, who) {
	case fearInSight:
		return "Frightened (its source is in sight)"
	case fearUnknown:
		askGMFrightenedSight(lobby, who)
		return "Frightened (assumed in sight: the GM decides whether its source is in sight)"
	}
	return ""
}

// frightenedSightEntry: the GM's open item that asks about one creature's line of sight to its source of fear.
const frightenedSightEntry = "frightened_sight"

// askGMFrightenedSight hands the question to the GM as an open item (gm_open_items_2024.go), the way the server hands the GM every
// mechanic it can't run: GM status lists it every check-in until the GM rules, the fear ends, or the map can tell (gmItemLive asks
// frightenSightOf). An open one is left as it is, so a roll never undoes the GM's snooze.
func askGMFrightenedSight(lobby, who int) {
	if db == nil || lobby == 0 || who == 0 {
		return
	}
	var open bool
	if db.QueryRow(`SELECT EXISTS (SELECT 1 FROM gm_open_items WHERE lobby_id = $1 AND entry = $2 AND target_ids = $3 AND resolved_at IS NULL)`,
		lobby, frightenedSightEntry, targetKey([]int{who})).Scan(&open) != nil || open {
		return
	}
	var src []string
	for _, r := range loadConditionRecords(lobby, who) {
		if r.Condition != "frightened" {
			continue
		}
		switch {
		case r.SourceID != 0:
			src = append(src, creatureName(lobby, r.SourceID))
		case r.Source != "":
			src = append(src, r.Source)
		}
	}
	of := "its source of fear"
	if len(src) > 0 {
		of = strings.Join(src, " or ")
	}
	name := creatureName(lobby, who)
	handOverToGM(gmHandover{Lobby: lobby, Source: who, Targets: []int{who}, Kind: "gm", Entry: frightenedSightEntry, EndKind: endNever,
		Title:  fmt.Sprintf("Is %s within %s's line of sight? (Frightened)", of, name),
		Detail: fmt.Sprintf(`Frightened: Disadvantage on ability checks and attack rolls while the source of fear is within line of sight. The battle map can't tell, so the server assumes it is in sight. Rule with POST /api/campaigns/%d/frightened-sight {"creature_id": %d, "in_sight": true or false}; the item ends when you rule, when the fear ends, or when the map can tell.`, lobby, who)})
}

// handleFrightenedSight godoc
// @Summary The GM rules whether a Frightened creature's source of fear is in its line of sight (GM only)
// @Description SRD 5.2.1 Frightened: Disadvantage on ability checks and attack rolls while the source of fear is within line of sight. The battle map decides when both tokens are placed and the source is known; otherwise GM status asks (an open item, entry frightened_sight) and the server assumes the source is in sight until the GM rules here. The ruling holds while the creature's fear is the same (a new or ended source of fear asks again); send it again whenever the scene changes.
// @Tags GM
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "the ruling"
// @Failure 403 {object} map[string]interface{} "not_gm"
// @Failure 404 {object} map[string]interface{} "not_frightened"
// @Router /campaigns/{id}/frightened-sight [post]
func handleFrightenedSight(w http.ResponseWriter, r *http.Request, lobby int) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	if _, ok := requireCampaignGM(w, r, lobby, "rule on a Frightened creature's line of sight"); !ok {
		return
	}
	var req struct {
		CreatureID int   `json:"creature_id"` // the Frightened creature: a character's id, or a monster's negative id in this fight
		InSight    *bool `json:"in_sight"`    // true: its source of fear is within its line of sight (Disadvantage); false: it isn't
	}
	if !readRequest(w, r, &req) {
		return
	}
	if req.InSight == nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "in_sight_required",
			"message": "Send in_sight: true if the source of fear is within the creature's line of sight, false if it isn't. Nothing was changed."})
		return
	}
	if req.CreatureID == 0 || !hasCond(creatureConditions(lobby, req.CreatureID), "frightened") {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_frightened",
			"message": fmt.Sprintf("Creature %d isn't Frightened in campaign %d: name one from your open items (entry frightened_sight). Nothing was changed.", req.CreatureID, lobby)})
		return
	}
	key := frightenedRecordKey(loadConditionRecords(lobby, req.CreatureID))
	_, err := db.Exec(`INSERT INTO frightened_sight_rulings (lobby_id, creature_id, record_ids, in_sight) VALUES ($1, $2, $3, $4)
		ON CONFLICT (lobby_id, creature_id) DO UPDATE SET record_ids = EXCLUDED.record_ids, in_sight = EXCLUDED.in_sight, ruled_at = NOW()`,
		lobby, req.CreatureID, key, *req.InSight)
	if err != nil {
		writeDBWriteError(w, err, "the ruling")
		return
	}
	db.Exec(`UPDATE gm_open_items SET resolved_at = NOW(), resolved_by = 'gm: ruled' WHERE lobby_id = $1 AND entry = $2 AND target_ids = $3 AND resolved_at IS NULL`,
		lobby, frightenedSightEntry, targetKey([]int{req.CreatureID}))
	name := creatureName(lobby, req.CreatureID)
	msg := fmt.Sprintf("%s's source of fear is within its line of sight: it has Disadvantage on ability checks and attack rolls.", name)
	if !*req.InSight {
		msg = fmt.Sprintf("%s's source of fear is out of its line of sight: Frightened gives it no Disadvantage until you say otherwise.", name)
	}
	msg += " The battle map overrides this once it can see both creatures; a new source of fear asks you again."
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "campaign_id": lobby, "creature_id": req.CreatureID, "in_sight": *req.InSight, "message": msg})
}
