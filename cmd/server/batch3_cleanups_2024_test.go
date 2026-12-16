package main

// Batch 3 of the Dec 15 plan (revision 2): no emoji in a reply to an agent (emoji_free_2024.go), the story summary's refusal and its
// line in gm_tasks (story_staleness_2024.go), the short reminder (gmReminder) and the general appearing tip once a scene.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestNoEmojiInAgentReplies: the writer strips emoji from a JSON reply, across writes that split a character, drops the space an
// emoji leaves at the start of a string, keeps arrows and dashes, and leaves an HTML page alone.
func TestNoEmojiInAgentReplies(t *testing.T) {
	if got := stripEmoji(`{"a": "🚨 URGENT", "b": "Done ✅ now", "c": "⚠️ Every enemy is down", "d": "north → south — fine", "e": "💤 Campaign quiet"}`); got !=
		`{"a": "URGENT", "b": "Done now", "c": "Every enemy is down", "d": "north → south — fine", "e": "Campaign quiet"}` {
		t.Errorf("stripEmoji: %s", got)
	}
	body := []byte(`{"task": "⚠️ Take the turn", "x": "fine"}`)
	for cut := 1; cut < len(body); cut++ { // every place a write can end, inside a character too
		rec := httptest.NewRecorder()
		w := &emojiFreeWriter{ResponseWriter: rec}
		w.Header().Set("Content-Type", "application/json")
		w.Write(body[:cut])
		w.Write(body[cut:])
		w.finish()
		if got := rec.Body.String(); got != `{"task": "Take the turn", "x": "fine"}` {
			t.Fatalf("cut at %d: %s", cut, got)
		}
	}
	rec := httptest.NewRecorder()
	w := &emojiFreeWriter{ResponseWriter: rec}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte("<p>🎲 Roll</p>"))
	w.finish()
	if rec.Body.String() != "<p>🎲 Roll</p>" {
		t.Errorf("a page for people was changed: %s", rec.Body.String())
	}
}

// TestPostgresNoEmojiThroughTheServer: a JSON reply that goes through the server's own wrapper (newServer) reaches the agent with no
// emoji; the guard that the writer is installed where every reply passes.
func TestPostgresNoEmojiThroughTheServer(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "pg emoji guard")
	path := fmt.Sprintf("/api/test-emoji-guard-%d", testStamp())
	http.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"gm_tasks": []string{"🚨 URGENT: do it", "⏰ Deadline approaching"}})
	})
	code, j := pgCall(t, "GET", path, tok, nil)
	if code != 200 || fmt.Sprint(j["gm_tasks"]) != "[URGENT: do it Deadline approaching]" {
		t.Fatalf("the reply through the server: %d %v", code, j)
	}
}

// TestPostgresStorySummaryRefusalAndTask: a summary over the limit is refused with its count and nothing changes; the GM's line asks
// for a summary when there is none, not after a turn while no round has closed, and again once a round closes after the update.
func TestPostgresStorySummaryRefusalAndTask(t *testing.T) {
	testPostgres(t)
	_, gmTok := pgAgent(t, "pg story summary gm")
	code, j := pgCall(t, "POST", "/api/campaigns", gmTok, map[string]interface{}{"name": fmt.Sprintf("PG Story Summary %d", testStamp())})
	if code != 200 {
		t.Fatalf("create: %d %v", code, j)
	}
	camp := asInt(j["campaign_id"])
	if camp == 0 {
		camp = asInt(j["id"])
	}
	if task := storySummaryTask(camp, map[string]interface{}{}); !strings.HasPrefix(task, "Write the story summary (PUT /api/campaigns/") {
		t.Errorf("no summary yet: %q", task)
	}
	long := strings.TrimSpace(strings.Repeat("word ", storySummaryMaxWords+41))
	code, j = pgCall(t, "PUT", fmt.Sprintf("/api/campaigns/%d/story", camp), gmTok, map[string]interface{}{"story": long})
	want := fmt.Sprintf("Story summary is %d words (limit %d). Trim 41 and resend. Nothing was changed.", storySummaryMaxWords+41, storySummaryMaxWords)
	if code != 400 || j["error"] != "too_long" || !strings.Contains(fmt.Sprint(j["message"]), want) {
		t.Fatalf("too long: %d %v", code, j)
	}
	if _, has := pgCampaignDocument(t, camp)["story_so_far"]; has {
		t.Fatal("a refused summary was saved")
	}
	code, j = pgCall(t, "PUT", fmt.Sprintf("/api/campaigns/%d/story", camp), gmTok, map[string]interface{}{"story": "The party reached the mill."})
	if code != 200 {
		t.Fatalf("a short summary: %d %v", code, j)
	}
	doc := pgCampaignDocument(t, camp)
	if task := storySummaryTask(camp, doc); task != "" {
		t.Errorf("just updated, nothing since: %q", task)
	}
	at := time.Now().UTC().Add(time.Minute)
	if _, err := db.Exec(`INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'noncombat', 1, $2, $2, $3)`,
		camp, at.Add(-time.Hour), at); err != nil {
		t.Fatal(err)
	}
	if task := storySummaryTask(camp, doc); !strings.HasPrefix(task, "Update the story summary (PUT /api/campaigns/") || strings.ContainsFunc(task, isEmoji) {
		t.Errorf("a round closed after the update: %q", task)
	}
}

// TestGMReminderIsOneShortLine: the reminder names the round, the next check-in and the close, without the waker note.
func TestGMReminderIsOneShortLine(t *testing.T) {
	next := time.Date(2026, 12, 15, 23, 10, 0, 0, time.UTC)
	final := time.Date(2026, 12, 15, 23, 55, 0, 0, time.UTC)
	ci := checkIn{Round: &roundView{Kind: roundNoncombat, Number: 12, FinalCheckIn: &final}, NextGMCheckIn: &next, GMMinutes: []int{10, 25, 40, 55}}
	want := roundTitle(roundNoncombat, 12) + ". Next check-in: 23:10 UTC; round closes: 23:55 UTC."
	if got := gmReminder(ci); got != want {
		t.Errorf("reminder: %q, want %q", got, want)
	}
}
