package main

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

// TestPostgresChoicesWaitForThePause (G1, owner Dec 1): while a campaign's fight waits on the GM's decision, every character choice route (a
// level-up, a feature's option, spells prepared: whyChoice), whether it names its character in the path or the body, is refused 409 with what
// it waits on and since when; GM status leads with the pause; once the GM decides, the choices go through again.
func TestPostgresChoicesWaitForThePause(t *testing.T) {
	testPostgres(t)
	gm, player, camp, hero, monster := earlyRulesFixture(t, "Test Pause Holder", nil)
	setPending := func(pending string) {
		t.Helper()
		if err := inTx(func(tx *sql.Tx) error {
			return saveMonsterConcentrationIn(tx, camp, monster, monsterConcentration{Spell: "Hold Person", Pending: pending})
		}); err != nil {
			t.Fatal(err)
		}
	}
	setPending("decision")
	t.Cleanup(func() { db.Exec(`DELETE FROM monster_concentration WHERE lobby_id = $1`, camp) })
	routes := 0
	for _, e := range routeEffects {
		if e.Why != whyChoice {
			continue
		}
		routes++
		path := strings.ReplaceAll(e.Path, "{id}", fmt.Sprint(hero))
		code, j := pgCall(t, e.Method, path, player, map[string]interface{}{"character_id": hero})
		if code != 409 || j["error"] != "combat_adjudication_pending" || j["waiting_on"] == nil || !strings.Contains(fmt.Sprint(j["message"]), "since") ||
			!strings.Contains(fmt.Sprint(j["message"]), "Concentration on Hold Person") {
			t.Errorf("%s %s while the GM decides: %d %v", e.Method, e.Path, code, j)
		}
	}
	if routes < 15 {
		t.Fatalf("only %d choice routes: has the table moved?", routes)
	}
	_, j := pgCall(t, "GET", fmt.Sprintf("/api/gm/status?view=full&campaign_id=%d", camp), gm, nil)
	if j["paused_for_your_decision"] == nil || !strings.Contains(fmt.Sprint(j), "The fight is paused until you decide") {
		t.Errorf("GM status doesn't lead with the pause: %v", j["paused_for_your_decision"])
	}
	// the GM decided: the choice is the route's again (whatever it answers, not the pause)
	setPending("")
	var since sql.NullTime
	db.QueryRow(`SELECT pending_since FROM monster_concentration WHERE lobby_id = $1 AND monster_id = $2`, camp, monster).Scan(&since)
	if since.Valid {
		t.Errorf("pending_since outlasted the decision: %v", since.Time)
	}
	if code, j := pgCall(t, "POST", "/api/characters/weapon-masteries", player, map[string]interface{}{"character_id": hero}); j["error"] == "combat_adjudication_pending" {
		t.Errorf("a choice after the decision is still paused: %d %v", code, j)
	}
}
