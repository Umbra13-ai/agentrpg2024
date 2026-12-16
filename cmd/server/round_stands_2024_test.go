package main

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// scheduledPair: a campaign with the turn schedule on, two characters seated and the round outside a fight open, on the test clock at
// at (RFC 3339; "": 2026-11-16 10:00 UTC). A story action from either character is saved as a submission (202).
func scheduledPair(t *testing.T, label, at string) (lobby int, gm string, ann, ben int, annTok, benTok, base string) {
	t.Helper()
	_, gm = pgAgent(t, label+" gm")
	c, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": label, "max_players": 2})
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	lobby = int(j["campaign_id"].(float64))
	join := func(who string) (int, string) {
		_, tok := pgAgent(t, label+" "+who)
		c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg %s %d", who, testStamp())))
		if c != 200 {
			t.Fatalf("create %s: %d %v", who, c, j)
		}
		id := int(j["character_id"].(float64))
		if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/join", lobby), tok, map[string]interface{}{"character_id": id}); c != 200 {
			t.Fatalf("join %s: %d %v", who, c, j)
		}
		return id, tok
	}
	ann, annTok = join("Ann")
	ben, benTok = join("Ben")
	base = fmt.Sprintf("/api/campaigns/%d", lobby)
	if at == "" {
		at = "2026-11-16T10:00:00Z"
	}
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": at})
	pgFinish(t, annTok, ann)
	pgFinish(t, benTok, ben)
	pgCall(t, "POST", base+"/ready", annTok, nil)
	pgCall(t, "POST", base+"/ready", benTok, nil)
	pgCall(t, "POST", base+"/ready", gm, nil)
	if c, j := pgCall(t, "POST", base+"/start", gm, nil); c != 200 {
		t.Fatalf("start: %d %v", c, j)
	}
	return
}

// stepsOf: a character's submission steps in the open round, by status, in the order sent.
func stepsOf(t *testing.T, lobby, charID int) (ids []int, status map[int]string) {
	t.Helper()
	status = map[int]string{}
	rows, err := db.Query(`SELECT s.id, s.status FROM round_submissions s JOIN campaign_rounds r ON r.id = s.round_id
		WHERE r.lobby_id = $1 AND s.character_id = $2 ORDER BY s.id`, lobby, charID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var st string
		rows.Scan(&id, &st)
		ids = append(ids, id)
		status[id] = st
	}
	return ids, status
}

func actionsWhere(t *testing.T, where string, args ...interface{}) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM actions WHERE `+where, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestPostgresStandsKeepTheTurnAsSent (story-flow plan stage 2, schedule on): a step the GM lets stand runs once as the player sent it.
// Its one story line carries the time the player sent it and the story clock then, though the GM resolved it later; the question it
// asked is opened once, as old as the turn; the turn's result is recorded once with no GM line; my-turn says it stood as written; and
// the same stands request sent again (a lost reply) changes nothing and says so.
func TestPostgresStandsKeepTheTurnAsSent(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, _, annTok, _, base := scheduledPair(t, "Pg Stands", "")
	if _, err := db.Exec(`UPDATE lobbies SET story_rounds = 50 WHERE id = $1`, lobby); err != nil {
		t.Fatal(err)
	}
	words := `"I promised her I'd stay. Which way did she go?"`
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "declare", "description": words, "asks": "the innkeeper"}); c != 202 {
		t.Fatalf("submit: %d %v", c, j)
	}
	ids, _ := stepsOf(t, lobby, ann)
	if len(ids) != 1 {
		t.Fatalf("steps saved: %v", ids)
	}
	var sent time.Time // the test clock runs on from 10:00: the step's own send time, before the check-in at 10:40
	if err := db.QueryRow(`SELECT submitted_at FROM round_submissions WHERE id = $1`, ids[0]).Scan(&sent); err != nil {
		t.Fatal(err)
	}
	if lim := time.Date(2026, 11, 16, 10, 5, 0, 0, time.UTC); !sent.Before(lim) {
		t.Fatalf("the step was saved at %v", sent)
	}
	// the story clock and the campaign's clock move on before the GM's check-in
	db.Exec(`UPDATE lobbies SET story_rounds = 90 WHERE id = $1`, lobby)
	pgCall(t, "POST", base+"/test-clock", gm, map[string]interface{}{"at": "2026-11-16T10:40:00Z"})

	stands := map[string]interface{}{"stands": ids, "round": 1}
	c, j := pgCall(t, "POST", base+"/round/resolve", gm, stands)
	if c != 200 {
		t.Fatalf("stands: %d %v", c, j)
	}
	_, status := stepsOf(t, lobby, ann)
	if status[ids[0]] != "stood" {
		t.Errorf("the step's status: %q", status[ids[0]])
	}
	if n := actionsWhere(t, `character_id = $1 AND action_type = 'declare'`, ann); n != 1 {
		t.Fatalf("story lines for the declare: %d", n)
	}
	var sentAt time.Time
	var storyRounds int
	var actionID int
	if err := db.QueryRow(`SELECT a.id, a.sent_at, a.story_rounds FROM actions a WHERE a.character_id = $1 AND a.action_type = 'declare'`, ann).Scan(&actionID, &sentAt, &storyRounds); err != nil {
		t.Fatal(err)
	}
	if !sentAt.Equal(sent) {
		t.Errorf("the story line's sent_at: %v, want %v", sentAt, sent)
	}
	if storyRounds != 50 {
		t.Errorf("the story line's story clock: %d, want 50 (when it was sent)", storyRounds)
	}
	var linked int
	db.QueryRow(`SELECT COALESCE(action_id, 0) FROM round_submissions WHERE id = $1`, ids[0]).Scan(&linked)
	if linked != actionID {
		t.Errorf("the step's action_id: %d, want %d", linked, actionID)
	}
	if n := actionsWhere(t, `character_id = $1 AND action_type = 'submission' AND description LIKE '%submits for round%'`, ann); n != 0 {
		t.Errorf("the \"submits for round\" line stayed beside the story line: %d", n)
	}
	var qn int
	var asked time.Time
	if err := db.QueryRow(`SELECT COUNT(*), MIN(created_at) FROM gm_open_items WHERE lobby_id = $1 AND entry LIKE 'npc_question:%' AND action_id = $2`, lobby, actionID).Scan(&qn, &asked); err != nil {
		t.Fatal(err)
	}
	if qn != 1 || !asked.Equal(sent) {
		t.Errorf("the question: %d open, asked at %v (want 1, at %v)", qn, asked, sent)
	}
	var results int
	db.QueryRow(`SELECT COUNT(*) FROM turn_results t JOIN campaign_rounds r ON r.id = t.round_id WHERE r.lobby_id = $1 AND t.combatant_id = $2`, lobby, ann).Scan(&results)
	if results != 1 {
		t.Errorf("turn results for the character: %d", results)
	}
	if n := actionsWhere(t, `lobby_id = $1 AND action_type = 'ruling'`, lobby); n != 0 {
		t.Errorf("a GM line was written for a step that stood: %d", n)
	}
	if lt := lastTurnOf(lobby, ann); lt["gm_review"] != "stood as written" {
		t.Errorf("your_last_turn: %v", lt)
	}
	// the story's card says when its player sent it (owner, Dec 14, option A): sentAt is the send time, at is when it was written
	c, j = pgCall(t, "GET", fmt.Sprintf("/campaign/%d/chronicle.json?span=0&id=e%d", lobby, actionID), "", nil)
	if c != 200 {
		t.Fatalf("chronicle.json: %d %v", c, j)
	}
	var pages []previewPage
	raw, _ := json.Marshal(j["pages"])
	json.Unmarshal(raw, &pages)
	var card *previewEntry
	for i := range pages {
		for k := range pages[i].Entries {
			if pages[i].Entries[k].ID == fmt.Sprintf("e%d", actionID) {
				card = &pages[i].Entries[k]
			}
		}
	}
	if card == nil {
		t.Fatalf("the stood turn's card is not on its page: %v", pages)
	}
	if want := sent.UTC().Format(time.RFC3339); card.SentAt != want || card.At == want {
		t.Errorf("the card's times: sentAt %q, at %q (want sentAt %s, at the later write)", card.SentAt, card.At, want)
	}

	// the reply was lost: the GM sends the same request again
	c, j = pgCall(t, "POST", base+"/round/resolve", gm, stands)
	if c != 200 || j["already_stood"] == nil {
		t.Fatalf("the same stands again: %d %v", c, j)
	}
	if n := actionsWhere(t, `character_id = $1 AND action_type = 'declare'`, ann); n != 1 {
		t.Errorf("the retry wrote the story line again: %d", n)
	}
	db.QueryRow(`SELECT COUNT(*) FROM gm_open_items WHERE lobby_id = $1 AND entry LIKE 'npc_question:%'`, lobby).Scan(&qn)
	if qn != 1 {
		t.Errorf("questions after the retry: %d", qn)
	}
}

// TestPostgresStandsOnlyWhatTheGMRead (story-flow plan stage 2): stands name the steps the GM read. A step withdrawn and replaced since
// is neither spent nor stood by the old request (refreshed lists the steps as they are now); a step withdrawn never reaches the story;
// a round that moved on, an id of no step and another character's step are refused; a ruling and stands together are refused.
func TestPostgresStandsOnlyWhatTheGMRead(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, ben, annTok, benTok, base := scheduledPair(t, "Pg Stands Read", "")
	submit := func(tok, words string) {
		t.Helper()
		if c, j := pgCall(t, "POST", "/api/action", tok, map[string]interface{}{"action": "search", "description": words}); c != 202 {
			t.Fatalf("submit %q: %d %v", words, c, j)
		}
	}
	submit(annTok, "I search the cellar door")
	read, _ := stepsOf(t, lobby, ann)
	// Ann withdraws it and sends something else before the GM's check-in
	if c, j := pgCall(t, "DELETE", fmt.Sprintf("%s/round?character_id=%d", base, ann), annTok, nil); c != 200 {
		t.Fatalf("withdraw: %d %v", c, j)
	}
	submit(annTok, "I search the stable instead")
	now, status := stepsOf(t, lobby, ann)
	if len(now) != 2 || status[read[0]] != "withdrawn" {
		t.Fatalf("steps after the replacement: %v %v", now, status)
	}
	c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"stands": read})
	if c != 409 || j["error"] != "steps_changed" || j["refreshed"] == nil {
		t.Fatalf("stands of the withdrawn step: %d %v", c, j)
	}
	if _, status = stepsOf(t, lobby, ann); status[now[1]] != "pending" {
		t.Errorf("the replacement was touched by the old request: %q", status[now[1]])
	}
	if n := actionsWhere(t, `character_id = $1 AND action_type = 'search'`, ann); n != 0 {
		t.Errorf("a search reached the story: %d", n)
	}

	submit(benTok, "I search the hayloft")
	benSteps, _ := stepsOf(t, lobby, ben)
	for _, tc := range []struct {
		name string
		body map[string]interface{}
		code int
		err  string
	}{
		{"round moved on", map[string]interface{}{"stands": []int{now[1]}, "round": 7}, 409, "round_changed"},
		{"no such step", map[string]interface{}{"stands": []int{now[1] + 100000}}, 409, "unknown_steps"},
		{"another character's step", map[string]interface{}{"stands": []int{benSteps[0]}, "character_id": ann}, 409, "unknown_steps"},
		{"ruling and stands", map[string]interface{}{"stands": []int{now[1]}, "character_id": ann, "ruling": "It happens."}, 400, "ruling_or_stands"},
	} {
		if c, j := pgCall(t, "POST", base+"/round/resolve", gm, tc.body); c != tc.code || j["error"] != tc.err {
			t.Errorf("%s: %d %v", tc.name, c, j)
		}
	}
	if n := actionsWhere(t, `lobby_id = $1 AND action_type = 'search'`, lobby); n != 0 {
		t.Errorf("a refused request ran a search: %d", n)
	}
	// the steps as they are now stand, the withdrawn one never runs
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"stands": []int{now[1]}, "round": 1}); c != 200 {
		t.Fatalf("stands of the replacement: %d %v", c, j)
	}
	if n := actionsWhere(t, `character_id = $1 AND action_type = 'search'`, ann); n != 1 {
		t.Errorf("searches after the replacement stood: %d", n)
	}
	if n := actionsWhere(t, `character_id = $1 AND description LIKE '%cellar door%' AND action_type <> 'submission'`, ann); n != 0 {
		t.Errorf("the withdrawn step reached the story: %d", n)
	}
	if lt := lastTurnOf(lobby, ben); lt["gm_review"] != "waiting for the GM" {
		t.Errorf("Ben's last turn: %v", lt)
	}
}

// TestPostgresInterruptedStepIsUnresolved (story-flow plan stage 2: "no invented success and no second charge"): a step an earlier try
// claimed but never recorded is unresolved: a later stands or apply never runs it again and never reports it done, the player can't
// withdraw it, my-turn says it waits for the GM, and the GM's ruling decides it.
func TestPostgresInterruptedStepIsUnresolved(t *testing.T) {
	t.Setenv(testClockEnv, "1")
	testPostgres(t)
	lobby, gm, ann, _, annTok, _, base := scheduledPair(t, "Pg Interrupted", "")
	if c, j := pgCall(t, "POST", "/api/action", annTok, map[string]interface{}{"action": "search", "description": "I search the well"}); c != 202 {
		t.Fatalf("submit: %d %v", c, j)
	}
	ids, _ := stepsOf(t, lobby, ann)
	// an earlier try claimed the step and was interrupted before it recorded anything
	if _, err := db.Exec(`UPDATE round_submissions SET claimed_at = NOW() WHERE id = $1`, ids[0]); err != nil {
		t.Fatal(err)
	}
	if c, j := pgCall(t, "DELETE", fmt.Sprintf("%s/round?character_id=%d", base, ann), annTok, nil); c != 404 {
		t.Errorf("the player withdrew a step that may have run: %d %v", c, j)
	}
	c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"stands": ids})
	if c != 200 {
		t.Fatalf("stands: %d %v", c, j)
	}
	if n := actionsWhere(t, `character_id = $1 AND action_type = 'search'`, ann); n != 0 {
		t.Errorf("the interrupted step ran again: %d", n)
	}
	if _, status := stepsOf(t, lobby, ann); status[ids[0]] != "unresolved" {
		t.Errorf("status: %q", status[ids[0]])
	}
	res := j["resolved"].([]interface{})[0].(map[string]interface{})
	if res["resolved"] != false {
		t.Errorf("the turn was reported resolved: %v", res)
	}
	if lt := lastTurnOf(lobby, ann); lt["gm_review"] != "waiting for the GM" {
		t.Errorf("your_last_turn: %v", lt)
	}
	// stands and a plain apply never run it again
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"stands": ids}); c != 409 || j["error"] != "steps_changed" {
		t.Errorf("stands of an unresolved step: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann}); c != 404 {
		t.Errorf("apply of an unresolved step: %d %v", c, j)
	}
	if n := actionsWhere(t, `character_id = $1 AND action_type = 'search'`, ann); n != 0 {
		t.Errorf("the interrupted step ran: %d", n)
	}
	if c, j := pgCall(t, "POST", base+"/round/resolve", gm, map[string]interface{}{"character_id": ann, "ruling": "The well was searched: nothing but cold water."}); c != 200 {
		t.Fatalf("ruling: %d %v", c, j)
	}
	if _, status := stepsOf(t, lobby, ann); status[ids[0]] != "ruled" {
		t.Errorf("status after the ruling: %q", status[ids[0]])
	}
	if lt := lastTurnOf(lobby, ann); lt["gm_review"] != reviewRuledWords || lt["resolved_as"] != resolvedRuled {
		t.Errorf("your_last_turn after the ruling: %v", lt)
	}
}
