package main

// Hit Point Dice and what a player is told about resting (owner, Nov 16: a player didn't see how to use Hit Point Dice in a Short
// Rest). SRD 5.2.1 / PHB 2024 Short Rest: 1 hour; you need at least 1 Hit Point to start; when it finishes you can spend Hit Point
// Dice, each rolled and adding your Constitution modifier (at least 1 Hit Point each), "and you can decide to spend an additional Hit
// Point Die after each roll".
//
//   - rollHitDice is the one way Hit Point Dice are spent: the dice claimed in one guarded step (never more than are left), rolled,
//     and the healing given by the Hit Point owner. The Short Rest and POST /api/characters/{id}/hit-dice call it.
//   - POST /api/characters/{id}/hit-dice spends more right after a Short Rest, one at a time if you like, deciding after each roll:
//     only while the character's last entry in the log is that Short Rest (or a Hit Point Die spent after it) and no fight is on.
//   - restGuide is what every reply says about resting: Hit Points, the Hit Point Dice left, the die, what each heals on average, a
//     suggested number, what else comes back, and the requests. my-turn (your_options.rests), the after-battle reminder and the
//     Short Rest's replies show it.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// hitDiceRoll: what spending Hit Point Dice did.
type hitDiceRoll struct {
	Spent   int   `json:"hit_dice_spent"`
	Left    int   `json:"hit_dice_remaining"`
	Rolls   []int `json:"rolls"`
	Die     int   `json:"-"`
	ConMod  int   `json:"con_mod"`
	Healing int   `json:"total_healing"`
	Healed  int   `json:"actual_healing"`
	HP      int   `json:"hp"`
	MaxHP   int   `json:"max_hp"`
	Periapt bool  `json:"-"`
}

// errNotEnoughHitDice: fewer Hit Point Dice are left than were asked for (nothing was spent).
var errNotEnoughHitDice = errors.New("not enough Hit Point Dice left")

// rollHitDice spends n Hit Point Dice: claimed in one guarded statement, so two requests at once never spend more than are left;
// each is rolled and adds the Constitution modifier (at least 1; a Periapt of Wound Closure doubles it); the Hit Point owner heals.
// n of 0 spends nothing.
func rollHitDice(charID, n int) (hitDiceRoll, error) {
	var out hitDiceRoll
	var class string
	var con, level, spent int
	if err := db.QueryRow(`SELECT class, con, level, COALESCE(hit_dice_spent, 0), hp, max_hp FROM characters WHERE id = $1`, charID).
		Scan(&class, &con, &level, &spent, &out.HP, &out.MaxHP); err != nil {
		return out, err
	}
	out.Die, out.ConMod, out.Left, out.Rolls = game.HitDie(class), game.Modifier(con), level-spent, []int{}
	if n <= 0 {
		return out, nil
	}
	out.Periapt = periaptActive(charID)
	for i := 0; i < n; i++ {
		roll := game.RollDie(out.Die)
		heal := max(roll+out.ConMod, 1)
		if out.Periapt {
			heal *= 2 // Periapt of Wound Closure: a Hit Point Die heals double (F142)
		}
		out.Rolls = append(out.Rolls, roll)
		out.Healing += heal
	}
	// the dice are spent in the healing's own transaction: a failed heal spends nothing (review of 05f7818 #10), and the guarded
	// statement still means two requests at once never spend more than are left
	h, err := healHP(charID, out.Healing, healAlongside(func(tx *sql.Tx) error {
		err := tx.QueryRow(`UPDATE characters SET hit_dice_spent = COALESCE(hit_dice_spent, 0) + $2
			WHERE id = $1 AND level - COALESCE(hit_dice_spent, 0) >= $2 RETURNING level - hit_dice_spent`, charID, n).Scan(&out.Left)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotEnoughHitDice
		}
		return err
	}))
	if err != nil {
		out.Rolls, out.Healing = []int{}, 0
		return out, err
	}
	out.Spent = n
	out.HP, out.MaxHP, out.Healed = h.After.HP, h.After.Max, h.Healed
	return out, nil
}

// hitDiceSuggestion: about how many Hit Point Dice bring a character to its maximum (0 when it is there or has none left), and the
// average healing of one.
func hitDiceSuggestion(hp, maxHP, left, die, conMod int) (suggested int, average float64) {
	average = math.Max(float64(die)/2+0.5+float64(conMod), 1)
	if hp >= maxHP || left <= 0 {
		return 0, average
	}
	return min(int(math.Ceil(float64(maxHP-hp)/average)), left), average
}

// restGuide: what resting gives this character now, and how to ask for it (one source for my-turn, the reminders and the rest replies).
func restGuide(charID int) map[string]interface{} {
	r, err := rollHitDice(charID, 0)
	if err != nil {
		return nil
	}
	suggested, avg := hitDiceSuggestion(r.HP, r.MaxHP, r.Left, r.Die, r.ConMod)
	dice := map[string]interface{}{"left": r.Left, "die": fmt.Sprintf("d%d", r.Die),
		"each_heals": fmt.Sprintf("1d%d %+d (about %.1f; at least 1)", r.Die, r.ConMod, avg), "suggested": suggested}
	if byType := hitDiceLeftByType(charID); len(byType) > 1 {
		dice["by_type"] = byType
	}
	short := map[string]interface{}{
		"takes":    "1 hour of light activity (you need at least 1 Hit Point to start; rolling Initiative, casting a spell other than a cantrip or taking damage interrupts it)",
		"send":     fmt.Sprintf("POST /api/characters/%d/short-rest", charID),
		"example":  map[string]interface{}{"hit_dice": suggested},
		"hit_dice": dice,
		"how": fmt.Sprintf("When the rest finishes you spend Hit Point Dice: send hit_dice with the rest (each is rolled and adds your Constitution modifier), "+
			"or 0 and then spend them one at a time with POST /api/characters/%d/hit-dice {\"count\": 1}, deciding after each roll (only right after that Short Rest).", charID),
	}
	if back := shortRestRestores(charID); len(back) > 0 {
		short["restores"] = back
	}
	long := map[string]interface{}{
		"takes":    "8 hours, when the GM allows it (the GM keeps time)",
		"send":     fmt.Sprintf("POST /api/characters/%d/rest", charID),
		"restores": longRestRestores,
	}
	out := map[string]interface{}{"hp": fmt.Sprintf("%d/%d", r.HP, r.MaxHP), "short_rest": short, "long_rest": long}
	if usesScheduleFor(charID) {
		out["turn_schedule"] = "Outside a fight a rest is a game action: it is saved as your submission for the round and the GM resolves it (its duration, interruptions and benefits). Send hit_dice with it."
	}
	return out
}

// usesScheduleFor: the character's campaign uses the turn schedule.
func usesScheduleFor(charID int) bool {
	lobby := lobbyOfChar(charID)
	if lobby == 0 {
		return false
	}
	state, err := scheduleStateOf(db, lobby)
	return err == nil && usesSchedule(state)
}

// rightAfterShortRest: the character's last entry in the log is a Short Rest, or a Hit Point Die spent after one, and no fight is on.
func rightAfterShortRest(charID int) (bool, error) {
	if lobby := lobbyOfChar(charID); lobby != 0 && inActiveCombat(lobby) {
		return false, nil
	}
	recs, err := readActions(actionFilter{character: charID, skipTypes: []string{"poll", "following"}, newestFirst: true, limit: 1})
	if err != nil || len(recs) == 0 {
		return false, err
	}
	t := recs[0].view()["type"]
	return t == "short_rest" || t == "hit_dice", nil
}

// handleHitDice godoc
// @Summary Spend Hit Point Dice right after a Short Rest
// @Description SRD 5.2.1 Short Rest: when it finishes you can spend Hit Point Dice, each rolled and adding your Constitution modifier (at least 1 Hit Point each), and you can decide to spend another after each roll. Send {"count": 1} (the default) to roll one, read the result, and send again while you want more. Only right after a Short Rest (POST /api/characters/{id}/short-rest): the character's last action is that rest or a Hit Point Die spent after it, and no fight is on (409 not_after_short_rest otherwise). GET shows the Hit Point Dice left and the rest guide. Only the character's owner or the campaign's GM.
// @Tags Characters
// @Param id path int true "Character ID"
// @Body how many Hit Point Dice to spend now
// @Success 200 {object} map[string]interface{} "the rolls, the healing, hp and the Hit Point Dice left"
// @Failure 400 {object} map[string]interface{} "not_enough_hit_dice"
// @Failure 409 {object} map[string]interface{} "not_after_short_rest"
// @Router /characters/{id}/hit-dice [get]
// @Router /characters/{id}/hit-dice [post]
func handleHitDice(w http.ResponseWriter, r *http.Request, charID int) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		json.NewEncoder(w).Encode(map[string]interface{}{"character_id": charID, "rest": restGuide(charID)})
		return
	}
	var req struct {
		Count int `json:"count"` // Hit Point Dice to spend now (default 1): roll one, read it, send again for another
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	if req.Count == 0 {
		req.Count = 1
	}
	if req.Count < 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_count", "message": "count is how many Hit Point Dice to spend, 1 or more. Nothing was spent."})
		return
	}
	ok, err := rightAfterShortRest(charID)
	if answerDBFailure(w, err, "the character's log") {
		return
	}
	if !ok {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "not_after_short_rest",
			"message": fmt.Sprintf("Hit Point Dice are spent when a Short Rest finishes: take one with POST /api/characters/%d/short-rest (send hit_dice with it, or 0 and then spend them here one at a time). This works only right after that rest, outside a fight. Nothing was spent.", charID)})
		return
	}
	res, err := rollHitDice(charID, req.Count)
	if errors.Is(err, errNotEnoughHitDice) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "not_enough_hit_dice", "hit_dice_remaining": res.Left,
			"message": fmt.Sprintf("You have %d Hit Point Dice left. Nothing was spent.", res.Left)})
		return
	}
	if answerDBFailure(w, err, "the character") {
		return
	}
	lobby := lobbyOfChar(charID)
	writeAction(db, lobby, charID, "hit_dice", fmt.Sprintf("%s spends %d Hit Point Dice after the Short Rest", getCharacterName(charID), res.Spent), fmt.Sprintf("rolled %v, regained %d Hit Points", res.Rolls, res.Healed))
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "hit_dice_spent": res.Spent, "hit_dice_remaining": res.Left,
		"rolls": res.Rolls, "con_mod": res.ConMod, "total_healing": res.Healing, "actual_healing": res.Healed, "hp": res.HP, "max_hp": res.MaxHP,
		"message": hitDiceMessage(charID, res)})
}

// hitDiceMessage: what the dice did, and whether another may help.
func hitDiceMessage(charID int, res hitDiceRoll) string {
	msg := fmt.Sprintf("Rolled %s: regained %d Hit Points (%d/%d).", strings.Trim(fmt.Sprint(res.Rolls), "[]"), res.Healed, res.HP, res.MaxHP)
	if len(res.Rolls) == 0 { // no die spent with the rest: they are spent one at a time after it (Corwin, Dec 6: "Rolled :")
		msg = fmt.Sprintf("No Hit Point Dice spent yet (%d/%d Hit Points).", res.HP, res.MaxHP)
	}
	if res.HP < res.MaxHP && res.Left > 0 {
		msg += fmt.Sprintf(" %d Hit Point Dice left: spend another with POST /api/characters/%d/hit-dice {\"count\": 1}, or stop here.", res.Left, charID)
	}
	return msg
}

// logRest: a rest a character took goes into the campaign's log, so the GM and the party see it (playtest I-BRI-23: a Long Rest
// restored everything with no record the GM could read). Both rest routes call it once the rest is done.
func logRest(charID int, kind, summary string) {
	lobby := lobbyOfChar(charID) // 0 (in no campaign) is written too: the Hit Point Dice after a Short Rest read the record
	what := map[string]string{"long": "finishes a Long Rest", "short": "finishes a Short Rest"}[kind]
	writeAction(db, lobby, charID, kind+"_rest", getCharacterName(charID)+" "+what, summary)
}

// errClockPaused: the campaign's clock can't move now (a combat decision waits on the GM): a rest that needs it is refused, nothing changed.
var errClockPaused = errors.New("campaign_clock_paused")

// clockPausedReply: the refusal of a rest while the campaign's clock is paused.
var clockPausedReply = map[string]interface{}{"success": false, "error": "campaign_clock_paused",
	"message": "The campaign's clock can't move while a combat decision waits on the GM, so a rest can't pass its hours now. Ask the GM to settle it, then rest. Nothing was changed."}

// longRestRounds: how long the character's Long Rest is on the story clock (SRD 5.2.1: 8 hours; an Elf's Trance finishes it in 4). The
// rest route and the next rest's wait read it.
func longRestRounds(charID int) int {
	if isElf(charID) {
		return 2400
	}
	return 4800
}

// restOnStoryClock: a rest's time on the campaign's story clock (owner, Nov 30: rests move the clock; a Long Rest 8 hours, a Trance 4, a
// Short Rest 1), once for a party resting together (F72: four resting one after another pass 8 hours, not 32). Under the campaign clock's
// claim (a paused clock refuses the rest: errClockPaused), one transaction moves the story clock and writes the party rest's marker (its
// kind, start and end), so neither can be written without the other (code review N10). A rest of the same kind taken while the clock
// stands where the party rest began or ended belongs to it, and a longer one extends it to its own end (N8: a human's 8 hours after an
// elf's 4-hour Trance). The effects then age by what the marker says is not yet aged (party_rest_aged), recorded when done, so a rest
// retried after a failure catches up instead of skipping them. It returns the story round the party rest began. No campaign: 0.
func restOnStoryClock(lobby int, kind string, rounds int) (int64, error) {
	return restOnStoryClockFor(lobby, kind, rounds, 0)
}

// restOnStoryClockFor is restOnStoryClock for one character's rest: a character who already finished the party's Short Rest under way
// (characters.short_rest_story, written when its rest finishes) doesn't join it again: its second rest is a new hour. Other members
// still share the hour, and a rest that failed before finishing joins again when sent again (review of 05f7818 #11).
func restOnStoryClockFor(lobby int, kind string, rounds int, charID int) (int64, error) {
	if lobby == 0 {
		return 0, nil
	}
	release, ok := claimCampaignClock(lobby)
	if !ok {
		return 0, errClockPaused
	}
	defer release()
	var start, agedFrom, end, clockWas int64
	err := inTx(func(tx *sql.Tx) error {
		var now int64
		var lastKind sql.NullString
		var from, to, aged sql.NullInt64
		if err := tx.QueryRow(`SELECT story_rounds, party_rest_kind, party_rest_from, party_rest_to, party_rest_aged FROM lobbies WHERE id = $1 FOR UPDATE`, lobby).
			Scan(&now, &lastKind, &from, &to, &aged); err != nil {
			return err
		}
		start, end, agedFrom, clockWas = now, now+int64(rounds), now, now
		join := lastKind.String == kind && from.Valid && to.Valid && (now == to.Int64 || now == from.Int64) // the party's rest under way
		if join && kind == "short" && charID > 0 {
			var mine sql.NullInt64
			if err := tx.QueryRow(`SELECT short_rest_story FROM characters WHERE id = $1`, charID).Scan(&mine); err != nil {
				return err
			}
			join = !(mine.Valid && mine.Int64 == from.Int64)
		}
		if join {
			start, end, agedFrom = from.Int64, max(to.Int64, from.Int64+int64(rounds)), from.Int64
			if aged.Valid {
				agedFrom = aged.Int64
			}
		}
		_, err := tx.Exec(`UPDATE lobbies SET story_rounds = GREATEST(story_rounds, $5), party_rest_kind = $2, party_rest_from = $3, party_rest_to = $5,
			party_rest_aged = $4 WHERE id = $1`, lobby, kind, start, agedFrom, end)
		return err
	})
	if err != nil {
		return 0, err
	}
	if end > clockWas { // the rest moved the clock: it answers the players' time requests, as the GM's time pass does (time_request_2024.go;
		// owner, Dec 13: a rest in a narration left "until our Short Rest ends" waiting on the GM)
		answerTimeRequests(lobby, int(end-clockWas)/10)
	}
	if end > agedFrom {
		ageCampaignEffects(lobby, int(end-agedFrom), 0) // every effect of the campaign (spell_effects_2024.go)
		if _, err := db.Exec(`UPDATE lobbies SET party_rest_aged = $2 WHERE id = $1 AND party_rest_from = $3 AND party_rest_to = $2`, lobby, end, start); err != nil {
			return start, err
		}
	}
	return start, nil
}

// restClockNote: what a Long Rest did to the campaign's story clock, said in the rest's own reply (Corwin and Lark, Dec 11: four rests
// in a row moved the clock once, correctly, but every reply read the same, so a GM advanced it again by hand). Three cases: it advanced
// (from and to), it already advanced for the party's rest under way, or the GM finished a rest the story already spent (advance_time
// false). The fourth, held by the GM's time pass just before, is said by the caller (restHeldByLastPass). A notice only: nothing asks.
func restClockNote(before, after, partyStart, startMin int64, noAdvance bool) string {
	switch {
	case noAdvance:
		return fmt.Sprintf("Story clock unchanged at %s: advance_time false finished a rest the story already spent, so no hours passed.", storyClockExact(after, startMin))
	case after > before:
		return fmt.Sprintf("Story clock advanced %s for this Long Rest: %s -> %s.", storyLengthText(int((after-before)/10)), storyClockExact(before, startMin), storyClockExact(after, startMin))
	}
	return fmt.Sprintf("Story clock unchanged at %s: it already advanced for the party's Long Rest, which began at %s. Don't advance it again by hand.",
		storyClockExact(after, startMin), storyClockExact(partyStart, startMin))
}

// longRestHoursLeft returns how many story hours remain before charID may start another Long Rest
// (0 when allowed or no prior Long Rest is recorded). One owner for the rest's length + longRestWaitRounds rule.
func longRestHoursLeft(charID int, last sql.NullInt64, now int64) int64 {
	if !last.Valid {
		return 0
	}
	need := int64(longRestRounds(charID) + longRestWaitRounds) // the rest's own length from its start, then 16 hours
	if gone := now - last.Int64; gone < need {
		return (need - gone + 599) / 600
	}
	return 0
}

// longRestTooSoon: the refusal of a Long Rest started less than 16 hours of story time after the character's last one finished (SRD 5.2.1:
// "After you finish a Long Rest, you must wait at least 16 hours before starting another one"; code review N9: it counted 24 hours from the
// start, so an Elf's 4-hour Trance waited 4 hours too long), nil when it may rest. The story clock is the campaign's (lobbies.story_rounds: the GM's POST /api/campaigns/{id}/gm/pass-time, travel and the
// rests themselves move it: restOnStoryClock), counted from one rest's start to the next. A character in no campaign, or with no Long
// Rest on the story clock yet, may rest.
func longRestTooSoon(charID int) map[string]interface{} {
	var last sql.NullInt64
	var now int64
	var lobby sql.NullInt64
	if db.QueryRow(`SELECT c.last_long_rest_story, c.lobby_id, COALESCE(l.story_rounds, 0) FROM characters c LEFT JOIN lobbies l ON l.id = c.lobby_id
		WHERE c.id = $1`, charID).Scan(&last, &lobby, &now) != nil || !lobby.Valid {
		return nil
	}
	if left := longRestHoursLeft(charID, last, now); left > 0 {
		return map[string]interface{}{"success": false, "error": "long_rest_too_soon", "story_hours_left": left,
			"message": fmt.Sprintf("After finishing a Long Rest, a creature must wait at least 16 hours before starting another one, and the story clock shows %d more hours to go for this character. "+
				"If the story has moved on, the GM passes the time (POST /api/campaigns/{id}/gm/pass-time {\"minutes\": %d}) or sends the rest itself (the GM's own request is its ruling; a submission it resolves is checked like the player's). Nothing was changed.", left, left*60)}
	}
	return nil
}

// longRestWaitRounds: the 16 hours a creature waits after finishing a Long Rest before starting another (SRD 5.2.1).
const longRestWaitRounds = 16 * 600

// longRestRestores is what a Long Rest gives back, in the SRD 5.2.1's words, as the Long Rest applies it (handleRest): the rest guide and the
// scene menu say it (fix plan phase 5, step 50, code review R36: they said half the Hit Point Dice, and reduced scores weren't restored).
const longRestRestores = "all Hit Points and all spent Hit Point Dice, spell slots and class resources; reduced ability scores are restored and one Exhaustion level is removed"

// restInFightRefused answers 409 rest_in_fight to a player's rest while its campaign has a fight under way (SRD 5.2.1 Rules Glossary,
// Short Rest and Long Rest: combat interrupts a rest; SRD-GL-ShortRest-11). The GM's own request is its ruling.
func restInFightRefused(w http.ResponseWriter, r *http.Request, charID, lobby int, kind string) bool {
	if lobby == 0 || gmOwnRequest(r, charID) || !campaignInFight(lobby) {
		return false
	}
	writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "rest_in_fight",
		"message": "A " + kind + " Rest can't start during a fight: a fight interrupts a rest. Nothing was changed; rest when the fight ends."})
	return true
}

// lastPass: the GM's last time pass (pass-time or gm/time advance) as it bears on a Long Rest applied now: its length in rounds, where it
// ended on the story clock, and whether the GM marked it as the party's rest ("for_rest": true).
type lastPass struct {
	Rounds  int
	End     int64
	ForRest bool
}

// restHeldByLastPass: the GM's last time pass when it was long enough to hold a Long Rest of restRounds and the clock hasn't moved since it
// ended; nil otherwise. Only a pass marked for the rest (ForRest) holds it: a GM who passes the night with "for_rest" and then applies the
// party's Long Rests means one night, not the night and 8 more hours (Bracken and Umbra, Dec 8: the clock ran a day ahead in three nights).
// An unmarked pass is the day before the rest (Corwin and the admin agent, Dec 14: 9 hours of daytime before camp swallowed the night): the rest
// passes its own hours, and the caller says so. SRD 5.2.1 Rules Glossary, Long Rest: a period of extended downtime, at least 8 hours
// long; hours spent before it don't count toward it.
func restHeldByLastPass(charID, restRounds int) *lastPass {
	var now int64
	var end, passed sql.NullInt64
	var forRest bool
	if db.QueryRow(`SELECT COALESCE(l.story_rounds, 0), l.last_pass_end, l.last_pass_rounds, COALESCE(l.last_pass_for_rest, false) FROM characters c
		JOIN lobbies l ON l.id = c.lobby_id WHERE c.id = $1`, charID).Scan(&now, &end, &passed, &forRest) != nil || !end.Valid || !passed.Valid {
		return nil
	}
	if now != end.Int64 || passed.Int64 < int64(restRounds) {
		return nil
	}
	return &lastPass{Rounds: int(passed.Int64), End: end.Int64, ForRest: forRest}
}

// heldRestNote: the clock_note of a GM's Long Rest that met the GM's last time pass (restHeldByLastPass). A pass marked for the rest held
// it, and the note names that pass, so a wrong hold shows at once; an unmarked pass didn't, and the note says the rest passed its own
// hours on top and how to mark the night next time.
func heldRestNote(p *lastPass, after, startMin int64, restRounds int) string {
	from, to := storyClockExact(p.End-int64(p.Rounds), startMin), storyClockExact(p.End, startMin)
	if p.ForRest {
		return fmt.Sprintf("Story clock unchanged at %s: the %s you passed for the rest (%s -> %s) held this Long Rest, so the clock didn't move again. "+
			"If the rest came after that time, send POST /api/campaigns/{id}/gm/time {\"advance\": \"%s\"}.", to, storyLengthText(p.Rounds/10), from, to, storyLengthText(restRounds/10))
	}
	return fmt.Sprintf("Story clock advanced %s for this Long Rest: %s -> %s. The %s you passed just before (%s -> %s) wasn't marked for the rest, "+
		"so it counts as the day before the rest. If that time was this night, put the calendar back with POST /api/campaigns/{id}/gm/time "+
		"{\"set\": {...}}; next time pass the night with \"for_rest\": true.", storyLengthText(restRounds/10), to, storyClockExact(after, startMin),
		storyLengthText(p.Rounds/10), from, to)
}
