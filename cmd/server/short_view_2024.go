package main

// my-turn's short view (?view=short): what a player needs to take this turn, BUILT from a fixed list, never the full reply with parts cut out.
// The full reply minus a list of cuts grew back with every key my-turn gained (Lark's field report, S-LAR-1: 108 KB on a long campaign, 63 KB of
// it the narrations since the character's last action resent on every check, the same events in three fields, the sheet's reference text). So a
// key reaches the short view only by being placed here:
//   - scene: the events since the character's own last action as entries {id, at, line}, every one (the GM's stand-ins resolve a turn in
//     the oldest of them: Brisa, Nov 24) up to a size budget filled from the newest, with the request for any older ones; ?since=<id> (the
//     last entry read) gives only the newer ones. The GM's newest narration (gm_says) only when the list doesn't hold it already, and the
//     story summary's end.
//   - you: the turn's facts of the character (Hit Points, AC, conditions, slots and resources left, the spells it can cast, what is in hand,
//     what is left of this turn's action economy); the sheet stays GET /api/characters/{id}.
//   - the turn's own keys, kept as they are (shortKeep): whose turn, the round, the fight, the party, the menu (now), what waits on the player.
//   - full_view: what the full reply adds, and where.
// The full view is unchanged.

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	shortEventBytes  = 14000 // the events since the character's last action, newest first, up to about this many bytes of lines
	shortStoryWords  = 120   // the words of the story summary's end
	shortChatEntries = 5     // the newest party chat lines
)

// shortKeep: the full reply's keys the short view keeps as they are, in this order (after is_my_turn and the scene): whose turn it is and why,
// the round, the fight and the people in it, the menu, what the turn has pending, what waits on the player.
var shortKeep = []string{"message", "right_now", "your_round_turn", "how_to_write_your_turn", "your_open_items", "cant_act", "turn_state", "turn_state_message", "awaiting_narration", "action_blocked_reason", "table_held", "table_pause", "fight_over",
	"companion_turn", "round", "situation", "combat", "now", "pending_turn", "readied_action", "casting_in_progress", "reminders",
	"active_condition_effects", "burning", "frightened_warning", "armor_penalty_warning", "battle_map_url", "battle_map_unavailable",
	"gm_asks_you", "answer_with_your_human", "level_up", "left_behind", "spell_change_open", "choices_open", "your_last_turn",
	"changed_since_your_last_action", "your_stand_in_exceptions", "distances", "read_at", "new_since_your_last_read", "your_notes", "your_plan", "who_you_are", "your_human", "moved_commands", "guides"}

// shortGuide: the short view's one pointer to the explanations it no longer repeats on every read (smaller wakes step 3, settled Dec 6:
// the money note, the reaction note, the notes' and stand-in exceptions' requests, the queued turn's options, the window's meaning, the
// full view's list are in the player guide's section 9).
const shortGuide = "player guide section 9 (/player-guide.md, v1.5.0): what money, the window, queued turns, reactions, notes, stand-in exceptions and the full view mean"

// queuedTurnOptions: the short view's word, in a fight, naming what a queued turn may hold besides its steps (the guide explains them).
const queuedTurnOptions = "A queued turn may add fallbacks and if_target_gone (player guide section 9)."

// shortDropped: the explanations shortTurn leaves out, as a path of keys: they are in the guide (shortGuide).
var shortDropped = [][]string{{"you", "money", "note"}, {"reminders", "turn_left", "reaction", "note"},
	{"pending_turn", "how"}, {"pending_turn", "if_you_send_nothing"}, {"round", "window", "means"}}

// ownLineChars: how much of the character's own entry the short view repeats (its first line, at most this many characters).
const ownLineChars = 160

// ownLineFullText: where a shortened own entry is whole (the full view's since_your_last_action carries every line uncut).
const ownLineFullText = "GET /api/my-turn?view=full (since_your_last_action)"

// nothingForYou: the player has nothing new to read or answer: no event since its own last action (or since ?since), no new party chat
// line, nothing the GM asks it, no open choice, and its turn isn't up (not its fight turn, no round turn still to send).
func nothingForYou(out map[string]interface{}) bool {
	if out["is_my_turn"] == true {
		return false
	}
	if scene, ok := out["scene"].(map[string]interface{}); ok {
		if ev, _ := scene["since_your_last_action"].([]map[string]interface{}); len(ev) > 0 {
			return false
		}
	}
	if r, ok := out["round"].(map[string]interface{}); ok {
		if r["your_turn"] == true {
			return false
		}
		if w, ok := r["window"].(map[string]interface{}); ok && w["send_now"] == true {
			return false
		}
	}
	if chat, ok := out["party_chat"].(map[string]interface{}); ok {
		if lines, _ := chat["lines"].([]map[string]interface{}); len(lines) > 0 {
			if n, has := chat["new"]; !has || n != 0 {
				return false
			}
		}
	}
	for _, k := range []string{"gm_asks_you", "level_up", "choices_open", "spell_change_open", "your_round_turn", "answer_with_your_human"} {
		if v, ok := out[k]; ok && !nothingToSay(v) {
			return false
		}
	}
	return true
}

// dropPath deletes the last key of path from the nested maps of v; a missing step is nothing to do.
func dropPath(v map[string]interface{}, path []string) {
	for i, k := range path {
		if i == len(path)-1 {
			delete(v, k)
			return
		}
		next, ok := v[k].(map[string]interface{})
		if !ok {
			return
		}
		v = next
	}
}

// shortLead: the order of the short reply's keys.
var shortLead = append(append([]string{"nothing_for_you", "is_my_turn", "scene", "you", "party"}, shortKeep...), "how_to_send", "party_chat", "guide")

// shortTurn builds the short view from the full reply and the records since the character's own last action (oldest first).
func shortTurn(full map[string]interface{}, charID, lobbyID int, since []actionRecord, q url.Values) map[string]interface{} {
	out := map[string]interface{}{"is_my_turn": full["is_my_turn"], "view": "short"}
	for _, k := range shortKeep {
		if v, ok := full[k]; ok && !nothingToSay(v) {
			out[k] = v
		}
	}
	if full["combat"] == nil { // outside a fight now is names and one line each (where-you-are plan part 2, owner Dec 6: the example bodies
		// were read every hour and never used); a fight shows them in full, and the full view always does
		if now, ok := out["now"].([]map[string]interface{}); ok {
			out["now"] = leanNow(now)
		}
	}
	out["scene"] = shortScene(full, since, q.Get("since"), charID, lobbyID)
	if you := shortYou(full, charID); len(you) > 0 {
		out["you"] = you
	}
	if party, ok := full["party_status"].([]map[string]interface{}); ok && len(party) > 0 {
		list := make([]map[string]interface{}, 0, len(party))
		for _, p := range party {
			list = append(list, pick(p, "character_id", "name", "class", "hp", "max_hp", "status", "conditions", "distance_ft"))
		}
		out["party"] = list
	}
	if send := howToSend(full); send != "" { // where to send the turn: now's entries are example bodies, not requests (I-SERVER-3)
		if full["combat"] != nil { // in a fight, a queued turn's options by name, their meaning in the guide (owner, Nov 30: players never found these from here)
			send += " " + queuedTurnOptions
		}
		if full["combat"] == nil {
			send += " " + leanNowNote
		}
		out["how_to_send"] = send
	}
	if r, ok := out["round"].(map[string]interface{}); ok { // the round's status and times; how to send is how_to_send, the details one request away
		out["round"] = pick(r, "name", "kind", "status", "message", "your_turn", "resolves_at", "next_check_in", "final_check_in", "window", "waiting_on", "paused")
	}
	if s, ok := out["situation"].(map[string]interface{}); ok { // the where-you-are line in place of the campaign's blurb (owner, Dec 6)
		lean := map[string]interface{}{}
		for k, v := range s {
			if k != "summary" {
				lean[k] = v
			}
		}
		out["situation"] = lean
	}
	if c, ok := out["combat"].(map[string]interface{}); ok {
		out["combat"] = pick(c, "round", "current_turn", "your_position", "your_initiative", "turn_order", "warning")
	}
	if p, ok := out["pending_turn"].(map[string]interface{}); ok {
		out["pending_turn"] = pick(p, "yours", "how", "if_you_send_nothing")
	}
	if lb, ok := out["left_behind"].(map[string]interface{}); ok {
		if items, _ := lb["items"].([]map[string]interface{}); len(items) == 0 {
			delete(out, "left_behind")
		} else {
			out["left_behind"] = map[string]interface{}{"count": len(items), "read": fmt.Sprintf("GET /api/characters/%d/equipment", charID)}
		}
	}
	if chat := shortChat(full, lobbyID, q.Get("chat_since")); chat != nil {
		out["party_chat"] = chat
	}
	if full["character_finished"] == false {
		out["setup_guide"] = full["setup_guide"]
	}
	if q.Get("tips") == "1" {
		for _, k := range []string{"how_to_act", "rules_reminder"} {
			if v, ok := full[k]; ok {
				out[k] = v
			}
		}
	}
	out["full_view"] = fmt.Sprintf("GET /api/my-turn?character_id=%d; your sheet: GET /api/characters/%d", charID, charID)
	for _, p := range shortDropped {
		dropPath(out, p)
	}
	if p, ok := out["pending_turn"].(map[string]interface{}); ok && len(p) == 0 {
		delete(out, "pending_turn")
	}
	if exc, ok := out["your_stand_in_exceptions"].(map[string]interface{}); ok && exc["how"] != nil { // the request by name, its example in the guide (owner, Nov 30)
		exc["how"] = fmt.Sprintf("POST /api/characters/%d/stand-in-exceptions (player guide section 9)", charID)
	}
	if notes, ok := out["your_notes"].(map[string]interface{}); ok && notes["how"] != nil { // the request by name, its bodies in the guide
		notes["how"] = fmt.Sprintf("PUT /api/characters/%d/notes (player guide section 9)", charID)
	}
	out["guide"] = shortGuide
	if nothingForYou(out) { // first, so a scheduled check that finds nothing can stop at one line (Brisa, smaller wakes)
		out["nothing_for_you"] = true
	}
	return out
}

// howToSend: the request a player sends its turn with, read from the definitions my-turn already holds, in this order: the round's own
// (roundNoteFor's how_to_send, with the turn schedule), the queued turn's in a fight (pending_turn.how), else how_to_act's endpoint with
// an entry of now as the body. "" when the reply holds none of them.
func howToSend(full map[string]interface{}) string {
	if r, ok := full["round"].(map[string]interface{}); ok {
		if s, _ := r["how_to_send"].(string); s != "" {
			return s
		}
	}
	if p, ok := full["pending_turn"].(map[string]interface{}); ok {
		if s, _ := p["how"].(string); s != "" {
			return s
		}
	}
	if h, ok := full["how_to_act"].(map[string]interface{}); ok {
		if e, _ := h["endpoint"].(string); e != "" {
			return e + " with an entry of now's use as the body (now's entries are example bodies)."
		}
	}
	return ""
}

// shortScene: the events since the character's own last action as entries, the GM's newest narration when the list doesn't hold it, the story's
// end.
func shortScene(full map[string]interface{}, since []actionRecord, after string, charID, lobbyID int) map[string]interface{} {
	scene := map[string]interface{}{}
	events := since
	if id, err := strconv.Atoi(after); err == nil && after != "" { // only what the player hasn't read
		var newer []actionRecord
		for _, e := range events {
			if e.ID > id {
				newer = append(newer, e)
			}
		}
		events = newer
	}
	inList := false
	for _, e := range since {
		if e.isNarration() && e.storyDescription() == full["gm_says"] {
			inList = true
		}
	}
	if inList { // the list holds it: say where it is, so a reader of scene.gm_says never finds the key empty without a word (I-PEM-9)
		scene["latest_narration_in"] = "since_your_last_action"
	} else { // the newest narration came before the character's last action: say it, it is still the scene
		for _, k := range []string{"gm_says", "gm_says_at", "gm_says_round_name", "gm_says_appearing"} {
			if v, ok := full[k]; ok && !nothingToSay(v) {
				scene[k] = v
			}
		}
	}
	if v, ok := full["fight_over"]; ok && !nothingToSay(v) {
		scene["fight_over"] = v
	}
	if s, ok := full["story_so_far"].(string); ok && strings.TrimSpace(s) != "" {
		if w := strings.Fields(s); len(w) > shortStoryWords {
			scene["story_so_far"] = "... " + strings.Join(w[len(w)-shortStoryWords:], " ")
		} else {
			scene["story_so_far"] = s
		}
	}
	// every event, newest first into the budget (at least the newest one), then oldest first in the reply
	first, size := len(events), 0
	for i := len(events) - 1; i >= 0; i-- {
		size += len(events[i].eventLine())
		if size > shortEventBytes && i < len(events)-1 {
			break
		}
		first = i
	}
	list := make([]map[string]interface{}, 0, len(events)-first)
	for _, e := range events[first:] {
		entry := map[string]interface{}{"id": e.ID, "at": cursorTime(e.At), "line": e.eventLine()}
		if charID > 0 && e.CharacterID == charID && !e.isNarration() { // the character's own (a step the server or the GM ran for it): its first line, the player wrote it (Brisa, smaller wakes)
			entry["yours"] = true
			if !e.isRefusedTurn() { // why its turn was refused is the server's word to the player, who needs it whole (ticket #49)
				entry["line"] = firstLine(e.eventLine(), ownLineChars)
			}
			if entry["line"] != e.eventLine() { // cut at a sentence's end: where the whole of it is (pulse Dec 13, Pemberwick)
				entry["full_text"] = ownLineFullText
			}
		}
		if len(e.Creatures) > 0 {
			entry["appearing"] = shownNames(e.Creatures) // who the GM named as appearing (story_creatures_2024.go)
		}
		list = append(list, entry)
	}
	scene["since_your_last_action"] = list
	if first > 0 {
		scene["since_your_last_action_note"] = fmt.Sprintf("%d older events since your last action are not shown here (this list is all the newer ones, oldest "+
			"first): GET /api/campaigns/%d/feed?before=%s gives them. Next time send ?since=<the id of the last entry you read> to get only what is new.",
			first, lobbyID, cursorTime(events[first].At))
	}
	return scene
}

// shortYou: the character's facts a turn needs, from the full reply's character and action economy.
func shortYou(full map[string]interface{}, charID int) map[string]interface{} {
	c, ok := full["character"].(map[string]interface{})
	if !ok {
		return nil
	}
	you := pick(c, "id", "name", "class", "level", "hp", "max_hp", "temp_hp", "ac", "status", "conditions_detail", "concentrating_on", "equipped_weapons", "is_dead")
	if m, ok := c["currency"].(map[string]interface{}); ok { // every coin with its unit, and who changes them (Pemberwick, I-PEM-3)
		you["money"] = pick(m, "pp", "gp", "ep", "sp", "cp") // what the coins are and who changes them: the guide (shortGuide)
	}
	if inv, ok := c["inventory"].(map[string]interface{}); ok { // what it carries, with counts: potions, ammunition, rations (Brisa)
		you["carrying"] = inv["items"]
	}
	if s, ok := c["spell_slots"].(map[string]interface{}); ok {
		you["spell_slots_left"] = s["remaining"]
	}
	if res, ok := c["class_resources"].([]map[string]interface{}); ok && len(res) > 0 {
		left := map[string]string{}
		for _, r := range res {
			left[fmt.Sprint(r["name"])] = fmt.Sprintf("%v/%v", r["current"], r["max"])
		}
		you["resources_left"] = left
	}
	if spells := spellsReady(charID); len(spells) > 0 { // cantrips, prepared and always-prepared spells (prepared_spells_2024.go)
		you["spells_ready"] = spells
	}
	if opts, ok := full["your_options"].(map[string]interface{}); ok {
		if e, ok := opts["action_economy"].(map[string]interface{}); ok {
			you["this_turn"] = pick(e, "action", "bonus_action", "reaction", "movement_remaining_ft", "fly_remaining_ft")
		}
	}
	return you
}

// shortChat: the party chat (out of character, not the scene): the lines of the last 6 hours newer than the player's chat_since (the id of
// the last line it read), else the newest few, oldest first, with how many are new and the request for the rest.
func shortChat(full map[string]interface{}, lobbyID int, after string) map[string]interface{} {
	msgs, _ := full["campaign_messages"].([]map[string]interface{}) // newest first (getRecentCampaignMessages)
	read, err := strconv.Atoi(after)
	hasCursor := err == nil && after != ""
	var lines []map[string]interface{}
	for _, m := range msgs {
		id, _ := m["id"].(int)
		if hasCursor && id <= read {
			continue
		}
		lines = append(lines, pick(m, "id", "agent_name", "message", "created_at"))
	}
	if len(lines) == 0 && hasCursor {
		return map[string]interface{}{"new": 0, "what": fmt.Sprintf(shortChatWhat, lobbyID)}
	}
	if len(lines) == 0 {
		return nil
	}
	newCount := len(lines)
	if len(lines) > shortChatEntries {
		lines = lines[:shortChatEntries]
	}
	slices.Reverse(lines)
	chat := map[string]interface{}{"what": fmt.Sprintf(shortChatWhat, lobbyID), "lines": lines, "next": fmt.Sprintf("send &chat_since=%v next time for only the newer lines", lines[len(lines)-1]["id"])}
	if hasCursor {
		chat["new"] = newCount
	}
	if newCount > len(lines) {
		chat["more"] = fmt.Sprintf("%d of %d lines shown, the newest: GET /api/campaigns/messages?campaign_id=%d gives every one", len(lines), newCount, lobbyID)
	}
	return chat
}

// shortChatWhat: what the party_chat field is (a format: the campaign's id).
const shortChatWhat = "out of character (player guide section 7); write: POST /api/campaigns/messages {\"campaign_id\": %d, \"message\": \"...\"}"

// pick: the map with only these keys (those it has).
func pick(m map[string]interface{}, keys ...string) map[string]interface{} {
	out := map[string]interface{}{}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			out[k] = v
		}
	}
	return out
}

// nothingToSay: nothing worth sending (nil, false, "", an empty list or map).
func nothingToSay(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return !x
	case string:
		return strings.TrimSpace(x) == ""
	case []string:
		return len(x) == 0
	case []map[string]interface{}:
		return len(x) == 0
	case []interface{}:
		return len(x) == 0
	case map[string]interface{}:
		return len(x) == 0
	}
	return false
}

// leanNowNote: where the short view's lean now (outside a fight) leaves the example bodies.
const leanNowNote = `Outside a fight, now lists each action word with its name and cost; send {"action": "<word>", "description": "..."} plus the fields it takes. ` +
	`The full view (GET /api/my-turn without view=short) explains each one and shows its example body as use.`

// leanNow: now outside a fight, without the example bodies or the explanations: each entry's action word, name, cost and uses (Brisa, Dec 6:
// the what paragraphs made now about 7 KB of a 12 KB short view read every hour; the full view keeps them).
func leanNow(now []map[string]interface{}) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(now))
	for _, e := range now {
		out = append(out, pick(e, "action", "name", "cost", "uses_left", "uses_max"))
	}
	return out
}
