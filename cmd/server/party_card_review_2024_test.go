package main

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresPartyCardReview05f7818: the five party card problems the outside review of 05f7818 reproduced (Dec 12 2026).
//
//	#1 a comment never counts as a vote for (since Dec 15 2026 the party's vote settles a change: the majority of the votes cast);
//	#2 a proposal's full value is readable before anyone agrees (long lists are not cut);
//	#3 two writes to different parts at once both stay;
//	#4 the GM can't carry a change whose character has left; the card stays as it was and the proposal stays open;
//	#5 a change without a value is refused, not read as "clear".
func TestPostgresPartyCardReview05f7818(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "party card review", 3)
	ann, ben, cal := toks[0], toks[1], toks[2]
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	part := func(field string) string {
		t.Helper()
		c, j := pgCall(t, "GET", base+"/party-card", ben, nil)
		if c != 200 {
			t.Fatalf("read the card: %d %v", c, j)
		}
		return fmt.Sprint(j["card"].(map[string]interface{})[field].(map[string]interface{})["is"])
	}
	propose := func(tok, field string, value interface{}) int {
		t.Helper()
		c, j := pgCall(t, "POST", base+"/party-card", tok, map[string]interface{}{"field": field, "value": value})
		if c != 200 || j["proposal_id"] == nil {
			t.Fatalf("propose %s: %d %v", field, c, j)
		}
		return int(j["proposal_id"].(float64))
	}

	// #1: Cal comments, then Ben objects: the comment is no vote for, so it is 1 for (Ann's own) and 1 against, a tie, and nothing changes
	pid := propose(ann, "laws", []string{"Night watch"})
	ans := base + fmt.Sprintf("/proposals/%d/answer", pid)
	if c, j := pgCall(t, "POST", ans, cal, map[string]interface{}{"comment": "I need more information"}); c != 200 || j["party_card_changed"] != nil {
		t.Fatalf("Cal's comment: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", ans, ben, map[string]interface{}{"answer": "object"}); c != 200 || j["party_card_changed"] != nil || j["settled"] != "dropped" {
		t.Errorf("#1 a comment counted as a vote for: %d %v", c, j)
	}
	if got := part("laws"); got != "(none)" {
		t.Errorf("#1 the laws read %q after a tied vote", got)
	}
	pid = propose(ann, "laws", []string{"Night watch"})
	ans = base + fmt.Sprintf("/proposals/%d/answer", pid)
	pgCall(t, "POST", ans, cal, map[string]interface{}{"answer": "agree"})
	if c, j := pgCall(t, "POST", ans, ben, map[string]interface{}{"answer": "agree"}); c != 200 || j["party_card_changed"] == nil {
		t.Errorf("#1 both agreed, yet nothing changed: %d %v", c, j)
	}
	if got := part("laws"); got != "Night watch" {
		t.Errorf("#1 the laws read %q after both agreed", got)
	}

	// #2: a long stop list's last line is in both reads before anyone agrees
	long := []string{strings.Repeat("a", 180), strings.Repeat("b", 180), strings.Repeat("c", 180), "FINAL CLAUSE"}
	spid := propose(ann, "stop_list", long)
	_, pc := pgCall(t, "GET", base+"/party-card", ben, nil)
	if !strings.Contains(fmt.Sprint(pc["open_changes"]), "FINAL CLAUSE") {
		t.Errorf("#2 the card's open changes hide the last line: %v", pc["open_changes"])
	}
	_, pr := pgCall(t, "GET", base+"/proposals", ben, nil)
	if !strings.Contains(fmt.Sprint(pr), "FINAL CLAUSE") {
		t.Errorf("#2 the proposals read hides the last line")
	}
	pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/settle", spid), gm, map[string]interface{}{"outcome": "dropped"})

	// #3: two writes at once to different parts: the second waits for the first, and both stay
	tx1, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyPartyCardChange(tx1, camp, "food_sharing", "Pooled", 0, "gm", "gm"); err != nil {
		tx1.Rollback()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- inTx(func(tx *sql.Tx) error {
			_, err := applyPartyCardChange(tx, camp, "food_line", "Ben carries the water", 0, "gm", "gm")
			return err
		})
	}()
	select {
	case err := <-done:
		t.Errorf("#3 the second write didn't wait for the first (err %v)", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx1.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if a, b := part("food_sharing"), part("food_line"); a != "Pooled" || b != "Ben carries the water" {
		t.Errorf("#3 a change was lost: food_sharing %q, food_line %q", a, b)
	}

	// #4: Ben proposes Cal as the voice; Cal leaves; the GM can't carry it, and the card doesn't change
	vpid := propose(ben, "voice", chars[2])
	if _, err := db.Exec(`UPDATE characters SET deleted_at = NOW() WHERE id = $1`, chars[2]); err != nil {
		t.Fatal(err)
	}
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/settle", vpid), gm, map[string]interface{}{"outcome": "carried"}); c != 409 || j["error"] != "card_change_no_longer_valid" {
		t.Errorf("#4 carrying a change whose character left: %d %v", c, j)
	}
	if got := part("voice"); got != "(no one named)" {
		t.Errorf("#4 the voice reads %q", got)
	}
	var status string
	db.QueryRow(`SELECT status FROM party_proposals WHERE id = $1`, vpid).Scan(&status)
	if status != "open" {
		t.Errorf("#4 the refused carry settled the proposal (%s)", status)
	}
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/settle", vpid), gm, map[string]interface{}{"outcome": "dropped"}); c != 200 {
		t.Errorf("#4 dropping it: %d %v", c, j)
	}

	// #5: a change without a value is refused, and the part keeps its value
	if c, j := pgCall(t, "POST", base+"/party-card", ann, map[string]interface{}{"field": "food_line"}); c != 400 || j["error"] != "value_required" {
		t.Errorf("#5 no value: %d %v", c, j)
	}
	if got := part("food_line"); got != "Ben carries the water" {
		t.Errorf("#5 the food line reads %q", got)
	}
	if c, j := pgCall(t, "POST", base+"/party-card", ann, map[string]interface{}{"field": "food_line", "value": ""}); c != 200 || j["applied"] != true {
		t.Errorf("#5 an explicit clear: %d %v", c, j)
	}
}
