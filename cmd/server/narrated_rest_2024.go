package main

// A rest told in a narration, applied with it (I-PEM-20: a Long Rest the GM narrated never reached the sheets; Brisa, Dec 5 item 1:
// a quiet night took hours of real time, one declare, ruling and pass_time a watch). POST /api/campaigns/{id}/gm/narrate {"rest": "long"} passes the rest
// on the story clock once for the party and gives every character present its benefits, through the one rest owner (handleRest, run as the
// GM's own request for each character), and a Long Rest eats one ration each (item 5). The GM's round_wrap files a narration under the
// round it closes (I-COR-13).

import (
	"bytes"
	"database/sql"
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

// restTriggerPhrases: explicit rest names or party resting acts (ticket #23). Does not match bare "rest" ("the rest of the party").
var restTriggerPhrases = regexp.MustCompile(`(?i)\b(?:(?:long|short)\s+rests?|(?:make|makes|making|made)\s+camp|(?:sleep|sleeps|sleeping|slept)|(?:bed|beds|bedding|bedded)\s+down|(?:take|takes|taking|took|set|sets|setting)\s+(?:a\s+)?watch(?:es)?|(?:turn|turns|turning|turned)\s+in\s+for\s+the\s+night)\b`)

var (
	partySubjectRe = regexp.MustCompile(`(?i)\b(the\s+party|you|we)\b`)
	sentenceEndRe  = regexp.MustCompile(`[.;:!?]`)
	npcArticleRe   = regexp.MustCompile(`(?i)\b(the|a|an)\s+[a-z]+\b`)
)

func hasPartySubject(s string, pcNames []string) bool {
	if partySubjectRe.MatchString(s) {
		return true
	}
	for _, pc := range pcNames {
		pc = strings.TrimSpace(pc)
		if pc != "" && regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(pc)+`\b`).MatchString(s) {
			return true
		}
	}
	return false
}

// partyRestSubjectAt reports whether the clause containing pos has the party (or a PC) as its subject rather than an NPC.
func partyRestSubjectAt(text string, pos int, pcNames []string) bool {
	sentence := text[:pos]
	if locs := sentenceEndRe.FindAllStringIndex(sentence, -1); len(locs) > 0 {
		sentence = sentence[locs[len(locs)-1][1]:]
	}
	prior, clause := "", sentence
	if locs := clauseBreak.FindAllStringIndex(sentence, -1); len(locs) > 0 {
		cut := locs[len(locs)-1][1]
		prior, clause = sentence[:cut], sentence[cut:]
	}
	if hasPartySubject(clause, pcNames) {
		return true
	}
	if prior != "" && len(strings.Fields(clause)) <= 2 && !npcArticleRe.MatchString(clause) {
		return hasPartySubject(prior, pcNames)
	}
	return false
}

// narratedRestTriggerWords returns the unnegated rest/camp/sleep/watch phrases in text whose subject is the party, in order, each once.
func narratedRestTriggerWords(text string, pcNames []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, loc := range restTriggerPhrases.FindAllStringIndex(text, -1) {
		if negatedAt(text, loc[0]) || !partyRestSubjectAt(text, loc[0], pcNames) {
			continue
		}
		w := text[loc[0]:loc[1]]
		if !seen[strings.ToLower(w)] {
			seen[strings.ToLower(w)] = true
			out = append(out, w)
		}
	}
	return out
}

func campaignPCNames(lobby int) []string {
	rows, err := db.Query(`SELECT name FROM characters WHERE lobby_id = $1 AND NOT COALESCE(is_dead, false)`, lobby)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			names = append(names, name)
		}
	}
	return names
}

// partyLongRestInCooldown reports whether any living character in the campaign is still inside the Long Rest wait window
// (longRestHoursLeft > 0), so rest_warning isn't shown while another Long Rest wouldn't be allowed anyway.
func partyLongRestInCooldown(lobby int) bool {
	rows, err := db.Query(`SELECT c.id, c.last_long_rest_story, COALESCE(l.story_rounds, 0)
		FROM characters c JOIN lobbies l ON l.id = c.lobby_id
		WHERE c.lobby_id = $1 AND NOT COALESCE(c.is_dead, false)`, lobby)
	if err != nil {
		return false
	}
	type row struct {
		id   int
		last sql.NullInt64
		now  int64
	}
	var chars []row
	for rows.Next() {
		var r row
		if rows.Scan(&r.id, &r.last, &r.now) == nil {
			chars = append(chars, r)
		}
	}
	rows.Close()
	for _, r := range chars {
		if longRestHoursLeft(r.id, r.last, r.now) > 0 {
			return true
		}
	}
	return false
}

func restNotAppliedWarning(words []string, hours int64) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = fmt.Sprintf("%q", w)
	}
	return fmt.Sprintf("Rest not applied: your narration says %s and moves the clock %d hours, but no rest was sent, so nobody's HP, spell slots or Hit Dice came back. If they rested, send \"rest\": \"long\" (or \"short\") with the narration, or POST /api/characters/{id}/rest.", strings.Join(quoted, ", "), hours)
}

// narratedMealWords: a narration that tells of a meal eaten ("ate her evening ration", "eats a ration", "they share a meal").
var narratedMealWords = regexp.MustCompile(`(?i)\b(eat|eats|ate|eaten|eating|share|shares|shared)\b[^.!?]{0,40}\b(rations?|meal|supper|dinner|breakfast)\b`)

// mentionsMeal: the narration tells of a meal (Brisa, Dec 6: a declared meal left the rations unchanged).
func mentionsMeal(text string) bool { return narratedMealWords.MatchString(text) }

// mealTip: the one rule for rations, said where a narration tells of a meal: the day's ration is eaten by the Long Rest the GM applies
// (narratedRest), one each; a meal in the story deducts nothing by itself, so it is never counted twice and never fixed by hand.
const mealTipPerRest = "Rations: a character eats one a day, deducted by the Long Rest you apply (\"rest\": \"long\"). A meal told in the story deducts nothing by itself, so nothing was deducted now; don't remove rations by hand for it."

// mealTipFor: the meal tip under the campaign's food rule ("" when food is assumed).
func mealTipFor(lobby int) string {
	switch rule := tableRule(lobby, "food_and_water"); {
	case rule == "assumed":
		return ""
	case rationDays(rule) > 0:
		return "Rations: at this table they are eaten by the story day, taken from each pack as the clock moves into a new day (pass time to move it). A meal told in the story deducts nothing by itself, so nothing was deducted now; don't remove rations by hand for it."
	}
	return mealTipPerRest
}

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
	ids = withoutRepeats(ids)                   // a character named twice rests once
	_, clockFrom, startMin := whereState(lobby) // the clock before the party's rest, for the reply's one clock_note
	clockNote := ""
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
			if n, _ := res["clock_note"].(string); clockNote == "" && res["last_pass"] != nil { // met the GM's time pass just before: held by it, or not (heldRestNote)
				clockNote = n
			}
		}
		out = append(out, one)
	}
	reply := map[string]interface{}{"kind": kind, "characters": out}
	if kind == "long" && lobby > 0 { // one line for the whole party's rest: what the clock did (Corwin and Lark, Dec 11)
		applied := 0
		for _, one := range out {
			if one["applied"] == true {
				applied++
			}
		}
		if clockNote == "" && applied > 0 {
			_, clockTo, _ := whereState(lobby)
			partyStart := clockFrom
			db.QueryRow(`SELECT COALESCE(party_rest_from, story_rounds, 0) FROM lobbies WHERE id = $1`, lobby).Scan(&partyStart) // the party's rest under way
			clockNote = restClockNote(clockFrom, clockTo, partyStart, startMin, false)
		}
		if clockNote != "" {
			reply["clock_note"] = fmt.Sprintf("Long Rest applied to %d of %d characters. %s", applied, len(out), clockNote)
		}
	}
	return reply
}

// longRestRation: a Long Rest eats one ration (Brisa, Dec 5 item 5; one rule: a meal told in the story eats none). Every finished Long Rest
// calls it (handleRest), so the narration's rest, the GM's rest request and a player's own all eat the day's food. It answers the line said.
func longRestRation(charID int) string {
	switch rule := tableRule(lobbyOfChar(charID), "food_and_water"); {
	case rule == "assumed": // the GM's table rule: food isn't tracked, so no ration is eaten
		return "Food and water are assumed at this table: no ration was used."
	case rationDays(rule) > 0: // eaten by the story day as the clock passes, not by the rest (rations_daily_2024.go)
		return "Rations are eaten by the story day at this table, as the clock passes, not by the rest: the rest itself used none."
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

// rationEater: what eats a ration under a food rule, as the reminders of low food say it ("" where food is assumed: no reminder shows).
func rationEater(rule string) string {
	switch {
	case rule == "assumed":
		return ""
	case rationDays(rule) == 1:
		return "each story day"
	case rationDays(rule) == 3:
		return "every third story day"
	}
	return "a Long Rest"
}

// rationLine: the player's open item when its food runs short (Brisa, Dec 5 item 5), "" otherwise. Only a character who carries rations,
// and only where the campaign's food rule eats them (ticket #50).
func rationLine(charID int) string {
	eats := rationEater(tableRule(lobbyOfChar(charID), "food_and_water"))
	if eats == "" || rationsLeft(charID) != 1 {
		return ""
	}
	return "Food: one ration left. " + strings.ToUpper(eats[:1]) + eats[1:] + " eats one; buy or find more before the next."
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
