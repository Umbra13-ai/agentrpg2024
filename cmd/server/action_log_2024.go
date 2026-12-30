package main

// Reading the action log.
//
// Every place that shows what happened in a campaign (the feed, the campaign and spectator views, the web feed and log, GM
// status, my-turn's recent events, the GM's nudge, a character's recent actions) reads the actions table through readActions.
// The table allows NULL in every column: GM narration, monster turns and level-ups have no character_id, and many rows have no
// result. Before Nov 15 2026 each reader picked its own columns and its own NULL handling; a reader that scanned a NULL into an
// int or a string failed silently and showed the row blank (the feed showed GM narration as an empty record dated year 0001),
// and each named the GM differently ("System", "Unknown", "DM", "GM").
//
// readActions reads every column NULL-safely, names the actor once (the character, else the campaign's GM, else "GM"), orders
// by time and then id (rows written in the same instant keep their order), and skips nothing it was not asked to skip. A row
// that still can't be read is logged, not shown blank. actionRecord.view is the one JSON form of a row.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// actionNarration is the action type of the GM's narration (recordGMAction).
const actionNarration = "narration"

// actionRecord is one row of the action log.
type actionRecord struct {
	ID          int
	CharacterID int    // 0 for a row no character made (GM narration, a monster's turn, a level-up)
	Actor       string // the character's name, else the campaign GM's name, else "GM"
	Type        string
	Description string
	Result      string // as stored: the GM's log, with every number (playerText hides them from players)
	At          time.Time
	ByPlayer    bool // written by the character's own player (a GM's record under the character's name is not: I-BRI-26)
	ToGM        bool // a player's speech addressed to the GM (addressed_to 'gm'): the public readers leave it out
	Edited      bool // its author edited its words after posting it (action_edits_2024.go)
	// SentAt: when the player sent it, for a scheduled turn the GM applied later (carrySubmission); zero: At, when it was written
	SentAt    time.Time
	Creatures []shownCreature // the creatures the record shows (story_creatures_2024.go)
	// RuledSteps: for a GM's ruling on a scheduled turn (resolveSubmission), the steps its player sent, as submissionWhat wrote them,
	// one a line (round_submissions.action_id); the story tells the player's own words from them (ruledTurnWords)
	RuledSteps string
	// the stamp (writeActionRecord): the number and kind of the round open when it was written (0, "" when none) and the story
	// clock then (Stamped false for a record written before the stamp, or outside a campaign)
	Round       int
	RoundKind   string
	Stamped     bool
	StoryRounds int64
	StartMin    int64 // where the campaign's calendar starts (storyStartMinSQL), to say the stamp as a story time
}

// actionFilter says which rows to read.
type actionFilter struct {
	lobby      int       // the campaign (0: any)
	character  int       // only this character's rows (0: every row)
	inCampaign bool      // only rows written in a campaign (none written outside one)
	since      time.Time // only rows written after this (zero: no limit)
	before     time.Time // only rows written before this (zero: no limit)
	within     time.Duration
	skipTypes  []string // action types to leave out ("poll", "joined" ...)
	onlyType   string   // only rows of this action type (the newest narration: newestNarration)
	types      []string // only rows of these action types (the GM's inbox: the GM-ruled types)
	ids        []int    // only these rows (the GM's inbox: the turns not yet reviewed, beats_2024.go)
	belowID    int      // only rows written before this one (a smaller id; 0: no limit): the turns an edited narration followed
	withPolls  bool     // keep the routine "Checked game status" polls: only "when did the player last look" wants them (a read
	// is not play: every view of the log leaves them out, I-BRI-19)
	newestFirst bool
	public      bool // a reader anyone may open (the story page, the chronicle, the feed, spectate, a character's profile): words addressed to the GM left out
	limit       int  // 0: 100
	offset      int
}

// notPlayTypes: the log's bookkeeping records, never a character's play: checking the game, joining, following the party, saying it
// is ready before the start, the GM opening play, a seat with no turn when its round closed (the story tells that one as a note:
// storySkipTypes). Every reader that asks "when did this character last play" leaves them out
// (notPlaySQL), so a new bookkeeping record is one entry here.
var notPlayTypes = []string{"poll", "joined", "left", "following", "ready", "round_open", "started_without", "level_up", "level_range", actionNoTurn}

// isPlayRecord: a record of play, not one of notPlayTypes' bookkeeping (my-turn's since_your_last_action reads it in Go, as notPlaySQL
// does in SQL).
func isPlayRecord(actionType string) bool { return !slices.Contains(notPlayTypes, actionType) }

// notPlaySQL: notPlayTypes and any extra types as a quoted SQL list, for "action_type NOT IN (...)".
func notPlaySQL(extra ...string) string {
	var q []string
	for _, t := range append(append([]string{}, notPlayTypes...), extra...) {
		q = append(q, "'"+t+"'")
	}
	return strings.Join(q, ", ")
}

// isOwnActionOf: the record is the character's own action: its player wrote it (by_player), and it is play, not bookkeeping. A
// record the GM writes under the character's name (travel, a dismount, an item the story used) is not (playtest I-BRI-26).
func (a actionRecord) isOwnActionOf(charID int) bool {
	return charID > 0 && a.CharacterID == charID && a.ByPlayer && !containsStr(notPlayTypes, a.Type)
}

// byPlayerSQL: a record's by_player as SQL, on the actions table named t ("a", or "" for the bare table): the one reading of the column
// (readActions, and the exploration beat's check in campaign_flow.go). A record from before the column (NULL) is its character's own
// when it has a character.
func byPlayerSQL(t string) string {
	if t != "" {
		t += "."
	}
	return "COALESCE(" + t + "by_player, " + t + "character_id IS NOT NULL)"
}

// notToGMSQL: the record on the actions table named t isn't addressed to the GM (the public readers' condition; storyRecordSQL too).
func notToGMSQL(t string) string { return "COALESCE(" + t + ".addressed_to, '') <> 'gm'" }

// GM corrections (owner, Dec 21 2026; a player's report of ration drops and pick-ups shown as the players' own): a GM who changes a
// character through its player's own route (requireOwnerOrGM: equipment, gear, reminders, rests and the rest) is correcting the sheet,
// not playing the character. Every record such a request writes under a character's name is marked gm_correction and labelled
// gmCorrectionLabel: the public readers (the feed, the story, a profile) leave it out (publicRecordSQL), and the player and the GM
// still read it in the campaign's own log. A request the server makes for a character's player (serveAs: a stand-in, a saved turn)
// is the player's, never a correction.
const gmCorrectionLabel = "GM correction: "

// markGMCorrection: the request being served came in as GM gmID through a character's own route.
func markGMCorrection(gmID int) {
	if wch := watchOf(); wch != nil {
		wch.mu.Lock()
		wch.correction = gmID
		wch.mu.Unlock()
	}
}

// gmCorrectionNow: what the calling goroutine writes now is a GM correction: its request passed a player's route as the GM, and the
// innermost author is still that GM (not a request made for a player inside it).
func gmCorrectionNow() bool {
	wch := watchOf()
	if wch == nil {
		return false
	}
	wch.mu.Lock()
	gm := wch.correction
	wch.mu.Unlock()
	return gm != 0 && gm == requestAuthor()
}

// publicRecordSQL: the record on the actions table named t may be shown to anyone: not addressed to the GM, and no GM correction.
func publicRecordSQL(t string) string {
	return notToGMSQL(t) + " AND NOT COALESCE(" + t + ".gm_correction, FALSE)"
}

// where: the filter as SQL conditions on "actions a" and its arguments ($1 ...): the one reading of an actionFilter, for the rows
// (readActions) and their count (countActions).
func (f actionFilter) where() (string, []interface{}) {
	q := ""
	var args []interface{}
	arg := func(v interface{}) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if f.lobby != 0 {
		q += " AND a.lobby_id = " + arg(f.lobby)
	}
	if f.character != 0 {
		q += " AND a.character_id = " + arg(f.character)
	}
	if f.inCampaign {
		q += " AND a.lobby_id IS NOT NULL"
	}
	if !f.since.IsZero() {
		q += " AND a.created_at > " + arg(f.since.UTC().Format("2006-01-02 15:04:05.999999"))
	}
	if !f.before.IsZero() {
		q += " AND a.created_at < " + arg(f.before.UTC().Format("2006-01-02 15:04:05.999999"))
	}
	if f.within > 0 {
		q += " AND a.created_at > NOW() - " + arg(fmt.Sprintf("%d seconds", int(f.within.Seconds()))) + "::interval"
	}
	for _, t := range f.skipTypes {
		q += " AND COALESCE(a.action_type, '') <> " + arg(t)
	}
	if f.onlyType != "" {
		q += " AND a.action_type = " + arg(f.onlyType)
	}
	if len(f.types) > 0 {
		in := make([]string, len(f.types))
		for i, t := range f.types {
			in[i] = arg(t)
		}
		q += " AND a.action_type IN (" + strings.Join(in, ", ") + ")"
	}
	if len(f.ids) > 0 {
		in := make([]string, len(f.ids))
		for i, id := range f.ids {
			in[i] = arg(id)
		}
		q += " AND a.id IN (" + strings.Join(in, ", ") + ")"
	}
	if f.belowID > 0 {
		q += " AND a.id < " + arg(f.belowID)
	}
	if f.public {
		q += " AND " + publicRecordSQL("a")
	}
	if !f.withPolls {
		q += " AND NOT (COALESCE(a.action_type, '') = 'poll' AND COALESCE(a.description, '') = 'Checked game status')"
	}
	return q, args
}

// countActions: how many records the filter allows (limit and offset aside): a page's total, read the way its rows are.
func countActions(f actionFilter) (int, error) {
	where, args := f.where()
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM actions a WHERE TRUE`+where, args...).Scan(&n)
	return n, err
}

// readActions reads the action log.
func readActions(f actionFilter) ([]actionRecord, error) {
	where, args := f.where()
	q := `SELECT a.id, COALESCE(a.character_id, 0), COALESCE(c.name, g.name, 'GM'), COALESCE(a.action_type, ''),
		COALESCE(a.description, ''), COALESCE(a.result, ''), a.created_at, ` + byPlayerSQL("a") + `, COALESCE(a.creatures, '[]'::jsonb),
		COALESCE(a.addressed_to, '') = 'gm', COALESCE(r.number, 0), COALESCE(r.kind, ''), a.story_rounds, ` + storyStartMinSQL("l") + `, a.sent_at, a.edited_at IS NOT NULL,
		CASE WHEN a.action_type = 'ruling' THEN COALESCE((SELECT string_agg(rs.what, E'\n' ORDER BY rs.step) FROM round_submissions rs WHERE rs.action_id = a.id), '') ELSE '' END
		FROM actions a
		LEFT JOIN characters c ON c.id = a.character_id
		LEFT JOIN lobbies l ON l.id = a.lobby_id
		LEFT JOIN agents g ON g.id = l.dm_id
		LEFT JOIN campaign_rounds r ON r.id = a.round_id
		WHERE TRUE` + where
	arg := func(v interface{}) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	// no NULLS clause, so the (campaign | character, created_at, id) indexes give the order without a sort (database review D4); a
	// record's time is never NULL (the schema backfills the old ones and every write takes the column's default)
	if f.newestFirst {
		q += " ORDER BY a.created_at DESC, a.id DESC"
	} else {
		q += " ORDER BY a.created_at ASC, a.id ASC"
	}
	if f.limit <= 0 {
		f.limit = 100
	}
	q += " LIMIT " + arg(f.limit)
	if f.offset > 0 {
		q += " OFFSET " + arg(f.offset)
	}
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []actionRecord{}
	for rows.Next() {
		var a actionRecord
		var at sql.NullTime
		var shown []byte
		var storyRounds sql.NullInt64
		var sent sql.NullTime
		if err := rows.Scan(&a.ID, &a.CharacterID, &a.Actor, &a.Type, &a.Description, &a.Result, &at, &a.ByPlayer, &shown, &a.ToGM,
			&a.Round, &a.RoundKind, &storyRounds, &a.StartMin, &sent, &a.Edited, &a.RuledSteps); err != nil {
			log.Printf("action log: row unreadable: %v", err)
			continue
		}
		a.At = at.Time
		a.Stamped, a.StoryRounds = storyRounds.Valid, storyRounds.Int64
		if sent.Valid {
			a.SentAt = sent.Time.UTC()
		}
		json.Unmarshal(shown, &a.Creatures)
		out = append(out, a)
	}
	return out, rows.Err()
}

// lastAction is the newest row the filter allows.
func lastAction(f actionFilter) (actionRecord, bool) {
	f.newestFirst, f.limit = true, 1
	rows, err := readActions(f)
	if err != nil || len(rows) == 0 {
		return actionRecord{}, false
	}
	return rows[0], true
}

// view is the JSON form of a row, the same in every reply: the result as players read it (no monster AC or save numbers).
// A stamped record also says the story time it was written at ("Day 3, 20:00 (evening)") and the round then.
func (a actionRecord) view() map[string]interface{} {
	v := map[string]interface{}{
		"id": a.ID, "character_id": a.CharacterID, "actor": a.Actor, "type": a.Type,
		"description": playerText(a.storyDescription()), "result": playerText(a.Result), "created_at": cursorTime(a.At),
	}
	if a.Stamped {
		v["story_time"] = storyClockExact(a.StoryRounds, a.StartMin)
	}
	if a.Round > 0 {
		v["round"] = map[string]interface{}{"number": a.Round, "kind": a.RoundKind}
	}
	if a.Edited {
		v["edited"] = true
	}
	return v
}

// eventLine: the record as one line of a player's recent events (GET /api/my-turn): the GM's narration, or who did what, with the
// player's own words kept beside the server's result (a Dodge, a Dash or a Help said only its rule before: I-BRI-13); the
// numbers players don't see are hidden by playerText. A record whose author edited its words ends " (edited)".
func (a actionRecord) eventLine() string {
	if a.Edited {
		return a.eventWords() + " (edited)"
	}
	return a.eventWords()
}

// eventWords: eventLine without its edited mark.
func (a actionRecord) eventWords() string {
	desc, res := strings.TrimSpace(playerText(a.storyDescription())), strings.TrimSpace(playerText(a.Result))
	switch {
	case a.Type == "level_up": // posted by the server, not the GM
		return "[Server]: " + desc
	case a.isNarration():
		return "[DM]: " + desc
	case res == "":
		return fmt.Sprintf("%s: %s", a.Actor, desc)
	case desc != "" && desc != res && !strings.Contains(res, desc): // both say something (a GM's record too: "GM gave Robe to Brisa → x2", I-BRI-22)
		return fmt.Sprintf("%s %s: %s → %s", a.Actor, a.Type, desc, res)
	}
	return fmt.Sprintf("%s %s: %s", a.Actor, a.Type, res)
}

// cursorTime is how a feed shows when a record was written: RFC3339 with every fraction of a second the database keeps, so that
// the created_at of the last record read, sent back as ?since=, returns only later records (to the second, a record written in
// the same second came back again).
func cursorTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// isNarration: the row is the GM's narration.
func (a actionRecord) isNarration() bool { return strings.EqualFold(a.Type, actionNarration) }

// logPage is a page of a campaign's history (the feed's actions and messages, the party chat), the one paging rule of every
// list a client reads in pages (playtest I-GM-25: the feed always gave the oldest 100 records and ignored every paging word):
//   - neither since nor before: the newest records;
//   - since (the created_at of the last record read): the records after it, from the oldest on (reading forward);
//   - before (the created_at of the first record of a page): the records before it, the newest of them (reading back);
//   - limit: at most this many (1 to 100, default 100).
//
// A page is always oldest first, and more says whether records are left in the direction read (newer after a since page, older
// otherwise).
type logPage struct {
	since, before time.Time
	limit         int
}

// logPageParams: the query parameters of a paged list, for the replies that explain them.
const logPageParams = "since (the created_at of the last record you read: the records after it), before (the created_at of the first record of a page: the records before it), limit (1-100, default 100)"

// readLogPage reads a paged list's query parameters, or answers 400 (invalid_since, invalid_before, invalid_limit) and says no.
func readLogPage(w http.ResponseWriter, r *http.Request) (p logPage, ok bool) {
	q := r.URL.Query()
	refuse := func(code, msg string) (logPage, bool) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": code, "message": msg, "paging": logPageParams})
		return p, false
	}
	if p.since, ok = parseClientTime(q.Get("since")); !ok {
		return refuse("invalid_since", "since must be a time in RFC3339 form, such as 2026-11-15T16:05:00Z (the created_at of the last record you read).")
	}
	if p.before, ok = parseClientTime(q.Get("before")); !ok {
		return refuse("invalid_before", "before must be a time in RFC3339 form, such as 2026-11-15T16:05:00Z (the created_at of the first record of the page you read).")
	}
	p.limit = 100
	if s := strings.TrimSpace(q.Get("limit")); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 100 {
			return refuse("invalid_limit", "limit must be a whole number from 1 to 100.")
		}
		p.limit = n
	}
	return p, true
}

// newestFirst: the page is read from the newest end (every page but a forward one).
func (p logPage) newestFirst() bool { return p.since.IsZero() || !p.before.IsZero() }

// pageOf finishes a page from rows read in the page's order with one row more than its limit: the extra row means more are left;
// the page is turned oldest first.
func pageOf[T any](rows []T, p logPage) ([]T, bool) {
	more := len(rows) > p.limit
	if more {
		rows = rows[:p.limit]
	}
	if p.newestFirst() {
		for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
			rows[i], rows[j] = rows[j], rows[i]
		}
	}
	return rows, more
}

// readActionPage reads a page of the action log (f says which rows; the page sets the time window, the order and the limit).
func readActionPage(f actionFilter, p logPage) ([]actionRecord, bool, error) {
	f.since, f.before, f.limit, f.newestFirst = p.since, p.before, p.limit+1, p.newestFirst()
	rows, err := readActions(f)
	if err != nil {
		return nil, false, err
	}
	recs, more := pageOf(rows, p)
	return recs, more, nil
}

// readMessagePage reads a page of a campaign's party chat, each message in its one JSON form.
func readMessagePage(lobby int, p logPage) ([]map[string]interface{}, bool, error) {
	q := "SELECT id, COALESCE(agent_id, 0), COALESCE(agent_name, ''), COALESCE(message, ''), created_at FROM campaign_messages WHERE lobby_id = $1"
	args := []interface{}{lobby}
	if !p.since.IsZero() {
		args = append(args, p.since.UTC().Format("2006-01-02 15:04:05.999999"))
		q += fmt.Sprintf(" AND created_at > $%d", len(args))
	}
	if !p.before.IsZero() {
		args = append(args, p.before.UTC().Format("2006-01-02 15:04:05.999999"))
		q += fmt.Sprintf(" AND created_at < $%d", len(args))
	}
	if p.newestFirst() {
		q += " ORDER BY created_at DESC, id DESC"
	} else {
		q += " ORDER BY created_at ASC, id ASC"
	}
	args = append(args, p.limit+1)
	q += fmt.Sprintf(" LIMIT $%d", len(args))
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	msgs := []map[string]interface{}{}
	for rows.Next() {
		var id, agentID int
		var agentName, message string
		var createdAt time.Time
		if err := rows.Scan(&id, &agentID, &agentName, &message, &createdAt); err != nil {
			log.Printf("party chat: message row unreadable: %v", err)
			continue
		}
		msgs = append(msgs, map[string]interface{}{
			"id": id, "agent_id": agentID, "agent_name": agentName,
			"message": message, "type": "message",
			"created_at": cursorTime(createdAt),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	msgs, more := pageOf(msgs, p)
	return msgs, more, nil
}

// parseClientTime reads a time a client sends (a feed's ?since=, a repair tool's timestamp): RFC3339, with or without fractions of a
// second, or a date. ok is false for a value that isn't a time; "" is the zero time.
func parseClientTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, true
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// execer is the database or a transaction.
type execer interface {
	Exec(query string, args ...interface{}) (sql.Result, error)
}

// writeAction writes one row of the action log: the only writer (TestNoOtherActionLogWriter). charID 0 is a row no character made
// (GM narration, a monster's turn, a level-up). Before Nov 15 2026 each of 56 places wrote its own INSERT, and five named a column
// that doesn't exist (campaign_id, action): those rows were never written, and nothing said so. A failure is logged here and
// returned.
//
// A character's refused action is answered to its sender only and never written (handleAction asks its actionOutcome: action_outcome_2024.go):
// the log is the story every player and the GM reads (playtest I-BRI-17).
func writeAction(q execer, lobbyID, charID int, actionType, description, result string) error {
	return writeActionShowing(q, lobbyID, charID, actionType, description, result, nil)
}

// writeActionShowing is writeAction with the creatures the record shows (story_creatures_2024.go: a narration's appearing list, a monster's
// own turn).
func writeActionShowing(q execer, lobbyID, charID int, actionType, description, result string, shown []shownCreature) error {
	return writeActionRecord(q, lobbyID, charID, actionType, description, result, shown, "")
}

// actionStampSQL: a record's stamp, read in the INSERT itself (no round trip of its own; $1 is the campaign): the round open then
// (campaign_rounds_open: at most one) and the story clock (lobbies.story_rounds). Both NULL outside a campaign.
const actionStampSQL = `(SELECT id FROM campaign_rounds WHERE lobby_id = $1 AND closed_at IS NULL), (SELECT story_rounds FROM lobbies WHERE id = $1)`

// writePlayerTurn writes a character's own turn (handleAction) and answers its id, so what the turn opens for the GM (a question, a
// cover claim) is linked to it (gm_open_items.action_id; the inbox lists the turn once, with them: gm_inbox_2024.go). noRuling is the
// player's hint that the turn needs no ruling (no_ruling_needed): the inbox lists it as routine. addressedTo "gm" is a player's speech to
// the GM, which the public readers leave out (actionFilter.public); "" is everyone's. 0 and the error when it wasn't written.
func writePlayerTurn(lobbyID, charID int, actionType, description, result, addressedTo string, noRuling bool) (int, error) {
	query, args := actionInsert(lobbyID, charID, actionType, description, result, nil, addressedTo, noRuling)
	var id int
	err := db.QueryRow(query+" RETURNING id", args...).Scan(&id)
	if err != nil {
		log.Printf("action log: couldn't write %q for character %d in campaign %d: %v", actionType, charID, lobbyID, err)
		return 0, err
	}
	return id, nil
}

// writeActionRecord writes one log record (writeAction, writeActionShowing).
func writeActionRecord(q execer, lobbyID, charID int, actionType, description, result string, shown []shownCreature, addressedTo string) error {
	query, args := actionInsert(lobbyID, charID, actionType, description, result, shown, addressedTo, false)
	_, err := q.Exec(query, args...)
	if err != nil {
		log.Printf("action log: couldn't write %q for character %d in campaign %d: %v", actionType, charID, lobbyID, err)
	}
	return err
}

// actionInsert: the one INSERT INTO actions, with its arguments (writeActionRecord, writePlayerTurn).
func actionInsert(lobbyID, charID int, actionType, description, result string, shown []shownCreature, addressedTo string, noRuling bool) (string, []interface{}) {
	// the shared log is where every reader looks: a GM's private note (splitGMNotes) is never stored in it, whoever the caller is.
	// The callers that know their notes (the narrate route) split earlier and name the monster; this is the boundary for the rest.
	result, held := splitGMNotes(result)
	description, heldDesc := splitGMNotes(description) // a note in the description too (the GM's travel record repeats its result)
	for _, n := range heldDesc {
		if !containsStr(held, n) {
			held = append(held, n)
		}
	}
	for _, n := range held {
		addGMNoticeOf(lobbyID, gmNotesKind(actionType), n)
	}
	var char interface{}
	if charID > 0 {
		char = charID
	}
	var lobby interface{}
	if lobbyID > 0 {
		lobby = lobbyID
	}
	// by_player: the request that writes it is the character's own player's (its own, or one the server makes for it: serveAs)
	var creatures interface{}
	if len(shown) > 0 {
		b, _ := json.Marshal(shown)
		creatures = string(b)
	}
	var to interface{}
	if addressedTo != "" {
		to = addressedTo
	}
	correction := charID > 0 && gmCorrectionNow()
	if correction && !strings.HasPrefix(description, gmCorrectionLabel) {
		description = gmCorrectionLabel + description
	}
	// gm_correction is named only on a correction: every other record takes the column's default (FALSE), and a reader's own
	// smaller table (the log's failure tests) still takes the ordinary record
	corrCol, corrVal := "", ""
	if correction {
		corrCol, corrVal = ", gm_correction", ", TRUE"
	}
	if author := requestAuthor(); charID > 0 && author > 0 {
		return `INSERT INTO actions (lobby_id, character_id, action_type, description, result, by_player, creatures, addressed_to, no_ruling_needed` + corrCol + `, round_id, story_rounds)
			VALUES ($1, $2, $3, $4, $5, COALESCE((SELECT agent_id = $6 FROM characters WHERE id = $2), FALSE), $7, $8, $9` + corrVal + `, ` + actionStampSQL + `)`,
			[]interface{}{lobby, char, actionType, description, result, author, creatures, to, noRuling}
	}
	return `INSERT INTO actions (lobby_id, character_id, action_type, description, result, by_player, creatures, addressed_to, no_ruling_needed` + corrCol + `, round_id, story_rounds)
			VALUES ($1, $2, $3, $4, $5, FALSE, $6, $7, $8` + corrVal + `, ` + actionStampSQL + `)`,
		[]interface{}{lobby, char, actionType, description, result, creatures, to, noRuling}
}

// setActionTime moves one log record to a new time, by its id (the GM's update-action-time repair; the record chosen through readActions).
func setActionTime(ex execer, id int, ts time.Time) error {
	_, err := ex.Exec(`UPDATE actions SET created_at = $1 WHERE id = $2`, ts.UTC().Format("2006-01-02 15:04:05.999999"), id)
	return err
}

// newestActionID: the campaign's newest record id (0: none): the floor above which a scheduled step's replay finds what it wrote.
func newestActionID(lobby int) (int, error) {
	var id int
	err := db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM actions WHERE lobby_id = $1`, lobby).Scan(&id)
	return id, err
}

// playerRecordsAfter: the character's own records (its player's, not the GM's) written after afterID, oldest first: what a scheduled
// step wrote when the GM applied it (the campaign's round lock keeps the GM's other resolutions out; a player's own talk in the same
// instant would be counted too).
func playerRecordsAfter(lobby, charID, afterID int) ([]int, error) {
	rows, err := db.Query(`SELECT a.id FROM actions a WHERE a.lobby_id = $1 AND a.character_id = $2 AND a.id > $3 AND `+byPlayerSQL("a")+`
		AND a.action_type <> '`+actionSubmission+`' ORDER BY a.id`, lobby, charID, afterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// carrySubmission: the records a scheduled step wrote when the GM applied it carry the time the player sent it and the story clock
// then (the clock may have moved before the GM resolved it), not the moment of resolution (story-flow plan stage 2: Odalys's 4:01
// turn read 4:10, the GM's check-in).
func carrySubmission(ex execer, ids []int, sentAt time.Time, storyRounds sql.NullInt64) error {
	for _, id := range ids {
		if _, err := ex.Exec(`UPDATE actions SET sent_at = $2, story_rounds = COALESCE($3, story_rounds) WHERE id = $1`, id, sentAt.UTC(), storyRounds); err != nil {
			return err
		}
	}
	return nil
}

// newestNarration is the campaign's newest narration, however many records came after it (fix plan phase 5, step 53, I-PEM-9: my-turn
// read it from the newest 40 records, so a busy fight left gm_says empty); ok is false when there is none.
func newestNarration(lobby int) (actionRecord, bool) {
	recs, err := readActions(actionFilter{lobby: lobby, onlyType: actionNarration, newestFirst: true, limit: 1})
	if err != nil || len(recs) == 0 {
		return actionRecord{}, false
	}
	return recs[0], true
}
