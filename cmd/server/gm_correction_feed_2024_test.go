package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// A GM who drops and picks up a character's item through the player's own routes is correcting the sheet: the records are labelled
// GM corrections, kept in the campaign's own log, and left out of every public reader. The player's own drop is unchanged.
func TestPostgresGMChangeThroughPlayerRouteIsACorrection(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "gmcorrect", 1)
	tok, hero := toks[0], chars[0]
	pgExec(t, `UPDATE characters SET inventory = '[{"id":"i1","name":"Rations","quantity":3}]'::jsonb WHERE id = $1`, hero)

	drop := func(who string) int {
		c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/equipment/drop", hero), who, map[string]interface{}{"item": "i1", "quantity": 1})
		if c != 200 {
			t.Fatalf("drop: %d %v", c, j)
		}
		return int(j["dropped_id"].(float64))
	}
	pickUp := func(who string, id int) {
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/equipment/pick-up", hero), who, map[string]interface{}{"dropped_id": id}); c != 200 {
			t.Fatalf("pick up: %d %v", c, j)
		}
	}
	floor, _ := newestActionID(camp)
	var since time.Time
	db.QueryRow(`SELECT created_at FROM actions WHERE id = $1`, floor).Scan(&since)
	pickUp(gm, drop(gm)) // the GM's correction
	gmTo, _ := newestActionID(camp)
	drop(tok) // the player's own drop

	var corrections, labelled, own int
	rows, err := db.Query(`SELECT description, gm_correction, action_type FROM actions WHERE lobby_id = $1 AND id > $2 AND character_id = $3 ORDER BY id`, camp, floor, hero)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var desc, typ string
		var corr bool
		if err := rows.Scan(&desc, &corr, &typ); err != nil {
			t.Fatal(err)
		}
		if typ != "drop" && typ != "pick_up" {
			continue
		}
		switch {
		case corr:
			corrections++
			if strings.HasPrefix(desc, gmCorrectionLabel) {
				labelled++
			}
		case strings.HasPrefix(desc, gmCorrectionLabel):
			t.Errorf("a record labelled a correction but not marked: %q", desc)
		default:
			own++
		}
	}
	rows.Close()
	if corrections != 2 || labelled != 2 || own != 1 {
		t.Fatalf("corrections %d (labelled %d), the player's own %d: want 2, 2, 1", corrections, labelled, own)
	}

	public, err := readActions(actionFilter{lobby: camp, since: since, public: true, limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	all, err := readActions(actionFilter{lobby: camp, since: since, limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	count := func(recs []actionRecord, label bool) int {
		n := 0
		for _, a := range recs {
			if (a.Type == "drop" || a.Type == "pick_up") && strings.HasPrefix(a.Description, gmCorrectionLabel) == label {
				n++
			}
		}
		return n
	}
	if count(public, true) != 0 || count(public, false) != 1 {
		t.Errorf("the public readers: %d corrections, %d own drops; want 0 and 1", count(public, true), count(public, false))
	}
	if count(all, true) != 2 {
		t.Errorf("the campaign's own log: %d corrections, want 2", count(all, true))
	}
	if gmTo <= floor {
		t.Error("the GM's correction wrote nothing")
	}
}
