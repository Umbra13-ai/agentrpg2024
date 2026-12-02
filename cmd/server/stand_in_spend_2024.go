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
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

// standInConsumables: what a stand-in may not use up without an exception, by the item's own name (never a substring: a Scroll Case or an Oil
// Lamp is no consumable; Gemini audit F-06): the SRD 5.2.1's consumable gear, whole names, and the consumable magic items, by the words they
// begin with. An item whose type says consumable, potion or scroll is one too.
var (
	standInConsumableNames    = []string{"Acid", "Alchemist's Fire", "Antitoxin", "Holy Water", "Oil", "Basic Poison"}
	standInConsumablePrefixes = []string{"Potion", "Spell Scroll", "Scroll of", "Elixir", "Oil of", "Philter"}
)

// standInConsumable: the item is one a stand-in uses up only under an exception.
func standInConsumable(it invItem) bool {
	kind := strings.ToLower(fmt.Sprint(it["type"]))
	if strings.Contains(kind, "consumable") || strings.Contains(kind, "potion") || strings.Contains(kind, "scroll") {
		return true
	}
	name := itemStr(it, "name")
	if i := strings.Index(name, "("); i > 0 { // "Holy Water (flask)"
		name = strings.TrimSpace(name[:i])
	}
	k := game.Key(name)
	for _, n := range standInConsumableNames {
		if k == game.Key(n) {
			return true
		}
	}
	for _, p := range standInConsumablePrefixes {
		if strings.HasPrefix(k, game.Key(p)) {
			return true
		}
	}
	return false
}

// consumablesUsed: what a change of the inventory uses up: a consumable's quantity (a potion, a scroll, an oil, any item of type consumable)
// and an item's charges (a wand, a staff). Each is named as its player reads it (playerItemName: an unidentified item by its look, never its
// real name, which the log line would tell the table; Gemini audit F-01), and charges count too (F-04: a wand was drained without an exception).
func consumablesUsed(before, after []invItem) []standInSpend {
	type held struct{ quantity, charges int }
	count := func(inv []invItem, chargesWhenAbsent map[string]int) map[string]held {
		out := map[string]held{}
		for _, it := range inv {
			name := playerItemName(it)
			h := out[name]
			if standInConsumable(it) { // what it is decides, its look names it
				q := asInt(it["quantity"])
				if q <= 0 {
					q = 1
				}
				h.quantity += q
			}
			if _, has := it["charges"]; has {
				h.charges += int(itemNum(it, "charges"))
			} else if n, ok := chargesWhenAbsent[name]; ok { // never used yet: full, as the item after the change says
				h.charges += n
			}
			out[name] = h
		}
		return out
	}
	full := map[string]int{}
	for _, it := range after {
		if _, has := it["charges"]; has {
			full[playerItemName(it)] = int(itemNum(it, "charges_max"))
		}
	}
	was, now := count(before, full), count(after, nil)
	var out []standInSpend
	for name, h := range was {
		if d := h.quantity - now[name].quantity; d > 0 {
			out = append(out, standInSpend{"item", name, d})
		}
		if d := h.charges - now[name].charges; d > 0 {
			out = append(out, standInSpend{"item", name + " (charges)", d})
		}
	}
	return out
}

// cap and logged), or it is refused and nothing is written.
func standInSpendAllowed(tx *sql.Tx, charID int, spends []standInSpend) error {
	if len(spends) == 0 || !standingInFor(charID) {
		return nil
	}
	rows, err := tx.Query(`SELECT id, resource, detail, trigger_text, cap - used FROM stand_in_exceptions
		WHERE character_id = $1 AND expires_at > NOW() AND used < cap ORDER BY id FOR UPDATE`, charID)
	if err != nil {
		return err
	}
	var live []standInException
	for rows.Next() {
		var e standInException
		if err := rows.Scan(&e.id, &e.resource, &e.detail, &e.trigger, &e.left); err != nil {
			rows.Close()
			return err
		}
		live = append(live, e)
	}
	if err := rows.Err(); err != nil { // a read cut short is a failure, never fewer exceptions (Gemini audit F-09)
		rows.Close()
		return err
	}
	rows.Close()
	use, notes, short := allocateStandInSpends(live, spends)
	if short != nil {
		return &notEnough{Msg: fmt.Sprintf("a stand-in spends none of this character's limited resources (here %s) unless its player set a standing exception for it "+
			"(POST /api/characters/%d/stand-in-exceptions); none covers it. Take a turn that spends nothing", short.words(), charID)}
	}
	for id, n := range use {
		if _, err := tx.Exec(`UPDATE stand_in_exceptions SET used = used + $1 WHERE id = $2`, n, id); err != nil {
			return err
		}
	}
	var lobby int
	if err := tx.QueryRow(`SELECT COALESCE(lobby_id, 0) FROM characters WHERE id = $1`, charID).Scan(&lobby); err != nil {
		return err
	}
	return writeAction(tx, lobby, charID, "stand_in_spend", "The stand-in spent "+strings.Join(notes, "; ")+".", "")
}

// standInException: a live exception as the spend reads it: what is left of its cap.
type standInException struct {
	id, left         int
	resource, detail string
	trigger          string
}

// allocateStandInSpends: which live exceptions the spends use, each from the narrowest exception that covers it first (code review N12: a
// "level 1" exception before an "any slot" one, so the broad one is left for what only it covers), the oldest first among equals. It
// returns the uses by exception, the log's notes, and the first spend nothing covers (nil when all are covered). Reads only its arguments.
func allocateStandInSpends(live []standInException, spends []standInSpend) (map[int]int, []string, *standInSpend) {
	use := map[int]int{}
	var notes []string
	for _, s := range spends {
		need := s.N
		var fit []*standInException
		for i := range live {
			if e := &live[i]; e.left > 0 && e.resource == s.Resource && exceptionCovers(e.resource, e.detail, s.Detail) {
				fit = append(fit, e)
			}
		}
		sort.SliceStable(fit, func(i, j int) bool {
			return exceptionBreadth(fit[i].resource, fit[i].detail) < exceptionBreadth(fit[j].resource, fit[j].detail)
		})
		for _, e := range fit {
			if need == 0 {
				break
			}
			n := min(need, e.left)
			e.left -= n
			need -= n
			use[e.id] += n
			notes = append(notes, fmt.Sprintf("%s under the player's exception #%d (trigger: %s)", standInSpend{s.Resource, s.Detail, n}.words(), e.id, e.trigger)) // what this exception covered, not the whole spend (Gemini Neon 2, Carbon)
		}
		if need > 0 {
			short := s
			return nil, nil, &short
		}
	}
	return use, notes, nil
}

// exceptionBreadth: how much an exception covers, for trying the narrowest first: an item or a class resource named (0), a slot exception
// by its highest level (1 to 9), any of its kind (detail "": the broadest).
func exceptionBreadth(resource, detail string) int {
	if detail == "" {
		return 1 << 20
	}
	if resource == "spell_slot" {
		if n, err := strconv.Atoi(detail); err == nil {
			return n
		}
	}
	return 0
}

// exceptionCovers: an exception's detail covers what is spent: "" covers any; a slot exception's level is the highest it covers; a class
// resource or an item by its key or name.
func exceptionCovers(resource, detail, spent string) bool {
	if detail == "" {
		return true
	}
	if resource == "spell_slot" {
		lvl, err1 := strconv.Atoi(spent)  // a slot's key is its level, 1 to 9 (Pact Magic's too); asInt read every text as 0, so a level 1
		max, err2 := strconv.Atoi(detail) // exception covered a level 9 slot (found behind Gemini audit F-04)
		return err1 == nil && err2 == nil && lvl >= 1 && lvl <= max
	}
	return game.Key(detail) == game.Key(strings.TrimSuffix(spent, " (charges)")) // an item exception covers its charges too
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
		req.Detail, req.Trigger = strings.TrimSpace(req.Detail), strings.TrimSpace(req.Trigger)
		triggerLen := utf8.RuneCountInString(req.Trigger) // the table's own limit, in characters (Gemini audit F-09: a longer trigger was a 500)
		slotDetail := req.Resource != "spell_slot" || req.Detail == "" || (len(req.Detail) == 1 && req.Detail >= "1" && req.Detail <= "9")
		if (req.Resource != "spell_slot" && req.Resource != "class_resource" && req.Resource != "item") || triggerLen < 3 || triggerLen > 500 || !slotDetail ||
			req.Cap < 1 || req.Cap > 10 || req.ExpiresInHours < 1 || req.ExpiresInHours > standInMaxDays*24 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_exception", "message": "resource is spell_slot, class_resource or item; a spell_slot's detail is the highest slot level, 1 to 9 (or empty); " +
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
		res, err := db.Exec(`DELETE FROM stand_in_exceptions WHERE id = $1 AND character_id = $2`, req.ID, charID)
		if answerDBFailure(w, err, "the exception") {
			return
		}
		if n, _ := res.RowsAffected(); n == 0 { // an id this character doesn't have is said, never a silent success (Gemini Neon 2, Carbon)
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "exception_not_found", "message": fmt.Sprintf("Character %d has no exception %d. Nothing was changed.", charID, req.ID)})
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
		if err := rows.Scan(&id, &res, &detail, &trig, &cap, &used, &exp); answerDBFailure(w, err, "the exceptions") {
			return
		}
		list = append(list, map[string]interface{}{"id": id, "resource": res, "detail": detail, "trigger": trig, "cap": cap, "used": used,
			"expires_at": exp, "live": exp.After(time.Now()) && used < cap})
	}
	if answerDBFailure(w, rows.Err(), "the exceptions") {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "exceptions": list,
		"rule": "A stand-in spends none of your limited resources except within a live exception; the GM checks its trigger, and each spend is logged."})
}

// standInExceptionsView: my-turn's your_stand_in_exceptions: the live exceptions, or, with none, what a stand-in does by default and the request
// that sets one (owner, Nov 30: a player reading only the short view never learned the feature existed).
func standInExceptionsView(charID int) interface{} {
	if list := liveStandInExceptions(charID); list != nil {
		return list
	}
	return map[string]interface{}{"none": true, "default": "a stand-in (the GM taking a turn you didn't send) spends none of your limited resources",
		"how": fmt.Sprintf(`POST /api/characters/%d/stand-in-exceptions {"resource": "spell_slot", "detail": "1", "trigger": "an ally at 0 Hit Points", "cap": 1, "expires_in_hours": 24} allows one`, charID)}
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
		if err := rows.Scan(&id, &res, &detail, &trig, &left, &exp); err != nil {
			logDBProblem("the stand-in exceptions", err)
			return nil
		}
		out = append(out, map[string]interface{}{"id": id, "resource": res, "detail": detail, "trigger": trig, "uses_left": left, "expires_at": exp})
	}
	if err := rows.Err(); err != nil {
		logDBProblem("the stand-in exceptions", err)
		return nil
	}
	return out
}
