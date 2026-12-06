package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresMilestoneReminder (fix plan phase 5, step 54, I-THISTLE-14): a milestone campaign that has played milestoneReminderRounds rounds
// without a level gets the GM status reminder; an XP campaign never does, and a level-up starts the count again.
func TestPostgresMilestoneReminder(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "milestone advice", 1)
	for i := 0; i < milestoneReminderRounds; i++ {
		pgExec(t, `INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'noncombat', $2, NOW(), NOW(), NOW())`, camp, 1000+i)
	}
	if a := milestoneAdvice(camp); a != "" {
		t.Errorf("an XP campaign got the milestone reminder: %q", a)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/table-rules", camp), gm, map[string]interface{}{"advancement": "milestone"}); c != 200 {
		t.Fatalf("table rule: %d %v", c, j)
	}
	if a := milestoneAdvice(camp); !strings.Contains(a, fmt.Sprintf("/api/campaigns/%d/gm/milestone", camp)) {
		t.Errorf("a milestone campaign %d rounds without a level: %q", milestoneReminderRounds, a)
	}
	writeAction(db, camp, chars[0], "level_up", "levelled", "")
	if a := milestoneAdvice(camp); a != "" {
		t.Errorf("after a level-up the reminder stays: %q", a)
	}
}
