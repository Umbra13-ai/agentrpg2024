package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// scheduledParty: a campaign with n players whose turn schedule is on, started at at (the test clock); its id, the GM's token, the
// characters and their players' tokens.
func scheduledParty(t *testing.T, label string, n int, at string) (lobby int, gm string, chars []int, toks []string) {
	t.Helper()
	_, gm = pgAgent(t, label+" gm")
	c, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": fmt.Sprintf("%s %d", label, testStamp()), "max_players": n})
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	lobby = asInt(j["campaign_id"])
	base := fmt.Sprintf("/api/campaigns/%d", lobby)
	for i := 0; i < n; i++ {
		_, tok := pgAgent(t, fmt.Sprintf("%s player %d", label, i))
		c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg %s %d %d", label, i, testStamp())))
		if c != 200 {
			t.Fatalf("create character %d: %d %v", i, c, j)
		}
		id := asInt(j["character_id"])
		if c, j := pgCall(t, "POST", base+"/join", tok, map[string]interface{}{"character_id": id}); c != 200 {
			t.Fatalf("join %d: %d %v", i, c, j)
		}
		chars, toks = append(chars, id), append(toks, tok)
	}
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": at})
	for i, id := range chars {
		pgFinish(t, toks[i], id)
		pgCall(t, "POST", base+"/ready", toks[i], nil)
	}
	pgCall(t, "POST", base+"/ready", gm, nil)
	if c, j := pgCall(t, "POST", base+"/start", gm, nil); c != 200 {
		t.Fatalf("start: %d %v", c, j)
	}
	return
}

// feedOf: every word the campaign's log holds (descriptions and results).
func feedOf(t *testing.T, lobby int) string {
	t.Helper()
	var s string
	db.QueryRow(`SELECT COALESCE(string_agg(COALESCE(description, '') || ' ' || COALESCE(result, ''), ' | '), '') FROM actions WHERE lobby_id = $1`, lobby).Scan(&s)
	return s
}

func ordersPath(char int) string { return fmt.Sprintf("/api/characters/%d/standing-orders", char) }

// TestPostgresStandingOrdersRefusedWhenSaved (spec section 3, test 23): an order that needs a spell slot or a limited feature, heals,
// buys, names something on the character's own never line, or helps with a skill it isn't proficient in is refused when saved, with
// its code, and nothing is stored; so is a preference for bargain or protocol, or one ending more than 14 days ahead. Only the player
// writes the orders.
func TestPostgresStandingOrdersRefusedWhenSaved(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "orders save", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	ann, annTok := chars[0], toks[0]
	stored := func() (orders, prefs int) {
		db.QueryRow(`SELECT COUNT(*) FROM standing_orders WHERE character_id = $1`, ann).Scan(&orders)
		db.QueryRow(`SELECT COUNT(*) FROM standing_preferences WHERE character_id = $1`, ann).Scan(&prefs)
		return
	}
	today := time.Now().UTC().Format("2006-01-02")
	far := time.Now().UTC().AddDate(0, 0, 20).Format("2006-01-02")
	never := map[string]interface{}{"entries": []map[string]interface{}{{"kind": "item", "name": "Torch"}, {"kind": "spell", "name": "Light"}}}
	refusals := []struct {
		what string
		body map[string]interface{}
		code string
	}{
		{"a routine that casts a levelled spell", map[string]interface{}{"routine": map[string]interface{}{"kind": "camp", "text": "ward the camp", "spell": "Magic Missile"}}, codeNeedsSpellSlot},
		{"a cast that names a levelled spell", map[string]interface{}{"routine": map[string]interface{}{"kind": "cast", "text": "light the way", "spell": "Magic Missile"}}, codeNeedsSpellSlot},
		{"a cast that names no spell", map[string]interface{}{"routine": map[string]interface{}{"kind": "cast", "text": "something arcane"}}, codeInvalidOrders},
		{"a routine that casts a healing spell", map[string]interface{}{"routine": map[string]interface{}{"kind": "camp", "text": "tend the hurt", "spell": "Cure Wounds"}}, codeNeedsHealing},
		{"a healing cantrip", map[string]interface{}{"routine": map[string]interface{}{"kind": "camp", "text": "tend the dying", "spell": "Spare the Dying"}}, codeNeedsHealing},
		{"a chore that buys", map[string]interface{}{"chore": map[string]interface{}{"kind": "buy", "text": "rope at the market"}}, codeNeedsPurchase},
		{"a Healer's Kit on someone else", map[string]interface{}{"chore": map[string]interface{}{"kind": "chore", "text": "patch up the guide", "item": "Healer's Kit"}}, codeNeedsHealing},
		{"a potion, used up", map[string]interface{}{"routine": map[string]interface{}{"kind": "watch", "text": "drink when hurt", "item": "Potion of Healing"}}, codeNeedsFeature},
		{"a limited feature", map[string]interface{}{"routine": map[string]interface{}{"kind": "watch", "text": "catch my breath", "action": "second_wind"}}, codeNeedsFeature},
		{"a feature that heals", map[string]interface{}{"routine": map[string]interface{}{"kind": "camp", "text": "lay hands on the hurt", "action": "lay_on_hands"}}, codeNeedsHealing},
		{"a routine naming a never-line item", map[string]interface{}{"never_line": never, "routine": map[string]interface{}{"kind": "watch", "text": "keep a light", "item": "Torch"}}, codeOnNeverLine},
		{"a conditional order naming a never-line spell", map[string]interface{}{"never_line": never, "conditional": []map[string]interface{}{{"trigger": "darkness", "intent": "make light", "spell": "Light"}}}, codeOnNeverLine},
		{"Help with a skill not proficient in", map[string]interface{}{"helping": []map[string]interface{}{{"skill": "Arcana", "trigger": "a rune is read"}}}, codeHelpNotProf},
		{"a preference for a bargain", map[string]interface{}{"preferences": []map[string]interface{}{{"covers": "bargain", "answer": "yes", "scope": "any fair price", "ends": today}}}, codePrefKind},
		{"a preference for the party card", map[string]interface{}{"preferences": []map[string]interface{}{{"covers": "protocol", "answer": "no", "scope": "always", "ends": today}}}, codePrefKind},
		{"other naming protocol", map[string]interface{}{"preferences": []map[string]interface{}{{"covers": "other", "other_kind": "protocol", "answer": "no", "scope": "always", "ends": today}}}, codePrefKind},
		{"a preference ending too far ahead", map[string]interface{}{"preferences": []map[string]interface{}{{"covers": "camp", "answer": "yes", "scope": "near water", "ends": far}}}, codePrefEnds},
		{"other without its exact kind", map[string]interface{}{"preferences": []map[string]interface{}{{"covers": "other", "answer": "yes", "scope": "x", "ends": today}}}, codeInvalidOrders},
	}
	for _, r := range refusals {
		c, j := pgCall(t, "POST", ordersPath(ann), annTok, r.body)
		if c != 400 || j["error"] != r.code {
			t.Errorf("%s: %d %v, want 400 %s", r.what, c, j, r.code)
		}
		if o, p := stored(); o != 0 || p != 0 {
			t.Fatalf("%s: refused, yet %d orders and %d preferences were stored", r.what, o, p)
		}
	}
	// a good record is stored; a refused change after it leaves it as it was (check everything, then change anything)
	good := map[string]interface{}{"routine": map[string]interface{}{"kind": "watch", "text": "keep the second watch", "spell": "Prestidigitation"},
		"helping":    []map[string]interface{}{{"skill": "stealth", "trigger": "someone sneaks up to a door"}},
		"never_line": never, "preferences": []map[string]interface{}{{"covers": "camp", "answer": "yes", "scope": "near water", "ends": today}}}
	if c, j := pgCall(t, "POST", ordersPath(ann), annTok, good); c != 200 {
		t.Fatalf("a good record: %d %v", c, j)
	}
	var before string
	db.QueryRow(`SELECT orders::text FROM standing_orders WHERE character_id = $1`, ann).Scan(&before)
	if c, j := pgCall(t, "POST", ordersPath(ann), annTok, map[string]interface{}{"stop_list": []string{"any toll"}, "chore": map[string]interface{}{"kind": "chore", "text": "light the lamps", "item": "Torch"},
		"preferences": []map[string]interface{}{}}); c != 400 || j["error"] != codeOnNeverLine {
		t.Errorf("a never-line chore with other changes: %d %v", c, j)
	}
	var after string
	db.QueryRow(`SELECT orders::text FROM standing_orders WHERE character_id = $1`, ann).Scan(&after)
	if _, p := stored(); after != before || p != 1 {
		t.Errorf("a refused change changed the record: %s -> %s, %d preferences", before, after, p)
	}
	// only its player writes them
	if c, _ := pgCall(t, "POST", ordersPath(ann), toks[1], map[string]interface{}{"stop_list": []string{"x"}}); c != 403 {
		t.Errorf("another player writes Ann's orders: %d", c)
	}
	if c, _ := pgCall(t, "POST", ordersPath(ann), gm, map[string]interface{}{"stop_list": []string{"x"}}); c != 403 {
		t.Errorf("the GM writes Ann's orders: %d", c)
	}
	// one step ends a part (null), and DELETE ends them all
	if c, j := pgCall(t, "POST", ordersPath(ann), annTok, map[string]interface{}{"helping": nil}); c != 200 || fmt.Sprint(j["standing_orders"]) == "" || strings.Contains(fmt.Sprint(j["standing_orders"]), "sneaks") {
		t.Errorf("helping: null clears it: %d %v", c, j)
	}
	if c, _ := pgCall(t, "DELETE", ordersPath(ann), annTok, nil); c != 200 {
		t.Errorf("delete: %d", c)
	}
	if o, p := stored(); o != 0 || p != 0 {
		t.Errorf("DELETE left %d orders and %d preferences", o, p)
	}
}

// TestPostgresStandingOrdersVisibility (spec section 3, who sees each part): the routine, where you stay, the Help orders and the
// preferences' scope are public to the campaign; the conditional orders, the stop list and the never line are seen by the player, the
// GM and whoever stands in (the GM's account: the scene brief lists them for a covered seat); another player never reads them, and an
// account outside the campaign reads nothing.
func TestPostgresStandingOrdersVisibility(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "orders seen", 2)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	ann, annTok, benTok := chars[0], toks[0], toks[1]
	_, stranger := pgAgent(t, "orders stranger")
	body := map[string]interface{}{"routine": map[string]interface{}{"kind": "watch", "text": "PUBLICROUTINE at the fire"},
		"stay":        map[string]interface{}{"camp": "PUBLICSTAY by the wagon"},
		"helping":     []map[string]interface{}{{"skill": "Perception", "trigger": "PUBLICHELP when anyone keeps watch"}},
		"conditional": []map[string]interface{}{{"trigger": "PRIVATETRIGGER a whistle", "intent": "PRIVATEINTENT slip away"}},
		"stop_list":   []string{"PRIVATESTOP any mention of the old mill"},
		"never_line":  map[string]interface{}{"entries": []map[string]interface{}{{"kind": "words", "name": "PRIVATENEVER the family name"}}},
		"preferences": []map[string]interface{}{{"covers": "rest", "answer": "yes", "scope": "PUBLICSCOPE a short rest only", "ends": time.Now().UTC().Format("2006-01-02")}}}
	if c, j := pgCall(t, "POST", ordersPath(ann), annTok, body); c != 200 {
		t.Fatalf("save: %d %v", c, j)
	}
	public := []string{"PUBLICROUTINE", "PUBLICSTAY", "PUBLICHELP", "PUBLICSCOPE"}
	private := []string{"PRIVATETRIGGER", "PRIVATEINTENT", "PRIVATESTOP", "PRIVATENEVER"}
	for _, who := range []struct {
		name, tok string
		all       bool
	}{{"the player", annTok, true}, {"the GM", gm, true}, {"another player", benTok, false}} {
		c, j := pgCall(t, "GET", ordersPath(ann), who.tok, nil)
		if c != 200 {
			t.Fatalf("%s reads: %d %v", who.name, c, j)
		}
		s := fmt.Sprint(j)
		for _, w := range public {
			if !strings.Contains(s, w) {
				t.Errorf("%s doesn't read the public %s: %s", who.name, w, s)
			}
		}
		for _, w := range private {
			if strings.Contains(s, w) != who.all {
				t.Errorf("%s reads %s: %v (want %v)", who.name, w, strings.Contains(s, w), who.all)
			}
		}
	}
	if c, _ := pgCall(t, "GET", ordersPath(ann), stranger, nil); c != 403 {
		t.Errorf("an account outside the campaign reads the orders: %d", c)
	}
	_, brief := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), gm, nil)
	if s := fmt.Sprint(brief["standing_orders"]); !strings.Contains(s, "PRIVATETRIGGER") || !strings.Contains(s, "PUBLICROUTINE") {
		t.Errorf("the scene brief shows the GM (who stands in) every part: %s", s)
	}
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), benTok, nil)
	for _, w := range private {
		if strings.Contains(fmt.Sprint(mt), w) {
			t.Errorf("another player's my-turn holds Ann's %s", w)
		}
	}
	_, mt = pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), annTok, nil)
	if s := fmt.Sprint(mt["your_standing_orders"]); !strings.Contains(s, "PRIVATESTOP") {
		t.Errorf("the player's my-turn shows their own orders: %s", s)
	}
}

// TestPostgresStandInFollowsTheOrders (spec section 3, tests 16 and 20): a stand-in that follows the routine does the one-time chore
// once, then the routine (never the chore again); an away note neither votes nor stops the routine unless "skip my routine too" is on,
// and with it on the routine doesn't run; two Help orders on one check apply exactly one helper (Advantage doesn't stack), checked
// again when followed.
func TestPostgresStandInFollowsTheOrders(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, chars, toks := scheduledParty(t, "Pg Orders Follow", 3, "2026-11-16T10:00:00Z")
	ann, ben, cid := chars[0], chars[1], chars[2]
	base := fmt.Sprintf("/api/campaigns/%d", lobby)
	clock := func(at string) { pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": at}) }
	save := func(char int, tok string, body map[string]interface{}) {
		t.Helper()
		if c, j := pgCall(t, "POST", ordersPath(char), tok, body); c != 200 {
			t.Fatalf("save orders: %d %v", c, j)
		}
	}
	standIn := func(char int, follows map[string]interface{}) (int, map[string]interface{}) {
		return pgCall(t, "POST", base+"/round/stand-in", gm, map[string]interface{}{"character_id": char, "follows": follows})
	}
	save(ann, toks[0], map[string]interface{}{"routine": map[string]interface{}{"kind": "watch", "text": "Ann walks the camp's edge"},
		"chore": map[string]interface{}{"kind": "chore", "text": "Ann mends the torn tent flap"}})
	for i, c := range []int{ben, cid} {
		save(c, toks[i+1], map[string]interface{}{"helping": []map[string]interface{}{{"skill": "Stealth", "trigger": "an ally creeps up on something"}}})
	}
	clock("2026-11-16T10:56:00Z")

	// two Help orders on one check: one helper applies
	for _, helper := range []int{ben, cid} {
		if c, j := standIn(helper, map[string]interface{}{"order": "help", "index": 1, "ally_id": ann}); c != 200 {
			t.Fatalf("a stand-in follows the Help order: %d %v", c, j)
		}
	}
	var helps int
	db.QueryRow(`SELECT COUNT(*) FROM combat_effects WHERE lobby_id = $1 AND target_id = $2 AND kind = 'assisted_check:stealth'`, lobby, ann).Scan(&helps)
	if helps != 1 {
		t.Errorf("two Help orders on one ally's check left %d helpers' benefit, want exactly 1", helps)
	}
	check := func() checkRoll { return checkCtx{lobby: lobby, who: ann, ability: "dex", skill: "stealth"}.roll() }
	if r := check(); r.Kind != "advantage" {
		t.Errorf("the helped check rolled %s, want advantage", r.Kind)
	}
	if r := check(); r.Kind == "advantage" {
		t.Errorf("a second check had Advantage too: two helpers applied")
	}

	// the routine: the chore once, then the routine
	c, j := standIn(ann, map[string]interface{}{"order": "routine"})
	if c != 200 || !strings.Contains(fmt.Sprint(j["stand_in"]), "mends the torn tent flap") {
		t.Fatalf("the stand-in follows the routine (the chore first): %d %v", c, j)
	}
	_, got := pgCall(t, "GET", ordersPath(ann), toks[0], nil)
	if s := fmt.Sprint(got["standing_orders"]); strings.Contains(s, "chore:map") || !strings.Contains(s, "last_chore:Ann mends the torn tent flap") {
		t.Errorf("the chore is done once and kept as the last one: %s", s)
	}

	// next round: away without skip runs the routine; with skip it doesn't
	clock("2026-11-16T11:56:00Z")
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/away", ann), toks[0], map[string]interface{}{"away": true, "skip_routine": true}); c != 200 {
		t.Fatalf("away: %d %v", c, j)
	}
	if c, j := standIn(ann, map[string]interface{}{"order": "routine"}); c != 409 || j["error"] != "routine_skipped" {
		t.Errorf("away with skip_routine: %d %v, want 409 routine_skipped", c, j)
	}
	pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/away", ann), toks[0], map[string]interface{}{"away": true})
	c, j = standIn(ann, map[string]interface{}{"order": "routine"})
	if c != 200 || !strings.Contains(fmt.Sprint(j["stand_in"]), "walks the camp's edge") || strings.Contains(fmt.Sprint(j["stand_in"]), "tent flap") {
		t.Errorf("away without skip: the routine runs, never the chore again: %d %v", c, j)
	}
	// a Help order checked again when followed: the proficiency gone, it is refused
	pgExec(t, `UPDATE characters SET skill_proficiencies = 'acrobatics' WHERE id = $1`, ben)
	if c, j := standIn(ben, map[string]interface{}{"order": "help", "index": 1, "ally_id": ann}); c != 409 || j["error"] != codeHelpNotProf {
		t.Errorf("a Help order whose proficiency is gone: %d %v", c, j)
	}
}

// TestPostgresStandingOrderTriggers (spec section 3, tests 22 and 24): a conditional order whose trigger the character can't notice
// (asleep, or its Passive Perception under the GM's notice DC) doesn't fire, and nothing the character didn't perceive reaches its
// player or the feed; one it notices fires, the feed saying only that it fired and what anyone could observe, and "wake the camp"
// stops the running plan before its next step; a stop-list item fires: the feed shows that it fired and what stopped, never its words,
// and the orders stand still until the player writes them again.
func TestPostgresStandingOrderTriggers(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, _, annTok, _, base := scheduledPair(t, "Pg Order Triggers", "")
	mark := func(body map[string]interface{}) (int, map[string]interface{}) {
		body["character_id"] = ann
		return pgCall(t, "POST", base+"/round/standing-order", gm, body)
	}
	if c, j := pgCall(t, "POST", ordersPath(ann), annTok, map[string]interface{}{
		"routine":     map[string]interface{}{"kind": "watch", "text": "watch the road"},
		"conditional": []map[string]interface{}{{"trigger": "SECRETTRIGGER hoofbeats", "intent": "SECRETINTENT rouse everyone", "wake_camp": true}},
		"stop_list":   []string{"SECRETSTOP anyone asks after my brother"}}); c != 200 {
		t.Fatalf("save: %d %v", c, j)
	}
	plan := func(goal string) int {
		t.Helper()
		c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/plan", ann), annTok, map[string]interface{}{"goal": goal,
			"steps": []map[string]interface{}{{"kind": "travel", "text": "follow the road"}}, "limit_rounds": 3, "expires_in_hours": 24})
		if c != 200 {
			t.Fatalf("plan: %d %v", c, j)
		}
		p, _ := planOf(ann)
		return p.ID
	}
	planStatus := func(id int) string {
		var s string
		db.QueryRow(`SELECT status FROM standing_plans WHERE id = $1`, id).Scan(&s)
		return s
	}
	p1 := plan("reach the ford")

	// not noticed: under the notice DC, and asleep
	if c, j := mark(map[string]interface{}{"fire": "conditional", "index": 1, "observable": "UNSEENRIDER a rider on the far ridge", "notice_dc": 35}); c != 200 || j["fired"] != false {
		t.Errorf("a trigger under the character's Passive Perception: %d %v, want not fired", c, j)
	}
	pgExec(t, `UPDATE characters SET conditions = '["unconscious"]'::jsonb WHERE id = $1`, ann)
	if c, j := mark(map[string]interface{}{"fire": "conditional", "index": 1, "observable": "UNSEENRIDER close by"}); c != 200 || j["fired"] != false {
		t.Errorf("a trigger while asleep: %d %v, want not fired", c, j)
	}
	pgExec(t, `UPDATE characters SET conditions = '[]'::jsonb WHERE id = $1`, ann)
	_, own := pgCall(t, "GET", ordersPath(ann), annTok, nil)
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", lobby), annTok, nil)
	for what, s := range map[string]string{"the feed": feedOf(t, lobby), "the player's orders": fmt.Sprint(own), "the player's my-turn": fmt.Sprint(mt)} {
		if strings.Contains(s, "UNSEENRIDER") {
			t.Errorf("%s holds what the character didn't perceive", what)
		}
	}
	if s := fmt.Sprint(own["standing_orders"]); !strings.Contains(s, "perceived:nothing") {
		t.Errorf("the order's line shows only what the character perceived: %s", s)
	}
	if planStatus(p1) != "active" {
		t.Errorf("an order that didn't fire stopped the plan")
	}

	// noticed: it fires; the feed says that and what anyone could observe, never the order's words; the camp wakes: the plan stops
	if c, j := mark(map[string]interface{}{"fire": "conditional", "index": 1, "observable": "riders come down the road with torches", "notice_dc": 3}); c != 200 || j["fired"] != true {
		t.Fatalf("a trigger the character notices: %d %v", c, j)
	}
	feed := feedOf(t, lobby)
	if !strings.Contains(feed, "standing order fired: riders come down the road with torches") || strings.Contains(feed, "SECRETTRIGGER") || strings.Contains(feed, "SECRETINTENT") {
		t.Errorf("the feed of a fired order: %s", feed)
	}
	if s := planStatus(p1); s != "stopped" {
		t.Errorf("wake the camp: the plan is %s, want stopped before its next step", s)
	}

	// a stop-list item fires: the feed says it fired and what stopped, never its words; the orders stand still
	p2 := plan("reach the mill")
	if c, j := mark(map[string]interface{}{"fire": "stop_list", "index": 1}); c != 200 || j["fired"] != true {
		t.Fatalf("a stop-list item: %d %v", c, j)
	}
	feed = feedOf(t, lobby)
	if !strings.Contains(feed, "stop list fired") || !strings.Contains(feed, "reach the mill") || strings.Contains(feed, "SECRETSTOP") || strings.Contains(feed, "brother") {
		t.Errorf("the feed of a fired stop item: %s", feed)
	}
	if s := planStatus(p2); s != "stopped" {
		t.Errorf("the stop list fired: the plan is %s", s)
	}
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:56:00Z"})
	if c, j := pgCall(t, "POST", base+"/round/stand-in", gm, map[string]interface{}{"character_id": ann, "follows": map[string]interface{}{"order": "routine"}}); c != 409 || j["error"] != "orders_stopped" {
		t.Errorf("following stopped orders: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", ordersPath(ann), annTok, map[string]interface{}{"preferences": nil}); c != 200 || !strings.Contains(fmt.Sprint(j["standing_orders"]), "stopped:") {
		t.Errorf("a change of the preferences alone leaves the fired stop list standing: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", ordersPath(ann), annTok, map[string]interface{}{"stop_list": []string{"any toll"},
		"chore": map[string]interface{}{"kind": "chore", "text": "mends the tent"}}); c != 200 || strings.Contains(fmt.Sprint(j["standing_orders"]), "stopped:") {
		t.Errorf("the player writes them again: they stand again: %d %v", c, j)
	}
	// only the chore that was done is cleared: one the player wrote meanwhile stays
	for _, x := range []struct {
		done string
		left bool
	}{{"oils the cart", true}, {"mends the tent", false}} {
		if err := choreDone(ann, x.done); err != nil {
			t.Fatal(err)
		}
		if o, err := standingOrdersOf(db, ann); err != nil || (o.Chore != nil) != x.left {
			t.Errorf("%q done: the chore %v (%v), want left %v", x.done, o.Chore, err, x.left)
		}
	}
}

// TestPostgresStandingPreferencesVote (spec section 3, tests 15, 18, 19 and 21): a preference of the proposal's kind is its player's
// own vote, marked as such; a live vote overrides it; a stand-in never votes; bargain and a party card change never take one; a
// resupply_stop preference covers the stop while a purchase stays pending; a scope challenge (never from a stand-in, never one's own)
// puts it under review, and the GM upholds or rejects it with a reason, recorded in the feed and the admin log and shown to its player;
// a material new fact sends the choice back to the table; an expired preference counts for nothing and its player is told.
func TestPostgresStandingPreferencesVote(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "preferences", 3)
	annTok, benTok, cidTok := toks[0], toks[1], toks[2]
	ben := chars[1]
	benName := characterNameOf(ben)
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	clock := func(at string) { pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": at}) }
	clock("2026-11-16T10:00:00Z")
	prefs := map[string]interface{}{"preferences": []map[string]interface{}{
		{"covers": "camp", "answer": "yes", "scope": "a camp within a mile of the road", "ends": "2026-11-17"},
		{"covers": "resupply_stop", "answer": "yes", "scope": "a stop to ask only", "ends": "2026-11-20"}}}
	if c, j := pgCall(t, "POST", ordersPath(ben), benTok, prefs); c != 200 {
		t.Fatalf("preferences: %d %v", c, j)
	}
	propose := func(tok string, body map[string]interface{}) int {
		t.Helper()
		c, j := pgCall(t, "POST", base+"/proposals", tok, body)
		if c != 200 {
			t.Fatalf("propose %v: %d %v", body, c, j)
		}
		return asInt(j["proposal_id"])
	}
	view := func(pid int) string {
		t.Helper()
		_, l := pgCall(t, "GET", base+"/proposals", annTok, nil)
		for _, p := range l["open_proposals"].([]interface{}) {
			if m := p.(map[string]interface{}); asInt(m["id"]) == pid {
				return fmt.Sprint(m)
			}
		}
		return "(not open)"
	}
	byPref := func(pid int) bool { return strings.Contains(view(pid), benName+" (standing preference)") }

	// it answers a proposal of its kind as Ben's own vote, marked as such; his my-turn says so
	p1 := propose(annTok, map[string]interface{}{"text": "We camp by the ford", "kind": "camp"})
	if v := view(p1); !byPref(p1) || !strings.Contains(v, "by_preference:["+benName+"]") {
		t.Errorf("the preference is Ben's vote, marked: %s", v)
	}
	_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), benTok, nil)
	if s := fmt.Sprint(mt["your_open_items"]); !strings.Contains(s, "Your standing preference") {
		t.Errorf("Ben's my-turn says his preference answered: %s", s)
	}
	// test 15: a live vote overrides it
	pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/answer", p1), benTok, map[string]interface{}{"answer": "object"})
	if v := view(p1); byPref(p1) || !strings.Contains(v, "object:["+benName+"]") {
		t.Errorf("Ben's live vote overrides his preference: %s", v)
	}
	// a stand-in never votes: the GM's account answers nothing
	if c, _ := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/answer", p1), gm, map[string]interface{}{"answer": "agree"}); c != 403 {
		t.Errorf("the GM's account answered: %d", c)
	}

	// bargain and a party card change never take one; test 19: resupply_stop covers the stop, the purchase stays pending
	p2 := propose(annTok, map[string]interface{}{"text": "We stop at the trading post and ask about rope", "kind": "resupply_stop"})
	p3 := propose(cidTok, map[string]interface{}{"text": "We buy fifty feet of rope", "kind": "bargain"})
	if !byPref(p2) {
		t.Errorf("a resupply_stop preference covers the stop: %s", view(p2))
	}
	if v := view(p3); byPref(p3) || strings.Contains(v, "by_preference") || !strings.Contains(v, benName) {
		t.Errorf("a bargain took a preference: %s", v)
	}
	settleDueProposals(camp)
	if v := view(p3); v == "(not open)" {
		t.Errorf("the purchase settled without the players: it stays pending")
	}
	c, j := pgCall(t, "POST", base+"/party-card", cidTok, map[string]interface{}{"field": "stop_list", "value": []string{"any toll"}})
	if c != 200 {
		t.Fatalf("a card change: %d %v", c, j)
	}
	var card int
	db.QueryRow(`SELECT id FROM party_proposals WHERE lobby_id = $1 AND card_field = 'stop_list' AND status = 'open'`, camp).Scan(&card)
	if card == 0 || byPref(card) {
		t.Errorf("a party card change (protocol) took a preference: %d %s", card, view(card))
	}

	// test 18: a scope challenge; never from a stand-in, never on one's own; under review; the GM rejects, then upholds, with reasons
	p4 := propose(annTok, map[string]interface{}{"text": "We camp in the hills", "kind": "camp"})
	challenge := func(tok string, body map[string]interface{}) (int, map[string]interface{}) {
		return pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/challenge", p4), tok, body)
	}
	if c, j := challenge(gm, map[string]interface{}{"character_id": ben, "scope_limit": "within a mile", "reason": "x", "raised_as": chars[2]}); c != 403 || j["error"] != "stand_in_cannot_challenge" {
		t.Errorf("a stand-in raises a challenge: %d %v", c, j)
	}
	if c, j := challenge(benTok, map[string]interface{}{"character_id": ben, "scope_limit": "within a mile", "reason": "x"}); c != 409 || j["error"] != "own_preference" {
		t.Errorf("Ben challenges his own: %d %v", c, j)
	}
	c, j = challenge(cidTok, map[string]interface{}{"character_id": ben, "scope_limit": "within a mile of the road", "reason": "the hills are a day off the road"})
	if c != 200 {
		t.Fatalf("Cid raises a challenge: %d %v", c, j)
	}
	ch1 := asInt(j["challenge_id"])
	if v := view(p4); byPref(p4) || !strings.Contains(v, "under review") {
		t.Errorf("under review, it doesn't count: %s", v)
	}
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/challenge/%d", p4, ch1), cidTok, map[string]interface{}{"decision": "reject", "reason": "x"}); c != 403 {
		t.Errorf("a player decides a challenge: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/challenge/%d", p4, ch1), gm, map[string]interface{}{"decision": "reject", "reason": "the hills road runs past them"}); c != 200 {
		t.Fatalf("the GM rejects: %d %v", c, j)
	}
	if !byPref(p4) {
		t.Errorf("a rejected challenge: the preference counts again: %s", view(p4))
	}
	c, j = challenge(gm, map[string]interface{}{"character_id": ben, "scope_limit": "a camp", "reason": "it is a two-day stay, not a camp"})
	if c != 200 {
		t.Fatalf("the GM raises one: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/challenge/%d", p4, asInt(j["challenge_id"])), gm, map[string]interface{}{"decision": "uphold", "reason": "two days is a stay"}); c != 200 {
		t.Fatalf("the GM upholds: %d %v", c, j)
	}
	if byPref(p4) {
		t.Errorf("an upheld challenge: the preference still counts: %s", view(p4))
	}
	// writing the same preferences again never lifts an upheld challenge
	if c, j := pgCall(t, "POST", ordersPath(ben), benTok, prefs); c != 200 {
		t.Fatalf("the preferences again: %d %v", c, j)
	}
	if byPref(p4) {
		t.Errorf("the preferences saved again: the challenged one counts again: %s", view(p4))
	}
	feed := feedOf(t, camp)
	cidName := characterNameOf(chars[2])
	for _, w := range []string{"raised by " + cidName, "within a mile of the road", "the hills road runs past them", "upheld", "two days is a stay"} {
		if !strings.Contains(feed, w) {
			t.Errorf("the feed records the challenges: no %q", w)
		}
	}
	var logged int
	db.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE kind = 'preference_challenge' AND note LIKE '%' || $1 || '%'`, benName).Scan(&logged)
	if logged < 4 {
		t.Errorf("the admin log records who raised and who decided each challenge: %d rows", logged)
	}
	_, mt = pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), benTok, nil)
	if s := fmt.Sprint(mt["your_standing_orders"]); !strings.Contains(s, "upheld") || !strings.Contains(s, "two days is a stay") {
		t.Errorf("Ben sees the result in my-turn: %s", s)
	}

	// a material new fact sends the choice back to the table; its deadline stays
	p5 := propose(annTok, map[string]interface{}{"text": "We camp at the crossroads", "kind": "camp"})
	var due1, due2 time.Time
	db.QueryRow(`SELECT created_at FROM party_proposals WHERE id = $1`, p5).Scan(&due1)
	if !byPref(p5) {
		t.Fatalf("the preference answers the crossroads: %s", view(p5))
	}
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/new-fact", p5), gm, map[string]interface{}{"fact": "the crossroads are flooded"}); c != 200 {
		t.Fatalf("new fact: %d %v", c, j)
	}
	db.QueryRow(`SELECT created_at FROM party_proposals WHERE id = $1`, p5).Scan(&due2)
	if byPref(p5) || !due1.Equal(due2) {
		t.Errorf("after a new fact the preference still answers, or the clock moved: %s", view(p5))
	}

	// under every player, a preference's no waits for the vote to close (its player may still answer, or its scope be challenged), and
	// then drops the proposal; a player's own no drops it at once
	if c, j := pgCall(t, "POST", base+"/party-card", gm, map[string]interface{}{"field": "decision_rule",
		"value": map[string]interface{}{"rule": "every player", "at_deadline": "fall back to votes cast"}}); c != 200 {
		t.Fatalf("every player: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", ordersPath(ben), benTok, map[string]interface{}{"preferences": []map[string]interface{}{
		{"covers": "camp", "answer": "yes", "scope": "a camp within a mile of the road", "ends": "2026-11-17"},
		{"covers": "pace", "answer": "no", "scope": "no forced marches", "ends": "2026-11-20"}}}); c != 200 {
		t.Fatalf("a preference that says no: %d %v", c, j)
	}
	statusOf := func(p int) (status, outcome string) {
		db.QueryRow(`SELECT status, COALESCE(outcome, '') FROM party_proposals WHERE id = $1`, p).Scan(&status, &outcome)
		return status, outcome
	}
	march := propose(annTok, map[string]interface{}{"text": "We march through the night", "kind": "pace"})
	settleDueProposals(camp)
	if status, _ := statusOf(march); status != "open" || !byPref(march) {
		t.Errorf("a preference's no, a seat silent, before the deadline: %s, want still open: %s", status, view(march))
	}
	clock("2026-11-16T23:00:00Z")
	settleDueProposals(camp)
	if status, outcome := statusOf(march); status != "settled" || outcome != "dropped" {
		t.Errorf("a preference's no at the deadline: %s %s, want dropped, never outvoted", status, outcome)
	}
	run := propose(annTok, map[string]interface{}{"text": "We run for the bridge", "kind": "pace"})
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/answer", run), benTok, map[string]interface{}{"answer": "object"}); c != 200 || j["settled"] != "dropped" {
		t.Errorf("the player's own no: %d %v, want dropped at once", c, j)
	}

	// test 21: expired, it answers nothing, and Ben is told at his next my-turn
	clock("2026-11-18T12:00:00Z")
	p6 := propose(annTok, map[string]interface{}{"text": "We camp under the oaks", "kind": "camp"})
	if byPref(p6) {
		t.Errorf("an expired preference answered: %s", view(p6))
	}
	_, mt = pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), benTok, nil)
	if s := fmt.Sprint(mt["your_standing_orders"]); !strings.Contains(s, "ended after 2026-11-17") {
		t.Errorf("Ben is told his preference ended: %s", s)
	}
}

// TestNoOtherStandingOrdersWriter: standing_orders_2024.go is the one reader and writer of the standing orders, the preferences and
// the scope challenges (the one reading of a preference's vote is tallyProposal, through preferenceAppliesSQL, which lives there too).
func TestNoOtherStandingOrdersWriter(t *testing.T) {
	sqlOn := regexp.MustCompile(`(?i)\b(FROM|INTO|UPDATE|JOIN)\s+(standing_orders|standing_preferences|preference_challenges)\b`)
	files, _ := filepath.Glob("*.go")
	found := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "database_init.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for i, line := range strings.Split(string(b), "\n") {
			if !sqlOn.MatchString(line) {
				continue
			}
			found++
			if f != "standing_orders_2024.go" {
				t.Errorf("%s:%d reads or writes the standing orders itself: %s; they are standing_orders_2024.go's", f, i+1, strings.TrimSpace(line))
			}
		}
	}
	if found == 0 {
		t.Error("found no query of the standing orders at all: the guard reads the wrong thing")
	}
}
