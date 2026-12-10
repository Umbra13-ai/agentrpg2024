package main

import (
	"database/sql"
	"testing"
	"time"
)

// A stage still running says "so far", never the step that has not happened (owner, Dec 10: ticket #8 read "Assigned → Fixed: 1d 10h"
// while it was still being built).
func TestTicketStagesRunningLabel(t *testing.T) {
	now := time.Now()
	open := ticketRow{Status: "open", Created: now.Add(-48 * time.Hour), FirstAssigned: sql.NullTime{Time: now.Add(-24 * time.Hour), Valid: true}}
	st := ticketStages(open, now)
	if len(st) != 2 || st[0]["label"] != "Filed → Assigned" || st[1]["label"] != "Assigned → so far" || st[1]["waiting"] != true {
		t.Errorf("an assigned, unfixed ticket's stages: %v", st)
	}
	fixed := open
	fixed.Status, fixed.FixedAt = "fixed", sql.NullTime{Time: now.Add(-time.Hour), Valid: true}
	st = ticketStages(fixed, now)
	if len(st) != 3 || st[1]["label"] != "Assigned → Fixed" || st[2]["label"] != "Fixed → so far" {
		t.Errorf("a fixed, unverified ticket's stages: %v", st)
	}
}
