package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// An Influence on a creature whose attitude the GM hasn't set rolls nothing: its record carries no result, the GM's open item says which
// attitude request to send, and the story shows no dice. When the GM sets the attitude, the server rolls the check once for the player:
// one d20 if Indifferent, two if Friendly or Hostile; it is recorded as the player's check, compared with DC 15 (a named NPC has no
// Intelligence score here), and the story shows the dice and the outcome, never the DC. A second ruling rolls nothing more; an
// Influence the GM answers in a narration first is settled without a roll; one on a creature whose attitude is recorded rolls at once
// (owner, Dec 13 2026: "once the GM returns the attitude towards the player, have the server roll the check for the player").
func TestPostgresInfluenceRollsWhenTheGMSetsTheAttitude(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "influence rolls", 1)
	tok, char := toks[0], chars[0]
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	count := func(q string, args ...interface{}) int {
		var n int
		if err := db.QueryRow(q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	influence := func(npc, words string) map[string]interface{} {
		// one action per exploration beat: the GM moves the scene on first (no answers, so no question closes)
		if c, j := pgNewBeat(t, gm, camp, "The road goes on."); c != 200 {
			t.Fatalf("narration before %s: %d %v", npc, c, j)
		}
		c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"campaign_id": camp, "action": "influence", "target": npc, "description": words})
		if c != 200 {
			t.Fatalf("influence %s: %d %v", npc, c, j)
		}
		return j
	}
	attitude := func(npc, att string) map[string]interface{} {
		c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/attitude", camp), gm, map[string]interface{}{"npc": npc, "attitude": att})
		if c != 200 {
			t.Fatalf("attitude %s: %d %v", npc, c, j)
		}
		return j
	}
	lastResult := func(kind string) string {
		var s string
		if err := db.QueryRow(`SELECT COALESCE(result, '') FROM actions WHERE lobby_id = $1 AND action_type = $2 ORDER BY id DESC LIMIT 1`, camp, kind).Scan(&s); err != nil {
			t.Fatalf("%s record: %v", kind, err)
		}
		return s
	}
	twoDice := regexp.MustCompile(`d20\(\d+,\d+→\d+\)`)
	oneDie := regexp.MustCompile(`d20\(\d+\)`)

	// the attitude unknown: nothing is rolled, and the GM is told how to rule it
	j := influence("the travelers", "Marigold urges the travelers to share news of the road north.")
	if r := fmt.Sprint(j["result"]); !strings.Contains(r, "nothing is rolled yet") || strings.Contains(r, "d20(") {
		t.Fatalf("an Influence waiting on the attitude rolls nothing: %s", r)
	}
	if r := lastResult("influence"); r != "" {
		t.Errorf("the waiting Influence's record carries a result: %q", r)
	}
	if n := count(`SELECT COUNT(*) FROM influence_waiting WHERE lobby_id = $1 AND character_id = $2 AND creature_key = 'npc:the travelers' AND settled_at IS NULL`, camp, char); n != 1 {
		t.Fatalf("waiting Influences on the travelers: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM gm_open_items WHERE lobby_id = $1 AND entry LIKE $2 AND resolved_at IS NULL AND detail LIKE $3`, camp, npcQuestionEntry+"the travelers#%", fmt.Sprintf("%%/api/campaigns/%d/gm/attitude%%", camp)); n != 1 {
		t.Errorf("the GM's open item names the attitude request: %d", n)
	}
	if ps := storyPassages(loadStoryRecords(t, camp), nil); len(ps) == 0 || ps[len(ps)-1].Dice != "" {
		t.Errorf("the story shows no dice before the GM rules: %+v", ps)
	}

	// the GM rules Friendly: the server rolls two d20s, once, for the player
	j = attitude("the travelers", "friendly")
	rolls, _ := j["influence_rolls"].([]interface{})
	if len(rolls) != 1 {
		t.Fatalf("the ruling rolls the waiting Influence once: %v", j)
	}
	roll := rolls[0].(map[string]interface{})
	if roll["dc"] != float64(15) || (roll["outcome"] != "SUCCESS" && roll["outcome"] != "FAILURE") || int(roll["character_id"].(float64)) != char {
		t.Errorf("the GM's reply carries the total, DC 15 and the outcome: %v", roll)
	}
	res := lastResult("influence_check")
	if !twoDice.MatchString(res) || !strings.Contains(res, "→ "+fmt.Sprint(roll["outcome"])) {
		t.Errorf("a Friendly creature's Influence is two d20s and its outcome: %q", res)
	}
	// a kept 10 ("d20(8,10→10)") reads like a floor of 10, so the box declines it by design (d20Unclear) and the line shows as written;
	// any other roll reads as one box (the dice are random: about 1 roll in 20 keeps a 10)
	if b := readRollBox(res); d20Unclear.MatchString(res) {
		if b != nil {
			t.Errorf("a kept 10 is read as a box though its form is unclear: %+v (%q)", b, res)
		}
	} else if b == nil || len(b.Rows) != 1 {
		t.Errorf("the rolled Influence reads as one roll box: %+v (%q)", b, res)
	}
	if shown := playerText(res); strings.Contains(shown, "DC") {
		t.Errorf("what players read of the roll names the DC: %q", shown)
	}
	if ps := storyPassages(loadStoryRecords(t, camp), nil); len(ps) == 0 || ps[len(ps)-1].Dice == "" {
		t.Errorf("the story shows the rolled check: %+v", ps)
	}
	if j = attitude("the travelers", "hostile"); j["influence_rolls"] != nil {
		t.Errorf("a second ruling rolls nothing more: %v", j["influence_rolls"])
	}
	if n := count(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'influence_check'`, camp); n != 1 {
		t.Errorf("influence checks recorded: %d, want 1", n)
	}

	// the attitude recorded (Hostile now): the Influence rolls at once, and nothing waits
	j = influence("the travelers", "Marigold tries once more to win the travelers over.")
	if r := fmt.Sprint(j["result"]); !strings.Contains(r, "who is Hostile") || !twoDice.MatchString(r) {
		t.Errorf("an Influence on a creature with a recorded attitude rolls at once: %s", r)
	}
	if n := count(`SELECT COUNT(*) FROM influence_waiting WHERE lobby_id = $1 AND settled_at IS NULL`, camp); n != 0 {
		t.Errorf("waiting Influences after one rolled at once: %d", n)
	}

	// Indifferent: one d20
	influence("the miller", "Marigold asks the miller to lend us his cart.")
	attitude("the miller", "indifferent")
	if res := lastResult("influence_check"); !oneDie.MatchString(res) || twoDice.MatchString(res) {
		t.Errorf("an Indifferent creature's Influence is one d20: %q", res)
	}

	// answered in a narration before a ruling: the wait ends without a roll
	influence("the ferryman", "Marigold urges the ferryman to take us across tonight.")
	if c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp,
		"narration": "The ferryman shakes his head and points at the storm.", "answers": []map[string]interface{}{{"character_id": char, "npc": "the ferryman"}}}); c != 200 {
		t.Fatalf("narration answering the ferryman: %d %v", c, j)
	}
	if n := count(`SELECT COUNT(*) FROM influence_waiting WHERE lobby_id = $1 AND creature_key = 'npc:the ferryman' AND settled_how = 'answered'`, camp); n != 1 {
		t.Errorf("an Influence answered in a narration is settled unrolled: %d", n)
	}
	if j := attitude("the ferryman", "friendly"); j["influence_rolls"] != nil {
		t.Errorf("a ruling after the answer rolls nothing: %v", j["influence_rolls"])
	}
}

// loadStoryRecords: the campaign's log records as the story reads them.
func loadStoryRecords(t *testing.T, camp int) []actionRecord {
	t.Helper()
	recs, err := readActions(actionFilter{lobby: camp, limit: storyMaxRecords, skipTypes: storySkipTypes()})
	if err != nil {
		t.Fatal(err)
	}
	return recs
}
