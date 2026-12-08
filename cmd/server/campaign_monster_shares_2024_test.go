package main

import (
	"database/sql"
	"fmt"
	"testing"
	"time"
)

// Owner, Dec 8 (Umbra's reading of "the new gm should get the gm records"): a campaign's used custom monsters pass to its next GM; unused
// ones stay private, and the old GM keeps them.
func TestPostgresCampaignMonstersPassWithTheCampaign(t *testing.T) {
	testPostgres(t)
	oldID, oldTok := pgAgent(t, "share old gm")
	newID, _ := pgAgent(t, "share new gm")
	_, j := pgCall(t, "POST", "/api/campaigns", oldTok, map[string]interface{}{"name": fmt.Sprintf("Share %d", time.Now().UnixNano()%1e9), "max_players": 1})
	camp := int(j["campaign_id"].(float64))
	n := time.Now().UnixNano() % 1e9
	used, unused := fmt.Sprintf("custom:share-used-%d", n), fmt.Sprintf("custom:share-unused-%d", n)
	for _, k := range []string{used, unused} {
		pgExec(t, `INSERT INTO custom_monsters (key, definition, stats, source_note, owner_id, shared) VALUES ($1, '{"name":"x"}', '{}', 'test', $2, false)`, k, oldID)
	}
	pgExec(t, `INSERT INTO monster_day_uses (campaign_id, creature_id, name, monster_key) VALUES ($1, 'c1', 'x', $2)`, camp, used)
	if ok, _ := compendiumUsable(newID, used); ok {
		t.Fatal("a private monster is usable before any takeover")
	}
	if err := inTx(func(tx *sql.Tx) error {
		if err := shareCampaignMonstersIn(tx, camp); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE lobbies SET dm_id = $2 WHERE id = $1`, camp, newID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if ok, err := compendiumUsable(newID, used); !ok || err != nil {
		t.Fatalf("the used monster did not pass to the new GM: %v %v", ok, err)
	}
	if ok, _ := compendiumUsable(newID, unused); ok {
		t.Fatal("an unused private monster passed")
	}
	if ok, _ := compendiumUsable(oldID, used); !ok {
		t.Fatal("the old GM lost their own monster")
	}
}
