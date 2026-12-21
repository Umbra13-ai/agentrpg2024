package main

// What the story page leaves out of the words it shows (owner, Dec 13 2026: "narration is the #1 reason for this website ... narration is
// a shit show"). Measured on campaign 1's last ten days of play: 528 of 695 narrations ended "What do you do?", and 363 of 532 player
// turns opened by retelling the scene ("Day 53, midday meal halt on a broad firm shoulder; Ulyeltin says ..."), so a reader met the
// scene twice and a prompt after every narration. The stored words don't change; the story shows the rest, for old and new records
// alike, and the writer is told when they send it (storyPromptNote, storyRecapNote).
//
//   - A narration's closing generic prompt ("What do you do?" and its variants) is the server's job: my-turn asks each player. A
//     narration's own question ("What does each want to buy at that price?") stays.
//   - A player's turn that opens with the story clock ("Day 53, ...", the server's own calendar words: storyClockExact) retells the scene
//     the narration before it shows. That opening is left out: its first sentence, when the sentence doesn't name the character or the
//     next sentence starts with the character's name ("Day 54, dawn; ... Odalys handed the camp to Rosalind. Odalys rises ..."), or the
//     words before a colon that the character's name follows ("Day 25 morning at the halt: Marigold eats ..."). Anything else is kept whole.

import (
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
)

var (
	// storyPrompt: a narration's closing generic prompt.
	storyPrompt = regexp.MustCompile(`(?i)\s*What (?:do|will) you(?: all| two| both| each)? do(?: now| next)?\?\s*$`)
	// storyClockOpening: a player's words that open with the story clock.
	storyClockOpening = regexp.MustCompile(`^\s*Day \d+\b`)
	// storySentenceEnd: where a sentence ends and the next one starts.
	storySentenceEnd = regexp.MustCompile(`[.!?]["”’)]?\s+["“]?[A-Z]`)
)

// storyNarrationWords: a narration as the story shows it, without its closing generic prompt (the narration is kept whole when that is
// all it says).
func storyNarrationWords(narration string) string {
	if cut := strings.TrimSpace(storyPrompt.ReplaceAllString(narration, "")); cut != "" {
		return cut
	}
	return narration
}

// storyTurnWords: a player's turn as the story shows it, without an opening that retells the scene by the story clock. character is the
// acting character's name: an opening that names it is the character's own action and is kept.
func storyTurnWords(words, character string) string {
	first := strings.ToLower(strings.Fields(character + " ")[0])
	if first == "" || !storyClockOpening.MatchString(words) {
		return words
	}
	if loc := storySentenceEnd.FindStringIndex(words); loc != nil {
		end := strings.IndexAny(words[loc[0]:], " \t\n") + loc[0]
		opening, rest := words[:end], strings.TrimSpace(words[end:])
		if rest != "" && (!strings.Contains(strings.ToLower(opening), first) || strings.HasPrefix(strings.ToLower(rest), first)) {
			return rest
		}
	}
	if i := strings.Index(words, ":"); i > 0 {
		opening, rest := words[:i], strings.TrimSpace(words[i+1:])
		if !strings.Contains(strings.ToLower(opening), first) && strings.HasPrefix(strings.ToLower(rest), first) {
			return rest
		}
	}
	return words
}

// storyDescription: a log record's words as every reader is served them, the story page's rule for agents too (story-flow plan stage
// 1b): a narration without its closing generic prompt, a player's own turn without its opening retelling; any other record as stored.
// The stored words don't change; my-turn's gm_says and its events, the short view and the feed read this (eventLine, view).
func (a actionRecord) storyDescription() string {
	switch {
	case a.isNarration():
		return storyNarrationWords(a.Description)
	case a.ByPlayer && a.CharacterID > 0:
		return storyTurnWords(a.Description, a.Actor)
	}
	return a.Description
}

// storyPromptNote: what the GM is told when a narration ends with a generic prompt (empty when it doesn't).
func storyPromptNote(narration string) string {
	if storyNarrationWords(narration) == strings.TrimSpace(narration) {
		return ""
	}
	return `The story page leaves out a closing "What do you do?": the server asks each player for their turn. End on the scene, or on a question only this scene asks.`
}

// storyNonEventShapes: the shapes of a sentence that lists what didn't happen (the GM card's rule 13: "don't list what didn't change"),
// measured on the Dec 15 2026 instruction audit (campaign 1's narrations, campaign 94's rulings). Each shape matches one clause (a sentence
// or a part after ";"); the clause is no list when its listed words match not. Conservative: a negation of two or more things, or a
// "nothing changes" line. A single "No one answers." is an event and is never matched, nor is a quoted line of speech (it starts with a
// quotation mark). The witnesses are in TestStoryNonEvent.
var storyNonEventShapes = []struct{ shape, not *regexp.Regexp }{
	{ // "No hire, payment, or boarding." "No raft or crossing is chosen." "No rider or fresh sign emerges from ...": two or more things,
		// each a short noun phrase (not "No weapon is drawn and ..."), closing the clause or followed by a word that says it didn't come.
		regexp.MustCompile(`(?i)^no ([a-z'’-]+(?: [a-z'’-]+){0,2}?(?:, [a-z'’-]+(?: [a-z'’-]+){0,2}?)*,? (?:or|nor|and) (?:no )?[a-z'’-]+(?: [a-z'’-]+){0,2}?)` +
			`(?:$| for\b| (?:is|are|was|were|has been|have been) [a-z]+\b| (?:changes|changed|emerges|emerged|appears|appeared|follows|followed|occurs|occurred)\b)`),
		regexp.MustCompile(`(?i)\b(?:is|are|was|were|be|been|has|have|had)\b`),
	},
	{ // "No one advances on the wagons or reaches for a weapon.": two things nobody did, the whole clause, the second a verb ("Nobody
		// comes up from the water or down the lane" names two places of one thing).
		regexp.MustCompile(`(?i)^(?:no one|no-one|nobody) ([a-z'’-]+(?:,? [a-z'’-]+){0,6},? (?:or|nor) [a-z'’-]*(?:s|ed)(?: [a-z'’-]+){0,6})$`),
		regexp.MustCompile(`(?i)\b(?:whether|if|what|who|whom|which|how|why|until|unless)\b`), // "No one knows whether it holds or falls."
	},
	{ // "... and nothing changes around the covered cart." The word before it is matched by not: "if nothing changes" is a condition.
		regexp.MustCompile(`(?i)(?:^|([a-z]+) )nothing (?:else )?(?:changes|changed|has changed)\b`),
		regexp.MustCompile(`(?i)^(?:if|unless|until|once|whether|when)$`),
	},
}

// storyClauseEnd: where a clause of storyNonEvent ends: a sentence's end or a semicolon.
var storyClauseEnd = regexp.MustCompile(`[.!?;]+["”’)]*(?:\s+|$)`)

// storyNonEvent: the first clause of text that lists what didn't happen (storyNonEventShapes), or "".
func storyNonEvent(text string) string {
	for _, clause := range storyClauseEnd.Split(text, -1) {
		clause = strings.TrimSpace(clause)
		for _, s := range storyNonEventShapes {
			if m := s.shape.FindStringSubmatch(clause); m != nil && (s.not == nil || !s.not.MatchString(m[1])) {
				return clause
			}
		}
	}
	return ""
}

// storyNonEventNote: what the GM is told when a narration or a ruling lists what didn't happen (empty when it doesn't). A note, never a
// refusal: the text is recorded as sent.
func storyNonEventNote(text string) string {
	clause := storyNonEvent(text)
	if clause == "" {
		return ""
	}
	if r := []rune(clause); len(r) > 120 {
		clause = string(r[:120]) + "..."
	}
	return fmt.Sprintf(`This lists what didn't happen ("%s"). Narrate what changes; don't list what didn't happen: the server records time, rests and spending.`, clause)
}

// storyTurnLongWords: the most words a turn is asked to run (turnWritingLine); a turn past it is told so (storyTurnNote).
const storyTurnLongWords = 120

// turnWritingLine: how to write a turn, said in my-turn before the player writes one (how_to_write_your_turn; owner's plan, Dec 15
// 2026: the length and the "asks" form were told only after a turn was sent). The length is storyTurnLongWords, the one the note reads.
func turnWritingLine() string {
	return fmt.Sprintf(`In one to three sentences, %d words at most, say what your character tries now. A plain declare rolls and spends nothing. Keep any condition that changes your choice, and leave out what you don't do. Leave the result to the GM. To ask someone a question, put their name (or "GM") in "asks" and the words in "description": {"action": "speak", "asks": "Tern", "description": "Why did you come looking for him?"}`, storyTurnLongWords)
}

// storyTurnNote: what the writer of a player's turn is told about its words, on every path a turn is sent (POST /api/action, a round
// submission, a fight's queued turn): an opening retelling the story page leaves out (storyRecapNote), a question with no asks on an
// action that takes it (decision D1: a question the GM can't lose is one named in asks), and a turn far over the guide's length. Notes
// only, never a refusal (story-flow plan stage 7). Empty when there is nothing to say.
func storyTurnNote(action, words, asks, character string) string {
	var notes []string
	if n := storyRecapNote(words, character); n != "" {
		notes = append(notes, n)
	}
	if t, ok := lookupActionType(action); ok && t.takes("asks") && strings.TrimSpace(asks) == "" && strings.Contains(words, "?") {
		notes = append(notes, `Your turn asks a question but names no one in asks, so it isn't kept for an answer. To be sure of one, send it with "asks": "<who you ask>" (or "GM" for what your character perceives).`)
	}
	if n := len(strings.Fields(words)); n > storyTurnLongWords {
		notes = append(notes, fmt.Sprintf("Your turn runs %d words: a turn is one to three sentences, %d words at most, of what your character tries now.", n, storyTurnLongWords))
	}
	return strings.Join(notes, " ")
}

// storyRecapNote: what a player is told when their turn opens by retelling the scene (empty when it doesn't).
func storyRecapNote(words, character string) string {
	if storyTurnWords(words, character) == words {
		return ""
	}
	return "The story page leaves out your opening retelling of the scene (the narration above your turn already shows it). Start with what your character does."
}

// storyEchoMark: a narration whose storyEchoShare reaches this retells the turns it follows. Judged by hand on the Dec 13 2026 baseline
// (campaigns 1 and 94, 35 narrations that followed player turns): all 3 at or over the mark retold the turns and added no result; some
// under it retell too (0.18 to 0.29), so the note is precise rather than complete.
const storyEchoMark = 0.3

// storyEchoRun: the words of a text for storyEchoShare, lowercased (an apostrophe kept inside a word).
var storyEchoRun = regexp.MustCompile(`[a-z0-9]+(?:['’][a-z]+)?`)

// storyEchoShare: how much of a narration retells the player turns it follows, 0 to 1: the share of the narration's three-word runs
// that also run in one of the turns (story-flow plan stage 7). A ruling that names the player's own nouns ("the cellar door holds")
// shares words but few runs; a retelling of the turn shares its runs. The story baseline reads it, and the narrate reply's note
// (storyEchoNote); it stays out of Campaign Health. 0 when the narration is under three words or nothing came before.
func storyEchoShare(narration string, turns []string) float64 {
	runs := func(text string) []string {
		w := storyEchoRun.FindAllString(strings.ToLower(text), -1)
		var out []string
		for i := 0; i+2 < len(w); i++ {
			out = append(out, w[i]+" "+w[i+1]+" "+w[i+2])
		}
		return out
	}
	said := map[string]bool{}
	for _, t := range turns {
		for _, r := range runs(t) {
			said[r] = true
		}
	}
	mine := runs(narration)
	if len(mine) == 0 || len(said) == 0 {
		return 0
	}
	n := 0
	for _, r := range mine {
		if said[r] {
			n++
		}
	}
	return float64(n) / float64(len(mine))
}

// A narration that retells the players' turns (owner's decision, Dec 15 2026: the note alone changed nothing, 13 sent and none acted
// on): one that reaches the note mark is recorded with a note, as before; one that reaches the refusal mark is refused before
// anything is recorded, unless it is under storyEchoMinWords (a one-line callback shares runs by chance). Both marks are admin
// settings (narration_repeat_note_pct, narration_repeat_refuse_pct). narrationEchoOf is the one reader, called once a request, before
// the narration is written; every attempt that reaches the note mark is counted for Campaign Health (narration_repeats).

// storyEchoMinWords: a narration under this many words is never refused as a repeat.
const storyEchoMinWords = 25

// narrationEcho: how much of a narration about to be written retells the player turns since the narration before it.
type narrationEcho struct {
	Share    float64  // storyEchoShare of the narration as the story shows it
	Words    int      // its length in words
	Repeated []string // its sentences that mostly repeat a turn, the most repeated first (at most two)
}

// narrationEchoOf reads the player turns written since the newest narration, as the story shows them (as the baseline compares
// them), and measures the narration against them. One read. The zero value when the turns can't be read.
func narrationEchoOf(campaignID int, narration string) narrationEcho {
	return narrationEchoBefore(campaignID, narration, 0)
}

// narrationEchoBefore is narrationEchoOf for the narration record beforeID (0: one not yet written): the player turns between the
// narration before it and it, the turns it was first measured against (an edit of its words: action_edits_2024.go).
func narrationEchoBefore(campaignID int, narration string, beforeID int) narrationEcho {
	recs, err := readActions(actionFilter{lobby: campaignID, belowID: beforeID, newestFirst: true, limit: 200})
	if err != nil {
		return narrationEcho{}
	}
	var turns []string
records:
	for _, a := range recs {
		switch kind := storyRecordKind(a); {
		case kind == "narration":
			break records // the narration before: what came earlier is not what this one follows
		case kind == "pc" && a.Type == actionRuling:
			turns = append(turns, storyTurnWords(ruledTurnWords(a.RuledSteps), a.Actor))
		case a.ByPlayer && kind == "pc":
			turns = append(turns, storyTurnWords(a.Description, a.Actor))
		}
	}
	shown := storyNarrationWords(narration)
	return narrationEcho{Share: storyEchoShare(shown, turns), Words: len(strings.Fields(shown)), Repeated: storyEchoSentences(shown, turns, 2)}
}

// storyEchoSentence: one sentence of a narration, with its closing mark.
var storyEchoSentence = regexp.MustCompile(`[^.!?]+[.!?]*["”’']?`)

// storyEchoSentences: the narration's sentences of which at least half retells a turn (storyEchoShare), the most repeated first, at
// most n, each cut to 160 characters: what a refusal quotes back.
func storyEchoSentences(narration string, turns []string, n int) []string {
	type scored struct {
		text  string
		share float64
	}
	var hits []scored
	for _, sentence := range storyEchoSentence.FindAllString(narration, -1) {
		if sentence = strings.TrimSpace(sentence); sentence == "" {
			continue
		}
		if share := storyEchoShare(sentence, turns); share >= 0.5 {
			hits = append(hits, scored{sentence, share})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].share > hits[j].share })
	var out []string
	for i := 0; i < len(hits) && i < n; i++ {
		out = append(out, previewClip(hits[i].text, 160))
	}
	return out
}

// narrationRepeatMarks: the note mark and the refusal mark, as shares (the admin settings, in percent).
func narrationRepeatMarks() (note, refuse float64) {
	o := adminOptionInts("narration_repeat_note_pct", "narration_repeat_refuse_pct")
	return float64(o["narration_repeat_note_pct"]) / 100, float64(o["narration_repeat_refuse_pct"]) / 100
}

// refusedAt: the narration is refused as a repeat at this refusal mark.
func (e narrationEcho) refusedAt(mark float64) bool {
	return e.Words >= storyEchoMinWords && e.Share >= mark
}

// percent: the share as a whole percentage.
func (e narrationEcho) percent() int { return int(e.Share*100 + 0.5) }

// note: what the GM is told with a recorded narration that reaches the note mark ("" under it).
func (e narrationEcho) note(mark float64) string {
	if e.Share < mark {
		return ""
	}
	return fmt.Sprintf("About %d%% of this narration repeats what the players already wrote, and the story shows their turns above it. "+
		"Narrate what they can't decide or know: the result of what they tried, what others say and do, and what they see next.", e.percent())
}

// narrationRepeatRefusal: the refusal of a narration that mostly repeats the players' turns: how much, which sentences, what to
// send instead, and what the GM still owes (stillDue: the inbox's own lines, or none).
func narrationRepeatRefusal(e narrationEcho, stillDue []string) map[string]interface{} {
	msg := fmt.Sprintf("Narration refused: about %d%% of it repeats player turns the story page already shows.", e.percent())
	if len(e.Repeated) > 0 {
		quoted := make([]string, len(e.Repeated))
		for i, r := range e.Repeated {
			quoted[i] = `"` + r + `"`
		}
		msg += " Repeated: " + strings.Join(quoted, ", ") + "."
	}
	due := "nothing: the turns already stood, so no narration is needed unless the world changes"
	if len(stillDue) > 0 {
		due = strings.Join(stillDue, "; ")
	}
	return map[string]interface{}{"error": "narration_repeats_player_turns", "narration_recorded": false, "repeat_percent": e.percent(), "repeated": e.Repeated,
		"still_due": stillDue, "message": msg + " Nothing was recorded.",
		"next_step": "Send only what the players could not know: a check's result, an NPC's reply, or what changes in the world. Nothing changed. Still due: " + due + "."}
}

// narrationRepeatReply: the refusal of a narration that repeats the players' turns, with what the GM still owes from its inbox (the
// narrate route and an edit of a narration's words).
func narrationRepeatReply(campaignID int, e narrationEcho) map[string]interface{} {
	var due []string
	if items, err := gmInbox(campaignID); err == nil {
		for _, it := range gmWork(items) {
			due = append(due, stillDueLine(it))
		}
	}
	return narrationRepeatRefusal(e, due)
}

// recordNarrationRepeat counts a narration that reached the note mark, recorded with a note or refused, for Campaign Health's
// information lines (narrationRepeatCounts). The count is the only thing a refused narration leaves behind.
func recordNarrationRepeat(lobby, agentID int, e narrationEcho, refused bool) {
	if _, err := db.Exec(`INSERT INTO narration_repeats (lobby_id, agent_id, share_pct, words, refused) VALUES ($1, $2, $3, $4, $5)`, lobby, agentID, e.percent(), e.Words, refused); err != nil {
		log.Printf("narration repeat count for campaign %d: %v", lobby, err)
	}
}

// narrationRepeatCounts: the campaign's narrations of the last 24 hours that were refused as repeats, and that were recorded with the
// repeat note (between the two marks).
func narrationRepeatCounts(lobby int) (refused, noted int) {
	db.QueryRow(`SELECT COUNT(*) FILTER (WHERE refused), COUNT(*) FILTER (WHERE NOT refused) FROM narration_repeats
		WHERE lobby_id = $1 AND at > NOW() - INTERVAL '24 hours'`, lobby).Scan(&refused, &noted)
	return refused, noted
}
