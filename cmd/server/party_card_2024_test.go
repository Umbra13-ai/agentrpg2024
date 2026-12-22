package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresPartyCard (journeys part 1, approved by the players and GMs Dec 12 2026): the free parts change at once; a player's change
// to a binding part is a proposal that takes effect when the party's vote carries it (the owner's decision of Dec 15 2026: the
// majority of the votes cast; a comment alone votes neither way); the GM's settle as carried applies it, a drop doesn't; the GM changes a part directly; every change is in the
// history and the campaign log; the watch order is the party's own; the ledger adds and strikes; my-turn and the GM's scene brief carry
// the card; bad fields and values are refused with nothing changed.
func TestPostgresPartyCard(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "party card", 3)
	ann, ben, cal := toks[0], toks[1], toks[2]
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	card := func() map[string]interface{} {
		t.Helper()
		c, j := pgCall(t, "GET", base+"/party-card", ben, nil)
		if c != 200 {
			t.Fatalf("read the card: %d %v", c, j)
		}
		return j
	}
	part := func(j map[string]interface{}, field string) string {
		return fmt.Sprint(j["card"].(map[string]interface{})[field].(map[string]interface{})["is"])
	}
	lastLog := func() string {
		var s string
		db.QueryRow(`SELECT result FROM actions WHERE lobby_id = $1 AND action_type = 'party_card' ORDER BY id DESC LIMIT 1`, camp).Scan(&s)
		return s
	}

	// a part nobody has set says so: the decision rule reads as not chosen, never as the table's choice of votes cast
	setOf := func(field string) interface{} {
		return card()["card"].(map[string]interface{})[field].(map[string]interface{})["set"]
	}
	for _, f := range partyCardFields {
		if got := setOf(f.Key); got != false {
			t.Errorf("a new card's %s: set is %v, want false", f.Key, got)
		}
	}
	if got := part(card(), "decision_rule"); got != decisionRuleUnset {
		t.Errorf("a decision rule nobody chose reads %q", got)
	}
	briefRule := func() string {
		_, sb := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), gm, nil)
		_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), ann, nil)
		var in []string
		for _, r := range []map[string]interface{}{sb, mt} {
			b, _ := r["party_card"].(map[string]interface{})
			in = append(in, fmt.Sprint(b["decision_rule"]))
		}
		return strings.Join(in, " | ")
	}

	// a free part changes at once
	if c, j := pgCall(t, "POST", base+"/party-card", ann, map[string]interface{}{"field": "food_line", "value": "Ann carries the bread, Ben the water"}); c != 200 || j["applied"] != true {
		t.Fatalf("the food line: %d %v", c, j)
	}
	if got := part(card(), "food_line"); got != "Ann carries the bread, Ben the water" {
		t.Errorf("the food line reads %q", got)
	}
	if l := lastLog(); !strings.Contains(l, "food carried") || !strings.Contains(l, "out of character") {
		t.Errorf("the log for the food line: %q", l)
	}

	// a binding part from a player is a proposal: nothing changes until the party's vote carries it
	c, j := pgCall(t, "POST", base+"/party-card", ann, map[string]interface{}{"field": "laws", "value": []string{"Nobody alone", "No names to strangers"}})
	if c != 200 || j["applied"] != false || j["proposal_id"] == nil {
		t.Fatalf("Ann's laws: %d %v", c, j)
	}
	pid := int(j["proposal_id"].(float64))
	answer := base + fmt.Sprintf("/proposals/%d/answer", pid)
	if got := part(card(), "laws"); got != "(none)" {
		t.Errorf("proposed only, yet the laws read %q", got)
	}
	if open := card()["open_changes"]; !strings.Contains(fmt.Sprint(open), "laws") {
		t.Errorf("the open change isn't listed: %v", open)
	} else if ch := open.([]interface{})[0].(map[string]interface{}); asInt(ch["votes_for"]) != 1 || ch["settles_when"] == nil {
		t.Errorf("the open change doesn't say how the vote stands and when it closes: %v", ch)
	}
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), cal, nil); !strings.Contains(fmt.Sprint(mt["your_open_items"]), "Party card") {
		t.Errorf("Cal's open items don't ask about the card change: %v", mt["your_open_items"])
	}
	if c, j := pgCall(t, "POST", answer, ben, map[string]interface{}{"answer": "agree"}); c != 200 || j["party_card_changed"] != nil {
		t.Errorf("one voted, one seat unanswered (the vote is still open): %d %v", c, j)
	}
	if got := part(card(), "laws"); got != "(none)" {
		t.Errorf("the vote is still open, yet the laws read %q", got)
	}
	// Cal answers with a comment alone: every other player has answered, so the vote closes on the votes cast (2 for, 0 against)
	if c, j := pgCall(t, "POST", answer, cal, map[string]interface{}{"comment": "Fine by me"}); c != 200 || j["party_card_changed"] == nil || j["settled"] != "carried" {
		t.Fatalf("the last answer closes the vote: %d %v", c, j)
	}
	if got := part(card(), "laws"); got != "Nobody alone; No names to strangers" {
		t.Errorf("the laws read %q after the vote carried", got)
	}
	// the card holds laws and no decision rule: the brief says the rule isn't chosen, until the table chooses one
	if got := setOf("laws"); got != true {
		t.Errorf("the laws are set, yet set is %v", got)
	}
	if got := briefRule(); got != decisionRuleUnsetBrief+" | "+decisionRuleUnsetBrief {
		t.Errorf("laws and no decision rule: the scene brief and my-turn say %q", got)
	}
	if c, j := pgCall(t, "POST", base+"/party-card", gm, map[string]interface{}{"field": "decision_rule", "value": map[string]interface{}{"rule": "votes cast"}}); c != 200 {
		t.Fatalf("the GM sets votes cast: %d %v", c, j)
	}
	if set, is := setOf("decision_rule"), part(card(), "decision_rule"); set != true || is != ruleVotesCast {
		t.Errorf("votes cast, chosen: set %v, reads %q", set, is)
	}
	if got := briefRule(); got != ruleVotesCast+" | "+ruleVotesCast {
		t.Errorf("votes cast, chosen: the scene brief and my-turn say %q", got)
	}
	var status, outcome string
	db.QueryRow(`SELECT status, outcome FROM party_proposals WHERE id = $1`, pid).Scan(&status, &outcome)
	if status != "settled" || outcome != "carried" {
		t.Errorf("the carried proposal is %s/%s, want settled/carried", status, outcome)
	}

	// more against than for: it does not carry; the GM's drop leaves the card as it was, the GM's carry applies it
	_, j = pgCall(t, "POST", base+"/party-card", ben, map[string]interface{}{"field": "watch_order", "value": []int{chars[2], chars[0], chars[1]}})
	wpid := int(j["proposal_id"].(float64))
	pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/answer", wpid), ann, map[string]interface{}{"answer": "object"})
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/answer", wpid), cal, map[string]interface{}{"answer": "object", "comment": "I need the last watch"}); c != 200 || j["party_card_changed"] != nil || j["settled"] != "dropped" {
		t.Errorf("1 for, 2 against: %d %v", c, j)
	}
	if got := part(card(), "watch_order"); got != "(none)" {
		t.Errorf("the vote went against it, yet the watch order reads %q", got)
	}
	_, j = pgCall(t, "POST", base+"/party-card", ben, map[string]interface{}{"field": "watch_order", "value": []int{chars[1], chars[0], chars[2]}})
	pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/settle", int(j["proposal_id"].(float64))), gm, map[string]interface{}{"outcome": "dropped"})
	if got := part(card(), "watch_order"); got != "(none)" {
		t.Errorf("dropped, yet the watch order reads %q", got)
	}
	_, j = pgCall(t, "POST", base+"/party-card", ben, map[string]interface{}{"field": "voice", "value": chars[0]})
	vpid := int(j["proposal_id"].(float64))
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/settle", vpid), gm, map[string]interface{}{"outcome": "carried"}); c != 200 || j["party_card_changed"] == nil {
		t.Errorf("the GM carries the voice: %d %v", c, j)
	}
	var annName string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, chars[0]).Scan(&annName)
	if got := part(card(), "voice"); got != annName {
		t.Errorf("carried, yet the voice reads %q (want %q)", got, annName)
	}

	// the GM changes a binding part directly, and the log says it was the GM
	if c, j := pgCall(t, "POST", base+"/party-card", gm, map[string]interface{}{"field": "stop_list", "value": []string{"Any price", "Any door or bridge"}}); c != 200 || j["applied"] != true {
		t.Fatalf("the GM's stop list: %d %v", c, j)
	}
	if l := lastLog(); !strings.Contains(l, "The GM set stop list") {
		t.Errorf("the log for the GM's change: %q", l)
	}
	hist := fmt.Sprint(card()["history"])
	for _, want := range []string{"stop_list", "voice", "laws", "food_line", "carried by the party's vote", "carried by the GM"} {
		if !strings.Contains(hist, want) {
			t.Errorf("the history lacks %q: %s", want, hist)
		}
	}

	// the ledger
	c, j = pgCall(t, "POST", base+"/party-card/ledger", cal, map[string]interface{}{"kind": "debt", "text": "We owe the ferryman 2 sp"})
	if c != 200 {
		t.Fatalf("a ledger entry: %d %v", c, j)
	}
	entry := int(j["entry_id"].(float64))
	if l := fmt.Sprint(card()["ledger"]); !strings.Contains(l, "ferryman") {
		t.Errorf("the ledger: %s", l)
	}
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/party-card/ledger/%d/strike", entry), ann, map[string]interface{}{"note": "Paid at the far bank"}); c != 200 {
		t.Errorf("strike: %d %v", c, j)
	}
	if l := fmt.Sprint(card()["ledger"]); strings.Contains(l, "ferryman") {
		t.Errorf("struck, yet still in the open ledger: %s", l)
	}
	if c, _ := pgCall(t, "POST", base+fmt.Sprintf("/party-card/ledger/%d/strike", entry), ann, map[string]interface{}{}); c != 404 {
		t.Errorf("striking it twice: %d, want 404", c)
	}

	// my-turn and the GM's scene brief carry the card
	if _, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp), ann, nil); !strings.Contains(fmt.Sprint(mt["party_card"]), "Nobody alone") {
		t.Errorf("my-turn's party card: %v", mt["party_card"])
	}

	// refusals change nothing
	if c, j := pgCall(t, "POST", base+"/party-card", ann, map[string]interface{}{"field": "dragons", "value": "x"}); c != 400 || j["error"] != "invalid_field" {
		t.Errorf("an unknown field: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/party-card", ann, map[string]interface{}{"field": "marching_order", "value": []int{999999999}}); c != 400 || j["error"] != "invalid_value" {
		t.Errorf("a character outside the campaign: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/party-card", ann, map[string]interface{}{"field": "marching_order", "value": []int{chars[0], chars[0]}}); c != 400 || j["error"] != "invalid_value" {
		t.Errorf("a character twice: %d %v", c, j)
	}
	// characters by name: the full name or its first word, any case; an unknown or shared name is refused with the list
	var annName2, benName string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, chars[0]).Scan(&annName2)
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, chars[1]).Scan(&benName)
	if c, j := pgCall(t, "POST", base+"/party-card", ann, map[string]interface{}{"field": "marching_order", "value": []interface{}{strings.ToUpper(benName), chars[0]}}); c != 200 || j["applied"] != true {
		t.Errorf("the marching order by name: %d %v", c, j)
	} else if got := part(card(), "marching_order"); got != benName+", "+annName2 {
		t.Errorf("the marching order by name reads %q", got)
	}
	if c, j := pgCall(t, "POST", base+"/party-card", ann, map[string]interface{}{"field": "marching_order", "value": []string{"Nobody Here"}}); c != 400 || !strings.Contains(fmt.Sprint(j), fmt.Sprintf("(%d)", chars[0])) {
		t.Errorf("an unknown name should be refused with the party's ids: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/party-card", ann, map[string]interface{}{"field": "marching_order", "value": []interface{}{benName, chars[1]}}); c != 400 {
		t.Errorf("a character twice, once by name: %d %v", c, j)
	}
	if list := fmt.Sprint(card()["characters"]); !strings.Contains(list, benName) || !strings.Contains(list, fmt.Sprint(chars[1])) {
		t.Errorf("the card lists the characters with ids: %v", list)
	}
	// a plain proposal doesn't replace a card change, nor the other way round
	_, j = pgCall(t, "POST", base+"/party-card", ann, map[string]interface{}{"field": "food_sharing", "value": "Pooled, shared evenly"})
	fpid := int(j["proposal_id"].(float64))
	pgCall(t, "POST", base+"/proposals", ann, map[string]interface{}{"text": "We take the river road"})
	db.QueryRow(`SELECT status FROM party_proposals WHERE id = $1`, fpid).Scan(&status)
	if status != "open" {
		t.Errorf("a plain proposal replaced Ann's card change (status %s)", status)
	}
}

// TestPostgresPartyCardOnePlayer: a party with one player changes even its binding parts at once (no one else to agree).
func TestPostgresPartyCardOnePlayer(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "party card solo", 1)
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	if c, j := pgCall(t, "POST", base+"/party-card", toks[0], map[string]interface{}{"field": "laws", "value": []string{"Doors in daylight"}}); c != 200 || j["applied"] != true {
		t.Errorf("the only player's laws: %d %v", c, j)
	}
	_, sb := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), gm, nil)
	if !strings.Contains(fmt.Sprint(sb), "Doors in daylight") {
		t.Errorf("the GM's scene brief lacks the card: %v", sb["party_card"])
	}
}
