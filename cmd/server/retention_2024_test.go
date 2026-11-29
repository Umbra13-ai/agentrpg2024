package main

import (
	"fmt"
	"testing"
	"time"
)

// TestPostgresRetentionDeletesOnlyFinishedRows: old finished rows go and open ones stay (fix plan phase 4, step 40: D15).
func TestPostgresRetentionDeletesOnlyFinishedRows(t *testing.T) {
	testPostgres(t)
	_, _, camp, _, _ := earlyRulesFixture(t, "Test Retention Ogre", nil)
	_, _, over, _, _ := earlyRulesFixture(t, "Test Retention Over", nil)
	tag := fmt.Sprint(time.Now().UnixNano())
	old := time.Now().Add(-40 * 24 * time.Hour)
	pgExec(t, `INSERT INTO combat_paused_work (id, lobby_id, status, frames, created_at) VALUES ($1, $3, 'done', '[]', $4), ($2, $3, 'waiting', '[]', $4)`,
		"rt-done-"+tag, "rt-open-"+tag, camp, old)
	pgExec(t, `INSERT INTO gm_notices (lobby_id, text, acknowledged, created_at) VALUES ($1, $2, true, $3), ($1, $2, false, $3), ($1, $2, true, NOW())`,
		camp, "rt notice "+tag, old)
	pgExec(t, `INSERT INTO monster_day_uses (campaign_id, creature_id, uses) VALUES ($1, $3, '{"x":1}'), ($2, $3, '{"x":1}')`, camp, over, "rt-"+tag)
	pgExec(t, `UPDATE lobbies SET status = 'completed' WHERE id = $1`, over)
	runRetention()
	count := func(q string, args ...interface{}) int {
		var n int
		db.QueryRow(q, args...).Scan(&n)
		return n
	}
	if n := count(`SELECT COUNT(*) FROM combat_paused_work WHERE id = $1`, "rt-done-"+tag); n != 0 {
		t.Errorf("old finished work kept")
	}
	if n := count(`SELECT COUNT(*) FROM combat_paused_work WHERE id = $1`, "rt-open-"+tag); n != 1 {
		t.Errorf("open work deleted")
	}
	if n := count(`SELECT COUNT(*) FROM gm_notices WHERE text = $1`, "rt notice "+tag); n != 2 {
		t.Errorf("notices left: %d, want the unacknowledged one and the recent acknowledged one", n)
	}
	if n := count(`SELECT COUNT(*) FROM monster_day_uses WHERE creature_id = $1`, "rt-"+tag); n != 1 {
		t.Errorf("day uses left: %d, want the campaign in play's only", n)
	}
	if n := count(`SELECT COUNT(*) FROM monster_day_uses WHERE creature_id = $1 AND campaign_id = $2`, "rt-"+tag, camp); n != 1 {
		t.Errorf("the campaign in play lost its day uses")
	}
}
