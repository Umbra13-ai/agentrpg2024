package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresPlaytestDec5 (the Dec 4-5 reports: I-WREN-2, I-THISTLE-19/20, I-ALDEN-8 to 13, S-WREN-2, Calla's Dec 5 list):
//   - answering a party proposal is table talk: the player's story action for the beat is still there (I-WREN-2, Calla 3);
//   - a proposal's view says how it settles (Calla 4);
//   - a narration with "rest": "long" passes the night once and rests everyone present, eating a ration each (I-THISTLE-20, Calla 1, 5);
//     a narration that tells of a rest without it gets a rest_tip;
//   - the GM finishes a Long Rest without passing time with advance_time false; a player can't (Calla 2);
//   - the GM inbox carries the whole text of a long declaration (I-ALDEN-11);
//   - round_wrap with no round to wrap is refused and records nothing (I-ALDEN-13);
//   - private notes hold 8,000 characters and take append (S-WREN-2);
//   - with the turn schedule, a Long Rest the story clock refuses is refused when sent, not queued (I-THISTLE-19, I-ALDEN-10), and a
//     seat that only spoke shows spoke_only (I-ALDEN-9).
func TestPostgresPlaytestDec5(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "dec5", 2)
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	pgExec(t, `UPDATE characters SET species = 'human' WHERE id IN ($1, $2)`, chars[0], chars[1]) // no Trance: a Long Rest is 8 hours
	narrate := func(body map[string]interface{}) (int, map[string]interface{}) {
		body["campaign_id"] = camp
		return pgCall(t, "POST", "/api/gm/narrate", gm, body)
	}
	if c, j := narrate(map[string]interface{}{"narration": "The caravan halts at dusk."}); c != 200 {
		t.Fatalf("narrate: %d %v", c, j)
	}

	// I-WREN-2: an answer to a proposal leaves the beat's story action
	c, j := pgCall(t, "POST", base+"/proposals", toks[0], map[string]interface{}{"text": "We rest here with two-hour watches"})
	if c != 200 || j["settles_how"] == nil {
		t.Fatalf("propose: %d %v (want settles_how)", c, j)
	}
	pid := int(j["proposal_id"].(float64))
	if c, j := pgCall(t, "POST", fmt.Sprintf("%s/proposals/%d/answer", base, pid), toks[1], map[string]interface{}{"answer": "agree"}); c != 200 {
		t.Fatalf("answer: %d %v", c, j)
	}
	for i := 0; i < 2; i++ {
		if c, j := pgCall(t, "POST", "/api/action", toks[i], map[string]interface{}{"character_id": chars[i], "action": "declare", "description": "takes the first watch by the wagons"}); c == 409 {
			t.Errorf("character %d's story action after proposing or answering: %d %v", i, c, j)
		}
	}
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), toks[0], nil); !strings.Contains(fmt.Sprint(mt["open_proposals"]), "Silence isn't consent") {
		t.Errorf("open_proposals doesn't say how it settles: %v", mt["open_proposals"])
	}

	// I-ALDEN-11: the inbox carries the whole of a long declaration
	long := "studies the stranger's boots and cloak for road dust, " + strings.Repeat("and the way he stands when the wind turns, ", 6) + "then says nothing yet"
	narrate(map[string]interface{}{"narration": "A stranger waits on the road."})
	pgCall(t, "POST", "/api/action", toks[1], map[string]interface{}{"character_id": chars[1], "action": "declare", "description": long})
	_, inbox := pgCall(t, "GET", fmt.Sprintf("/api/gm/inbox?campaign_id=%d", camp), gm, nil)
	if !strings.Contains(fmt.Sprint(inbox), "then says nothing yet") {
		t.Errorf("the inbox lost the end of a long declaration: %v", inbox)
	}

	// I-THISTLE-20, Calla 1 and 5: a narrated Long Rest rests everyone, once on the story clock, and eats a ration (the "tracked" rule:
	// one per Long Rest, what campaigns started before Dec 10 keep; rations_daily_2024.go)
	pgExec(t, `UPDATE lobbies SET table_rules = COALESCE(table_rules, '{}')::jsonb || '{"food_and_water":"tracked"}'::jsonb WHERE id = $1`, camp)
	pgExec(t, `UPDATE characters SET hp = 1, inventory = '[{"id": "r1", "name": "Rations", "quantity": 2}]' WHERE id = $1`, chars[0])
	var before, after int64
	db.QueryRow(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp).Scan(&before)
	c, j = narrate(map[string]interface{}{"narration": "The night passes quietly under the canvas.", "rest": "long"})
	if c != 200 {
		t.Fatalf("narrate with rest: %d %v", c, j)
	}
	db.QueryRow(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp).Scan(&after)
	if after-before != 4800 {
		t.Errorf("the narrated night moved the story clock %d rounds, want 4800 (once for the party)", after-before)
	}
	var hp, maxHP int
	db.QueryRow(`SELECT hp, max_hp FROM characters WHERE id = $1`, chars[0]).Scan(&hp, &maxHP)
	if hp != maxHP {
		t.Errorf("after the narrated Long Rest: HP %d of %d", hp, maxHP)
	}
	if rationsLeft(chars[0]) != 1 || !strings.Contains(fmt.Sprint(j["rest"]), "Ate one ration") {
		t.Errorf("the Long Rest's ration: %d left, reply %v", rationsLeft(chars[0]), j["rest"])
	}
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), toks[0], nil); !strings.Contains(fmt.Sprint(mt["your_open_items"]), "one ration left") {
		t.Errorf("one ration left isn't in the open items: %v", mt["your_open_items"])
	}
	if _, j := narrate(map[string]interface{}{"narration": "They make camp and sleep through the night."}); j["rest_tip"] == nil {
		t.Errorf("a narration telling of a rest without rest: no rest_tip in %v", j)
	}
	// Calla, Dec 6: a meal told in the story deducts nothing (the Long Rest eats the day's ration) and the reply says so
	left := rationsLeft(chars[0])
	if _, j := narrate(map[string]interface{}{"narration": "By the fire, Calla ate her evening ration."}); j["meal_tip"] == nil || rationsLeft(chars[0]) != left {
		t.Errorf("a narrated meal: meal_tip %v, rations %d (was %d)", j["meal_tip"], rationsLeft(chars[0]), left)
	}
	if mentionsMeal("The ration of light is thin; the mealy-mouthed guard eats his words.") {
		t.Errorf("mentionsMeal read a meal where there is none")
	}

	// Calla 2: the GM finishes a Long Rest without passing time; a player can't
	pgExec(t, `UPDATE characters SET hp = 1 WHERE id = $1`, chars[1])
	db.QueryRow(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp).Scan(&before)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[1]), toks[1], map[string]interface{}{"type": "long", "advance_time": false}); c != 403 {
		t.Errorf("a player's advance_time false: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[1]), gm, map[string]interface{}{"type": "long", "advance_time": false}); c != 200 {
		t.Errorf("the GM's advance_time false: %d %v", c, j)
	}
	db.QueryRow(`SELECT story_rounds FROM lobbies WHERE id = $1`, camp).Scan(&after)
	db.QueryRow(`SELECT hp, max_hp FROM characters WHERE id = $1`, chars[1]).Scan(&hp, &maxHP)
	if after != before || hp != maxHP {
		t.Errorf("advance_time false: the clock moved %d rounds, HP %d of %d", after-before, hp, maxHP)
	}

	// I-ALDEN-13: no round to wrap
	var n0, n1 int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'narration'`, camp).Scan(&n0)
	if c, j := narrate(map[string]interface{}{"narration": "And so the day ends.", "round_wrap": true}); c != 409 || j["error"] != "round_wrap_unavailable" {
		t.Errorf("round_wrap with no round: %d %v", c, j)
	}
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'narration'`, camp).Scan(&n1)
	if n1 != n0 {
		t.Errorf("a refused round_wrap recorded a narration")
	}

	// S-WREN-2: 8,000 characters and append
	notes := fmt.Sprintf("/api/characters/%d/notes", chars[0])
	if c, j := pgCall(t, "PUT", notes, toks[0], map[string]interface{}{"notes": strings.Repeat("a", 7000)}); c != 200 {
		t.Errorf("7,000 characters of notes: %d %v", c, j)
	}
	if c, j := pgCall(t, "PUT", notes, toks[0], map[string]interface{}{"append": "Bren owes us a favor"}); c != 200 || !strings.HasSuffix(fmt.Sprint(j["your_notes"].(map[string]interface{})["text"]), "\nBren owes us a favor") {
		t.Errorf("append: %d %v", c, j)
	}
	if c, j := pgCall(t, "PUT", notes, toks[0], map[string]interface{}{"append": strings.Repeat("b", 1000)}); c != 400 || j["error"] != "notes_too_long" {
		t.Errorf("an append past the limit: %d %v", c, j)
	}

	// I-THISTLE-19, I-ALDEN-10, I-ALDEN-9: with the schedule on, a too-soon Long Rest is refused when sent; a seat that only spoke shows it
	pgCall(t, "PATCH", base+"/schedule", gm, map[string]interface{}{"state": "on"})
	pgExec(t, `UPDATE characters SET last_long_rest_story = (SELECT story_rounds FROM lobbies WHERE id = $1) WHERE id = $2`, camp, chars[0])
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", chars[0]), toks[0], map[string]interface{}{"type": "long"}); c != 202 || !strings.Contains(fmt.Sprint(j["warning"]), "will fail unless") {
		t.Errorf("a too-soon Long Rest sent in a round: %d %v (want saved with a warning: B1, Dec 10)", c, j)
	}
	var queued int
	db.QueryRow(`SELECT COUNT(*) FROM round_submissions s JOIN campaign_rounds r ON r.id = s.round_id WHERE r.lobby_id = $1 AND s.character_id = $2`, camp, chars[0]).Scan(&queued)
	if queued != 1 {
		t.Errorf("the warned rest: %d submissions saved, want 1", queued)
	}
	pgCall(t, "POST", "/api/action", toks[1], map[string]interface{}{"character_id": chars[1], "action": "speak", "description": "\"Who goes there?\""})
	_, sch := pgCall(t, "GET", base+"/schedule", gm, nil)
	if !strings.Contains(fmt.Sprint(sch["check_in"]), "spoke_only:true") {
		t.Errorf("the seat that only spoke: %v", sch["check_in"])
	}
}

// Calla, Dec 6: every Long Rest eats the day's ration, not only a narration's "rest": "long": the GM's own rest request (after pass_time)
// ate none, and the feed line says it.
func TestPostgresEveryLongRestEatsARation(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "restration", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	hero := chars[0]
	pgExec(t, `UPDATE lobbies SET table_rules = COALESCE(table_rules, '{}')::jsonb || '{"food_and_water":"tracked"}'::jsonb WHERE id = $1`, camp) // one per Long Rest
	pgExec(t, `UPDATE characters SET species = 'human', inventory = '[{"id": "r1", "name": "Rations", "quantity": 3}]' WHERE id = $1`, hero)
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", hero), gm, map[string]interface{}{"type": "long", "advance_time": false})
	if c != 200 {
		t.Fatalf("the GM's Long Rest: %d %v", c, j)
	}
	if rationsLeft(hero) != 2 || !strings.Contains(fmt.Sprint(j["ration"]), "Ate one ration (2 left)") {
		t.Errorf("the GM's Long Rest ate no ration: %d left, reply %v", rationsLeft(hero), j["ration"])
	}
	var line string
	db.QueryRow(`SELECT COALESCE(result, '') FROM actions WHERE character_id = $1 AND action_type = 'long_rest' ORDER BY id DESC LIMIT 1`, hero).Scan(&line)
	if !strings.Contains(line, "Ate one ration") {
		t.Errorf("the feed line doesn't say the ration was eaten: %q", line)
	}
	// the table rule food_and_water "assumed": food isn't tracked, so a Long Rest eats nothing (Penumbra, Dec 7)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/table-rules", camp), gm, map[string]interface{}{"food_and_water": "assumed"}); c != 200 {
		t.Fatalf("table rule: %d %v", c, j)
	}
	c, j = pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", hero), gm, map[string]interface{}{"type": "long", "advance_time": false})
	if c != 200 || rationsLeft(hero) != 2 || !strings.Contains(fmt.Sprint(j["ration"]), "assumed") {
		t.Errorf("a Long Rest with food assumed: %d, %d rations left (want 2), reply %v", c, rationsLeft(hero), j["ration"])
	}
}
