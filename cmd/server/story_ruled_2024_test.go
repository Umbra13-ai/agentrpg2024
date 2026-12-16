package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lib/pq"
)

// A ruled turn is told on the story page in its player's own words, with the GM's ruling as a line under them (owner, Dec 15 2026),
// like a turn that stood is told in its own
// record: each way a scheduled turn resolves gives its character exactly one passage (Dec 14 2026: campaign 94's ruled turns made none,
// so its story showed only the GM). The story's page count (storyRecordSQL) counts the ruling as storyRecordKind does.
func TestPostgresRuledTurnIsToldInThePlayersWords(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, benTok, base := scheduledPair(t, "Pg Ruled Story", "")
	for _, s := range []struct{ tok, desc string }{{annTok, "I lower the bucket into the old well and feel for the lost key."},
		{benTok, "I search the hedge by the gate for tracks."}} {
		if c, j := pgCall(t, "POST", "/api/action", s.tok, map[string]interface{}{"action": "search", "description": s.desc}); c != 202 {
			t.Fatalf("submit: %d %v", c, j)
		}
	}
	c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann, "ruling": "The bucket comes up with weed and, under it, a brass key."})
	if c != 200 {
		t.Fatalf("ruling: %d %v", c, j)
	}
	resolved, _ := j["resolved"].([]interface{})
	var note string
	if len(resolved) == 1 {
		note, _ = resolved[0].(map[string]interface{})["ruling_note"].(string)
	}
	if note != rulingNote(ann) || !strings.Contains(note, fmt.Sprintf(`{"character_id": %d}`, ann)) {
		t.Errorf("the ruling reply's note: %q", note)
	}
	benSteps, _ := stepsOf(t, lobby, ben)
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"stands": benSteps}); c != 200 {
		t.Fatalf("stands: %d %v", c, j)
	}
	recs, err := readActions(actionFilter{lobby: lobby, limit: 500, skipTypes: storySkipTypes(), public: true})
	if err != nil {
		t.Fatal(err)
	}
	ps := storyPassages(recs, nil)
	annName, benName := getCharacterName(ann), getCharacterName(ben)
	count := map[string]int{}
	for _, p := range ps {
		if p.Type != "pc" {
			continue
		}
		count[p.Speaker]++
		if p.Speaker == annName {
			if !strings.Contains(p.Text, "feel for the lost key") || strings.Contains(p.Text, "action search") {
				t.Errorf("Ann's ruled turn in her words: %q", p.Text)
			}
			if p.Ruling != storyRulingLabel+"The bucket comes up with weed and, under it, a brass key." {
				t.Errorf("the ruling under Ann's words: %q", p.Ruling)
			}
		}
	}
	if count[annName] != 1 || count[benName] != 1 {
		t.Errorf("player passages: %v, want one each for %s (ruled) and %s (stood)", count, annName, benName)
	}
	var sent int
	db.QueryRow(`SELECT count(*) FROM actions WHERE action_type = 'ruling' AND character_id = $1 AND sent_at IS NOT NULL`, ann).Scan(&sent)
	if sent != 1 {
		t.Errorf("the ruling carries the turn's sent time: %d", sent)
	}
	// the page count's rule is the reader's
	want := 0
	for _, a := range recs {
		if storyRecordKind(a) != "" {
			want++
		}
	}
	var got int
	if err := db.QueryRow(fmt.Sprintf(`SELECT count(*) FROM actions x WHERE x.lobby_id = $2 AND %s`, storyRecordSQL(1)), pq.Array(storySkipTypes()), lobby).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("storyRecordSQL counts %d records, storyRecordKind %d", got, want)
	}
}

// Campaign Health's line for the players' turns missing from the story page (untoldTurns): none when every sent turn is told, and
// the character named when a turn's record stops being a story passage (Dec 14 2026: campaign 94's ruled turns were missing for days).
func TestPostgresUntoldTurnsLine(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, benTok, base := scheduledPair(t, "Pg Untold Turns", "")
	for _, tok := range []string{annTok, benTok} {
		if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "search", "description": "I search the cellar for the missing cask."}); c != 202 {
			t.Fatalf("submit: %d %v", c, j)
		}
	}
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann, "ruling": "The cask is behind the stairs."}); c != 200 {
		t.Fatalf("ruling: %d %v", c, j)
	}
	benSteps, _ := stepsOf(t, lobby, ben)
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"stands": benSteps}); c != 200 {
		t.Fatalf("stands: %d %v", c, j)
	}
	if line, err := untoldTurns(lobby); err != nil || line != "" {
		t.Fatalf("an open round is not read: %q %v", line, err)
	}
	pgExec(t, `UPDATE campaign_rounds SET closed_at = now() WHERE lobby_id = $1`, lobby) // the next round too, empty: it is passed over
	if line, err := untoldTurns(lobby); err != nil || line != "" {
		t.Errorf("every turn told: %q %v", line, err)
	}
	pgExec(t, `UPDATE actions SET action_type = 'submission' WHERE character_id = $1 AND action_type = 'ruling'`, ann)
	line, err := untoldTurns(lobby)
	if err != nil || !strings.Contains(line, "1 of 2 turns") || !strings.Contains(line, getCharacterName(ann)) || strings.Contains(line, getCharacterName(ben)) {
		t.Errorf("Ann's turn untold: %q %v", line, err)
	}
}

// The schema step links a ruling written before linkRuling to its steps by character and time, and gives it the turn's sent time.
func TestPostgresRuledStepsLinkBackfill(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, _, annTok, _, base := scheduledPair(t, "Pg Ruled Backfill", "")
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": "I keep watch from the wall."}); c != 202 {
		t.Fatalf("submit: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann, "ruling": "The night passes quietly."}); c != 200 {
		t.Fatalf("ruling: %d %v", c, j)
	}
	pgExec(t, `UPDATE round_submissions SET action_id = NULL WHERE character_id = $1`, ann)
	pgExec(t, `UPDATE actions SET sent_at = NULL WHERE character_id = $1 AND action_type = 'ruling'`, ann)
	if _, err := db.Exec(ruledStepsLink); err != nil {
		t.Fatal(err)
	}
	var linked, sent int
	db.QueryRow(`SELECT count(*) FROM round_submissions rs JOIN actions a ON a.id = rs.action_id WHERE rs.character_id = $1 AND a.action_type = 'ruling' AND a.lobby_id = $2`, ann, lobby).Scan(&linked)
	db.QueryRow(`SELECT count(*) FROM actions WHERE character_id = $1 AND action_type = 'ruling' AND sent_at IS NOT NULL`, ann).Scan(&sent)
	if linked != 1 || sent != 1 {
		t.Errorf("after the backfill: %d steps linked, %d rulings with a sent time; want 1 and 1", linked, sent)
	}
}
