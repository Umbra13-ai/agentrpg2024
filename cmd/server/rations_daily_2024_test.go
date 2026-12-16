package main

import (
	"fmt"
	"strings"
	"testing"
)

// Step 6 (rations_daily_2024.go): a new campaign eats one ration a story day as the clock passes, never twice for a day, and a rest eats
// none; going without is said; "thirds" eats one every third day; a switch charges nothing for the past; "tracked" (one per Long Rest)
// draws nothing by the day; the campaigns that existed before keep "tracked".
func TestPostgresDailyRations(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "rations daily", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	hero := chars[0]
	if r := tableRule(camp, "food_and_water"); r != "daily" {
		t.Fatalf("a new campaign's food rule: %q", r)
	}
	pass := func(minutes int) {
		t.Helper()
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/gm/pass-time", camp), gm, map[string]interface{}{"minutes": minutes}); c != 200 {
			t.Fatalf("pass-time %d: %d %v", minutes, c, j)
		}
	}
	setRations := func(n int) {
		pgExec(t, `UPDATE characters SET species = 'human', inventory = $2::jsonb WHERE id = $1`, hero, fmt.Sprintf(`[{"id": "r1", "name": "Rations", "quantity": %d}]`, n))
	}
	fed := func() int {
		var d int
		db.QueryRow(`SELECT COALESCE(fed_through_day, -1) FROM characters WHERE id = $1`, hero).Scan(&d)
		return d
	}
	lastChat := func() string {
		var m string
		db.QueryRow(`SELECT message FROM campaign_messages WHERE lobby_id = $1 AND agent_id IS NULL ORDER BY id DESC LIMIT 1`, camp).Scan(&m)
		return m
	}

	setRations(3)
	pass(10) // the first clock move counts the character from today: nothing charged for the past
	day := storyDayOf(camp)
	if fed() != day || rationsLeft(hero) != 3 {
		t.Fatalf("first count: fed through %d (today %d), %d rations", fed(), day, rationsLeft(hero))
	}
	pass(24 * 60) // a day passes: one ration
	if rationsLeft(hero) != 2 || fed() != day+1 || !strings.Contains(lastChat(), "one ration a day") || !strings.Contains(lastChat(), "ate a ration (2 left)") {
		t.Errorf("a day: %d rations, fed through %d, chat %q", rationsLeft(hero), fed(), lastChat())
	}
	pass(30) // within the same day: nothing more
	if storyDayOf(camp) == day+1 && rationsLeft(hero) != 2 {
		t.Errorf("the same day charged again: %d", rationsLeft(hero))
	}

	// a Long Rest eats none under this rule, and says why
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/rest", hero), gm, map[string]interface{}{"type": "long", "advance_time": false})
	if c != 200 || rationsLeft(hero) != 2 || !strings.Contains(fmt.Sprint(j["ration"]), "by the story day") {
		t.Errorf("a Long Rest: %d, %d rations, ration %v", c, rationsLeft(hero), j["ration"])
	}

	// three days with two rations: two eaten, one day without, said
	start := fed()
	pass(3 * 24 * 60)
	if rationsLeft(hero) != 0 || fed() != start+3 || !strings.Contains(lastChat(), "Went without") || !strings.Contains(lastChat(), "short a ration") {
		t.Errorf("three days, two rations: %d left, fed through %d (from %d), chat %q", rationsLeft(hero), fed(), start, lastChat())
	}

	// thirds: the switch starts at today; one ration every third day
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/table-rules", camp), gm, map[string]interface{}{"food_and_water": "thirds"}); c != 200 {
		t.Fatalf("switch to thirds: %d %v", c, j)
	}
	if fed() != storyDayOf(camp) {
		t.Errorf("the switch didn't count from today: fed through %d, today %d", fed(), storyDayOf(camp))
	}
	setRations(3)
	pass(2 * 24 * 60)
	if rationsLeft(hero) != 3 {
		t.Errorf("thirds, two days: %d rations (want 3)", rationsLeft(hero))
	}
	pass(24 * 60)
	if rationsLeft(hero) != 2 || !strings.Contains(lastChat(), "every third day") {
		t.Errorf("thirds, three days: %d rations (want 2), chat %q", rationsLeft(hero), lastChat())
	}

	// tracked: one per Long Rest, nothing by the day
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/table-rules", camp), gm, map[string]interface{}{"food_and_water": "tracked"})
	pass(2 * 24 * 60)
	if rationsLeft(hero) != 2 {
		t.Errorf("tracked, two days: %d rations (want 2)", rationsLeft(hero))
	}

	// the one-time step: a campaign with no food rule saved keeps one per Long Rest; one with a rule keeps its own
	pgExec(t, `UPDATE lobbies SET table_rules = '{}'::jsonb WHERE id = $1`, camp)
	if _, err := db.Exec(rationsPinTracked+` AND id = $1`, camp); err != nil {
		t.Fatal(err)
	}
	if r := tableRule(camp, "food_and_water"); r != "tracked" {
		t.Errorf("the pin: %q", r)
	}
	pgExec(t, `UPDATE lobbies SET table_rules = '{"food_and_water": "thirds"}'::jsonb WHERE id = $1`, camp)
	db.Exec(rationsPinTracked+` AND id = $1`, camp)
	if r := tableRule(camp, "food_and_water"); r != "thirds" {
		t.Errorf("the pin changed a chosen rule: %q", r)
	}
}
