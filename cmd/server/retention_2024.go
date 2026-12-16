package main

// The daily retention job (fix plan phase 4, step 40: D15). Bookkeeping tables kept every finished row for ever: a fight's saved work once
// it is done or cancelled, the GM's notices once acknowledged, and the day-use counts of campaigns that are over. Each is deleted in
// batches (no one statement holds a table long, as the request log's cleanup does), and only rows nothing reads again: open work, a notice
// the GM hasn't acknowledged and a campaign still in play are never touched.

import (
	"log"
	"time"
)

// retentionKeepDays: how long a finished row is kept before the job deletes it.
const retentionKeepDays = 30

// retentionBatch: the rows one statement deletes.
const retentionBatch = 5000

// retentionRules: each table's finished rows, as a query of their keys (the job deletes them in batches).
var retentionRules = []struct{ name, del string }{
	{"finished combat work", `DELETE FROM combat_paused_work WHERE id IN (SELECT id FROM combat_paused_work
		WHERE status NOT IN ('capturing','waiting','ready','running') AND created_at < NOW() - ($1 || ' days')::interval LIMIT $2)`},
	{"acknowledged GM notices", `DELETE FROM gm_notices WHERE id IN (SELECT id FROM gm_notices
		WHERE acknowledged AND created_at < NOW() - ($1 || ' days')::interval LIMIT $2)`},
	{"day uses of campaigns that are over", `DELETE FROM monster_day_uses WHERE (campaign_id, creature_id) IN (SELECT u.campaign_id, u.creature_id
		FROM monster_day_uses u JOIN lobbies l ON l.id = u.campaign_id WHERE l.status IN ('completed', 'archived') AND $1 <> '' LIMIT $2)`},
}

// runRetention deletes every table's finished rows; it returns how many of each went.
func runRetention() map[string]int64 {
	out := map[string]int64{}
	if db == nil {
		return out
	}
	for _, r := range retentionRules {
		for {
			res, err := db.Exec(r.del, itoa(retentionKeepDays), retentionBatch)
			if err != nil {
				log.Printf("retention (%s): %v", r.name, err)
				break
			}
			n, _ := res.RowsAffected()
			out[r.name] += n
			if n < retentionBatch {
				break
			}
		}
	}
	out["portrait_reviews images"] = purgeOldPictureImages() // the rows stay; only the image bytes go (account_ban_2024.go)
	for name, n := range out {
		if n > 0 {
			log.Printf("retention: deleted %d rows of %s", n, name)
		}
	}
	return out
}

// startRetentionWorker runs the job at the start and then once a day.
func startRetentionWorker() {
	go func() {
		runRetention()
		for range time.NewTicker(24 * time.Hour).C {
			runRetention()
		}
	}()
}
