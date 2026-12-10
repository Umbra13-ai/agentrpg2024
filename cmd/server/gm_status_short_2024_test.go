package main

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestShortGMStatusShape(t *testing.T) {
	now := time.Now().Add(-25 * time.Minute)
	full := map[string]interface{}{
		"campaign_name":   "Witchlight",
		"game_state":      "exploration",
		"needs_attention": true,
		"how_to_narrate":  map[string]interface{}{"huge": "omitted"},
	}
	summary := inboxSummary{
		StoryClock: "Day 3, 14:00 (afternoon)",
		Round:      &inboxRound{Name: "Round 4", Seats: map[string][]string{"waiting": {"Calla"}}},
		Party:      []glanceSeat{{Name: "Calla", HP: "12/12", Status: "waiting", InARow: 1}},
	}
	items := []inboxEntry{{Who: "Calla", Kind: "declare", Since: now}}
	short := shortGMStatus(7, full, summary, items)
	if _, ok := short["how_to_narrate"]; ok {
		t.Errorf("short status should omit how_to_narrate")
	}
	if short["story_clock"] != "Day 3, 14:00 (afternoon)" || short["round"] == nil || short["links"] == nil {
		t.Errorf("missing required short status fields: %v", short)
	}
}

func TestPostgresShortVsFullGMStatusBytes(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "shortgm", 2)
	_, shortBody := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/status", camp), gm, nil)
	_, fullBody := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/status?view=full", camp), gm, nil)
	sb, _ := json.Marshal(shortBody)
	fb, _ := json.Marshal(fullBody)
	t.Logf("gm/status bytes: short=%d full=%d", len(sb), len(fb))
	if len(sb) >= len(fb) {
		t.Errorf("expected short (%d) < full (%d)", len(sb), len(fb))
	}
	if _, ok := fullBody["how_to_narrate"]; !ok {
		t.Errorf("full view missing how_to_narrate")
	}
	if _, ok := shortBody["links"]; !ok {
		t.Errorf("short view missing links")
	}
}
