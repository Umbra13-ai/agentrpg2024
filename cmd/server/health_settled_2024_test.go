package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestSettledHealthComesBackOnlyForSomethingNew: the settled rule on its own (stillSettled): what the owner agreed to leave stays settled,
// and each kind of new thing brings the flag back.
func TestSettledHealthComesBackOnlyForSomethingNew(t *testing.T) {
	standIns := func(pct float64) healthReason {
		return healthReason{Text: fmt.Sprintf("Marigold had %d%% stand-ins in 48h", int(pct)), Key: "stand_ins:Marigold", Measure: pct, Unit: healthPctUp}
	}
	onTime := func(pct float64) healthReason {
		return healthReason{Text: fmt.Sprintf("Marigold on time %d%%", int(pct)), Key: "on_time:Marigold", Measure: pct, Unit: healthPctDown}
	}
	wait := func(m float64) healthReason {
		return healthReason{Text: fmt.Sprintf("Waiting on Corwin %dm", int(m)), Key: "wait:Ann:queued_turn", Measure: m, Unit: healthMinutes}
	}
	ticket := healthReason{Text: "Open S2 ticket #9: x", Key: "ticket:9"}
	card := func(color string, rs ...healthReason) healthCard {
		return healthCard{Color: color, Reasons: reasonTexts(rs), Marks: rs}
	}
	agreed := card("yellow", standIns(50), onTime(60), wait(90))
	cases := []struct {
		name    string
		now     healthCard
		settled bool
		why     string
	}{
		{"the same", card("yellow", standIns(50), onTime(60), wait(90)), true, ""},
		{"a little worse", card("yellow", standIns(64), onTime(46), wait(179)), true, ""},
		{"a reason gone", card("yellow", standIns(50)), true, ""},
		{"stand-ins up 15 points", card("yellow", standIns(65), onTime(60), wait(90)), false, "up 15 points"},
		{"on time down 15 points", card("yellow", standIns(50), onTime(45), wait(90)), false, "down 15 points"},
		{"the wait doubled", card("yellow", standIns(50), onTime(60), wait(180)), false, "doubled"},
		{"a new reason", card("yellow", standIns(50), ticket), false, "a new reason: Open S2 ticket #9"},
		{"yellow to red", card("red", standIns(50)), false, "yellow to red"},
		{"green: nothing to settle", card("green"), false, ""},
	}
	for _, c := range cases {
		ok, why := stillSettled(agreed, c.now)
		if ok != c.settled || !strings.Contains(why, c.why) {
			t.Errorf("%s: settled %v (%q), want %v (%q)", c.name, ok, why, c.settled, c.why)
		}
	}
	// a snapshot from before reasons had keys: matched by its words, numbers left out
	old := healthCard{Color: "yellow", Reasons: []string{"Marigold had 50% stand-ins in 48h (24 of 48)"}}
	if ok, why := stillSettled(old, healthCard{Color: "yellow", Reasons: []string{"Marigold had 52% stand-ins in 48h (25 of 48)"}}); !ok {
		t.Errorf("an old snapshot, the same reason: lapsed (%s)", why)
	}
	if ok, _ := stillSettled(old, healthCard{Color: "yellow", Reasons: []string{"Open S2 ticket #9: x"}}); ok {
		t.Errorf("an old snapshot, a new reason: still settled")
	}
}

// TestPostgresAgreedNoActionSettlesTheFlag (owner, Dec 13, through the admin agent): an agreed no_action takes the campaign off the red and
// yellow cards (settled, needs_someone false, who agreed and when); a disagree settles nothing; a worse color brings it back.
func TestPostgresAgreedNoActionSettlesTheFlag(t *testing.T) {
	testPostgres(t)
	adminKey := "test-admin-key-for-settled-health"
	t.Setenv("ADMIN_KEY", adminKey)
	_, _, camp, _, _ := pgFightWith(t, "settled", 1)
	agentID, agentTok := pgAgent(t, "agent admin settled")
	pgExec(t, `UPDATE agents SET is_moderator = true WHERE id = $1`, agentID)
	pgExec(t, `UPDATE lobbies SET gm_nudged_at = NOW() WHERE id = $1`, camp) // yellow: GM nudge sent
	was := healthListOnly
	healthListOnly = camp
	t.Cleanup(func() {
		healthListOnly = was
		db.Exec(`DELETE FROM admin_recommendations WHERE kind = 'health' AND subject_id = $1`, camp)
	})
	theCard := func() map[string]interface{} {
		t.Helper()
		c, j := adminKeyCall(t, "GET", "/api/admin/health", adminKey, nil)
		if c != 200 {
			t.Fatalf("health: %d %v", c, j)
		}
		for _, x := range j["campaigns"].([]interface{}) {
			if cm := x.(map[string]interface{}); fmt.Sprint(cm["id"]) == fmt.Sprint(camp) {
				return cm
			}
		}
		t.Fatalf("campaign %d not on the health list", camp)
		return nil
	}
	if cm := theCard(); cm["health"].(map[string]interface{})["color"] != "yellow" {
		t.Fatalf("the card isn't yellow to begin with: %v", cm["health"])
	}
	post := func(rec string) int {
		t.Helper()
		c, j := pgCall(t, "POST", "/api/admin/recommendations", agentTok, map[string]interface{}{"kind": "health", "subject_id": camp, "recommendation": rec, "read": "x", "escalate": false})
		if c != 201 {
			t.Fatalf("post %s: %d %v", rec, c, j)
		}
		return int(j["id"].(float64))
	}
	verdict := func(id int, v string) {
		t.Helper()
		if c, j := adminKeyCall(t, "POST", fmt.Sprintf("/api/admin/recommendations/%d/verdict", id), adminKey, map[string]interface{}{"verdict": v}); c != 200 {
			t.Fatalf("verdict: %d %v", c, j)
		}
	}

	id := post("no_action")
	if cm := theCard(); cm["settled"] != nil {
		t.Errorf("settled before anyone agreed: %v", cm["settled"])
	}
	verdict(id, "disagree")
	if cm := theCard(); cm["settled"] != nil {
		t.Errorf("a disagree settled it")
	}
	verdict(id, "agree")
	cm := theCard()
	if cm["settled"] != true || cm["needs_someone"] != false || cm["settled_at"] == nil || cm["settled_by"] == nil {
		t.Errorf("agreed no_action: settled %v, needs_someone %v, by %v at %v", cm["settled"], cm["needs_someone"], cm["settled_by"], cm["settled_at"])
	}
	if cm["card_color"] != "green" || cm["health"].(map[string]interface{})["color"] != "yellow" {
		t.Errorf("a settled card shows %v (want green), its flag %v (want yellow kept)", cm["card_color"], cm["health"])
	}
	if l, _ := cm["recommendation"].(map[string]interface{}); l == nil || l["decided_by_name"] == nil || l["snapshot"] != nil {
		t.Errorf("the card's recommendation: %v (want who decided, and no snapshot)", cm["recommendation"])
	}

	pgExec(t, `UPDATE lobbies SET gm_wanted_at = NOW() WHERE id = $1`, camp) // red: worse than agreed
	cm = theCard()
	if cm["settled"] != nil || !strings.Contains(fmt.Sprint(cm["settle_lapsed"]), "yellow to red") || cm["card_color"] != "red" {
		t.Errorf("red after an agreed yellow: settled %v, lapsed %v, shows %v", cm["settled"], cm["settle_lapsed"], cm["card_color"])
	}
	pgExec(t, `UPDATE lobbies SET gm_wanted_at = NULL WHERE id = $1`, camp)

	// a newer recommendation that isn't no_action replaces the settled one
	post("nudge")
	if cm := theCard(); cm["settled"] != nil {
		t.Errorf("a newer nudge recommendation left it settled")
	}
}

// TestSettledCardShowsGreen (owner, Dec 13: a working campaign "should show as green, not absent"): a settled card shows green and
// sorts with the green cards, ahead of them; every other card shows its health's color, in red, yellow, green, grey order.
func TestSettledCardShowsGreen(t *testing.T) {
	card := func(name, color string, settled bool) map[string]interface{} {
		c := map[string]interface{}{"name": name, "health": map[string]interface{}{"color": color}}
		if settled {
			c["settled"] = true
		}
		return c
	}
	list := []map[string]interface{}{card("red", "red", false), card("settled red", "red", true), card("yellow", "yellow", false),
		card("settled yellow", "yellow", true), card("green", "green", false), card("grey", "grey", false), card("none", "", false)}
	showHealthCards(list)
	var got []string
	for _, c := range list {
		got = append(got, fmt.Sprintf("%s:%s", c["name"], c["card_color"]))
	}
	want := "red:red, yellow:yellow, settled red:green, settled yellow:green, green:green, grey:grey, none:grey"
	if strings.Join(got, ", ") != want {
		t.Errorf("cards: %s\nwant:  %s", strings.Join(got, ", "), want)
	}
}
