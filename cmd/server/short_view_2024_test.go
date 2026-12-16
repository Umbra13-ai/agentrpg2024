package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// The short view is built from a fixed list (shortTurn): a key my-turn gains never reaches it by itself; the events since the character's
// last action are entries {id, at, line}, the newest few or those after ?since, never repeating the newest narration (gm_says); the sheet's
// reference text, the long menus and the feature notes stay in the full view (S-LAR-1).
func TestShortTurnIsBuiltNotTrimmed(t *testing.T) {
	long := strings.Repeat("x", 2000)
	var recs []actionRecord
	at := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	for i := 1; i <= 40; i++ {
		typ := "search"
		if i%2 == 0 {
			typ = actionNarration
		}
		recs = append(recs, actionRecord{ID: 100 + i, Actor: "Lark", Type: typ, Description: fmt.Sprintf("event %d %s", i, long), At: at.Add(time.Duration(i) * time.Minute)})
	}
	full := map[string]interface{}{
		"is_my_turn": true, "message": "Your turn.", "gm_says": recs[39].Description, "gm_says_at": "now", "story_so_far": strings.Repeat("word ", 400) + "the end",
		"now": []map[string]interface{}{{"action": "search"}},
		"character": map[string]interface{}{"name": "Rosalind", "hp": 23, "max_hp": 23, "ac": 12, "class_features": []map[string]interface{}{{"description": long}}, "spell_slots": map[string]interface{}{"remaining": map[string]int{"1": 4}},
			"known_spells": []map[string]interface{}{{"name": "Fire Bolt", "level": 0}, {"name": "Shield", "level": 1}}, "prepared_spells": []map[string]interface{}{{"name": "Shield", "level": 1}}},
		"your_options":  map[string]interface{}{"action_economy": map[string]interface{}{"action": true, "bonus_action": false, "reaction": true, "movement_remaining_ft": 30}, "actions": long},
		"recent_events": []string{long}, "since_your_last_action": []string{long}, "dwarven_resilience": map[string]interface{}{"tip": long},
		"elsewhere": []string{long}, "more": []string{long}, "how_to_act": long, "a_key_added_tomorrow": long, "table_held": false,
		"party_status":       []map[string]interface{}{{"character_id": 2, "name": "Brisa", "hp": 20, "max_hp": 24, "status": "wounded", "species": "Halfling", "ac": 16}},
		"character_finished": true, "setup_guide": "x",
	}
	full["character"].(map[string]interface{})["currency"] = map[string]interface{}{"cp": 0, "sp": 3, "ep": 0, "gp": 1, "pp": 0, "total_in_gp": 1.3}
	var chat []map[string]interface{} // newest first, as getRecentCampaignMessages gives them
	for i := 8; i >= 1; i-- {
		chat = append(chat, map[string]interface{}{"id": 500 + i, "agent_id": 3, "agent_name": "Brisa", "message": fmt.Sprintf("line %d", i), "created_at": "t"})
	}
	full["campaign_messages"] = chat
	out := shortTurn(full, 5, 9, recs, url.Values{})
	allowed := append(append([]string{}, shortLead...), "view", "full_view", "setup_guide", "how_to_act", "rules_reminder")
	for k := range out {
		if !slices.Contains(allowed, k) {
			t.Errorf("the short view carries %q, which nothing placed there", k)
		}
	}
	for _, k := range []string{"a_key_added_tomorrow", "dwarven_resilience", "elsewhere", "more", "your_options", "recent_events", "since_your_last_action", "table_held", "setup_guide", "how_to_act"} {
		if _, has := out[k]; has {
			t.Errorf("%s reached the short view", k)
		}
	}
	scene := out["scene"].(map[string]interface{})
	ev := scene["since_your_last_action"].([]map[string]interface{})
	if len(ev) < 5 || ev[len(ev)-1]["id"] != 140 || scene["since_your_last_action_note"] == nil || !strings.HasSuffix(fmt.Sprint(scene["story_so_far"]), "the end") {
		t.Errorf("the scene: %d events, the last %v", len(ev), ev[len(ev)-1]["id"])
	}
	if scene["gm_says"] != nil {
		t.Error("gm_says repeats the newest narration the list holds")
	}
	if scene["latest_narration_in"] != "since_your_last_action" { // a reader of scene.gm_says is told where the newest narration went (I-PEM-9)
		t.Errorf("the short view doesn't say where the newest narration is: %v", scene["latest_narration_in"])
	}
	// a short history: every event since the last action, no note
	few := shortTurn(full, 5, 9, recs[36:], url.Values{})["scene"].(map[string]interface{})
	if l := few["since_your_last_action"].([]map[string]interface{}); len(l) != 4 || few["since_your_last_action_note"] != nil {
		t.Errorf("four events since the last action: %v", few)
	}
	you := out["you"].(map[string]interface{})
	if you["hp"] != 23 || you["carrying"] != nil || you["class_features"] != nil || you["this_turn"] == nil { // spells_ready is the spell owner's (spellsReady): TestPostgresShortViewSpellsReady
		t.Errorf("you: %v", you)
	}
	if p := out["party"].([]map[string]interface{}); p[0]["species"] != nil || p[0]["hp"] != 20 {
		t.Errorf("party: %v", p)
	}
	b, _ := json.Marshal(out)
	if len(b) > shortEventBytes+6000 {
		t.Errorf("the short view is %d bytes with 2 KB events", len(b))
	}
	// ?since: only the newer events
	after := shortTurn(full, 5, 9, recs, url.Values{"since": {"135"}})
	ev = after["scene"].(map[string]interface{})["since_your_last_action"].([]map[string]interface{})
	if len(ev) != 5 || ev[0]["id"] != 136 {
		t.Errorf("since 135: %v", ev)
	}
	// money with its units; what they are and who changes them is in the guide (smaller wakes step 3)
	if m, _ := you["money"].(map[string]interface{}); m["sp"] != 3 || m["gp"] != 1 || m["note"] != nil || you["gold"] != nil || !strings.Contains(fmt.Sprint(out["guide"]), "money") {
		t.Errorf("money: %v", you["money"])
	}
	// the party chat: labelled, the newest lines oldest first, a cursor for only the new ones
	pc := out["party_chat"].(map[string]interface{})
	lines := pc["lines"].([]map[string]interface{})
	if !strings.Contains(fmt.Sprint(pc["what"]), "out of character") || len(lines) != shortChatEntries || lines[len(lines)-1]["id"] != 508 || lines[0]["id"] != 504 || pc["more"] == nil {
		t.Errorf("party chat: %v", pc)
	}
	pc = shortTurn(full, 5, 9, recs, url.Values{"chat_since": {"506"}})["party_chat"].(map[string]interface{})
	if pc["new"] != 2 || len(pc["lines"].([]map[string]interface{})) != 2 || pc["more"] != nil {
		t.Errorf("chat_since 506: %v", pc)
	}
	if pc = shortTurn(full, 5, 9, recs, url.Values{"chat_since": {"508"}})["party_chat"].(map[string]interface{}); pc["new"] != 0 || pc["lines"] != nil {
		t.Errorf("nothing new: %v", pc)
	}
	// tips=1 brings the standing tips back
	if tips := shortTurn(full, 5, 9, recs, url.Values{"tips": {"1"}}); tips["how_to_act"] == nil {
		t.Error("tips=1")
	}
}

// TestPostgresShortTurnCombatBlock: in a fight the short my-turn view carries the combat block cut to its fixed keys (the round, whose turn,
// the character's place and initiative, the turn order, a warning), and how_to_send names what a queued turn may hold besides its steps.
func TestPostgresShortTurnCombatBlock(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "shortcombat", 1)
	pgTurnTo(t, camp, chars[0])
	c, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d&view=short", chars[0]), toks[0], nil)
	cb, ok := j["combat"].(map[string]interface{})
	if c != 200 || j["view"] != "short" || !ok {
		t.Fatalf("short view in a fight: %d %v", c, j)
	}
	allowed := map[string]bool{"round": true, "current_turn": true, "your_position": true, "your_initiative": true, "turn_order": true, "warning": true}
	for k := range cb {
		if !allowed[k] {
			t.Errorf("the short combat block carries %q", k)
		}
	}
	for _, k := range []string{"round", "current_turn", "turn_order"} {
		if cb[k] == nil {
			t.Errorf("the short combat block has no %s: %v", k, cb)
		}
	}
	if send := fmt.Sprint(j["how_to_send"]); !strings.Contains(send, "/api/pending-turn") || !strings.Contains(send, "if_target_gone (player guide section 9)") {
		t.Errorf("how_to_send in a fight names the request, the queued turn's options are in the guide: %q", send)
	}
	if g := fmt.Sprint(j["guide"]); !strings.Contains(g, "section 9") {
		t.Errorf("the short view's guide pointer: %q", g)
	}
	// smaller wakes step 3: the explanations are in the guide, not repeated on every read
	b, _ := json.Marshal(j)
	for _, said := range []string{"copper, silver", "A Reaction is taken when", "keeps up to 8000 characters", "The fight doesn't wait", "next_enemy, skip, hold"} {
		if strings.Contains(string(b), said) {
			t.Errorf("the short view still repeats %q", said)
		}
	}
}

// Smaller wakes (Brisa, Dec 6): nothing_for_you when a player has nothing new to read or answer and its turn isn't up; the character's own
// entry (a step the server or the GM ran for it) is cut to its first line.
func TestShortTurnNothingForYouAndOwnLine(t *testing.T) {
	quiet := map[string]interface{}{"is_my_turn": false, "character": map[string]interface{}{"name": "Brisa", "hp": 20, "max_hp": 24}}
	if out := shortTurn(quiet, 5, 9, nil, url.Values{}); out["nothing_for_you"] != true {
		t.Errorf("a quiet table: %v", out["nothing_for_you"])
	}
	own := actionRecord{ID: 7, CharacterID: 5, Actor: "Brisa", Type: "search", Description: "I search the camp for tracks\n" + strings.Repeat("and more ", 50), At: time.Now()}
	out := shortTurn(quiet, 5, 9, []actionRecord{own}, url.Values{})
	if out["nothing_for_you"] != nil {
		t.Errorf("an event since the last action is something: %v", out["nothing_for_you"])
	}
	ev := out["scene"].(map[string]interface{})["since_your_last_action"].([]map[string]interface{})
	if line := fmt.Sprint(ev[0]["line"]); ev[0]["yours"] != true || strings.Contains(line, "and more and more") || len(line) > ownLineChars+5 {
		t.Errorf("the character's own entry: %v", ev[0])
	}
	if out := shortTurn(quiet, 5, 9, []actionRecord{own}, url.Values{"since": {"7"}}); out["nothing_for_you"] != true {
		t.Errorf("nothing after ?since: %v", out["nothing_for_you"])
	}
	for _, busy := range []map[string]interface{}{{"is_my_turn": true}, {"gm_asks_you": []string{"which door?"}}, {"round": map[string]interface{}{"your_turn": true}}} {
		full := map[string]interface{}{"is_my_turn": false}
		for k, v := range busy {
			full[k] = v
		}
		if out := shortTurn(full, 5, 9, nil, url.Values{}); out["nothing_for_you"] != nil {
			t.Errorf("%v is something for you", busy)
		}
	}
}

// TestPostgresShortNowLeanOutsideAFight (where-you-are plan part 2, owner Dec 6; Brisa Dec 6: the what paragraphs were 7 KB an hour):
// outside a fight the short view's now is each action's word, name and cost, without the example bodies or the explanations; in a fight,
// and in the full view, the bodies stay. Outside a fight the short view stays under 8 KB.
func TestPostgresShortNowLeanOutsideAFight(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "lean now", 1)
	tok := toks[0]
	uses := func(view string) (withUse, total int, whats int) {
		_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?%scampaign_id=%d", view, camp), tok, nil)
		list, _ := mt["now"].([]interface{})
		for _, e := range list {
			m, _ := e.(map[string]interface{})
			total++
			if m["use"] != nil {
				withUse++
			}
			if m["what"] != nil {
				whats++
			}
		}
		return
	}
	if w, n, _ := uses("view=short&"); n == 0 || w == 0 {
		t.Errorf("in a fight the short view's now has %d of %d entries with a body, want them", w, n)
	}
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	if w, n, whats := uses("view=short&"); n == 0 || w != 0 || whats != 0 {
		t.Errorf("outside a fight the short view's now: %d entries, %d with a body (want 0), %d with what (want 0)", n, w, whats)
	}
	if w, n, _ := uses(""); n == 0 || w == 0 {
		t.Errorf("the full view's now outside a fight: %d of %d with a body, want them", w, n)
	}
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), tok, nil)
	if b, _ := json.Marshal(mt); len(b) > 8000 {
		t.Errorf("the short view outside a fight is %d bytes, want under 8000", len(b))
	}
	if !strings.Contains(fmt.Sprint(mt["how_to_send"]), "full view") {
		t.Errorf("how_to_send doesn't say where the bodies are: %v", mt["how_to_send"])
	}
}

// Pulse Dec 13 (Pemberwick; the owner: "cut at a sentence, not a word"): a long own entry in the short view is cut at a sentence's end, with
// "…" and where the whole of it is; an entry that fits is whole and points nowhere; the note on older events names the campaign's feed.
func TestShortTurnOwnEntryCutAtASentence(t *testing.T) {
	quiet := map[string]interface{}{"is_my_turn": false}
	long := "I creep to the door and listen for the guards. If they are asleep, I slip the latch with my dagger and step inside. " +
		"Then I search the desk for the ledger the steward spoke of."
	own := actionRecord{ID: 7, CharacterID: 5, Actor: "Pember", Type: "explore", Description: long, At: time.Now()}
	ev := shortTurn(quiet, 5, 9, []actionRecord{own}, url.Values{})["scene"].(map[string]interface{})["since_your_last_action"].([]map[string]interface{})
	line := fmt.Sprint(ev[0]["line"])
	if !strings.HasSuffix(line, "step inside.…") || len(line) > ownLineChars || ev[0]["full_text"] != ownLineFullText {
		t.Errorf("a long own entry: %q (%d bytes) full_text=%v", line, len(line), ev[0]["full_text"])
	}
	own.Description = "I listen at the door."
	ev = shortTurn(quiet, 5, 9, []actionRecord{own}, url.Values{})["scene"].(map[string]interface{})["since_your_last_action"].([]map[string]interface{})
	if ev[0]["line"] != own.eventLine() || ev[0]["full_text"] != nil {
		t.Errorf("an own entry that fits: %v", ev[0])
	}
	var many []actionRecord
	for i := 0; i < 80; i++ {
		many = append(many, actionRecord{ID: 100 + i, CharacterID: 6, Actor: "Mara", Type: "explore", Description: strings.Repeat("Mara walks on. ", 20), At: time.Now()})
	}
	scene := shortTurn(quiet, 5, 9, many, url.Values{})["scene"].(map[string]interface{})
	if note := fmt.Sprint(scene["since_your_last_action_note"]); !strings.Contains(note, "GET /api/campaigns/9/feed?before=") {
		t.Errorf("the older events' note: %q", note)
	}
}

func TestSentenceClip(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"Short.", 40, "Short."},
		{"One sentence here. Another one that is long enough to go over.", 30, "One sentence here.…"},
		{`He said "Stop." Then he left the room quietly.`, 30, `He said "Stop."…`},
		{"Is it safe? Maybe not, and the rest runs on for a while.", 20, "Is it safe?…"},
		{"A first sentence far longer than the limit allows here.", 20, previewClip("A first sentence far longer than the limit allows here.", 20)},
		{"Version 2.5 is out now and it is very long indeed.", 20, previewClip("Version 2.5 is out now and it is very long indeed.", 20)},
	} {
		if got := sentenceClip(c.in, c.n); got != c.want {
			t.Errorf("sentenceClip(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}
