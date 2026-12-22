package main

// Handing an item to an ally (survey step 5, Dec 10; the admin agent: interact already covers "hand an item to an ally", the gap was that the GM
// then had to give the item by hand). An interact that names the item and the ally moves it when the action is applied:
//
//	{"action": "interact", "description": "I hand Mara the rope", "item": "rope", "target_character_id": 7, "amount": 1}
//
// It is applied when it is taken, or, with the turn schedule outside a fight, when the GM resolves the round's submission; a GM who
// rules otherwise (round/resolve with a ruling) moves nothing. The item leaves the giver's inventory and goes into the ally's the way
// a drop and a pick-up do (dropToGround, pickUpFromGround: each locked; an attunement to it ends), and the log says both. If the ally
// can't carry it (more than it can drag), it stays on the ground where the ally can pick it up later, and the reply says so.

import (
	"database/sql"
	"fmt"
	"strings"
)

// interactHandOver hands the item an interact names to the ally it names (handed false: the interact names no item or no ally, and is
// the GM's to rule on as before).
func interactHandOver(charID int, description string) (actionOutcome, bool) {
	v, _ := castItems.Load(charID)
	req, _ := v.(itemCastReq)
	to := req.Target
	if req.Item == "" || to <= 0 || to == charID {
		return actionOutcome{}, false
	}
	var lobby, toLobby sql.NullInt64
	var toName string
	var dead bool
	db.QueryRow(`SELECT lobby_id FROM characters WHERE id = $1`, charID).Scan(&lobby)
	if db.QueryRow(`SELECT lobby_id, name, COALESCE(is_dead, false) FROM characters WHERE id = $1`, to).Scan(&toLobby, &toName, &dead) != nil ||
		!lobby.Valid || !toLobby.Valid || lobby.Int64 != toLobby.Int64 {
		return refusedText(fmt.Sprintf("Cannot hand %q over: character %d isn't in your campaign (target_character_id names a party member). Nothing was moved.", req.Item, to)), true
	}
	if dead {
		return refusedText(fmt.Sprintf("Cannot hand %q to %s: %s is dead. Nothing was moved.", req.Item, toName, toName)), true
	}
	drop, code := dropToGround(charID, req.Item, req.Amount, "handed to "+toName, dropOwn)
	if code != "" {
		why := map[string]string{"item_is_lost": "it is in a lost bag", "take_off_your_armor_first": "take the armor off first",
			"not_enough_in_stack": "you don't have that many"}[code]
		if why == "" {
			why = "it isn't in your inventory (" + code + ")"
		}
		return refusedText(fmt.Sprintf("Cannot hand %q to %s: %s. Nothing was moved.", req.Item, toName, why)), true
	}
	what := drop.Name
	if drop.Quantity > 1 {
		what = fmt.Sprintf("%d x %s", drop.Quantity, drop.Name)
	}
	note := ""
	if drop.Attunement != "" {
		note = " " + drop.Attunement
	}
	if _, code := pickUpFromGround(to, drop.DroppedID); code != "" {
		return actionDone(fmt.Sprintf("You hand %s to %s, but %s can't take it (%s): it is on the ground, where %s can pick it up later (POST /api/characters/%d/equipment/pick-up {\"dropped_id\": %d}).%s",
			what, toName, toName, code, toName, to, drop.DroppedID, note)), true
	}
	mergeHandedStack(to, drop.Name)
	return actionDone(fmt.Sprintf("You hand %s to %s: it is now in %s's pack.%s", what, toName, toName, note)), true
}

// mergeHandedStack joins a stack just handed over to the same stack the ally already carried (five Rations and two more are seven, not
// two entries): only items alike in every field but their id and quantity, so nothing with charges, an identity or contents merges.
func mergeHandedStack(charID int, name string) {
	same := func(a, b invItem) bool {
		if len(a) != len(b) {
			return false
		}
		for k, v := range a {
			if k == "id" || k == "quantity" {
				continue
			}
			if w, ok := b[k]; !ok || fmt.Sprint(v) != fmt.Sprint(w) {
				return false
			}
		}
		return true
	}
	editInventory(charID, func(inv []invItem) []invItem {
		last := -1
		for i, it := range inv {
			if strings.EqualFold(itemStr(it, "name"), name) {
				last = i
			}
		}
		if last < 0 || isContainer(inv[last]) {
			return nil
		}
		for i, it := range inv[:last] {
			if strings.EqualFold(itemStr(it, "name"), name) && !isContainer(it) && same(it, inv[last]) {
				inv[i]["quantity"] = float64(itemQty(it) + itemQty(inv[last]))
				return append(inv[:last], inv[last+1:]...)
			}
		}
		return nil
	})
}
