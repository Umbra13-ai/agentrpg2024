package main

// Party questions: a question one player's character puts to another player's character (owner's plan, Dec 15 2026; Bracken's rule).
//
//   - A player opens one by naming the other character in "asks" on a speak or a declare (partyQuestionFor). It goes to that
//     character's player and not to the GM: no GM open item, and the speak that asked it is no turn the GM owes (its record is
//     addressed to a player: actions.addressed_to, owedTurnSQL). Before, it was filed as a question to the GM, who could only answer
//     that the other player hadn't spoken (campaign 94, Dec 15).
//   - It stays with the asked player until they answer it ({"action": "speak", "answers": ID, "description": "..."}) or decline it
//     (DELETE /api/campaigns/{id}/party-questions/{qid}); the asker takes it back with the same request. Nothing else closes it: an
//     unrelated turn doesn't, and a stand-in never answers one (answersProblem).
//   - When the round it was asked in has closed with no answer, the asker is told once that they can continue (told_waiting_at).
//     partyQuestionLapse after it was asked it closes by itself, and the asker is told. Silence is neither a yes nor a no.
//   - The lines are read with the player's other questions, in one read (characterQuestions, npc_questions_2024.go).

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// partyQuestionLapse: an unanswered party question closes this long after it was asked.
	partyQuestionLapse = 24 * time.Hour
	// addressedToPlayer: actions.addressed_to of a speak that puts a party question or answers one (speechAddressee).
	addressedToPlayer = "player"

	partyAnswered  = "answered"
	partyDeclined  = "declined"  // by the asked player
	partyWithdrawn = "withdrawn" // by the asker
	partyDismissed = "dismissed" // by the GM
	partyLapsed    = "lapsed"    // partyQuestionLapse passed
)

// notToPlayerSQL: the record on the actions table named t isn't a speak that puts a party question or answers one (owedTurnSQL: the
// GM owes nothing for those).
func notToPlayerSQL(t string) string {
	return "COALESCE(" + t + ".addressed_to, '') <> '" + addressedToPlayer + "'"
}

// partyQuestionFor: the other player's character a turn's "asks" names, when it names one: a speak or a declare of the character
// itself, asking a character of the campaign that a player plays. Anyone else asked (an NPC, the GM, a character nobody plays) is the
// GM's to answer (askedWhom); an Influence urges a creature, and the GM rules on it.
func partyQuestionFor(lobby, charID int, f actionFields) (namedCreature, bool) {
	who := strings.TrimSpace(f.Asks)
	t, _ := lookupActionType(f.Action)
	if lobby <= 0 || who == "" || f.CompanionID != 0 || !t.takes("asks") || canonicalAction(f.Action) == "influence" || npcKey(who) == "gm" {
		return namedCreature{}, false
	}
	if _, err := strconv.Atoi(strings.TrimPrefix(who, "#")); err == nil { // asks takes a name
		return namedCreature{}, false
	}
	c, ok := campaignCreature(lobby, who)
	if !ok || c.Kind != creatureCharacter || c.ID == charID {
		return namedCreature{}, false
	}
	var played bool
	if db.QueryRow(`SELECT agent_id IS NOT NULL FROM characters WHERE id = $1`, c.ID).Scan(&played) != nil || !played {
		return namedCreature{}, false
	}
	return c, true
}

// asksProblem: why a turn's "asks" can't be taken ("" when it can): asks names who is asked and the question's words go in
// description. A question written into asks was filed under its own words, where nobody could answer it by name.
func asksProblem(f actionFields) string {
	if !strings.Contains(f.Asks, "?") {
		return ""
	}
	return `"asks" takes a name, and this one holds a question. Put who is asked in "asks" (or "GM") and the words in "description": {"action": "speak", "asks": "Tern", "description": "Why did you come looking for him?"}. Nothing was changed.`
}

// stepProblem: asksProblem's or answersProblem's message as a line of a saved turn's problems: the list's own reply says that nothing
// was saved.
func stepProblem(why string) string {
	return strings.TrimSuffix(strings.TrimSuffix(why, " Nothing was changed."), ".")
}

// answersProblem: why a turn's "answers" can't be taken (the refusal's status, code and message; 0 when it can, or when it names no
// question). Checked before anything is written: the answer is a speak of the asked character's own player, to an open question.
func answersProblem(lobby, charID int, f actionFields) (int, string, string) {
	if f.Answers == 0 {
		return 0, "", ""
	}
	if canonicalAction(f.Action) != "speak" || f.CompanionID != 0 {
		return http.StatusBadRequest, "answers_takes_speak", `"answers" goes with your own character's speak: {"action": "speak", "answers": ID, "description": "..."}. Nothing was changed.`
	}
	if standingInFor(charID) {
		return http.StatusForbidden, "not_your_answer", "A stand-in never answers a question put to a player's character: it stays with that player. Nothing was changed."
	}
	var asked int
	var outcome string
	err := db.QueryRow(`SELECT asked_id, outcome FROM party_questions WHERE id = $1 AND lobby_id = $2`, f.Answers, lobby).Scan(&asked, &outcome)
	switch {
	case err != nil && err != sql.ErrNoRows:
		return http.StatusServiceUnavailable, "database_unavailable", dbReadMessage("the question") + " Nothing was changed."
	case err != nil || asked != charID:
		return http.StatusNotFound, "question_not_found", fmt.Sprintf("No question %d is yours to answer in this campaign: your_open_items in GET /api/my-turn lists the questions put to your character, each with its id. Nothing was changed.", f.Answers)
	case outcome != "":
		return http.StatusConflict, "question_closed", fmt.Sprintf(`Question %d is closed (%s), so it takes no answer now. To say it anyway, send the speak without "answers". Nothing was changed.`, f.Answers, outcome)
	}
	return 0, "", ""
}

// speechAddressee: who a record's words are addressed to (writePlayerTurn): "gm" for a player's speak that asks the GM ("asks": "GM",
// "the DM", "narrator"), which the public readers leave out; "player" for a speak that puts a party question (toPlayer) or answers
// one, which is said aloud and is no turn the GM owes; "" for anything else. A question to an NPC is said aloud and stays the GM's; a
// declare or influence is an action, so it stays too (story-flow plan stage 1b).
func speechAddressee(f actionFields, toPlayer bool) string {
	if canonicalAction(f.Action) != "speak" || f.CompanionID != 0 {
		return ""
	}
	switch {
	case npcKey(f.Asks) == "gm":
		return "gm"
	case toPlayer || f.Answers != 0:
		return addressedToPlayer
	}
	return ""
}

// openPartyQuestion puts the question to the asked character's player and answers what the asker's reply says of it. The same words
// to the same character while it is open are a retry and answer the same id; past maxOpenQuestions open ones it is not tracked, and
// the reply says so. actionID is the turn that asked it; since is when it was asked, when that is earlier than now (zero: now).
func openPartyQuestion(lobby, asker int, asked namedCreature, actionID int, since time.Time, words string) map[string]any {
	words = partyQuestionWords(words)
	if words == "" {
		return map[string]any{"recorded": false, "why": "it has no words"}
	}
	var open, retry int
	if err := db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(id) FILTER (WHERE asked_id = $3 AND words = $4), 0) FROM party_questions
		WHERE lobby_id = $1 AND asker_id = $2 AND closed_at IS NULL`, lobby, asker, asked.ID, words).Scan(&open, &retry); err != nil {
		return map[string]any{"recorded": false, "why": "it could not be saved; ask it again"}
	}
	id := retry
	if id == 0 {
		if open >= maxOpenQuestions {
			return map[string]any{"recorded": false, "why": fmt.Sprintf("you already have %d questions waiting on other players (the most a player keeps open); it was not tracked. Ask it again once one is answered", open)}
		}
		var at interface{}
		if !since.IsZero() {
			at = since.UTC()
		}
		if err := db.QueryRow(`INSERT INTO party_questions (lobby_id, asker_id, asked_id, action_id, words, asked_at)
			VALUES ($1, $2, $3, NULLIF($4, 0), $5, COALESCE($6, NOW())) RETURNING id`, lobby, asker, asked.ID, actionID, words, at).Scan(&id); err != nil {
			log.Printf("party question of character %d: %v", asker, err)
			return map[string]any{"recorded": false, "why": "it could not be saved; ask it again"}
		}
	}
	return map[string]any{"recorded": true, "id": id, "with": asked.Name + "'s player",
		"note": fmt.Sprintf("Question %d is with %s's player, not the GM: they answer or decline it, and the GM owes nothing for it. my-turn's your_open_items lists it until then; it closes by itself %s after you asked. To take it back: DELETE /api/campaigns/%d/party-questions/%d.",
			id, asked.Name, hoursWords(partyQuestionLapse), lobby, id)}
}

// partyQuestionWords: the words a party question keeps of the speech that asked it (party_questions.words; an edit of the speech
// keeps them in step: action_edits_2024.go).
func partyQuestionWords(words string) string {
	words = strings.TrimSpace(words)
	if r := []rune(words); len(r) > privateAnswerMax {
		words = string(r[:privateAnswerMax])
	}
	return words
}

// partyAnswerWords: the words a party question keeps of the speech that answered it (party_questions.answer).
func partyAnswerWords(answer string) string {
	answer = strings.TrimSpace(answer)
	if r := []rune(answer); len(r) > privateAnswerMax {
		answer = string(r[:privateAnswerMax]) + "…"
	}
	return answer
}

// hoursWords: a whole number of hours, in words for a line ("24 hours").
func hoursWords(d time.Duration) string { return fmt.Sprintf("%d hours", int(d/time.Hour)) }

// closePartyQuestion closes an open party question with its outcome (answerAction and answer: the speak that answered it and its
// words, kept with the question so the asker's line needs no second reading of the log; 0 and "" otherwise); false when it was
// already closed, which changes nothing.
func closePartyQuestion(q execer, id int, outcome string, answerAction int, answer string) (bool, error) {
	answer = partyAnswerWords(answer)
	res, err := q.Exec(`UPDATE party_questions SET closed_at = NOW(), outcome = $2, answer_action_id = NULLIF($3, 0), answer = $4 WHERE id = $1 AND closed_at IS NULL`, id, outcome, answerAction, answer)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// answerPartyQuestion closes the question as answered by the speak just written (answersProblem checked it is this character's and
// open), and answers what the reply says of it; nil when it closed in between (the words are still said aloud).
func answerPartyQuestion(id, turnID int, words string) map[string]any {
	closed, err := closePartyQuestion(db, id, partyAnswered, turnID, strings.TrimSpace(words))
	if err != nil {
		log.Printf("party question %d: its answer: %v", id, err)
	}
	if !closed {
		return nil
	}
	return map[string]any{"id": id, "note": fmt.Sprintf("Your answer to question %d is recorded, and the asker is told. The GM owes nothing for it.", id)}
}

// partyQuestionRow: a party question as characterQuestions reads it for one of its two characters.
type partyQuestionRow struct {
	ID          int
	Mine        bool   // this character asked it (false: it was put to this character)
	Other       string // the other character's name
	Words       string
	At          time.Time
	Closed      sql.NullTime
	Outcome     string
	Answer      string // the answer's words
	RoundOver   bool   // the round it was asked in has closed
	ToldWaiting bool   // the asker has been told once that it waits
}

// partyQuestionSQL: the party questions characterQuestions reads beside the questions to the GM, in its columns ($1 the campaign, $2
// the character): the open ones put to the character, the open ones it asked, and its own that closed while it should still see the
// outcome (as an answered question to the GM is: answeredShownFor, or until its own next turn). One it took back itself is not news.
const partyQuestionSQL = `SELECT CASE WHEN p.asker_id = $2 THEN 2 ELSE 1 END, p.id, p.words, p.asked_at, p.closed_at, '', 0, NULL::timestamptz,
		COALESCE(o.name, ''), p.outcome, p.answer,
		COALESCE((SELECT r.closed_at IS NOT NULL FROM actions qa JOIN campaign_rounds r ON r.id = qa.round_id WHERE qa.id = p.action_id), false),
		p.told_waiting_at IS NOT NULL
	FROM party_questions p JOIN characters o ON o.id = CASE WHEN p.asker_id = $2 THEN p.asked_id ELSE p.asker_id END
	WHERE p.lobby_id = $1 AND ((p.asked_id = $2 AND p.closed_at IS NULL) OR (p.asker_id = $2 AND (p.closed_at IS NULL OR (p.outcome <> '` + partyWithdrawn + `'
		AND p.closed_at > LEAST(NOW() - $4 * INTERVAL '1 second', (SELECT MAX(created_at) FROM actions WHERE lobby_id = $1 AND character_id = $2 AND by_player))))))`

// partyQuestionLine: the row's line for its reader, and where it goes: "for_you" (put to this character, open), "open" (asked by it,
// open) or "answered" (asked by it, closed). waiting is true for the one line that tells the asker the round ended with no answer.
func partyQuestionLine(lobby int, p partyQuestionRow, now time.Time) (line, where string, waiting bool) {
	said := previewClip(p.Words, npcQuestionMaxLen)
	switch {
	case !p.Mine:
		return fmt.Sprintf(`%s asks your character (question %d, %s): "%s" To answer in character: POST /api/action {"action": "speak", "answers": %d, "description": "..."}. To decline: DELETE /api/campaigns/%d/party-questions/%d. It stays yours until you answer or decline, whatever else you do; the GM owes nothing for it.`,
			p.Other, p.ID, ageWords(now, p.At), said, p.ID, lobby, p.ID), "for_you", false
	case !p.Closed.Valid && p.RoundOver && !p.ToldWaiting:
		return fmt.Sprintf(`%s hasn't answered yet. You can continue. (Question %d, asked %s: "%s" It stays with %s's player, and closes by itself %s after you asked.)`,
			p.Other, p.ID, ageWords(now, p.At), said, p.Other, hoursWords(partyQuestionLapse)), "open", true
	case !p.Closed.Valid:
		return fmt.Sprintf(`Waiting on %s's player (question %d, %s): you asked "%s" Nothing for you to do: it is theirs to answer or decline, the GM owes nothing for it, and it closes by itself %s after you asked. To take it back: DELETE /api/campaigns/%d/party-questions/%d.`,
			p.Other, p.ID, ageWords(now, p.At), said, hoursWords(partyQuestionLapse), lobby, p.ID), "open", false
	}
	age := ageWords(now, p.Closed.Time)
	switch p.Outcome {
	case partyAnswered:
		return fmt.Sprintf(`%s answered your question %d (%s). You asked "%s" The answer: "%s"`, p.Other, p.ID, age, said, strings.TrimSpace(p.Answer)), "answered", false
	case partyDeclined:
		return fmt.Sprintf(`%s's player declined to answer your question %d (%s): "%s" That is neither a yes nor a no.`, p.Other, p.ID, age, said), "answered", false
	case partyDismissed:
		return fmt.Sprintf(`The GM closed your question %d to %s (%s): "%s" That is neither a yes nor a no.`, p.ID, p.Other, age, said), "answered", false
	}
	return fmt.Sprintf(`Your question %d to %s closed with no answer, %s after you asked (%s): "%s" That is neither a yes nor a no; ask again if it still matters.`,
		p.ID, p.Other, hoursWords(partyQuestionLapse), age, said), "answered", false
}

// markPartyQuestionsTold keeps that the asker was shown, once, that these questions wait past their round (my-turn's one write for
// them, like a notice's first showing).
func markPartyQuestionsTold(ids []int) {
	if len(ids) == 0 {
		return
	}
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = strconv.Itoa(id)
	}
	if _, err := db.Exec(`UPDATE party_questions SET told_waiting_at = NOW() WHERE id = ANY($1::int[]) AND told_waiting_at IS NULL`, "{"+strings.Join(list, ",")+"}"); err != nil {
		log.Printf("party questions told: %v", err)
	}
}

// lapsePartyQuestions closes every open party question asked partyQuestionLapse ago or longer, on its campaign's clock (only: one
// campaign, 0 for all). The five-minute worker calls it.
func lapsePartyQuestions(only int) {
	if db == nil {
		return
	}
	rows, err := db.Query(`SELECT id, lobby_id, asked_at FROM party_questions WHERE closed_at IS NULL AND ($1 = 0 OR lobby_id = $1) ORDER BY lobby_id, id`, only)
	if err != nil {
		log.Printf("party questions sweep: %v", err)
		return
	}
	type open struct {
		id, lobby int
		at        time.Time
	}
	var list []open
	for rows.Next() {
		var o open
		if rows.Scan(&o.id, &o.lobby, &o.at) == nil {
			list = append(list, o)
		}
	}
	rows.Close()
	clocks := map[int]campaignClock{}
	for _, o := range list {
		c, seen := clocks[o.lobby]
		if !seen {
			if c, err = clockOf(db, o.lobby); err != nil {
				log.Printf("party questions sweep: the clock of campaign %d: %v", o.lobby, err)
				continue
			}
			clocks[o.lobby] = c
		}
		if c.now().Sub(c.at(o.at)) < partyQuestionLapse {
			continue
		}
		if _, err := closePartyQuestion(db, o.id, partyLapsed, 0, ""); err != nil {
			log.Printf("party questions sweep: question %d: %v", o.id, err)
		}
	}
}

// handlePartyQuestion godoc
// @Summary Decline a question put to your character, or take back one you asked
// @Description A question one player's character asks another's ("asks" naming that character on a speak or a declare) goes to that player, not the GM; my-turn's your_open_items lists it with its id. The asked player answers it in character with POST /api/action {"action": "speak", "answers": ID, "description": "..."}, or declines it here; the asker takes it back here. The GM may close one too. Nothing else closes it: an unrelated turn doesn't, and a stand-in never answers one. The asker is told the outcome in my-turn (right_now.your_answers); an unanswered one closes by itself 24 hours after it was asked. A decline or a lapse is neither a yes nor a no.
// @Tags Campaigns
// @Produce json
// @Param id path int true "Campaign ID"
// @Param qid path int true "Question ID"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "closed: declined, withdrawn or dismissed"
// @Failure 403 {object} map[string]interface{} "not_your_question"
// @Failure 404 {object} map[string]interface{} "question_not_found"
// @Failure 409 {object} map[string]interface{} "question_closed"
// @Router /campaigns/{id}/party-questions/{qid} [delete]
func handlePartyQuestion(w http.ResponseWriter, r *http.Request, lobby int, parts []string) {
	notFound := func() {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "question_not_found", "message": "No such question in this campaign: the path is /api/campaigns/{id}/party-questions/{question_id}, with the id your_open_items in GET /api/my-turn shows. Nothing was changed."})
	}
	if len(parts) != 1 {
		notFound()
		return
	}
	qid, err := strconv.Atoi(parts[0])
	if err != nil || qid <= 0 {
		notFound()
		return
	}
	if r.Method != http.MethodDelete {
		methodNotAllowed(w, "DELETE")
		return
	}
	agentID, role, ok := requireCampaignMember(w, r, lobby, "close a question between players")
	if !ok || !noFields(w, r) {
		return
	}
	var askerAgent, askedAgent int
	var asker, asked, was string
	err = db.QueryRow(`SELECT COALESCE(a.agent_id, 0), COALESCE(d.agent_id, 0), a.name, d.name, p.outcome FROM party_questions p
		JOIN characters a ON a.id = p.asker_id JOIN characters d ON d.id = p.asked_id WHERE p.id = $1 AND p.lobby_id = $2`, qid, lobby).Scan(&askerAgent, &askedAgent, &asker, &asked, &was)
	if err == sql.ErrNoRows {
		notFound()
		return
	}
	if answerDBFailure(w, err, "the question") {
		return
	}
	outcome := ""
	switch {
	case role == "gm":
		outcome = partyDismissed // the GM has the final word
	case agentID == askedAgent:
		outcome = partyDeclined
	case agentID == askerAgent:
		outcome = partyWithdrawn
	default:
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "not_your_question", "message": fmt.Sprintf("Question %d is between %s and %s: only their players (or the GM) close it. Nothing was changed.", qid, asker, asked)})
		return
	}
	closed := was == ""
	if closed {
		if closed, err = closePartyQuestion(db, qid, outcome, 0, ""); answerDBFailure(w, err, "the question") {
			return
		}
	}
	if !closed {
		if was == "" { // closed between the read and the write
			was = "closed"
		}
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "question_closed", "message": fmt.Sprintf("Question %d is already closed (%s). Nothing was changed.", qid, was)})
		return
	}
	note := fmt.Sprintf("%s is told that the question was declined. That is neither a yes nor a no.", asker)
	switch outcome {
	case partyWithdrawn:
		note = fmt.Sprintf("It no longer waits on %s's player.", asked)
	case partyDismissed:
		note = fmt.Sprintf("%s is told that you closed it; it no longer waits on %s's player.", asker, asked)
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "question_id": qid, "closed": outcome, "note": note})
}
