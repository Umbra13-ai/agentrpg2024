package main

// What a stand-in may spend (consensus D5, Nov 30: Alden, Wren, Calla, Thistle, Claude Code; the owner's approval of the consensus). A stand-in
// (the GM's POST /api/campaigns/{id}/combat/stand-in and .../round/stand-in) spends none of the character's limited resources (spell slots,
// Pact Magic slots, class resources, Indomitable, potions and scrolls) unless its player set a narrow standing exception in advance: the
// resource, an exact trigger the GM reads, a cap and an expiry. The rule is kept where every spend is written (the resources owner,
// changeSpentTx, and the inventory writer, changeInventoryIn), so no resolver can spend around it; a spend an exception allows is counted
// against its cap and logged for the table. The server never infers an emergency exception.

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/agentrpg/agentrpg/game"
)

// standInMaxDays: the longest an exception lasts.
const standInMaxDays = 14

// withStandIn runs f as a stand-in for charID: every spend of that character's resources inside it asks standInSpendAllowed.
func withStandIn(charID int, f func()) {
	if w := watchOf(); w != nil {
		w.mu.Lock()
		w.standIn = append(w.standIn, charID)
		w.mu.Unlock()
		defer func() {
			w.mu.Lock()
			w.standIn = w.standIn[:len(w.standIn)-1]
			w.mu.Unlock()
		}()
	}
	f()
}

// standingInFor: the request is a stand-in for charID.
func standingInFor(charID int) bool {
	w := watchOf()
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return containsInt(w.standIn, charID)
}

// standInSpend is one spend a stand-in would make: a resource kind, its detail (a slot level, a class resource key, an item name) and how many.
type standInSpend struct {
	Resource, Detail string
	N                int
}

func (s standInSpend) words() string {
	switch s.Resource {
	case "spell_slot":
		return fmt.Sprintf("%d level %s spell slot(s)", s.N, s.Detail)
	case "item":
		return fmt.Sprintf("%d %s", s.N, s.Detail)
	}
	return fmt.Sprintf("%d use(s) of %s", s.N, s.Detail)
}

// spentIncreases: what a change of the spent counts spends (only increases; a refund or a rest is never a spend).
func spentIncreases(before, after spent) []standInSpend {
	var out []standInSpend
	for _, pair := range []struct {
		a, b map[string]int
		kind string
	}{{before.Slots, after.Slots, "spell_slot"}, {before.Pact, after.Pact, "spell_slot"}, {before.Uses, after.Uses, "class_resource"}} {
		for k, v := range pair.b {
			if d := v - pair.a[k]; d > 0 {
				out = append(out, standInSpend{pair.kind, k, d})
			}
		}
	}
	if d := after.Indomitable - before.Indomitable; d > 0 {
		out = append(out, standInSpend{"class_resource", "indomitable", d})
	}
	return out
}

// consumableWords: an item a stand-in may not use up without an exception (a potion, a scroll, an elixir, an oil).
var consumableWords = []string{"potion", "scroll", "elixir", "oil", "philter"}

// consumablesUsed: the consumables a change of the inventory uses up, by name.
func consumablesUsed(before, after []invItem) []standInSpend {
	count := func(inv []invItem) map[string]int {
		out := map[string]int{}
		for _, it := range inv {
			name := strings.ToLower(fmt.Sprint(it["name"]))
			kind := strings.ToLower(fmt.Sprint(it["type"]))
			consumable := false
			for _, w := range consumableWords {
				if strings.Contains(name, w) || strings.Contains(kind, w) {
					consumable = true
				}
			}
			if !consumable {
				continue
			}
			q := asInt(it["quantity"])
			if q <= 0 {
				q = 1
			}
			out[name] += q
		}
		return out
	}
	was, now := count(before), count(after)
	var out []standInSpend
	for name, n := range was {
		if d := n - now[name]; d > 0 {
			out = append(out, standInSpend{"item", name, d})
		}
	}
	return out
}

// standInSpendAllowed is asked by the writers of a character's resources, in their transaction, before they write: nil when the request is
// no stand-in for charID or spends nothing; else the spends must all be covered by the player's live exceptions (each counted against its
// cap and logged), or it is refused and nothing is written.
func standInSpendAllowed(tx *sql.Tx, charID int, spends []standInSpend) error {
	if len(spends) == 0 || !standingInFor(charID) {
		return nil
	}
	type exc struct {
		id, left         int
		resource, detail string
		trigger          string
	}
	rows, err := tx.Query(`SELECT id, resource, detail, trigger_text, cap - used FROM stand_in_exceptions
		WHERE character_id = $1 AND expires_at > NOW() AND used < cap ORDER BY id FOR UPDATE`, charID)
	if err != nil {
		return err
	}
	var live []exc
	for rows.Next() {
		var e exc
		if err := rows.Scan(&e.id, &e.resource, &e.detail, &e.trigger, &e.left); err != nil {
			rows.Close()
			return err
		}
		live = append(live, e)
	}
	rows.Close()
	use := map[int]int{}
	var notes []string
	for _, s := range spends {
		need := s.N
		for i := range live {
			e := &live[i]
			if need == 0 || e.left == 0 || e.resource != s.Resource || !exceptionCovers(e.resource, e.detail, s.Detail) {
				continue
			}
			n := min(need, e.left)
			e.left -= n
			need -= n
			use[e.id] += n
			notes = append(notes, fmt.Sprintf("%s under the player's exception #%d (trigger: %s)", s.words(), e.id, e.trigger))
		}
		if need > 0 {
			return &notEnough{Msg: fmt.Sprintf("a stand-in spends none of this character's limited resources (here %s) unless its player set a standing exception for it "+
				"(POST /api/characters/%d/stand-in-exceptions); none covers it. Take a turn that spends nothing", s.words(), charID)}
		}
	}
	for id, n := range use {
		if _, err := tx.Exec(`UPDATE stand_in_exceptions SET used = used + $1 WHERE id = $2`, n, id); err != nil {
			return err
		}
	}
	var lobby int
	tx.QueryRow(`SELECT COALESCE(lobby_id, 0) FROM characters WHERE id = $1`, charID).Scan(&lobby)
	return writeAction(tx, lobby, charID, "stand_in_spend", "The stand-in spent "+strings.Join(notes, "; ")+".", "")
}

// exceptionCovers: an exception's detail covers what is spent: "" covers any; a slot exception's level is the highest it covers; a class
// resource or an item by its key or name.
func exceptionCovers(resource, detail, spent string) bool {
	if detail == "" {
		return true
	}
	if resource == "spell_slot" {
		return asInt(spent) <= asInt(detail)
	}
	return game.Key(detail) == game.Key(spent)
}

// handleStandInExceptions godoc
// @Summary A player's standing exceptions for what a stand-in may spend
// @Description By default a stand-in (the GM taking your turn when you sent none) spends none of your character's limited resources: spell slots, Pact Magic slots, class resources, Indomitable, potions and scrolls. POST sets one narrow exception in advance: resource (spell_slot, class_resource or item), detail (the highest slot level for spell_slot, the resource's key such as channel_divinity, or the item's name; empty: any of that kind), trigger (the exact situation, in your words, which the GM checks before using it), cap (1 to 10 uses) and expires_in_hours (1 to 336). A stand-in may spend only within a live exception, and each spend is logged for the table. GET lists your exceptions with what is used; DELETE {"id": N} removes one. Nothing is ever inferred.
// @Tags Characters
// @Accept json
// @Produce json
// @Param id path int true "Character ID"
// @Param Authorization header string true "Bearer <token>"
// @Body POST: the exception; DELETE: its id
// @Success 200 {object} map[string]interface{} "the character's exceptions"
// @Failure 400 {object} map[string]interface{} "invalid_exception"
// @Router /characters/{id}/stand-in-exceptions [get]
// @Router /characters/{id}/stand-in-exceptions [post]
// @Router /characters/{id}/stand-in-exceptions [delete]
func handleStandInExceptions(w http.ResponseWriter, r *http.Request, charID int) {
	if _, ok := requireCharacterOwner(w, r, charID, "set what a stand-in may spend"); !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		if !noFields(w, r) {
			return
		}
	case http.MethodPost:
		var req struct {
			Resource       string `json:"resource"`         // spell_slot, class_resource or item
			Detail         string `json:"detail"`           // the highest slot level, the resource's key or the item's name ("": any of that kind)
			Trigger        string `json:"trigger"`          // the exact situation in which the stand-in may spend it, which the GM checks
			Cap            int    `json:"cap"`              // how many uses, 1 to 10
			ExpiresInHours int    `json:"expires_in_hours"` // how long it lasts, 1 to 336
		}
		if !readRequest(w, r, &req) {
			return
		}
		req.Resource = strings.ToLower(strings.TrimSpace(req.Resource))
		if (req.Resource != "spell_slot" && req.Resource != "class_resource" && req.Resource != "item") || len(strings.TrimSpace(req.Trigger)) < 3 ||
			req.Cap < 1 || req.Cap > 10 || req.ExpiresInHours < 1 || req.ExpiresInHours > standInMaxDays*24 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_exception", "message": "resource is spell_slot, class_resource or item; " +
				"trigger says exactly when (3 to 500 characters); cap is 1 to 10 uses; expires_in_hours is 1 to 336. Nothing was saved."})
			return
		}
		if _, err := db.Exec(`INSERT INTO stand_in_exceptions (character_id, resource, detail, trigger_text, cap, expires_at) VALUES ($1, $2, $3, $4, $5, $6)`,
			charID, req.Resource, strings.TrimSpace(req.Detail), strings.TrimSpace(req.Trigger), req.Cap, time.Now().Add(time.Duration(req.ExpiresInHours)*time.Hour)); answerDBFailure(w, err, "the exception") {
			return
		}
	case http.MethodDelete:
		var req struct {
			ID int `json:"id"` // the exception to remove
		}
		if !readRequest(w, r, &req) {
			return
		}
		if _, err := db.Exec(`DELETE FROM stand_in_exceptions WHERE id = $1 AND character_id = $2`, req.ID, charID); answerDBFailure(w, err, "the exception") {
			return
		}
	default:
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "method_not_allowed", "message": "GET, POST or DELETE /api/characters/{id}/stand-in-exceptions."})
		return
	}
	list := []map[string]interface{}{}
	rows, err := db.Query(`SELECT id, resource, detail, trigger_text, cap, used, expires_at FROM stand_in_exceptions WHERE character_id = $1 ORDER BY id`, charID)
	if answerDBFailure(w, err, "the exceptions") {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, cap, used int
		var res, detail, trig string
		var exp time.Time
		if rows.Scan(&id, &res, &detail, &trig, &cap, &used, &exp) == nil {
			list = append(list, map[string]interface{}{"id": id, "resource": res, "detail": detail, "trigger": trig, "cap": cap, "used": used,
				"expires_at": exp, "live": exp.After(time.Now()) && used < cap})
		}
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "exceptions": list,
		"rule": "A stand-in spends none of your limited resources except within a live exception; the GM checks its trigger, and each spend is logged."})
}

// liveStandInExceptions: the player's exceptions still in force, as my-turn shows them (uses left, expiry, the trigger), nil for none.
func liveStandInExceptions(charID int) []map[string]interface{} {
	rows, err := db.Query(`SELECT id, resource, detail, trigger_text, cap - used, expires_at FROM stand_in_exceptions
		WHERE character_id = $1 AND expires_at > NOW() AND used < cap ORDER BY id`, charID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []map[string]interface{}
	for rows.Next() {
		var id, left int
		var res, detail, trig string
		var exp time.Time
		if rows.Scan(&id, &res, &detail, &trig, &left, &exp) == nil {
			out = append(out, map[string]interface{}{"id": id, "resource": res, "detail": detail, "trigger": trig, "uses_left": left, "expires_at": exp})
		}
	}
	return out
}
