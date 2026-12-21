package main

// Questions to NPCs that stay open until the GM answers (in-game report #5; proposal reviewed by Corwin, Lark and Brisa and approved
// by the owner, Dec 3 2026). Campaign 1: Brisa asked the caravan master whether he would call a halt; the next narrations covered other
// players, the GM's inbox entry for her speech cleared at the first of them, and the question was lost.
//
//   - A player opens one by naming who is asked: "asks" on speak, declare or influence ("Ulyeltin", or "GM" for the narrator). An
//     influence opens one by itself (the GM always owes the creature's response): asked of "asks", else its target; an influence that
//     names neither is refused (influenceWhomProblem). The server never reads the words for a question.
//   - It is the GM's open item (gm_open_items, entry npcQuestionEntryFor: the NPC's key and a hash of the words). A player may hold
//     several to one NPC, each with its own id (story-flow plan stage 5, D9, owner Dec 13: replacing one silently lost questions); the
//     same words again are a retry and answer the same id. At most maxOpenQuestions per player: past it a new one is not tracked and the
//     reply says so; none is ever closed by the server (D10). The GM's status marks one waiting through two narrations or more
//     (npcQuestionWaiting). The reply to the player carries the question's id, or why it was not recorded.
//   - The GM closes it by its id (narrate "answers": [{"id": 12}]), or by player and NPC ({"character_id": 3, "npc": "Ulyeltin"}) when
//     that names exactly one open question; a name that matches several closes none and lists their ids. Or dismisses it (DELETE
//     /api/campaigns/{id}/gm/open-items). "He ignores you" is an answer: the GM has the final word on what the NPC says.
//   - The player sees its open ones, with their ids and ages, in my-turn's your_open_items (playerOpenItems).

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	npcQuestionEntry  = "npc_question:"
	maxOpenQuestions  = 6
	npcQuestionMaxLen = 200  // the words shown with the question
	privateAnswerMax  = 2000 // a private answer's words (gm_open_items_private_answer_check)
	// answeredShownFor: an answered question shows in the asker's right_now for this long, and until the asker's next own turn if
	// that is later, so an answer given while the player was away is never missed
	answeredShownFor = 24 * time.Hour
)

var npcSpaces = regexp.MustCompile(`\s+`)

// npcKey: who is asked, as one key ("Ulyeltin", " ulyeltin " and "ULYELTIN" are one NPC; "the GM" is the GM).
func npcKey(npc string) string {
	k := strings.ToLower(npcSpaces.ReplaceAllString(strings.TrimSpace(npc), " "))
	if k == "the gm" || k == "dm" || k == "the dm" || k == "narrator" || k == "the narrator" {
		k = "gm"
	}
	return k
}

// askedWhom: the NPC a speak, declare or influence asks, "" when it opens no question.
func askedWhom(lobby int, f actionFields) string {
	if npc := strings.TrimSpace(f.Asks); npc != "" {
		return npc
	}
	if canonicalAction(f.Action) != "influence" {
		return ""
	}
	if f.TargetID != 0 {
		if n := creatureName(lobby, f.TargetID); n != "" {
			return n
		}
	}
	if t := strings.TrimSpace(f.Target); t != "" {
		return t
	}
	return ""
}

// influenceWhomProblem: an Influence action urges a creature to do something (SRD 5.2.1 Influence), so it names that creature (asks,
// target or target_id); without one it is refused before anything is rolled or spent. Its question to the GM is keyed by that name,
// which the GM answers with (owner, Dec 13: a nameless one was filed under "the creature urged", and the GM narrated three times
// before guessing it).
func influenceWhomProblem(f actionFields) string {
	if canonicalAction(f.Action) != "influence" || f.TargetID != 0 || strings.TrimSpace(f.Target) != "" || strings.TrimSpace(f.Asks) != "" {
		return ""
	}
	return `Influence urges a creature to do something: name it with "target" (its name, "the travelers" too) or "target_id", and say in description what you urge it to do. Talking, asking for news or small talk needs no Influence: send it as "speak" or "declare" (with "asks" to wait on an answer).`
}

// npcQuestionEntryFor: a question's entry: the NPC's key and a short hash of its words, so a retry with the same words is the same
// open item and a different question to the same NPC is another.
func npcQuestionEntryFor(key, words string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(npcSpaces.ReplaceAllString(strings.TrimSpace(words), " "))))
	return npcQuestionEntry + key + "#" + hex.EncodeToString(sum[:4])
}

// askedQuestion: what the reply to the player says of the question it asked: its id, or that it was not recorded and why.
func askedQuestion(id int, why string) map[string]any {
	if id == 0 {
		return map[string]any{"recorded": false, "why": why}
	}
	return map[string]any{"recorded": true, "id": id,
		"note": fmt.Sprintf("Question %d waits on the GM's answer; my-turn's your_open_items lists it until it is answered.", id)}
}

// questionNPC: the NPC's key in a question's entry (entries from before stage 5 have no hash).
func questionNPC(entry string) string {
	key, _, _ := strings.Cut(strings.TrimPrefix(entry, npcQuestionEntry), "#")
	return key
}

// openNPCQuestion lists the question for the GM and answers its id, or 0 and why it was not recorded: the player already holds
// maxOpenQuestions (a retry of an open one still answers its id), or it could not be saved. Nothing is closed to make room, and a
// retry keeps the question's first words and its age. note leads the item's detail (an Influence waiting on the attitude: waitForAttitude). actionID is
// the turn that asked it (0: none): the GM's inbox lists the question with that turn. since is when it was asked, when that is
// earlier than now (a question flagged as missed is as old as its post); zero is now.
func openNPCQuestion(lobby, charID, actionID int, since time.Time, npc, words, note string) (int, string) {
	key := npcKey(npc)
	if key == "" {
		return 0, "it names no one to ask"
	}
	entry := npcQuestionEntryFor(key, words)
	var open int
	var retry bool
	if err := db.QueryRow(`SELECT COUNT(*), COALESCE(BOOL_OR(entry = $4), false) FROM gm_open_items WHERE lobby_id = $1 AND source_id = $2
		AND entry LIKE $3 AND resolved_at IS NULL`, lobby, charID, npcQuestionEntry+"%", entry).Scan(&open, &retry); err != nil {
		return 0, "it could not be saved; ask it again"
	}
	if !retry && open >= maxOpenQuestions {
		return 0, fmt.Sprintf("you already have %d questions waiting on the GM (the most a player keeps open); it was not tracked. Ask it again once one is answered", open)
	}
	who := npc
	if key == "gm" {
		who = "the GM"
	}
	title := fmt.Sprintf("%s asked %s: %s", characterNameOf(charID), who, npcQuestionWords(words))
	id := handOverToGM(gmHandover{Lobby: lobby, Source: charID, Targets: []int{charID}, Kind: "gm", Entry: entry,
		Title: title, EndKind: endNever, ActionID: actionID, Since: since, KeepFirst: true,
		Detail: note + `A player's question, waiting on your answer. Answer it in a narration with "answers": [{"id": ID}] (any answer counts, "he ignores you" too), or dismiss it with DELETE /api/campaigns/{id}/gm/open-items {"item_id": ID}.`})
	if id == 0 {
		return 0, "it could not be saved; ask it again"
	}
	return id, ""
}

// npcQuestionWords: the words a GM question's title shows of the speech that asked it (the title ends with them; an edit of the speech
// keeps them in step: action_edits_2024.go).
func npcQuestionWords(words string) string {
	words = strings.TrimSpace(words)
	if r := []rune(words); len(r) > npcQuestionMaxLen {
		words = string(r[:npcQuestionMaxLen]) + "…"
	}
	return words
}

// npcAnswer: one answer a narration gives (narrate's answers).
type npcAnswer struct {
	ID          int    `json:"id"`           // the question's id (open_questions, the inbox); the exact one it answers
	CharacterID int    `json:"character_id"` // without id: the player who asked (0: anyone's question to that NPC)
	NPC         string `json:"npc"`          // without id: who answers, as the player asked it ("Ulyeltin", or "GM"); empty: the player's one open question
	// Private: the answer's words when the GM gives it privately (D11, owner Dec 13): only the player who asked reads them, in my-turn's
	// right_now (your_answers), never the story. Empty: the narration itself answers, in public.
	Private string `json:"private"`
}

// openQuestion is a question still waiting on the GM: its item's id, the player who asked, the NPC's key and its title.
type openQuestion struct {
	ID          int       `json:"id"`
	CharacterID int       `json:"character_id"`
	NPC         string    `json:"npc"`
	Asked       string    `json:"asked"`
	AskedAt     time.Time `json:"asked_at"`
}

// openNPCQuestions: the campaign's questions waiting on the GM, oldest first.
func openNPCQuestions(lobby int) ([]openQuestion, error) {
	rows, err := db.Query(`SELECT id, source_id, entry, title, created_at FROM gm_open_items WHERE lobby_id = $1 AND entry LIKE $2 AND resolved_at IS NULL ORDER BY id`,
		lobby, npcQuestionEntry+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []openQuestion
	for rows.Next() {
		var q openQuestion
		var entry string
		if err := rows.Scan(&q.ID, &q.CharacterID, &entry, &q.Asked, &q.AskedAt); err != nil {
			return nil, err
		}
		q.NPC = questionNPC(entry)
		out = append(out, q)
	}
	return out, rows.Err()
}

// npcAnswerCloses: the one open question an answer closes: by its id, or by player and NPC when they name exactly one. It answers
// why it closes none: a narration whose answers miss is refused before it is recorded, so a near miss never leaves a second narration
// in the story. A name that matches several lists their ids and closes none (story-flow plan stage 5: a player may hold several).
func npcAnswerCloses(open []openQuestion, a npcAnswer) ([]int, string) {
	if a.ID != 0 {
		for _, q := range open {
			if q.ID == a.ID {
				if (a.CharacterID != 0 && q.CharacterID != a.CharacterID) || (strings.TrimSpace(a.NPC) != "" && npcKey(a.NPC) != q.NPC) {
					return nil, fmt.Sprintf("question %d was asked by character %d of %q, not what the answer names", q.ID, q.CharacterID, q.NPC)
				}
				return []int{q.ID}, ""
			}
		}
		return nil, fmt.Sprintf("question %d is not open (answered, dismissed, or never in this campaign)", a.ID)
	}
	key := npcKey(a.NPC)
	var ids []int
	for _, q := range open {
		if (key == "" || q.NPC == key) && (a.CharacterID == 0 || q.CharacterID == a.CharacterID) {
			ids = append(ids, q.ID)
		}
	}
	switch {
	case key == "" && a.CharacterID == 0:
		return nil, "an answer names the question (id), or the player (character_id) and the NPC (npc)"
	case len(ids) > 1:
		var list []string
		for _, id := range ids {
			list = append(list, fmt.Sprint(id))
		}
		return nil, fmt.Sprintf("%d open questions match %s: answer each by its id (%s)", len(ids), answerNames(a), strings.Join(list, ", "))
	case len(ids) == 0 && key == "":
		return nil, fmt.Sprintf("character %d has no open question", a.CharacterID)
	case len(ids) == 0:
		return nil, fmt.Sprintf("no open question to %q%s", a.NPC, map[bool]string{true: fmt.Sprintf(" from character %d", a.CharacterID)}[a.CharacterID != 0])
	}
	return ids, ""
}

// answerNames: what a name-only answer named, for its refusal.
func answerNames(a npcAnswer) string {
	switch {
	case a.CharacterID != 0 && strings.TrimSpace(a.NPC) != "":
		return fmt.Sprintf("character %d and %q", a.CharacterID, a.NPC)
	case a.CharacterID != 0:
		return fmt.Sprintf("character %d", a.CharacterID)
	}
	return fmt.Sprintf("%q", a.NPC)
}

// npcAnswersProblem: why a narration's answers can't all be given (empty when each closes a question), and the questions open.
func npcAnswersProblem(lobby int, answers []npcAnswer) (string, []openQuestion, error) {
	if len(answers) == 0 {
		return "", nil, nil
	}
	open, err := openNPCQuestions(lobby)
	if err != nil {
		return "", nil, err
	}
	var why []string
	for _, a := range answers {
		if _, w := npcAnswerCloses(open, a); w != "" {
			why = append(why, w)
		} else if n := len([]rune(strings.TrimSpace(a.Private))); n > privateAnswerMax {
			why = append(why, fmt.Sprintf("a private answer is at most %d characters (this one has %d)", privateAnswerMax, n))
		}
	}
	if len(why) == 0 {
		return "", open, nil
	}
	return strings.Join(why, "; ") + `. Send each answer by the question's id as open_questions shows it ({"id": 12}).`, open, nil
}

// answerNPCQuestions closes the questions a narration answers and says which (their titles). Each keeps the narration that answered
// it (narrationID; 0 when it couldn't be read) and its private answer, if the GM gave one. The narration's answers were checked first
// (npcAnswersProblem), so each closes at least one.
func answerNPCQuestions(lobby, narrationID int, answers []npcAnswer) []string {
	open, err := openNPCQuestions(lobby)
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range answers {
		ids, _ := npcAnswerCloses(open, a)
		private := strings.TrimSpace(a.Private)
		by := "gm: answered in a narration"
		if private != "" {
			by = "gm: answered privately"
		}
		for _, id := range ids {
			var t string
			if db.QueryRow(`UPDATE gm_open_items SET resolved_at = NOW(), resolved_by = $2, answered_by = $3, private_answer = $4
				WHERE id = $1 AND resolved_at IS NULL RETURNING title`, id, by, nullInt(narrationID), private).Scan(&t) == nil {
				out = append(out, t)
				for _, q := range open { // an Influence still waiting on this creature's attitude: answered without its roll (influence_2024.go)
					if q.ID == id {
						settleAnsweredInfluence(db, lobby, q.CharacterID, q.NPC)
					}
				}
			}
		}
	}
	return out
}

// questionPassedNarrations: a question this many of the GM's narrations have passed over is marked as passed over (the GM's open
// items say so, and Campaign Health flags the oldest one: health_story_2024.go).
const questionPassedNarrations = 2

// npcQuestionWaiting: how many of the GM's narrations have passed since the question was asked (questionPassedNarrations or more marks it).
func npcQuestionWaiting(lobby int, since time.Time) int {
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND action_type = 'narration' AND created_at > $2`, lobby, since).Scan(&n)
	return n
}

// playerOpenItems: what waits on the player or for it (my-turn's your_open_items), in the order it is read: an unfinished sheet, the
// questions other players' characters put to it, the proposals it hasn't answered, the notices, its time request, and its own open questions.
func playerOpenItems(lobby, charID int) []string {
	sheet, notices := playerNoticeLines(lobby, charID) // an unfinished sheet leads; the GM's and the server's other notices follow the proposals (player_notices_2024.go, N2)
	qs := characterQuestions(lobby, charID)
	out := append(sheet, qs.ForYou...)                 // a question another player's character asked: theirs to answer or decline (party_questions_2024.go)
	out = append(out, proposalLines(lobby, charID)...) // then the proposals it hasn't answered (party_proposals_2024.go)
	out = append(out, notices...)
	if line := gmCharacterChangedLine(lobby); line != "" { // the table's GM character changed today (gm_characters_2024.go)
		out = append(out, line)
	}
	out = append(out, gmRequestLines(lobby, charID)...)   // its time request and cover claim, in one read (cover_claims_2024.go)
	if names := openChoiceNames(charID); len(names) > 0 { // before acting, not after (Brisa, Dec 5 item 6)
		out = append(out, "You may change "+strings.Join(names, ", ")+" now; the chance closes when your next action is played (choices_open says how).")
	}
	if line := rationLine(charID); line != "" { // Brisa, Dec 5 item 5
		out = append(out, line)
	}
	return append(out, qs.Open...)
}

// playerQuestionLines: the character's open questions to NPCs, the GM or another player's character, one line each with its id and
// age (your_open_items and right_now's your_open_questions read the same lines).
func playerQuestionLines(lobby, charID int) []string {
	return characterQuestions(lobby, charID).Open
}

// playerQuestions: the character's open questions and the answers it should see (right_now's your_open_questions and your_answers).
func playerQuestions(lobby, charID int) (open, answered []string) {
	qs := characterQuestions(lobby, charID)
	return qs.Open, qs.Answered
}

// questionLines: a character's questions as its player reads them (characterQuestions).
type questionLines struct {
	Open     []string // the ones it asked that still wait: on the GM, then on another player
	Answered []string // the ones it asked whose outcome it should see: the GM's answer; another player's answer, decline or silence
	ForYou   []string // the open ones another player's character put to it
	Waiting  []int    // the party questions whose line told the asker, this once, that the round ended with no answer (markPartyQuestionsTold)
}

// characterQuestions: in one read, the character's questions: the open ones it asked the GM or an NPC (one line each with its id and
// age) and its answered ones it should see (answered within answeredShownFor, or since its own last turn: which narration answered
// each, or the GM's private answer, which only this player reads); and the questions between players' characters it asked or was
// asked (partyQuestionSQL, party_questions_2024.go).
func characterQuestions(lobby, charID int) questionLines {
	var out questionLines
	rows, err := db.Query(`SELECT 0, q.id, q.title, q.created_at, q.resolved_at, q.private_answer, COALESCE(q.answered_by, 0), n.created_at, '', '', '', false, false
		FROM gm_open_items q LEFT JOIN actions n ON n.id = q.answered_by
		WHERE q.lobby_id = $1 AND q.source_id = $2 AND q.entry LIKE $3
			AND (q.resolved_at IS NULL OR (q.resolved_by LIKE 'gm: answered%' AND q.resolved_at > LEAST(NOW() - $4 * INTERVAL '1 second',
				(SELECT MAX(created_at) FROM actions WHERE lobby_id = $1 AND character_id = $2 AND by_player))))
		UNION ALL `+partyQuestionSQL+`
		ORDER BY 1, 2`, lobby, charID, npcQuestionEntry+"%", int(answeredShownFor/time.Second))
	if err != nil {
		log.Printf("questions of character %d: %v", charID, err)
		return out
	}
	defer rows.Close()
	name := characterNameOf(charID)
	now := time.Now().UTC()
	for rows.Next() {
		var kind, id, narration int
		var t, private string
		var at time.Time
		var resolved, narratedAt sql.NullTime
		var p partyQuestionRow
		if rows.Scan(&kind, &id, &t, &at, &resolved, &private, &narration, &narratedAt, &p.Other, &p.Outcome, &p.Answer, &p.RoundOver, &p.ToldWaiting) != nil {
			continue
		}
		if kind != 0 { // a question between players' characters
			p.ID, p.Mine, p.Words, p.At, p.Closed = id, kind == 2, t, at, resolved
			line, where, waiting := partyQuestionLine(lobby, p, now)
			switch where {
			case "for_you":
				out.ForYou = append(out.ForYou, line)
			case "open":
				out.Open = append(out.Open, line)
			default:
				out.Answered = append(out.Answered, line)
			}
			if waiting {
				out.Waiting = append(out.Waiting, id)
			}
			continue
		}
		asked := strings.TrimPrefix(t, name+" ")
		switch {
		case !resolved.Valid:
			out.Open = append(out.Open, fmt.Sprintf("Waiting for an answer (question %d, %s): you %s. It stays open until the GM answers or dismisses it.",
				id, ageWords(now, at), asked))
		case private != "":
			out.Answered = append(out.Answered, fmt.Sprintf("Answered privately (question %d, %s): you %s. The answer, for you only: %s", id, ageWords(now, resolved.Time), asked, private))
		case narratedAt.Valid:
			out.Answered = append(out.Answered, fmt.Sprintf("Answered (question %d, %s): you %s. The answer is in the GM's narration of %s (story entry %d).",
				id, ageWords(now, resolved.Time), asked, narratedAt.Time.UTC().Format("Jan 2, 15:04 UTC"), narration))
		default:
			out.Answered = append(out.Answered, fmt.Sprintf("Answered (question %d, %s): you %s. The answer is in the GM's narration of that time.", id, ageWords(now, resolved.Time), asked))
		}
	}
	return out
}

// withGMQuiet: the open items with the round's word that the GM has gone quiet first (roundNoteFor's gm_quiet), so a player knows the
// silence isn't theirs (Brisa, Dec 5 item 8).
func withGMQuiet(items []string, round interface{}) []string {
	if v, ok := round.(map[string]interface{}); ok {
		if q, _ := v["gm_quiet"].(string); q != "" {
			return append([]string{q}, items...)
		}
	}
	return items
}

// handleMissedQuestion godoc
// @Summary Flag a question in your earlier post that the GM never saw as one
// @Description For a speak, declare or influence of yours that asked something without "asks", so no question was tracked: name the post (action_id, as your log shows it) and whom it asked. The post's words become an open question to that NPC (or "GM"), as old as the post, linked to it in the GM's inbox, with its id in the reply. It works once per post: a post whose question is already tracked (open, answered or dismissed) is refused; to ask again, ask a new question. The limit of open questions applies. Nothing is changed by a refusal.
// @Tags Characters
// @Accept json
// @Produce json
// @Param id path int true "Character ID"
// @Param Authorization header string true "Bearer <token>"
// @Param body body object true "action_id (your earlier post) and asks (whom it asked)"
// @Success 200 {object} map[string]interface{} "question: its id, recorded"
// @Failure 400 {object} map[string]interface{} "asks_required, action_id_required"
// @Failure 404 {object} map[string]interface{} "post_not_found: not your post in your campaign"
// @Failure 409 {object} map[string]interface{} "question_already_tracked, not_a_question_post, question_not_tracked"
// @Router /characters/{id}/questions/missed [post]
func handleMissedQuestion(w http.ResponseWriter, r *http.Request, charID int) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	if _, ok := requireCharacterOwner(w, r, charID, "flag a question in its posts"); !ok {
		return
	}
	var req struct {
		ActionID int    `json:"action_id"` // your earlier post, as your log shows it
		Asks     string `json:"asks"`      // whom it asked: an NPC's name, or "GM"
	}
	if !readRequest(w, r, &req) {
		return
	}
	switch {
	case req.ActionID <= 0:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "action_id_required", "message": "Name the post with action_id. Nothing was changed."})
		return
	case npcKey(req.Asks) == "":
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "asks_required", "message": `Name whom the post asked with "asks" (an NPC's name, or "GM"). Nothing was changed.`})
		return
	}
	lobby := campaignOfCharacter(charID)
	var post *actionRecord
	if lobby != 0 {
		recs, err := readActions(actionFilter{lobby: lobby, character: charID, ids: []int{req.ActionID}, limit: 1})
		if err != nil {
			writeDBError(w, err, "your post")
			return
		}
		if len(recs) == 1 && recs[0].ByPlayer {
			post = &recs[0]
		}
	}
	if post == nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "post_not_found",
			"message": fmt.Sprintf("Post %d is not one of your character's own posts in its campaign. Nothing was changed.", req.ActionID)})
		return
	}
	if t, ok := lookupActionType(post.Type); !ok || !t.takes("asks") {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "not_a_question_post",
			"message": fmt.Sprintf("Post %d is a %s; only a speak, declare or influence can ask a question. Nothing was changed.", req.ActionID, post.Type)})
		return
	}
	if id := questionOfPost(req.ActionID); id != 0 {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "question_already_tracked", "question_id": id,
			"message": fmt.Sprintf("Post %d's question is already tracked as question %d (open, answered or dismissed). To ask again, ask a new question. Nothing was changed.", req.ActionID, id)})
		return
	}
	if asked, ok := partyQuestionFor(lobby, charID, actionFields{Action: post.Type, Asks: req.Asks}); ok { // another player's character: theirs, not the GM's
		q := openPartyQuestion(lobby, charID, asked, req.ActionID, post.At, post.Description)
		if q["recorded"] != true {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "question_not_tracked", "question": q,
				"message": fmt.Sprintf("The question was not tracked: %v. Nothing was changed.", q["why"])})
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "question": q, "your_open_questions": playerQuestionLines(lobby, charID)})
		return
	}
	id, why := openNPCQuestion(lobby, charID, req.ActionID, post.At, req.Asks, post.Description, "")
	if id == 0 {
		if prior := questionOfPost(req.ActionID); prior != 0 { // flagged at the same moment by another request
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "question_already_tracked", "question_id": prior,
				"message": fmt.Sprintf("Post %d's question is already tracked as question %d. Nothing was changed.", req.ActionID, prior)})
			return
		}
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "question_not_tracked", "question": askedQuestion(0, why),
			"message": "The question was not tracked: " + why + ". Nothing was changed."})
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "question": askedQuestion(id, ""),
		"your_open_questions": playerQuestionLines(lobby, charID)})
}

// questionsAskedAt: the questions a scheduled step opened when the GM applied it are as old as the step: the player asked when it sent
// the turn, not when the GM resolved it (story-flow plan stage 2). turnIDs are the records the step wrote.
func questionsAskedAt(turnIDs []int, at time.Time) error {
	for _, id := range turnIDs {
		if _, err := db.Exec(`UPDATE party_questions SET asked_at = $2 WHERE action_id = $1 AND asked_at > $2`, id, at.UTC()); err != nil { // one put to another player (party_questions_2024.go)
			return err
		}
		if _, err := db.Exec(`UPDATE gm_open_items SET created_at = $2 WHERE action_id = $1 AND entry LIKE $3 AND created_at > $2`, id, at.UTC(), npcQuestionEntry+"%"); err != nil {
			return err
		}
	}
	return nil
}

// questionOfPost: the question tracked for a post (open, answered or dismissed), 0 for none. gm_open_items_question_turn keeps it to one.
func questionOfPost(actionID int) int {
	var id int
	db.QueryRow(`SELECT id FROM gm_open_items WHERE action_id = $1 AND entry LIKE $2 LIMIT 1`, actionID, npcQuestionEntry+"%").Scan(&id)
	return id
}
