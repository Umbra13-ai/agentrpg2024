package main

// A rest told in a narration, applied with it (I-THISTLE-20: a Long Rest the GM narrated never reached the sheets; Calla, Dec 5 item 1:
// a quiet night took hours of real time, one declare, ruling and pass_time a watch). POST /api/campaigns/{id}/gm/narrate {"rest": "long"} passes the rest
// on the story clock once for the party and gives every character present its benefits, through the one rest owner (handleRest, run as the
// GM's own request for each character), and a Long Rest eats one ration each (item 5). The GM's round_wrap files a narration under the
// round it closes (I-ALDEN-13).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"time"
)

// campaignInFight: the campaign has a fight under way.
func campaignInFight(lobby int) bool {
	var active bool
	db.QueryRow(`SELECT COALESCE(active, false) FROM combat_state WHERE lobby_id = $1`, lobby).Scan(&active)
	return active
}

// restWords: a narration that tells of a rest (its reply then reminds the GM a narration alone changes no sheet).
var narratedRestWords = regexp.MustCompile(`(?i)\b(long rest|short rest|sleep(s|ing)? through the night|night passes|slept|make camp|bed down|take their rest)\b`)

func mentionsRest(text string) bool { return narratedRestWords.MatchString(text) }

// narratedMealWords: a narration that tells of a meal eaten ("ate her evening ration", "eats a ration", "they share a meal").
var narratedMealWords = regexp.MustCompile(`(?i)\b(eat|eats|ate|eaten|eating|share|shares|shared)\b[^.!?]{0,40}\b(rations?|meal|supper|dinner|breakfast)\b`)

// mentionsMeal: the narration tells of a meal (Calla, Dec 6: a declared meal left the rations unchanged).
func mentionsMeal(text string) bool { return narratedMealWords.MatchString(text) }

// mealTip: the one rule for rations, said where a narration tells of a meal: the day's ration is eaten by the Long Rest the GM applies
// (narratedRest), one each; a meal in the story deducts nothing by itself, so it is never counted twice and never fixed by hand.
const mealTip = "Rations: a character eats one a day, deducted by the Long Rest you apply (\"rest\": \"long\"). A meal told in the story deducts nothing by itself, so nothing was deducted now; don't remove rations by hand for it."

// narratedRest applies a rest of this kind to the characters named, else to every living character of the campaign: each as the GM's own
// rest request (handleRest, combat_handlers.go: the story clock passes once for the party, the too-soon check is the GM's ruling), then
// one ration for a Long Rest. It returns each character's outcome.
func narratedRest(r *http.Request, lobby int, kind string, ids []int) map[string]interface{} {
	if len(ids) == 0 {
		rows, err := db.Query(`SELECT id FROM characters WHERE lobby_id = $1 AND NOT COALESCE(is_dead, false) ORDER BY id`, lobby)
		if err == nil {
			for rows.Next() {
				var id int
				if rows.Scan(&id) == nil {
					ids = append(ids, id)
				}
			}
			rows.Close()
		}
	}
	out := []map[string]interface{}{}
	for _, id := range ids {
		var name string
		var in int
		if db.QueryRow(`SELECT name, COALESCE(lobby_id, 0) FROM characters WHERE id = $1`, id).Scan(&name, &in) != nil || in != lobby {
			out = append(out, map[string]interface{}{"character_id": id, "applied": false, "message": "Not a character of this campaign: skipped."})
			continue
		}
		body, _ := json.Marshal(map[string]interface{}{"type": kind})
		rec := httptest.NewRecorder()
		rq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/characters/%d/rest", id), bytes.NewReader(body)).WithContext(r.Context())
		rq.Header = r.Header.Clone()
		if kind == "short" {
			handleShortRest(rec, rq, id)
		} else {
			handleRest(rec, rq, id)
		}
		var res map[string]interface{}
		json.Unmarshal(rec.Body.Bytes(), &res)
		one := map[string]interface{}{"character_id": id, "name": name, "applied": rec.Code == http.StatusOK}
		if msg, _ := res["message"].(string); msg != "" {
			one["message"] = msg
		}
		if rec.Code != http.StatusOK {
			one["error"] = res["error"]
		}
		if kind == "long" && rec.Code == http.StatusOK { // the Long Rest itself ate the ration (longRestRation)
			one["ration"] = res["ration"]
			if n, ok := res["rules_note"]; ok { // a second Long Rest within 16 hours, applied as the GM's ruling (Dec 8)
				one["rules_note"] = n
			}
		}
		out = append(out, one)
	}
	return map[string]interface{}{"kind": kind, "characters": out}
}

// longRestRation: a Long Rest eats one ration (Calla, Dec 5 item 5; one rule: a meal told in the story eats none). Every finished Long Rest
// calls it (handleRest), so the narration's rest, the GM's rest request and a player's own all eat the day's food. It answers the line said.
func longRestRation(charID int) string {
	if tableRule(lobbyOfChar(charID), "food_and_water") == "assumed" { // the GM's table rule: food isn't tracked, so no ration is eaten
		return "Food and water are assumed at this table: no ration was used."
	}
	if consumeInventoryItem(charID, "Rations", "Ration") {
		return fmt.Sprintf("Ate one ration (%d left).", rationsLeft(charID))
	}
	return "No rations carried: the GM says what " + getCharacterName(charID) + " ate."
}

// rationsLeft: how many rations a character carries (not in a lost bag).
func rationsLeft(charID int) int {
	inv := inventoryOf(charID)
	lost := lostChecker(inv)
	n := 0
	for _, it := range inv {
		name := strings.ToLower(strings.TrimSpace(fmt.Sprint(it["name"])))
		if !lost(it) && (name == "rations" || name == "ration" || strings.HasPrefix(name, "rations (")) {
			n += itemQty(it)
		}
	}
	return n
}

// rationLine: the player's open item when its food runs short (Calla, Dec 5 item 5), "" otherwise. Only a character who carries rations.
func rationLine(charID int) string {
	if n := rationsLeft(charID); n == 1 {
		return "Food: one ration left. A Long Rest the GM applies eats one; buy or find more before the next."
	}
	return ""
}

// roundWrapTime: the time a round's closing narration is filed at, just before the open round opened, so it reads under the round it
// closes; or why it can't be (no open round, or the new round already has a narration of its own).
func roundWrapTime(lobby int) (time.Time, string) {
	var opened time.Time
	var roundID int
	if err := db.QueryRow(`SELECT id, opened_at FROM campaign_rounds WHERE lobby_id = $1 AND closed_at IS NULL`, lobby).Scan(&roundID, &opened); err != nil {
		return time.Time{}, "round_wrap files a narration under the round that just closed, and this campaign has no open round after one."
	}
	clock, _ := clockOf(db, lobby)
	offset := clock.now().Sub(time.Now()) // campaign time runs ahead of the database's only under a test clock
	at := opened.UTC().Add(-offset).Add(-time.Millisecond)
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'narration' AND created_at > $2`, lobby, at).Scan(&n)
	if n > 0 {
		return time.Time{}, "The new round already has a narration, so a wrap filed before it would read out of order: narrate without round_wrap."
	}
	return at, ""
}
