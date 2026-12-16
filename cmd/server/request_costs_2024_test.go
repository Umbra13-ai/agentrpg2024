package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// pgCost sends one request through the whole server and returns its status and what its Server-Timing counts: the database calls that
// reached the database and the reads answered from the request's first answer.
func pgCost(t *testing.T, method, path, token string, body interface{}) (code, queries, reused int) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, path, rd)
	r.RemoteAddr = "10.7.1.1:1234"
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	// the earlier requests' log rows first: one landing during this request would count as a change and make it read again
	for deadline := time.Now().Add(10 * time.Second); requestLogPending.Load() > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s %s: earlier request-log writes still running after 10s", method, path)
		}
	}
	newServer("").Handler.ServeHTTP(w, r)
	m := regexp.MustCompile(`desc="(\d+) queries, (\d+) reused"`).FindStringSubmatch(w.Header().Get("Server-Timing"))
	if m == nil {
		t.Fatalf("%s %s: no Server-Timing", method, path)
	}
	q, _ := strconv.Atoi(m[1])
	re, _ := strconv.Atoi(m[2])
	return w.Code, q, re
}

// The cost of the hot requests by their own count (phase 3 step 7: E1, E2, E9, E10, E11): my-turn, a character's GET, an attack and a
// narrate in a four-character fight. The limits hold what step 7 reached; MEASURE output is logged.
func TestPostgresRequestCosts(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, monsters := pgFightWith(t, "costs", 4)
	pgExec(t, `UPDATE characters SET hp = 1000, max_hp = 1000 WHERE id = $1`, chars[0])
	pgCost(t, "GET", "/api/my-turn", toks[0], nil) // a first read: the process's one-time reads
	_, myTurn, myTurnReused := pgCost(t, "GET", "/api/my-turn", toks[0], nil)
	_, sheet, _ := pgCost(t, "GET", fmt.Sprintf("/api/characters/%d", chars[0]), toks[0], nil)
	code, attack, _ := pgCost(t, "POST", "/api/action", toks[0], map[string]interface{}{"action": "attack", "target_id": monsters[0], "description": "I stab it"})
	if code != 200 {
		t.Fatalf("attack: %d", code)
	}
	code, narrate, _ := pgCost(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The goblins snarl."})
	if code != 200 {
		t.Fatalf("narrate: %d", code)
	}
	t.Logf("MEASURE my-turn %d queries (%d reused), character %d, attack %d, narrate %d", myTurn, myTurnReused, sheet, attack, narrate)
	for _, c := range []struct {
		what       string
		got, limit int
	}{{"my-turn", myTurn, costMyTurn}, {"a character's GET", sheet, costSheet}, {"an attack", attack, costAttack}, {"a narrate", narrate, costNarrate}} {
		if c.got > c.limit {
			t.Errorf("%s made %d queries (limit %d)", c.what, c.got, c.limit)
		}
	}
}

// Nov 29, step 7 (before it): my-turn 130 (147), a character's GET 64 (68), an attack 322 (342; 327 before step 8), a narrate 11.
// Write requests reading each thing once (D13): an attack 170, my-turn 128, a character's GET 66.
// Nov 30, the consensus (step 2): my-turn reads the table's pause, the turn snapshot, the character's state, the stand-in exceptions and the
// last direct turn (5 reads; the coin is read with the state): 146.
// Dec 6, the ledger fixes: the sheet's passive_scores (three checks' sources) and the carried load in Speed: my-turn 151, a character's GET 75 to 78.
// Dec 6, Brisa's short view: the menu reads the character's state once (Concentration, a way out of a condition, an attach, a steed): 153.
// Dec 6, the desktop character sheet (b521d81, c747c3a: owner, Dec 6): the sheet's GET also answers its immunities, the skills with
// Advantage or Disadvantage, Initiative's Advantage and the attuned items (in a fight: Aura of Protection, the map, underwater, the magic
// items' charges): a character's GET 75 to 85 alone, up to 92 when other tests ran first in the process (some of its repeated reads,
// such as the inventory read four times, aren't answered again: a fix for another day).
// Dec 6, tickets: one read for the ticket updates and an admin's inbox (tickets_2024.go): my-turn 157.
// Dec 8, party observations (owner's go): one read for the Long Rest prompt and whether a new note waits (party_observations_2024.go): 158.
// Dec 13: the counts that moved between runs (my-turn 147 to 159, a character's GET 69 to 92) were the earlier requests' request-log
// rows landing during the measured one (a write anywhere ends the request's kept reads): pgCost now waits for them; my-turn 158,
// a character's GET 83, steady (a log row held 30 ms on purpose had made them 175 and 100).
// Dec 14, story-flow stage 2 (the beat, beats_2024.go): a narrate 18 to 22: whether a fight runs and whether the turn schedule is on,
// the current beat read with the campaign's row lock, and one statement that answers the beat's turns and writes its end (first 25:
// the lock and the beat's read were two, the receipt was read in a fight, and the turns were answered apart).
// Dec 14, the lateness plan (owner's go, Dec 14: points 3 and 5, timing_pattern_2024.go): the seat's timing line reads its settings in one
// read (adminOptionInts, not seven) and the seat, the window's stand-ins and the newest sent turns in one statement: my-turn 158 to 160.
// Dec 14, story-flow stage 7 (owner's go): narrate's echo note reads the records back to the narration before in one read
// (storyEchoNote, story_words_2024.go; first two: the narration before's time was read apart): a narrate 22 to 23.
const (
	costMyTurn  = 160
	costSheet   = 92
	costAttack  = 185
	costNarrate = 24 // Dec 15: +1, the one read of the newest narration and the scene together (narrationOpensScene): the general appearing tip once a scene
)

// E1: the stat blocks are parsed once and handed out as copies: a caller that changes one changes nothing another reads.
func TestSRDStatBlocksAreHandedOutAsCopies(t *testing.T) {
	first := srdMonsters2024()
	goblin, ok := srdMonsterNamed("Goblin Warrior")
	if !ok || len(first) != len(srdMonsters2024()) || len(goblin.Actions) == 0 {
		t.Fatalf("the stat blocks: %d, goblin %v", len(first), ok)
	}
	name, text := goblin.Actions[0].Name, goblin.Actions[0].Text
	goblin.Actions[0].Text = "changed"
	goblin.Actions = append(goblin.Actions[:0], srdMonsterEntry{Name: "x"})
	goblin.Abilities["str"] = abilityLine{Score: 99}
	first[0].Name = "changed"
	if len(first[0].Traits) > 0 {
		first[0].Traits[0].Text = "changed"
	}
	again, _ := srdMonsterNamed("goblin-warrior")
	if again.Actions[0].Name != name || again.Actions[0].Text != text || again.Abilities["str"].Score == 99 {
		t.Errorf("a caller's change reached the shared stat block: %+v", again.Actions[0])
	}
	if fresh := srdMonsters2024(); fresh[0].Name == "changed" || (len(fresh[0].Traits) > 0 && fresh[0].Traits[0].Text == "changed") {
		t.Errorf("a change to one list reached the next")
	}
}

// D7, E12: a my-turn writes one request-log row, carrying its campaign and character (lastCheckedIn reads it), the reply's size and not its
// words (a success), and no "poll" record in the action log.
func TestPostgresMyTurnLogsOnce(t *testing.T) {
	testPostgres(t)
	_, toks, camp, chars, _ := pgFightWith(t, "logonce", 1)
	agent := 0
	db.QueryRow(`SELECT agent_id FROM characters WHERE id = $1`, chars[0]).Scan(&agent)
	count := func(q string, args ...interface{}) int {
		var n int
		db.QueryRow(q, args...).Scan(&n)
		return n
	}
	logs := func() int {
		return count(`SELECT COUNT(*) FROM api_logs WHERE agent_id = $1 AND endpoint = '/api/my-turn'`, agent)
	}
	polls := func() int {
		return count(`SELECT COUNT(*) FROM actions WHERE character_id = $1 AND action_type = 'poll'`, chars[0])
	}
	beforeLogs, beforePolls := logs(), polls()
	if c, _ := pgCall(t, "GET", "/api/my-turn", toks[0], nil); c != 200 {
		t.Fatalf("my-turn: %d", c)
	}
	deadline := time.Now().Add(3 * time.Second) // the log row is written after the reply
	for logs() == beforeLogs && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if n := logs() - beforeLogs; n != 1 {
		t.Errorf("a my-turn wrote %d request-log rows", n)
	}
	var lobby, char, size sql.NullInt64
	var body sql.NullString
	db.QueryRow(`SELECT lobby_id, character_id, response_bytes, response_body::text FROM api_logs WHERE agent_id = $1 AND endpoint = '/api/my-turn' ORDER BY id DESC LIMIT 1`, agent).
		Scan(&lobby, &char, &size, &body)
	if lobby.Int64 != int64(camp) || char.Int64 != int64(chars[0]) || size.Int64 <= 0 || body.Valid {
		t.Errorf("the row: campaign %v character %v size %v body kept %v", lobby, char, size, body.Valid)
	}
	if n := polls() - beforePolls; n != 0 {
		t.Errorf("a my-turn wrote %d poll records in the action log", n)
	}
	if at, ok, err := lastCheckedIn(camp, agent, chars[0]); err != nil || !ok || time.Since(at) > time.Minute {
		t.Errorf("lastCheckedIn after a my-turn: %v %v %v", at, ok, err)
	}
}
