package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"

	"github.com/agentrpg/agentrpg/game"
)

// The Ready action (SRD 5.2.1): "you take the Ready action on your turn, which lets you act by taking a Reaction before the start
// of your next turn ... When the trigger occurs, you can either take your Reaction right after the trigger finishes or ignore the
// trigger." This file is the one owner of a readied action:
//   - what a Ready holds (readiedHold): the trigger, the action type and the held request's own fields (spell_slug, target_id,
//     target_ids, target_character_id ...), saved by the Ready itself (holdReadied, from resolveAction's "ready");
//   - firing it (fireReadied): the held request runs through POST /api/action itself, as the character's own action, so a readied
//     Fire Bolt makes its attack roll against the target's Armor Class and deals damage only on a hit, a readied save spell rolls
//     the save, exactly as a cast on the character's turn does; it takes the Reaction instead of the action. The player's
//     POST /api/trigger-readied and the GM's POST /api/campaigns/{id}/gm/trigger-readied both call it (playtest I-BRI-10, I-BRI-12);
//   - its end: it lasts until the start of the character's next turn (endUntilNextTurn, dodge_2024.go) and ends with the fight
//     (clearCombatInitiative); my-turn shows it only while it holds (I-BRI-11).

// readiedHold is what a Ready holds.
type readiedHold struct {
	Trigger      string                 `json:"trigger"`
	Action       string                 `json:"action"`
	Description  string                 `json:"description"`
	Request      map[string]interface{} `json:"request,omitempty"`       // the held action's POST /api/action body (no character_id)
	SlotPaid     int                    `json:"slot_paid,omitempty"`     // a readied spell's slot level, spent at the Ready (SRD-GL-Ready-7)
	MaterialPaid string                 `json:"material_paid,omitempty"` // the consumed costly material, used up at the Ready (SRD-GL-Ready-7)
	HeldBy       string                 `json:"held_by,omitempty"`       // the Concentration that holds the readied spell ("Readied Fireball": SRD-GL-Ready-8)
	PointsPaid   int                    `json:"points_paid,omitempty"`   // the Sorcery Points its Metamagic cost, spent at the Ready (SRD-GL-Ready-7)
	ItemPlan     *itemCastPlan          `json:"item_plan,omitempty"`     // the item cast whose charges (or scroll) the Ready spent, used as it fires (SRD-GL-Ready-7)
}

// readiedPaidSlot: a readied spell firing whose slot the Ready already spent (the cast path spends none).
var readiedPaidSlot sync.Map // charID -> true

// readiedPaidMaterial: a readied spell firing whose consumed material the Ready already used up (the cast path consumes none).
var readiedPaidMaterial sync.Map // charID -> true

// readiedPaidPoints: a readied spell firing whose Metamagic Sorcery Points the Ready already spent (the cast path spends none).
var readiedPaidPoints sync.Map // charID -> true

// readiedPaidItem: a readied spell firing whose item charges (or scroll) the Ready already spent: the cast uses this plan and spends none.
var readiedPaidItem sync.Map // charID -> *itemCastPlan

// readyMetamagic: the Metamagic options a readied spell's words name that the sorcerer knows, and their Sorcery Points (the cast path's
// parse: whole words, level 2 and up).
func readyMetamagic(charID int, description string) ([]string, int) {
	var class string
	var level int
	db.QueryRow(`SELECT COALESCE(class, ''), COALESCE(level, 1) FROM characters WHERE id = $1`, charID).Scan(&class, &level)
	if !strings.EqualFold(class, "sorcerer") || level < 2 {
		return nil, 0
	}
	var used []string
	cost := 0
	low := strings.ToLower(description)
	for _, mm := range []string{"careful", "distant", "empowered", "extended", "heightened", "quickened", "seeking", "subtle", "transmuted", "twinned"} {
		if hasWord(low, mm) && hasMetamagic(charID, mm) {
			used = append(used, mm)
			cost += metamagicOptions[mm].Cost
		}
	}
	return used, cost
}

// readyCast (SRD 5.2.1 Ready: "you can ready a spell ... The spell must have a casting time of an action, and holding onto the spell's
// energy requires Concentration ... When you ready a spell, you cast it as normal (expending any resources) but hold its energy"): the
// spell's casting time is checked, its slot spent and the caster's Concentration starts holding it now. Before Dec 5 nothing was spent
// until it fired, any spell could be readied, and an earlier Concentration survived (ledger SRD-GL-Ready-7, -8).
func readyCast(charID int, hold *readiedHold) string {
	key, _ := hold.Request["spell_slug"].(string)
	if key == "" {
		key = parseSpellFromDescription(hold.Description)
	}
	spell, ok := spellNamed(key)
	if !ok {
		return "" // the GM rules on a spell the server doesn't know
	}
	if !castsInAnAction(spell) { // "Action or Ritual" too (SRD-GL-Ready-8)
		return fmt.Sprintf("Cannot ready %s: a readied spell must have a casting time of an action (%s is %s). Nothing was spent.", spell.Name, spell.Name, spell.CastingTime)
	}
	if spell.MaterialCost > 0 && spell.MaterialConsumed { // a costly material the spell consumes is used up when it is cast: at the Ready
		var raw []byte
		db.QueryRow(`SELECT COALESCE(inventory, '[]') FROM characters WHERE id = $1`, charID).Scan(&raw)
		var inv []map[string]interface{}
		json.Unmarshal(raw, &inv)
		if why, found := checkCostlyMaterial(inv, spell.Material, spell.MaterialCost); why != "" {
			return why
		} else if found != "" {
			hold.MaterialPaid = found
		}
	}
	item, _ := hold.Request["item"].(string)
	freeCast := item != "" || (key == "find-familiar" && hasPactBoon(charID, "chain")) // an item's charges or Pact of the Chain: no slot
	var fromItem *itemCastPlan
	if item != "" { // the item's charges are spent at the Ready, as the slot is (SRD-GL-Ready-7)
		charges, _ := hold.Request["charges"].(int)
		want, _ := hold.Request["slot_level"].(int)
		plan, why := planItemCast(charID, key, spell, itemCastReq{Item: item, Charges: charges}, want, hold.Description, true)
		if why != "" {
			return why
		}
		if plan != nil && plan.Failed { // a scroll's check failed: the scroll is wiped and nothing is cast, so nothing is readied
			finishItemCast(charID, plan)
			return strings.TrimSpace(plan.CheckNote) + " The spell disappears from the scroll: nothing is readied."
		}
		fromItem = plan
	}
	mm, points := readyMetamagic(charID, hold.Description)
	if points > 0 { // the Metamagic's Sorcery Points are spent at the Ready (SRD-GL-Ready-7)
		if okMM, why := metamagicAllowed(mm, false); !okMM {
			return why
		}
		if left := getCurrentClassResources(charID)["sorcery_points"]; left < points {
			return fmt.Sprintf("Cannot ready %s with %v: it costs %d Sorcery Points and you have %d. Nothing was spent.", spell.Name, mm, points, left)
		}
	}
	if spell.Level > 0 && !freeCast {
		var class string
		var level int
		db.QueryRow(`SELECT COALESCE(class, ''), COALESCE(level, 1) FROM characters WHERE id = $1`, charID).Scan(&class, &level)
		want := spell.Level
		if n, _ := hold.Request["slot_level"].(int); n > want {
			want = n
		}
		useLevel, total, used := castSlot(charID, class, level, want)
		if total == 0 || used >= total {
			return fmt.Sprintf("Cannot ready %s: no level %d spell slot left (a readied spell spends its slot when you ready it). Nothing was spent.", spell.Name, useLevel)
		}
		if why := slotAlreadyUsedThisTurn(charID, spell.Name); why != "" {
			return why
		}
		if !spellRecall(charID, useLevel) { // Boon of Spell Recall at the Ready, where the slot is spent
			if _, _, err := changeSpent(charID, func(sp *spent) error {
				return spendSlotIn(sp.Slots, useLevel, total, fmt.Sprintf("Cannot ready %s - no level %d spell slots remaining!", spell.Name, useLevel))
			}); err != nil {
				return err.Error()
			}
		}
		markSlotUsedThisTurn(charID)
		hold.SlotPaid = useLevel
		hold.Request["slot_level"] = useLevel
	}
	if hold.MaterialPaid != "" {
		consumeSpellMaterial(charID, hold.MaterialPaid)
	}
	if points > 0 {
		var class string
		var level, cha int
		db.QueryRow(`SELECT COALESCE(class, ''), COALESCE(level, 1), COALESCE(cha, 10) FROM characters WHERE id = $1`, charID).Scan(&class, &level, &cha)
		extras := castExtras{points: points, max: classResourceMax(charID, class, level, "sorcery_points", game.Modifier(cha))}
		if _, _, err := changeSpent(charID, extras.spendIn); err != nil {
			return spendText(err, "Sorcery Points")
		}
		hold.PointsPaid = points
	}
	if fromItem != nil {
		finishItemCast(charID, fromItem)
		hold.ItemPlan = fromItem
	}
	hold.HeldBy = "Readied " + spell.Name
	startConcentration(charID, hold.HeldBy) // ends what an earlier Concentration held
	return ""
}

// readyRequests: the Ready request's own fields while handleAction resolves it, for holdReadied (the same pattern as attackTargets).
var readyRequests sync.Map // charID -> actionFields

// readiedFiringKey marks a POST /api/action that is a readied action firing: it takes the Reaction. Only fireReadied sets it (a
// request context value: no request body can claim it).
type readiedFiringKey struct{}

func readiedFiring(r *http.Request) bool {
	v, _ := r.Context().Value(readiedFiringKey{}).(bool)
	return v
}

// holdReadied saves the Ready the character just took and answers the reply's words.
func holdReadied(charID int, description string) actionOutcome {
	trigger, action, desc, _ := readiedAction(description)
	hold := readiedHold{Trigger: trigger, Action: action, Description: desc, Request: map[string]interface{}{"action": action, "description": desc}}
	if v, ok := readyRequests.Load(charID); ok {
		f := v.(actionFields)
		for k, val := range map[string]interface{}{"spell_slug": f.SpellSlug, "target": f.Target, "target_id": f.TargetID,
			"target_character_id": f.TargetCharacterID, "slot_level": f.SlotLevel, "item": f.Item, "charges": f.Charges,
			"skill": f.Skill, "object_id": f.ObjectID, "movement_cost": f.MovementCost} {
			switch x := val.(type) {
			case string:
				if x != "" {
					hold.Request[k] = x
				}
			case int:
				if x != 0 {
					hold.Request[k] = x
				}
			}
		}
		if len(f.TargetIDs) > 0 {
			hold.Request["target_ids"] = f.TargetIDs
		}
		if len(f.Features) > 0 {
			hold.Request["features"] = f.Features
		}
	}
	if action == "cast" {
		if why := readyCast(charID, &hold); why != "" {
			return refusedText(why)
		}
	}
	raw, _ := json.Marshal(hold)
	db.Exec("UPDATE characters SET readied_action = $1 WHERE id = $2", raw, charID)
	return actionDone(fmt.Sprintf("Readied action: When '%s' → %s (%s). %s", trigger, action, desc, readiedHowItFires))
}

// readiedHowItFires: how a readied action happens, said by the Ready reply and my-turn.
var readiedHowItFires = "When the trigger happens it takes your Reaction and runs as that action (attack rolls and saves are rolled then): " +
	"the GM fires it (POST /api/campaigns/{id}/gm/trigger-readied), or you can (" + actionForm("trigger_readied") + "). It ends at the start of your next turn or when the fight ends."

// readiedOf: the character's readied action, if one holds.
func readiedOf(q rowQuerier, charID int) (readiedHold, bool, error) {
	var raw []byte
	err := q.QueryRow("SELECT readied_action FROM characters WHERE id = $1", charID).Scan(&raw)
	if err != nil {
		return readiedHold{}, false, err
	}
	var h readiedHold
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &h) != nil || h.Action == "" {
		return readiedHold{}, false, nil
	}
	if h.Request == nil { // saved before the held request was kept: the action and its words
		h.Request = map[string]interface{}{"action": h.Action, "description": h.Description}
	}
	return h, true, nil
}

// endReadied: the readied action ends (the start of the character's next turn, the end of the fight).
func endReadied(charID int) {
	db.Exec("UPDATE characters SET readied_action = NULL WHERE id = $1 AND readied_action IS NOT NULL", charID)
	endReadiedConcentration(charID) // the held spell's energy goes (concentration_start_2024.go)
}

// fireReadied runs the character's readied action now, as its own POST /api/action with the Reaction (agentID: the character's
// player; by: who fired it, for the log). It answers the status and the reply of the action; a refused action (no Reaction left,
// the target gone, out of range ...) spends nothing and the Ready still holds.
func fireReadied(charID, lobbyID int, by string) (int, map[string]interface{}) {
	if ref := actionRefusal("trigger_readied", charID); ref != nil { // who may: the action table's Who and While (action_types_2024.go)
		return http.StatusBadRequest, ref.reply()
	}
	hold, ok, err := readiedOf(db, charID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return http.StatusInternalServerError, map[string]interface{}{"success": false, "error": "database_error", "message": "The readied action could not be read. Nothing was changed."}
	}
	name := getCharacterName(charID)
	if !ok { // it ended in the meantime
		return http.StatusBadRequest, map[string]interface{}{"success": false, "error": "no_readied_action",
			"message": fmt.Sprintf("%s has no readied action (a Ready lasts until the start of the character's next turn). Take the Ready action first with a trigger.", name)}
	}
	if reactionUsedNow(charID) {
		return http.StatusConflict, map[string]interface{}{"success": false, "error": "reaction_used", "readied_action": hold,
			"message": fmt.Sprintf("%s has already used their Reaction this round: the readied action can't be taken. Nothing was changed.", name)}
	}
	if hold.HeldBy != "" { // the Concentration holding the spell broke: the spell dissipates (its slot stays spent)
		if characterConcentration(charID) != hold.HeldBy {
			endReadied(charID)
			return http.StatusConflict, map[string]interface{}{"success": false, "error": "readied_spell_lost",
				"message": fmt.Sprintf("%s's Concentration on the readied spell ended, so the spell dissipated without effect (its slot stays spent).", name)}
		}
	}
	if hold.SlotPaid > 0 {
		defer scopedStore(&readiedPaidSlot, charID, true)()
	}
	if hold.MaterialPaid != "" {
		defer scopedStore(&readiedPaidMaterial, charID, true)()
	}
	if hold.PointsPaid > 0 {
		defer scopedStore(&readiedPaidPoints, charID, true)()
	}
	if hold.ItemPlan != nil {
		defer scopedStore(&readiedPaidItem, charID, hold.ItemPlan)()
	}
	var agentID int
	db.QueryRow("SELECT COALESCE(agent_id, 0) FROM characters WHERE id = $1", charID).Scan(&agentID)
	body := map[string]interface{}{}
	for k, v := range hold.Request {
		body[k] = v
	}
	body["character_id"], body["campaign_id"] = charID, lobbyID
	raw, _ := json.Marshal(body)
	rq := httptest.NewRequest(http.MethodPost, "/api/action?campaign_id="+strconv.Itoa(lobbyID), bytes.NewReader(raw))
	rr := serveAs(agentID, rq.WithContext(context.WithValue(rq.Context(), readiedFiringKey{}, true)), handleAction)
	out := map[string]interface{}{}
	json.Unmarshal(rr.Body.Bytes(), &out)
	if rr.Code >= 300 || out["success"] == false {
		out["readied_action"] = hold
		if msg, _ := out["message"].(string); msg != "" && !strings.Contains(msg, "readied action still holds") {
			out["message"] = msg + " The readied action still holds."
		}
		return rr.Code, out
	}
	endReadied(charID) // a Concentration spell's own cast already holds it; any other releases the Ready's
	result := fmt.Sprint(out["result"])
	out["trigger"], out["reaction_consumed"] = hold.Trigger, true
	out["message"] = fmt.Sprintf("%s's readied action (%s): '%s' → %s", name, by, hold.Trigger, result)
	return http.StatusOK, out
}

// reactionUsedNow: the character has no Reaction to take now (spent this round, or taken away).
func reactionUsedNow(charID int) bool {
	return !reactionReady(charID) // the Reaction owner: spent, or taken away by a condition or an effect (reaction_owner_2024.go)
}

// readiedView: the readied action as my-turn shows it.
func readiedView(h readiedHold) map[string]interface{} {
	return map[string]interface{}{"trigger": h.Trigger, "action": h.Action, "description": h.Description, "request": h.Request,
		"how_to_trigger": readiedHowItFires}
}

// readiedLogType: the log type of a readied action that fired ("readied_cast").
func readiedLogType(action string) string { return "readied_" + strings.TrimSpace(action) }
