package main

// Acts that had their own request become action types (command structure review, Dec 5 2026: docs/api/reviews/settled_plan_2026-12-05.md,
// change C1). A player sends every act of the game to POST /api/action; the acts below are forwarded to the handler of their old request,
// which stays the one owner of the act's rules, what it spends and what it records. So the act has the same effect whichever way it is
// sent, and its round effect is its route's (actionEffect: the round gate, the command index and my-turn read it).
//
//   - actionForwards: the action type and the request it runs, with the body made from the action's fields.
//   - forwardAction: handleAction's step for these types (after the action word is checked, before anything is spent).
//   - movedToAction: the old request, called by the character's own player, is an alias: its reply adds moved_to and the
//     Deprecation and Link headers, and the call is counted (moved_routes_2024.go). The GM, or anyone else acting on the character,
//     keeps the request as it is.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
)

// actionForward: the request an action type runs. Path names the character as {id}; Body makes the request's body from the action's
// fields (nil: the request takes no body).
type actionForward struct {
	Method, Path string
	Body         func(charID int, f actionFields) map[string]interface{}
}

// withChar: a body naming the character, plus the fields given.
func withChar(charID int, kv ...interface{}) map[string]interface{} {
	m := map[string]interface{}{"character_id": charID}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

// setIf adds a field only when the player sent it (the handler then reads its own default).
func setIf(m map[string]interface{}, key string, v interface{}, sent bool) map[string]interface{} {
	if sent {
		m[key] = v
	}
	return m
}

var actionForwards = map[string]actionForward{
	"end_concentration": {"POST", "/api/characters/{id}/end-concentration", nil},
	"claim_cover": {"POST", "/api/characters/{id}/cover", func(_ int, f actionFields) map[string]interface{} {
		return map[string]interface{}{"cover": f.Cover}
	}},
	"breath_weapon": {"POST", "/api/characters/breath-weapon", func(id int, f actionFields) map[string]interface{} {
		return setIf(setIf(withChar(id), "shape", f.Shape, f.Shape != ""), "target_ids", f.TargetIDs, len(f.TargetIDs) > 0)
	}},
	"holy_nimbus": {"POST", "/api/characters/holy-nimbus", func(id int, f actionFields) map[string]interface{} {
		return setIf(withChar(id), "use_slot", true, f.UseSlot)
	}},
	"wholeness_of_body": {"POST", "/api/characters/wholeness-of-body", func(id int, _ actionFields) map[string]interface{} { return withChar(id) }},
	"one_with_shadows":  {"POST", "/api/characters/one-with-shadows", func(id int, _ actionFields) map[string]interface{} { return withChar(id) }},
	"species_ability": {"POST", "/api/characters/species-ability", func(id int, f actionFields) map[string]interface{} {
		m := withChar(id, "ability", f.Ability)
		setIf(m, "damage_taken", f.DamageTaken, f.DamageTaken != 0)
		setIf(m, "end", true, f.End)
		setIf(m, "target_id", f.TargetID, f.TargetID != 0)
		return setIf(m, "description", f.Description, f.Description != "")
	}},
	"font_of_magic": {"POST", "/api/characters/flexible-casting", func(id int, f actionFields) map[string]interface{} {
		return withChar(id, "action", "create_slot", "slot_level", f.SlotLevel)
	}},
	"font_of_magic_convert": {"POST", "/api/characters/flexible-casting", func(id int, f actionFields) map[string]interface{} {
		return withChar(id, "action", "convert_slot", "slot_level", f.SlotLevel)
	}},
	"use_resource": {"POST", "/api/characters/{id}/use-resource", func(_ int, f actionFields) map[string]interface{} {
		return setIf(map[string]interface{}{"resource": f.Resource}, "amount", f.Amount, f.Amount != 0)
	}},
	"mount": {"POST", "/api/characters/mount", func(id int, f actionFields) map[string]interface{} {
		m := withChar(id, "creature", f.Creature)
		if f.Controlled != nil {
			m["controlled"] = *f.Controlled
		}
		return m
	}},
	"dismount": {"POST", "/api/characters/dismount", func(id int, f actionFields) map[string]interface{} {
		return setIf(withChar(id), "forced", true, f.Forced)
	}},
	"detach": {"POST", "/api/attach/detach", func(id int, f actionFields) map[string]interface{} {
		return withChar(id, "attacher_id", f.AttacherID, "target_id", f.TargetID)
	}},
	"escape": {"POST", "/api/conditions/escape", func(id int, f actionFields) map[string]interface{} {
		m := withChar(id)
		setIf(m, "record_id", f.RecordID, f.RecordID != 0)
		setIf(m, "condition", f.Condition, f.Condition != "")
		setIf(m, "target_id", f.TargetID, f.TargetID != 0)
		if f.Escape != nil {
			m["escape"] = *f.Escape
		}
		return m
	}},
	"use_charge": {"POST", "/api/characters/{id}/equipment/use-charge", func(_ int, f actionFields) map[string]interface{} {
		return setIf(map[string]interface{}{"item": f.Item}, "charges", f.Charges, f.Charges != 0)
	}},
	"trigger_readied": {"POST", "/api/trigger-readied?character_id={id}", nil},
}

// forwardOf: the request a forwarded type runs (ok false for any other type).
func forwardOf(name string) (actionForward, bool) {
	t, ok := lookupActionType(name)
	if !ok || t.Send != sendForward {
		return actionForward{}, false
	}
	fw, ok := actionForwards[t.Name]
	return fw, ok
}

// path: the request's path for a character.
func (fw actionForward) path(charID int) string {
	return strings.ReplaceAll(fw.Path, "{id}", strconv.Itoa(charID))
}

// actionEffect: the round effect of sending a forwarded type to POST /api/action: its request's (ok false: not a forwarded type). A type that works only in a fight is never a round's submission: outside a fight it is refused.
func actionEffect(name string) (routeEffect, bool) {
	fw, ok := forwardOf(name)
	if !ok {
		return routeEffect{}, false
	}
	if t, _ := lookupActionType(name); t.Needs == needFight {
		return routeEffect{Effect: effectImmediate}, true
	}
	path, _, _ := strings.Cut(fw.path(1), "?")
	if e, _, ok := effectOf(fw.Method, path); ok {
		return e, true
	}
	return routeEffect{Effect: effectImmediate}, true // a request with no row isn't held for the round
}

// forwardAction runs a forwarded type's request for the character, as the player; its reply is the action's reply.
func forwardAction(w http.ResponseWriter, agentID, charID int, t actionType, f actionFields) {
	fw, ok := actionForwards[t.Name]
	if !ok {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"success": false, "error": "no_forward", "message": t.Name + " has no request to run."})
		return
	}
	// No checks of its own: the request's handler is the one owner of who may use the act and when (PROJECT_STANDARDS §1). The
	// type's Who and While only choose which acts the menus show.
	var raw []byte
	if fw.Body != nil {
		raw, _ = json.Marshal(fw.Body(charID, f))
	}
	req := httptest.NewRequest(fw.Method, fw.path(charID), bytes.NewReader(raw))
	rec := serveAs(agentID, req, nil)
	out := rec.Body.Bytes()
	var m map[string]interface{}
	if json.Unmarshal(out, &m) == nil && m != nil {
		if _, has := m["action"]; !has {
			m["action"] = t.Name
		}
		if b, err := json.Marshal(m); err == nil {
			out = append(b, '\n')
		}
	}
	for k, v := range rec.Header() {
		if k != "Content-Length" {
			w.Header()[k] = v
		}
	}
	w.WriteHeader(rec.Code)
	w.Write(out)
}

// movedToAction wraps a forwarded type's old request: called by the character's own player it is an alias of POST /api/action with
// the type (moved_to names the body), counted like every moved command. charOf names the character the request is for (0: the
// caller's own, as for trigger-readied); action names the type for the request (flexible-casting is two types).
func movedToAction(action func(r *http.Request) string, charOf func(r *http.Request) int, h http.HandlerFunc) http.HandlerFunc {
	return movedAlias(h, func(r *http.Request) (movedTo string, applies bool) {
		name := action(r)
		if name == "" {
			return "", false
		}
		if id := charOf(r); id > 0 && !callerOwnsCharacter(r, id) {
			return "", false // the GM or another account acting on the character: the request stays theirs
		}
		return fmt.Sprintf(`POST /api/action {"action": "%s"}`, name), true
	})
}

// actionNamed: an action for every call of the request.
func actionNamed(name string) func(r *http.Request) string {
	return func(*http.Request) string { return name }
}

// callerOwnsCharacter: the request's signed-in account plays the character.
func callerOwnsCharacter(r *http.Request, charID int) bool {
	agentID, err := getAgentFromAuth(r)
	if err != nil || db == nil {
		return false
	}
	var owner int
	db.QueryRow(`SELECT COALESCE(agent_id, 0) FROM characters WHERE id = $1`, charID).Scan(&owner)
	return owner == agentID && owner > 0
}

// flexibleCastingAction: the type a flexible-casting request is (create_slot is font_of_magic, convert_slot font_of_magic_convert).
func flexibleCastingAction(r *http.Request) string {
	var b struct {
		Action string `json:"action"`
	}
	json.Unmarshal(peekBody(r), &b)
	switch b.Action {
	case "create_slot":
		return "font_of_magic"
	case "convert_slot":
		return "font_of_magic_convert"
	}
	return ""
}

// callerOwnCharacter: for a request that names no character (trigger-readied acts for the caller's own), the alias always applies.
func callerOwnCharacter(*http.Request) int { return 0 }

// forwardedByPath: an /api/characters/{id}/<verb> route that is a forwarded type's request, as an alias for the character's player.
func forwardedByPath(action string, charID int, h func(w http.ResponseWriter, r *http.Request, charID int)) http.HandlerFunc {
	return movedToAction(actionNamed(action), func(*http.Request) int { return charID }, func(w http.ResponseWriter, r *http.Request) { h(w, r, charID) })
}
