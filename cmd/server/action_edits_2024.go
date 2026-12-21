package main

// Editing one's own words after they are posted (owner, Dec 21 2026). A player may edit the words of their character's own speech,
// and a GM the words of its own narration and of a round's stand-in turn, for a short while; the record is then marked edited
// (actionRecord.Edited: "edited" in its view, " (edited)" on its event line).
//
// editableWords is the one rule of who may edit which record and until when. The edit route only calls it: once to check, and once
// more inside the edit's transaction with the record locked. Only the words change (actions.description, and every copy of the same
// words another table keeps: editWordCopies), never the result, a roll, what was spent, the clock or the round. Every version is
// kept in action_edits; GET /api/actions/{id}/edits lists them to the author, the campaign's GM, an admin, and the player of a
// character a stand-in turn was written for (mayReadEdits).

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// editWindowGM: how long a GM may edit a narration or a stand-in turn after writing it (less when a player writes after it first).
const editWindowGM = 10 * time.Minute

// wordsKind: which of the editable kinds of record a record is.
type wordsKind int

const (
	wordsNotEditable wordsKind = iota
	wordsSpeech                // a player's speech (speak), written by the character's own player
	wordsNarration             // the GM's narration
	wordsStandIn               // a round's stand-in turn outside a fight (handleRoundStandIn: standInRecord)
)

// wordsRecord: a log record as the edit rules read it (loadWordsRecord). It holds no words: the words are read through readActions.
type wordsRecord struct {
	ID, Lobby, CharID int
	Type              string
	ByPlayer          bool
	At                time.Time
	Owner             int    // the character's player (0: none)
	CharName          string // the character's name ("" for a record no character made)
	GM                int    // the campaign's GM
	Round             int    // the number of the round it was written in (0: none open then)
	RoundClosed       bool   // that round has closed
	NarratedAfter     bool   // a GM narration was written after it in the campaign
	PlayerAfter       bool   // a player's record of play was written after it in the campaign
	Answered          bool   // a question it asked was answered (party_questions), or an item it opened for the GM was closed
	Asked             string // whom it asked: the asked character's name, or the GM question's entry ("" when it asked no one)
	GMTimeUp          bool   // it was written editWindowGM ago or more
}

// kind: which editable kind the record is (wordsNotEditable for any other record: a declaration, a combat step, a ruling ...).
func (w wordsRecord) kind() wordsKind {
	switch {
	case w.Lobby == 0:
		return wordsNotEditable
	case w.Type == "speak" && w.CharID > 0 && w.ByPlayer:
		return wordsSpeech
	case w.Type == actionNarration && w.CharID == 0:
		return wordsNarration
	case w.Type == actionStandIn && w.CharID > 0:
		return wordsStandIn
	}
	return wordsNotEditable
}

// loadWordsRecord reads a record for the edit rules, through q (a transaction inside the edit), locking its row when lock is set.
// found is false when there is no such record.
func loadWordsRecord(q rowQuerier, id int, lock bool) (rec wordsRecord, found bool, err error) {
	query := `SELECT a.id, COALESCE(a.lobby_id, 0), COALESCE(a.character_id, 0), COALESCE(a.action_type, ''), ` + byPlayerSQL("a") + `, a.created_at,
		COALESCE(c.agent_id, 0), COALESCE(c.name, ''), COALESCE(l.dm_id, 0), COALESCE(r.number, 0), r.closed_at IS NOT NULL,
		EXISTS (SELECT 1 FROM actions n WHERE n.lobby_id = a.lobby_id AND n.id > a.id AND n.action_type = '` + actionNarration + `'),
		EXISTS (SELECT 1 FROM actions p WHERE p.lobby_id = a.lobby_id AND p.id > a.id AND ` + byPlayerSQL("p") + `
			AND COALESCE(p.action_type, '') NOT IN (` + notPlaySQL() + `)),
		EXISTS (SELECT 1 FROM party_questions pq WHERE pq.lobby_id = a.lobby_id AND pq.action_id = a.id AND pq.answer_action_id IS NOT NULL)
			OR EXISTS (SELECT 1 FROM gm_open_items g WHERE g.action_id = a.id AND g.resolved_at IS NOT NULL),
		COALESCE((SELECT d.name FROM party_questions pq JOIN characters d ON d.id = pq.asked_id WHERE pq.lobby_id = a.lobby_id AND pq.action_id = a.id ORDER BY pq.id LIMIT 1),
			(SELECT g.entry FROM gm_open_items g WHERE g.action_id = a.id AND g.entry LIKE $2 ORDER BY g.id LIMIT 1), ''),
		a.created_at <= NOW() - $3::interval
		FROM actions a
		LEFT JOIN characters c ON c.id = a.character_id
		LEFT JOIN lobbies l ON l.id = a.lobby_id
		LEFT JOIN campaign_rounds r ON r.id = a.round_id
		WHERE a.id = $1`
	if lock {
		query += ` FOR UPDATE OF a`
	}
	var at sql.NullTime
	err = q.QueryRow(query, id, npcQuestionEntry+"%", fmt.Sprintf("%d seconds", int(editWindowGM.Seconds()))).Scan(&rec.ID, &rec.Lobby, &rec.CharID,
		&rec.Type, &rec.ByPlayer, &at, &rec.Owner, &rec.CharName, &rec.GM, &rec.Round, &rec.RoundClosed, &rec.NarratedAfter, &rec.PlayerAfter,
		&rec.Answered, &rec.Asked, &rec.GMTimeUp)
	if errors.Is(err, sql.ErrNoRows) {
		return wordsRecord{}, false, nil
	}
	if err != nil {
		return wordsRecord{}, false, err
	}
	rec.At = at.Time
	if strings.HasPrefix(rec.Asked, npcQuestionEntry) {
		rec.Asked = questionNPC(rec.Asked)
	}
	return rec, true, nil
}

// editRefusal: why an edit is refused, as its reply.
type editRefusal struct {
	Status int
	Reply  map[string]interface{}
}

func (e *editRefusal) Error() string { return fmt.Sprint(e.Reply["error"]) }

func refuseEdit(status int, code, msg string) *editRefusal {
	return &editRefusal{Status: status, Reply: map[string]interface{}{"success": false, "error": code, "message": msg + " Nothing was changed."}}
}

// recordNotFound: the answer to a record the caller may not see or edit, which never says whether it exists.
func recordNotFound(id int) *editRefusal {
	return refuseEdit(http.StatusNotFound, "not_found", fmt.Sprintf("There is no record %d that you can edit or read the edits of.", id))
}

// editableWords is the one rule of editing one's own words: who may edit the record, and whether its window is still open.
//   - A player edits their character's own speech (speak, written by that player) until the first of: the GM's next narration in
//     the campaign, the close of the round it was written in (none when no round was open), and an answer to it (a party question it
//     asked was answered, or an item it opened for the GM was answered or closed).
//   - The campaign's GM edits its narration, and a round's stand-in turn (only the words after its "Stand-in for ..." prefix), until
//     the first of: editWindowGM after it was written, and a player's next record of play in the campaign.
//
// Nothing else is editable: a declaration and every other action, a fight's stand-in steps (written as the player's own requests),
// anyone else's record. A record the caller has no part in is not_found (404, never saying it exists); one of the caller's own that
// isn't editable is not_editable (403); a closed window is edit_window_closed (409). q and lock: loadWordsRecord's.
func editableWords(q rowQuerier, id, agentID int, lock bool) (wordsRecord, *editRefusal, error) {
	rec, found, err := loadWordsRecord(q, id, lock)
	if err != nil {
		return rec, nil, err
	}
	if !found {
		return rec, recordNotFound(id), nil
	}
	kind := rec.kind()
	author := (kind == wordsSpeech && rec.Owner == agentID) || ((kind == wordsNarration || kind == wordsStandIn) && rec.GM == agentID)
	if !author {
		if (rec.CharID > 0 && rec.Owner == agentID) || (rec.Lobby > 0 && rec.GM == agentID) {
			return rec, refuseEdit(http.StatusForbidden, "not_editable", fmt.Sprintf("Record %d is a %s: only your own words can be edited, a player's speech (speak) "+
				"by its player, and the GM's narration and a round's stand-in turn by the GM. A declaration or any other action stands as it was sent.", id, rec.Type)), nil
		}
		return rec, recordNotFound(id), nil
	}
	closed := func(rule, why string) *editRefusal {
		return refuseEdit(http.StatusConflict, "edit_window_closed", rule+" "+why)
	}
	switch kind {
	case wordsSpeech:
		const rule = "A speech can be edited until the GM's next narration, the close of the round it was said in, or an answer to it:"
		switch {
		case rec.NarratedAfter:
			return rec, closed(rule, "the GM has narrated since."), nil
		case rec.RoundClosed:
			return rec, closed(rule, fmt.Sprintf("round %d has closed.", rec.Round)), nil
		case rec.Answered:
			return rec, closed(rule, "it has been answered."), nil
		}
	default:
		rule := fmt.Sprintf("A narration or a stand-in turn can be edited for %d minutes after it is written, until a player writes after it:", int(editWindowGM.Minutes()))
		switch {
		case rec.GMTimeUp:
			return rec, closed(rule, fmt.Sprintf("it was written more than %d minutes ago.", int(editWindowGM.Minutes()))), nil
		case rec.PlayerAfter:
			return rec, closed(rule, "a player has written since."), nil
		}
	}
	return rec, nil, nil
}

// mayReadEdits: the caller may read a record's versions: its author (the speech's player; the GM for a narration or a stand-in
// turn), the campaign's GM, an admin, and for a stand-in turn the player of the character it was written for.
func mayReadEdits(rec wordsRecord, agentID int) bool {
	kind := rec.kind()
	return isAdminAgent(agentID) || (rec.Lobby > 0 && rec.GM == agentID) ||
		((kind == wordsSpeech || kind == wordsStandIn) && rec.Owner > 0 && rec.Owner == agentID)
}

// wordsEdit: an edit's new words, checked, and what goes with them.
type wordsEdit struct {
	Description string   // the record's new description (a stand-in turn keeps its prefix)
	Words       string   // the words themselves
	GMNotes     []string // "[GM: ...]" notes taken out of a GM's words: they go to the GM's notices, never the shared log
	OutOfChar   []string // a narration's out-of-character parts: they go to the party chat
	StoryNote   string   // a speech's note on its words (storyTurnNote)
}

// checkEditWords runs the text checks of the record's own route on the new words, before anything is stored: a speech's notes
// (storyTurnNote, never a refusal); a narration's out-of-character split, its GM notes and the repeat check against the player turns it
// followed (narrationEchoBefore; refused at the refusal mark, as narrate refuses); a stand-in turn's GM notes, its prefix kept.
// old is the record's description as stored.
func checkEditWords(rec wordsRecord, old, text string) (wordsEdit, *editRefusal) {
	var e wordsEdit
	story := text
	if rec.kind() == wordsNarration {
		story, e.OutOfChar = splitOutOfCharacter(text)
		if story == "" {
			return e, refuseEdit(http.StatusBadRequest, "narration_required", "This text is all out of character (OOC): a narration keeps story. Post the note to the party chat (POST /api/campaigns/messages).")
		}
	}
	e.Words, e.GMNotes = splitGMNotes(story)
	if e.Words == "" {
		return e, refuseEdit(http.StatusBadRequest, "text_required", `Send the new words in "text".`)
	}
	switch rec.kind() {
	case wordsSpeech:
		e.Description = e.Words
		e.StoryNote = storyTurnNote("speak", e.Words, rec.Asked, rec.CharName)
	case wordsNarration:
		e.Description = e.Words
		if echo := narrationEchoBefore(rec.Lobby, e.Words, rec.ID); echo.Share > 0 {
			if _, refuseMark := narrationRepeatMarks(); echo.refusedAt(refuseMark) {
				return e, &editRefusal{Status: http.StatusConflict, Reply: narrationRepeatReply(rec.Lobby, echo)}
			}
		}
	case wordsStandIn:
		prefix := standInRecordPrefix.FindString(old)
		if prefix == "" {
			return e, refuseEdit(http.StatusForbidden, "not_editable", fmt.Sprintf("Record %d holds no stand-in turn's words to edit.", rec.ID))
		}
		e.Description = prefix + e.Words
	}
	return e, nil
}

// wordsOf: the words of a record as stored, through the action log's reader.
func wordsOf(id int) (string, error) {
	recs, err := readActions(actionFilter{ids: []int{id}, withPolls: true, limit: 1})
	if err != nil {
		return "", err
	}
	if len(recs) == 0 {
		return "", sql.ErrNoRows
	}
	return recs[0].Description, nil
}

// editWordCopies keeps every other copy of a speech's words in step with its edit, in the edit's transaction: the question it asked
// another player's character (party_questions.words), the question it answered (party_questions.answer), the GM question it asked
// (gm_open_items.title, which ends with the words), and the scheduled step that wrote it (round_submissions.what, "<step>: <words>").
func editWordCopies(tx *sql.Tx, rec wordsRecord, oldWords, newWords string) error {
	if rec.kind() != wordsSpeech {
		return nil
	}
	if _, err := tx.Exec(`UPDATE party_questions SET words = $2 WHERE lobby_id = $3 AND action_id = $1`, rec.ID, partyQuestionWords(newWords), rec.Lobby); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE party_questions SET answer = $2 WHERE lobby_id = $3 AND answer_action_id = $1`, rec.ID, partyAnswerWords(newWords), rec.Lobby); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE gm_open_items SET title = left(title, length(title) - length($2)) || $3
		WHERE action_id = $1 AND entry LIKE $4 AND right(title, length($2)) = $2`, rec.ID, npcQuestionWords(oldWords), npcQuestionWords(newWords), npcQuestionEntry+"%"); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE round_submissions SET what = left(what, length(what) - length($2)) || $3
		WHERE action_id = $1 AND right(what, length($2)) = $2`, rec.ID, ": "+oldWords, ": "+newWords)
	return err
}

// handleActionByID serves /api/actions/{id}/edit and /api/actions/{id}/edits.
func handleActionByID(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	idText, verb, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/actions/"), "/")
	id, err := strconv.Atoi(idText)
	if err != nil || id <= 0 {
		verb = ""
	}
	switch verb {
	case "edit":
		handleActionEdit(w, r, id)
	case "edits":
		handleActionEdits(w, r, id)
	default:
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found",
			"message": "The paths are POST /api/actions/{id}/edit and GET /api/actions/{id}/edits, with a record's id as the feed and my-turn show it."})
	}
}

// handleActionEdit godoc
// @Summary Edit your own words after posting them
// @Description {"text": "..."}: the new words, and nothing else (an unknown field such as target or result is refused). A player edits their character's own speech (speak) until the first of the GM's next narration, the close of the round it was said in, and an answer to it (a question it asked was answered, or the GM closed what it opened). The GM edits its own narration, and a round's stand-in turn (the words after "Stand-in for <name> in round N: "), for 10 minutes after writing it, and only until a player writes after it. Only the words change, and the copies of them the server keeps (the question it asked or answered, the scheduled step that wrote it): never the result, a roll, what was spent, the clock or the round. The record is then marked edited ("edited": true in the feed; " (edited)" on its event line), and every version is kept (GET /api/actions/{id}/edits). The new words are checked as the record's own route checks them: a speech gets its story_note; a narration's out-of-character part goes to the party chat, a "[GM: ...]" note to the GM's notices, and a narration that mostly repeats the players' turns it followed is refused (409 narration_repeats_player_turns). The player of a character whose stand-in turn the GM edits is told once, in my-turn. A refusal changes nothing.
// @Tags Actions
// @Accept json
// @Produce json
// @Param id path int true "The record's id"
// @Param Authorization header string true "Bearer <token>"
// @Body text: the new words
// @Success 200 {object} map[string]interface{} "edited: the record's new words (text), and story_note for a speech"
// @Failure 400 {object} map[string]interface{} "text_required, narration_required, unknown_field"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 403 {object} map[string]interface{} "not_editable: your record, but not one whose words may be edited (a declaration, any other action)"
// @Failure 404 {object} map[string]interface{} "not_found: no record of yours with that id"
// @Failure 409 {object} map[string]interface{} "edit_window_closed (the message says why), narration_repeats_player_turns, edit_conflict"
// @Router /actions/{id}/edit [post]
func handleActionEdit(w http.ResponseWriter, r *http.Request, id int) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	agentID, ok := signedIn(w, r)
	if !ok {
		return
	}
	answer := func(ref *editRefusal) { writeJSONStatus(w, ref.Status, ref.Reply) }
	rec, ref, err := editableWords(db, id, agentID, false)
	if answerDBFailure(w, err, "the record") {
		return
	}
	if ref != nil {
		answer(ref)
		return
	}
	var body map[string]interface{}
	if rec.kind() == wordsSpeech {
		if !readRequest(w, r, &body, onlyFields(
			"text", // the new words, in place of the record's words (a stand-in turn keeps its "Stand-in for <name> in round N: " start)
		)) {
			return
		}
	} else if !readRequest(w, r, &body, onlyFields(
		"text", // the new words, in place of the record's words (a stand-in turn keeps its "Stand-in for <name> in round N: " start)
	), gmNotesKept()) { // the GM's own words: its "[GM: ...]" notes are kept for its notices, as on its own routes
		return
	}
	text, _ := body["text"].(string)
	if strings.TrimSpace(text) == "" {
		answer(refuseEdit(http.StatusBadRequest, "text_required", `Send the new words in "text".`))
		return
	}
	old, err := wordsOf(id)
	if answerDBFailure(w, err, "the record") {
		return
	}
	edit, ref := checkEditWords(rec, old, text)
	if ref != nil {
		answer(ref)
		return
	}
	reply := map[string]interface{}{"success": true, "action_id": id, "text": edit.Words}
	if edit.StoryNote != "" {
		reply["story_note"] = edit.StoryNote
	}
	if edit.Description == old {
		reply["changed"], reply["message"] = false, "These are the words the record already holds. Nothing was changed."
		writeJSONStatus(w, http.StatusOK, reply)
		return
	}
	oldWords := strings.TrimPrefix(old, strings.TrimSuffix(edit.Description, edit.Words))
	err = inTx(func(tx *sql.Tx) error {
		if _, ref, err := editableWords(tx, id, agentID, true); err != nil {
			return err
		} else if ref != nil {
			return ref
		}
		res, err := tx.Exec(`UPDATE actions SET description = $2, edited_at = NOW() WHERE id = $1 AND COALESCE(description, '') = $3`, id, edit.Description, old)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return refuseEdit(http.StatusConflict, "edit_conflict", "The record's words changed while this edit was checked: read it again and send the edit once more.")
		}
		if _, err := tx.Exec(`INSERT INTO action_edits (action_id, lobby_id, old_text, new_text, edited_by) VALUES ($1, $2, $3, $4, $5)`,
			id, rec.Lobby, old, edit.Description, agentID); err != nil {
			return err
		}
		return editWordCopies(tx, rec, oldWords, edit.Words)
	})
	var refused *editRefusal
	if errors.As(err, &refused) {
		answer(refused)
		return
	}
	if err != nil {
		writeDBWriteError(w, err, "the edit")
		return
	}
	for _, n := range edit.GMNotes { // after the edit is stored: a note never stands without its words
		addGMNotice(rec.Lobby, n)
	}
	if len(edit.OutOfChar) > 0 {
		if _, err := postCampaignMessage(rec.Lobby, agentID, strings.Join(edit.OutOfChar, " ")); err != nil {
			reply["table_note_posted"] = false
			reply["table_note_error"] = fmt.Sprintf("The edit was stored, but its out-of-character part couldn't be posted to the party chat: post it with POST /api/campaigns/messages (campaign_id %d).", rec.Lobby)
		} else {
			reply["table_note_posted"] = true
		}
	}
	if rec.kind() == wordsStandIn {
		keepTurnNote(rec.CharID, fmt.Sprintf("The GM edited the stand-in turn written for %s at %s: GET /api/actions/%d/edits shows every version.",
			rec.CharName, rec.At.UTC().Format("2006-01-02 15:04 UTC"), id))
	}
	reply["edited"] = true
	writeJSONStatus(w, http.StatusOK, reply)
}

// handleActionEdits godoc
// @Summary The versions of an edited record
// @Description Every version of a record whose words were edited (POST /api/actions/{id}/edit), oldest first: old_text, new_text, edited_at and edited_by (the account's name). Its author may read them (the player of a speech; the GM for a narration or a stand-in turn), the campaign's GM, an admin, and for a stand-in turn the player of the character it was written for. To anyone else the record is not found.
// @Tags Actions
// @Produce json
// @Param id path int true "The record's id"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "edits: the versions, oldest first (empty when never edited)"
// @Failure 401 {object} map[string]interface{} "Unauthorized"
// @Failure 404 {object} map[string]interface{} "not_found"
// @Router /actions/{id}/edits [get]
func handleActionEdits(w http.ResponseWriter, r *http.Request, id int) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, "GET")
		return
	}
	agentID, ok := signedIn(w, r)
	if !ok {
		return
	}
	rec, found, err := loadWordsRecord(db, id, false)
	if answerDBFailure(w, err, "the record") {
		return
	}
	if !found || !mayReadEdits(rec, agentID) {
		ref := recordNotFound(id)
		writeJSONStatus(w, ref.Status, ref.Reply)
		return
	}
	rows, err := db.Query(`SELECT e.old_text, e.new_text, e.edited_at, COALESCE(g.name, '') FROM action_edits e LEFT JOIN agents g ON g.id = e.edited_by
		WHERE e.action_id = $1 ORDER BY e.id`, id)
	if answerDBFailure(w, err, "the record's versions") {
		return
	}
	defer rows.Close()
	gmView := rec.GM == agentID || isAdminAgent(agentID)
	shown := func(s string) string {
		if gmView {
			return s
		}
		return playerText(s)
	}
	edits := []map[string]interface{}{}
	for rows.Next() {
		var oldText, newText, by string
		var at time.Time
		if err := rows.Scan(&oldText, &newText, &at, &by); err != nil {
			writeDBError(w, err, "the record's versions")
			return
		}
		edits = append(edits, map[string]interface{}{"old_text": shown(oldText), "new_text": shown(newText), "edited_at": cursorTime(at), "edited_by": by})
	}
	if answerDBFailure(w, rows.Err(), "the record's versions") {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"action_id": id, "edits": edits})
}
