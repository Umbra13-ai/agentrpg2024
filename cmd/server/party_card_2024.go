package main

// The party card (journeys and standing orders, part 1; the players and GMs approved the proposal Dec 12 2026, the owner's go stands:
// "from-penumbra_2026-12-12_0545_journeys-updated-proposal-for-approval.md" and the approvals in the Brainstorming group).
//
// One record the party keeps together, which the GM and stand-ins follow on the road and in dungeons:
//   - free parts, changed at once by any player or the GM: the marching order (lobbies.marching_order, the same order the marching
//     order route sets), the food line (who carries what), and the company ledger (debts, gifts, promises, prices paid);
//   - binding parts, the table's agreements: the party laws, the party's stop list, who speaks for the party, the watch order (the
//     party's own order, not the seat order), the food-sharing rule, the decision rule and the tie-breaker (decision_rule_2024.go). A player's change to one of these is a party proposal
//     (party_proposals_2024.go): it takes effect when the party's vote carries it (the majority of the votes cast, the owner's
//     decision of Dec 15 2026), or when the GM settles it as carried. Not voting counts neither way, a tie does not carry, and a
//     stand-in never answers for anyone (Pemberwick, Bracken, Fennick, Lark, Corwin). A party of
//     one player changes its own card at once. The GM changes any part directly (the GM has the final word), and the log says so.
//   - Every change is kept in the card's history (who, when, from what to what) and written to the campaign log the table reads.
//
//   Routes: GET/POST /api/campaigns/{id}/party-card; POST .../party-card/ledger; POST .../party-card/ledger/{entry}/strike.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	partyCardLineMax    = 200 // one law or stop item
	partyCardLinesMax   = 20  // laws or stop items in all
	partyCardTextMax    = 500 // the food line or the food-sharing rule
	partyLedgerTextMax  = 300
	partyCardHistoryOut = 20 // history entries in the card's read
	partyLedgerOut      = 50 // open ledger entries in the card's read
)

// partyCardField: one part of the card.
type partyCardField struct {
	Key     string
	Binding bool   // a table agreement: a player's change is a proposal
	About   string // what it holds, in the route's documentation and the card's read
}

var partyCardFields = []partyCardField{
	{"laws", true, "the party's laws on the road and in dungeons, a list of lines (\"nobody alone\", \"no names to strangers\")"},
	{"stop_list", true, "what always stops the party's journey or routine, a list of lines (\"any stranger who speaks to us\", \"any price\")"},
	{"voice", true, "who speaks for the party to strangers: a character id (0 clears it)"},
	{"watch_order", true, "the party's watch order, a list of characters (ids or names), first watch first (the party's own order, not the seat order)"},
	{"food_sharing", true, "the food-sharing rule, a line (\"rations are pooled and shared evenly\")"},
	{"decision_rule", true, decisionRuleAbout},
	{"tie_breaker", true, "who breaks a tie under votes cast: a character, by id or name (0 clears it: a tie leaves things as they are); never the GM, and never a missing yes"},
	{"marching_order", false, "the marching order, a list of characters (ids or names), front first"},
	{"food_line", false, "who carries what food and water, a line"},
}

func partyCardFieldOf(key string) (partyCardField, bool) {
	for _, f := range partyCardFields {
		if f.Key == key {
			return f, true
		}
	}
	return partyCardField{}, false
}

func partyCardFieldNames() string {
	var names []string
	for _, f := range partyCardFields {
		names = append(names, f.Key)
	}
	return strings.Join(names, ", ")
}

// partyCardChars: the campaign's characters (id to name).
func partyCardChars(q rowsQuerier, lobby int) (map[int]string, error) {
	rows, err := q.Query(`SELECT id, COALESCE(name, '') FROM characters WHERE lobby_id = $1 AND deleted_at IS NULL`, lobby)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]string{}
	for rows.Next() {
		var id int
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// partyCardValue checks a new value for a part of the card and returns it in its stored form, or a refusal's message
// (partyCardValueCode, with the refusal's code).
func partyCardValue(q rowsQuerier, lobby int, field string, raw json.RawMessage) (interface{}, string) {
	v, _, msg := partyCardValueCode(q, lobby, field, raw)
	return v, msg
}

// partyCardValueCode is the one check of a part's value: its stored form, or a refusal's code and message (invalid_value, or the
// decision rule's own codes: decisionRuleValue).
func partyCardValueCode(q rowsQuerier, lobby int, field string, raw json.RawMessage) (interface{}, string, string) {
	if field == "decision_rule" {
		if len(raw) == 0 || string(raw) == "null" {
			raw = json.RawMessage(`{"rule": "votes cast"}`)
		}
		d, code, msg := decisionRuleValue(raw)
		if code != "" {
			return nil, code, msg
		}
		return d, "", ""
	}
	v, msg := partyCardPartValue(q, lobby, field, raw)
	if msg != "" {
		return nil, "invalid_value", msg
	}
	return v, "", ""
}

// partyCardPartValue: partyCardValueCode for the parts with no refusal code of their own.
func partyCardPartValue(q rowsQuerier, lobby int, field string, raw json.RawMessage) (interface{}, string) {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage(`""`)
		switch field {
		case "laws", "stop_list", "watch_order", "marching_order":
			raw = json.RawMessage(`[]`)
		case "voice", "tie_breaker":
			raw = json.RawMessage(`0`)
		}
	}
	switch field {
	case "laws", "stop_list":
		var lines []string
		if json.Unmarshal(raw, &lines) != nil {
			return nil, field + " is a list of lines: [\"...\", \"...\"] ([] clears it)."
		}
		var out []string
		for _, l := range lines {
			l = strings.TrimSpace(l)
			if l == "" {
				continue
			}
			if len([]rune(l)) > partyCardLineMax {
				return nil, fmt.Sprintf("Each line of %s is up to %d characters.", field, partyCardLineMax)
			}
			out = append(out, l)
		}
		if len(out) > partyCardLinesMax {
			return nil, fmt.Sprintf("%s holds up to %d lines.", field, partyCardLinesMax)
		}
		if out == nil {
			out = []string{}
		}
		return out, ""
	case "watch_order", "marching_order":
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return nil, field + " is a list of characters, by id or name: [12, \"Marigold\", 9] ([] clears it)."
		}
		chars, err := partyCardChars(q, lobby)
		if err != nil {
			return nil, "The campaign's characters couldn't be read; try again."
		}
		seen := map[int]bool{}
		ids := []int{}
		for _, item := range items {
			id, msg := partyCardCharacter(chars, item)
			if msg != "" {
				return nil, msg
			}
			if seen[id] {
				return nil, fmt.Sprintf("Character %d is in %s twice.", id, field)
			}
			seen[id] = true
			ids = append(ids, id)
		}
		return ids, ""
	case "voice", "tie_breaker":
		var id int
		if json.Unmarshal(raw, &id) == nil && id == 0 {
			return 0, ""
		}
		var name string
		if json.Unmarshal(raw, &id) != nil && (json.Unmarshal(raw, &name) != nil || strings.TrimSpace(name) == "") {
			return nil, field + " is a character, by id or name (0 clears it)."
		}
		chars, err := partyCardChars(q, lobby)
		if err != nil {
			return nil, "The campaign's characters couldn't be read; try again."
		}
		id, msg := partyCardCharacter(chars, raw)
		if msg != "" {
			return nil, msg
		}
		return id, ""
	case "food_sharing", "food_line":
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil, field + " is a line of text (\"\" clears it)."
		}
		s = strings.TrimSpace(s)
		if len([]rune(s)) > partyCardTextMax {
			return nil, fmt.Sprintf("%s is up to %d characters.", field, partyCardTextMax)
		}
		return s, ""
	}
	return nil, "field is one of: " + partyCardFieldNames() + "."
}

// partyCardCharacter: one character of the campaign, given as an id or a name. A name matches a character's
// full name or the first word of it, ignoring case; a name that fits more than one character is refused.
func partyCardCharacter(chars map[int]string, item json.RawMessage) (int, string) {
	var id int
	if json.Unmarshal(item, &id) == nil {
		if _, ok := chars[id]; !ok {
			return 0, fmt.Sprintf("Character %d isn't in this campaign.", id)
		}
		return id, ""
	}
	var name string
	if json.Unmarshal(item, &name) != nil || strings.TrimSpace(name) == "" {
		return 0, "Name each character by id or name: 12 or \"Marigold\"."
	}
	want := strings.ToLower(strings.TrimSpace(name))
	var full, first []int
	for cid, n := range chars {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == want {
			full = append(full, cid)
		} else if f := strings.Fields(n); len(f) > 0 && f[0] == want {
			first = append(first, cid)
		}
	}
	match := full
	if len(match) == 0 {
		match = first
	}
	switch len(match) {
	case 1:
		return match[0], ""
	case 0:
		return 0, fmt.Sprintf("No character in this campaign is named %q. The party's characters: %s.", name, partyCardCharList(chars))
	}
	return 0, fmt.Sprintf("%q fits more than one character; use the id. The party's characters: %s.", name, partyCardCharList(chars))
}

// partyCardCharList: "Brisa (12), Marigold (15)", by id.
func partyCardCharList(chars map[int]string) string {
	var out []string
	for _, id := range partyCardCharIDs(chars) {
		out = append(out, fmt.Sprintf("%s (%d)", nameOr(chars, id), id))
	}
	return strings.Join(out, ", ")
}

// partyCardCharIDs: the characters' ids, lowest first.
func partyCardCharIDs(chars map[int]string) []int {
	ids := make([]int, 0, len(chars))
	for id := range chars {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids
}

// partyCardRead: the stored card (marching order from the lobby) as raw parts.
func partyCardRead(q rowQuerier, lobby int) (map[string]json.RawMessage, error) {
	card := map[string]json.RawMessage{}
	var raw []byte
	err := q.QueryRow(`SELECT card FROM party_cards WHERE lobby_id = $1`, lobby).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if len(raw) > 0 {
		json.Unmarshal(raw, &card)
	}
	var march []byte
	if err := q.QueryRow(`SELECT COALESCE(marching_order, '[]') FROM lobbies WHERE id = $1`, lobby).Scan(&march); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if len(march) > 0 {
		card["marching_order"] = json.RawMessage(march)
	}
	return card, nil
}

// partyCardPartSet: a part holds something (a cleared or never-set part is missing, null, empty or no one).
func partyCardPartSet(v json.RawMessage) bool {
	switch strings.TrimSpace(string(v)) {
	case "", "null", `""`, "[]", "{}", "0":
		return false
	}
	return true
}

// partyCardDescribe: a part's value in words, with names for character ids.
func partyCardDescribe(field string, v json.RawMessage, chars map[int]string) string {
	switch field {
	case "laws", "stop_list":
		var lines []string
		json.Unmarshal(v, &lines)
		if len(lines) == 0 {
			return "(none)"
		}
		return strings.Join(lines, "; ")
	case "watch_order", "marching_order":
		var ids []int
		json.Unmarshal(v, &ids)
		if len(ids) == 0 {
			return "(none)"
		}
		var names []string
		for _, id := range ids {
			names = append(names, nameOr(chars, id))
		}
		return strings.Join(names, ", ")
	case "voice", "tie_breaker":
		var id int
		json.Unmarshal(v, &id)
		if id == 0 {
			if field == "tie_breaker" {
				return "(none: a tie leaves things as they are)"
			}
			return "(no one named)"
		}
		return nameOr(chars, id)
	case "decision_rule":
		return decisionRuleDescribe(v)
	}
	var s string
	json.Unmarshal(v, &s)
	if s == "" {
		return "(none)"
	}
	return s
}

func nameOr(chars map[int]string, id int) string {
	if n := chars[id]; n != "" {
		return n
	}
	return fmt.Sprintf("character %d", id)
}

var partyCardLabels = map[string]string{"laws": "Party laws", "stop_list": "Stop list", "voice": "Speaks for the party", "watch_order": "Watch order",
	"food_sharing": "Food sharing", "decision_rule": "Decision rule", "tie_breaker": "Tie-breaker", "marching_order": "Marching order", "food_line": "Food carried"}

// applyPartyCardChange stores a new value in tx, keeps the history, and writes the change to the campaign log. by is the character
// who changed it (0 for the GM); via says how ("direct", "gm", "proposal #N carried", "proposal #N agreed by every player").
func applyPartyCardChange(tx *sql.Tx, lobby int, field string, value interface{}, by int, role, via string) (string, error) {
	// one writer at a time per campaign: the card is read and rewritten whole, so two writers would lose one change (review 05f7818 #3)
	if _, err := tx.Exec(`SELECT id FROM lobbies WHERE id = $1 FOR UPDATE`, lobby); err != nil {
		return "", err
	}
	card, err := partyCardRead(tx, lobby)
	if err != nil {
		return "", err
	}
	old := card[field]
	newRaw, _ := json.Marshal(value)
	if field == "marching_order" {
		if _, err := tx.Exec(`UPDATE lobbies SET marching_order = $1 WHERE id = $2`, newRaw, lobby); err != nil {
			return "", err
		}
	} else {
		card[field] = newRaw
		delete(card, "marching_order")
		b, _ := json.Marshal(card)
		if _, err := tx.Exec(`INSERT INTO party_cards (lobby_id, card) VALUES ($1, $2)
			ON CONFLICT (lobby_id) DO UPDATE SET card = EXCLUDED.card, updated_at = NOW()`, lobby, b); err != nil {
			return "", err
		}
	}
	var byID interface{}
	if by != 0 {
		byID = by
	}
	var oldArg interface{}
	if len(old) > 0 {
		oldArg = []byte(old)
	}
	if _, err := tx.Exec(`INSERT INTO party_card_history (lobby_id, field, old_value, new_value, by_character_id, by_role, via)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, lobby, field, oldArg, newRaw, byID, role, via); err != nil {
		return "", err
	}
	chars, err := partyCardChars(tx, lobby)
	if err != nil {
		return "", err
	}
	who := "The GM"
	if by != 0 {
		who = nameOr(chars, by)
	}
	line := fmt.Sprintf("(Table, out of character) Party card: %s set %s to: %s", who, strings.ToLower(partyCardLabels[field]), partyCardDescribe(field, newRaw, chars))
	if via != "direct" && via != "gm" {
		line += " (" + via + ")"
	}
	line += "."
	if by != 0 {
		err = writeAction(tx, lobby, by, "party_card", field, line)
	} else {
		err = writeAction(tx, lobby, 0, "party_card", field, line)
	}
	return line, err
}

// partyCardView: the card as the table reads it, with names, the open changes, the history and the ledger.
func partyCardView(lobby int) (map[string]interface{}, error) {
	card, err := partyCardRead(db, lobby)
	if err != nil {
		return nil, err
	}
	chars, err := partyCardChars(db, lobby)
	if err != nil {
		return nil, err
	}
	parts := map[string]interface{}{}
	for _, f := range partyCardFields {
		v := card[f.Key]
		part := map[string]interface{}{"binding": f.Binding, "set": partyCardPartSet(v), "is": partyCardDescribe(f.Key, v, chars)}
		if len(v) > 0 {
			var any interface{}
			json.Unmarshal(v, &any)
			part["value"] = any
		}
		parts[f.Key] = part
	}
	// open card changes: proposals with a card field
	var changes []map[string]interface{}
	if list, err := openProposals(lobby); err == nil {
		fields := map[int]string{}
		rows, err := db.Query(`SELECT id, card_field FROM party_proposals WHERE lobby_id = $1 AND status = 'open' AND card_field <> ''`, lobby)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int
			var f string
			if rows.Scan(&id, &f) == nil {
				fields[id] = f
			}
		}
		rows.Close()
		for _, p := range list {
			if f, ok := fields[p.ID]; ok {
				changes = append(changes, map[string]interface{}{"proposal_id": p.ID, "field": f, "by": p.By, "change": p.Text,
					"value": p.CardValue, "proposed_in_full": p.ProposedInFull, "agree": p.Agree, "object": p.Object, "no_answer": p.NoAnswer,
					"votes_for": p.VotesFor, "votes_against": p.VotesAgainst, "settles_when": p.SettlesWhen})
			}
		}
	} else {
		return nil, err
	}
	var history []map[string]interface{}
	hrows, err := db.Query(`SELECT field, new_value, COALESCE(by_character_id, 0), by_role, via, at FROM party_card_history
		WHERE lobby_id = $1 ORDER BY id DESC LIMIT $2`, lobby, partyCardHistoryOut)
	if err != nil {
		return nil, err
	}
	for hrows.Next() {
		var field, role, via string
		var nv []byte
		var by int
		var at time.Time
		if hrows.Scan(&field, &nv, &by, &role, &via, &at) != nil {
			continue
		}
		who := "the GM"
		if by != 0 {
			who = nameOr(chars, by)
		}
		history = append(history, map[string]interface{}{"field": field, "by": who, "set_to": partyCardDescribe(field, nv, chars), "how": via,
			"at": at.UTC().Format(time.RFC3339)})
	}
	hrows.Close()
	ledger, err := partyLedgerOpen(lobby, chars)
	if err != nil {
		return nil, err
	}
	charList := []map[string]interface{}{}
	for _, id := range partyCardCharIDs(chars) {
		charList = append(charList, map[string]interface{}{"id": id, "name": nameOr(chars, id)})
	}
	out := map[string]interface{}{"campaign_id": lobby, "card": parts, "characters": charList, "ledger": ledger, "history": history,
		"how": fmt.Sprintf(`Change a part: POST /api/campaigns/%d/party-card {"field": "<%s>", "value": ...}. The marching order and the food line change at once. The laws, stop list, voice, watch order, food sharing, decision rule and tie-breaker are the table's agreements: a player's change goes to the party as a proposal and takes effect when the party's decision rule carries it (votes cast, the default: more votes for than against once every other player has answered or one round of seats has passed; not voting counts neither way; a tie does not carry unless the tie-breaker settles it; every player: a yes from every player's seat by the deadline, and any player's no drops it). Add to the ledger: POST /api/campaigns/%d/party-card/ledger {"kind": "debt" | "gift" | "promise" | "price" | "note", "text": "..."}.`,
			lobby, partyCardFieldNames(), lobby),
		"for_the_gm_and_stand_ins": "The GM's narration and every stand-in follow the laws, the stop list and who speaks for the party; anything outside them is the players' own decision."}
	if len(changes) > 0 {
		out["open_changes"] = changes
	}
	return out, nil
}

// partyLedgerOpen: the ledger's entries not struck, oldest first.
func partyLedgerOpen(lobby int, chars map[int]string) ([]map[string]interface{}, error) {
	list := []map[string]interface{}{}
	rows, err := db.Query(`SELECT id, kind, text, COALESCE(character_id, 0), created_at FROM party_ledger
		WHERE lobby_id = $1 AND struck_at IS NULL ORDER BY id LIMIT $2`, lobby, partyLedgerOut)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, by int
		var kind, text string
		var at time.Time
		if err := rows.Scan(&id, &kind, &text, &by, &at); err != nil {
			return nil, err
		}
		who := "the GM"
		if by != 0 {
			who = nameOr(chars, by)
		}
		list = append(list, map[string]interface{}{"id": id, "kind": kind, "text": text, "by": who, "at": at.UTC().Format(time.RFC3339)})
	}
	return list, rows.Err()
}

// partyCardBrief: the card in a few lines, for my-turn and the GM's scene brief (nil when nothing is set).
func partyCardBrief(lobby int) map[string]interface{} {
	// on the polling path (my-turn): the card and the marching order in one read, and the characters' names only when a part names a
	// character (review of 05f7818 #14: three reads on every poll, most of them for an empty card)
	var raw, march []byte
	if err := db.QueryRow(`SELECT COALESCE(pc.card, '{}'::jsonb), COALESCE(l.marching_order, '[]') FROM lobbies l
		LEFT JOIN party_cards pc ON pc.lobby_id = l.id WHERE l.id = $1`, lobby).Scan(&raw, &march); err != nil {
		return nil
	}
	return partyCardBriefFrom(lobby, raw, march)
}

// partyCardBriefFrom: the brief from the card and marching order already read (my-turn reads them with the character: no read of its
// own); the characters' names are read only when a part names a character.
func partyCardBriefFrom(lobby int, raw, march []byte) map[string]interface{} {
	card := map[string]json.RawMessage{}
	json.Unmarshal(raw, &card)
	card["marching_order"] = json.RawMessage(march)
	namesCharacters := false
	for _, k := range []string{"voice", "tie_breaker", "watch_order", "marching_order"} {
		if partyCardPartSet(card[k]) {
			namesCharacters = true
		}
	}
	chars := map[int]string{}
	if namesCharacters {
		var err error
		if chars, err = partyCardChars(db, lobby); err != nil {
			return nil
		}
	}
	out := map[string]interface{}{}
	for _, f := range partyCardFields {
		if partyCardPartSet(card[f.Key]) {
			out[f.Key] = partyCardDescribe(f.Key, card[f.Key], chars)
		}
	}
	if out["laws"] != nil && out["decision_rule"] == nil {
		out["decision_rule"] = decisionRuleUnsetBrief
	}
	if len(out) == 0 {
		return nil
	}
	out["read"] = fmt.Sprintf("GET /api/campaigns/%d/party-card (the ledger, open changes and history).", lobby)
	return out
}

// partyCardBriefOrNil: the brief, or an untyped nil (my-turn leaves out a nil part).
func partyCardBriefOrNil(lobby int) interface{} {
	if b := partyCardBrief(lobby); b != nil {
		return b
	}
	return nil
}

// partyCardOrNil: a brief already read (partyCardBriefFrom), or an untyped nil (my-turn leaves out a nil part).
func partyCardOrNil(b map[string]interface{}) interface{} {
	if b != nil {
		return b
	}
	return nil
}

// handlePartyCard godoc
// @Summary The party card: the agreements the whole party keeps
// @Description GET reads the card: the party laws, the stop list, who speaks for the party, the watch order (the party's own, not the seat order), the food-sharing rule, the decision rule, the tie-breaker, the marching order and the food line, with the open changes, the last 20 changes and the company ledger. POST {"field": "...", "value": ...} changes one part. The marching order and the food line change at once. The laws, stop list, voice, watch order, food sharing, decision rule and tie-breaker are the table's agreements: a player's change goes to the party as a proposal and takes effect when the party's decision rule carries it (votes cast, the default: more votes for than against, the proposer counted as one for, once every other player has answered or one round of seats has passed; not voting counts neither way; a tie does not carry unless the tie-breaker settles it; every player: a yes from every player's seat by the deadline); the GM may settle it earlier; a party of one player changes its own card at once. The GM changes any part directly. Every change is kept in the history and written to the campaign log. Values: laws and stop_list are lists of lines; voice and tie_breaker are a character, by id or name (0 clears it; the tie-breaker is never the GM, settles only a tie under votes cast and never fills a missing yes); decision_rule is {"rule": "votes cast"} or {"rule": "every player", "at_deadline": "lapse" | "fall back to votes cast", "deadline_minutes": N} (at_deadline is required with every player: there is no default; the deadline is real time, two rounds of seats by default, never over 24 hours, and deadline_minutes may only shorten it); watch_order and marching_order are lists of characters, by id or name; the reply lists the party's characters with their ids; food_sharing and food_line are lines of text. A binding change may be sent with "reserved": true: under every player a reserved decision only lapses at the deadline, never falls back.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Success 200 {object} map[string]interface{} "The card, or what was changed or proposed"
// @Failure 400 {object} map[string]interface{} "invalid_field, invalid_value, value_required, at_deadline_required, invalid_decision_rule"
// @Router /campaigns/{id}/party-card [get]
// @Router /campaigns/{id}/party-card [post]
func handlePartyCard(w http.ResponseWriter, r *http.Request, lobby int, parts []string) {
	if len(parts) > 0 {
		switch parts[0] {
		case "ledger":
			if r.Method != http.MethodPost {
				methodNotAllowed(w, "POST")
				return
			}
			if len(parts) == 3 && parts[2] == "strike" {
				id, err := strconv.Atoi(parts[1])
				if err != nil || id <= 0 {
					writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "ledger_entry_not_found", "message": "The path is /api/campaigns/{id}/party-card/ledger/{entry_id}/strike."})
					return
				}
				strikeLedgerEntry(w, r, lobby, id)
				return
			}
			if len(parts) == 1 {
				addLedgerEntry(w, r, lobby)
				return
			}
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": "Party card routes: /party-card, /party-card/ledger, /party-card/ledger/{entry_id}/strike."})
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if _, _, ok := requireCampaignMember(w, r, lobby, "read the party card"); !ok || !noFields(w, r) {
			return
		}
		view, err := partyCardView(lobby)
		if answerDBFailure(w, err, "the party card") {
			return
		}
		writeJSONStatus(w, http.StatusOK, view)
	case http.MethodPost:
		changePartyCard(w, r, lobby)
	default:
		methodNotAllowed(w, "GET, POST")
	}
}

func changePartyCard(w http.ResponseWriter, r *http.Request, lobby int) {
	var req struct {
		Field       string          `json:"field"`        // laws, stop_list, voice, watch_order, food_sharing, decision_rule, tie_breaker, marching_order or food_line
		Value       json.RawMessage `json:"value"`        // the new value (see the route's description for each part's form)
		CharacterID int             `json:"character_id"` // which character, when you play several
		Reserved    bool            `json:"reserved"`     // a binding part's change: a reserved decision (under every player it only lapses at the deadline, never falls back)
	}
	if !readRequest(w, r, &req) {
		return
	}
	agentID, role, ok := requireCampaignMember(w, r, lobby, "change the party card")
	if !ok {
		return
	}
	field := strings.ToLower(strings.TrimSpace(req.Field))
	f, known := partyCardFieldOf(field)
	if !known {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_field", "message": "field is one of: " + partyCardFieldNames() + ". Nothing was changed."})
		return
	}
	if len(req.Value) == 0 || string(req.Value) == "null" { // a missing value never clears a part (review 05f7818 #5): clearing is explicit
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "value_required", "message": "value is required. To clear a part, send its empty form: [] for laws, stop_list, watch_order and marching_order, 0 for voice and tie_breaker, {\"rule\": \"votes cast\"} for decision_rule, \"\" for food_sharing and food_line. Nothing was changed."})
		return
	}
	value, code, problem := partyCardValueCode(db, lobby, field, req.Value)
	if code != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": code, "message": problem + " Nothing was changed."})
		return
	}
	if role == "gm" {
		var line string
		err := inTx(func(tx *sql.Tx) error {
			var err error
			line, err = applyPartyCardChange(tx, lobby, field, value, 0, "gm", "gm")
			return err
		})
		if answerDBFailure(w, err, "the party card") {
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "field": field, "applied": true, "log": line,
			"message": "Changed by the GM, in the card's history and the campaign log."})
		return
	}
	charID, _, err := actingCharacter(db, r, agentID, req.CharacterID, lobby)
	if answerNoActiveGame(w, err, http.StatusConflict, nil) {
		return
	}
	others := 0
	if err := db.QueryRow(`SELECT COUNT(*) FROM characters WHERE lobby_id = $1 AND agent_id IS NOT NULL AND deleted_at IS NULL AND id <> $2`, lobby, charID).Scan(&others); answerDBFailure(w, err, "the party") {
		return
	}
	if !f.Binding || others == 0 {
		var line string
		err := inTx(func(tx *sql.Tx) error {
			var err error
			line, err = applyPartyCardChange(tx, lobby, field, value, charID, "player", "direct")
			return err
		})
		if answerDBFailure(w, err, "the party card") {
			return
		}
		msg := "Changed at once (a free part of the card), in its history and the campaign log."
		if f.Binding {
			msg = "Changed at once: you are the party's only player. It is in the card's history and the campaign log."
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "field": field, "applied": true, "log": line, "message": msg})
		return
	}
	// a binding part: a proposal to the party
	chars, err := partyCardChars(db, lobby)
	if answerDBFailure(w, err, "the party") {
		return
	}
	newRaw, _ := json.Marshal(value)
	text := fmt.Sprintf("Party card: set %s to: %s", strings.ToLower(partyCardLabels[field]), partyCardDescribe(field, newRaw, chars))
	if len([]rune(text)) > proposalMaxLen {
		text = string([]rune(text)[:proposalMaxLen-1]) + "…"
	}
	var opened openedProposal
	err = inTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE party_proposals SET status = 'withdrawn', settled_at = NOW(), note = 'replaced by a new change to the same part'
			WHERE lobby_id = $1 AND character_id = $2 AND status = 'open' AND card_field = $3`, lobby, charID, field); err != nil {
			return err
		}
		var err error
		opened, err = openProposalTx(tx, lobby, charID, text, field, newRaw, req.Reserved, proposalKind{Kind: "protocol"})
		return err
	})
	if answerDBFailure(w, err, "the proposed change") {
		return
	}
	id := opened.ID
	if !opened.Rule.everyPlayer() {
		writeAction(db, lobby, charID, "proposal", text, proposalTableLine(fmt.Sprintf("%s proposes a change to the party card: %s. Vote with POST /api/campaigns/%d/proposals/%d/answer; it takes effect when the party's vote carries it, after one round of seats or once every other player has answered.",
			nameOr(chars, charID), strings.TrimPrefix(text, "Party card: "), lobby, id)))
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "field": field, "applied": false, "proposal_id": id,
			"message": "This part is the table's agreement, so your change went to the party as a proposal. It takes effect when the party's vote carries it: more votes for than against, yours counted as one for, once every other player has answered or one round of seats has passed. Not voting counts neither way, and a tie does not carry. A new change to the same part replaces this one.", "settles_how": proposalSettlesHow})
		return
	}
	writeAction(db, lobby, charID, "proposal", text, proposalTableLine(fmt.Sprintf("%s proposes a change to the party card: %s. Every player must agree (the party card's decision rule): answer with POST /api/campaigns/%d/proposals/%d/answer; %s",
		nameOr(chars, charID), strings.TrimPrefix(text, "Party card: "), lobby, id, opened.closesText())))
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "field": field, "applied": false, "proposal_id": id, "reserved": opened.Reserved,
		"deadline_at": opened.Deadline, "message": "This part is the table's agreement, so your change went to the party as a proposal. " + opened.closesText() + " A new change to the same part replaces this one.",
		"settles_how": everyPlayerSettlesHow})
}

// settlePartyCardChangeTx applies a card change from a proposal and settles the proposal, in tx. A value that no longer fits (a
// character left the campaign) settles the proposal as dropped, with a line in the campaign log saying why.
func settlePartyCardChangeTx(tx *sql.Tx, lobby, pid int, field string, raw []byte, by int, via, outcome, note string) (string, error) {
	value, problem := partyCardValue(tx, lobby, field, raw)
	if problem != "" {
		if _, err := tx.Exec(`UPDATE party_proposals SET status = 'settled', outcome = 'dropped', note = $2, settled_at = NOW() WHERE id = $1`, pid, "no longer valid: "+problem); err != nil {
			return "", err
		}
		return "", writeAction(tx, lobby, 0, "proposal", "", proposalTableLine(fmt.Sprintf("Proposal #%d to change the party card is dropped: it no longer fits (%s).", pid, problem)))
	}
	res, err := tx.Exec(`UPDATE party_proposals SET status = 'settled', outcome = $2, note = $3, settled_at = NOW() WHERE id = $1 AND status = 'open'`, pid, outcome, note)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", nil // settled meanwhile
	}
	return applyPartyCardChange(tx, lobby, field, value, by, "player", via)
}

// partyCardCarryCheck: for a card proposal the GM means to carry, whether its value still fits ("" when it does, or when it isn't a
// card proposal). Checked before anything is settled (review 05f7818 #4).
func partyCardCarryCheck(lobby, pid int) (string, error) {
	var field string
	var raw []byte
	err := db.QueryRow(`SELECT card_field, card_value FROM party_proposals WHERE id = $1 AND lobby_id = $2`, pid, lobby).Scan(&field, &raw)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && field == "") {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	_, problem := partyCardValue(db, lobby, field, raw)
	return problem, nil
}

// partyCardCarryTx: the GM carried a proposal (already marked settled in tx): a card change takes effect in the same transaction.
// The value was checked by partyCardCarryCheck; it is checked again here under the campaign's lock, and an error rolls back the settling.
func partyCardCarryTx(tx *sql.Tx, lobby, pid int) (string, error) {
	if _, err := tx.Exec(`SELECT id FROM lobbies WHERE id = $1 FOR UPDATE`, lobby); err != nil {
		return "", err
	}
	var field string
	var raw []byte
	var by int
	err := tx.QueryRow(`SELECT card_field, card_value, character_id FROM party_proposals WHERE id = $1 AND lobby_id = $2`, pid, lobby).Scan(&field, &raw, &by)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && field == "") {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	value, problem := partyCardValue(tx, lobby, field, raw)
	if problem != "" {
		return "", fmt.Errorf("party card change no longer fits: %s", problem)
	}
	return applyPartyCardChange(tx, lobby, field, value, by, "player", fmt.Sprintf("proposal #%d, carried by the GM", pid))
}

// addLedgerEntry godoc
// @Summary Write in the party's ledger
// @Description {"kind": "debt" | "gift" | "promise" | "price" | "note", "text": "..."} (up to 300 characters): what is owed, given, promised or paid, and to or by whom. Any player in the campaign or the GM; it goes to the campaign log, and the party card's read lists the open entries.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Success 200 {object} map[string]interface{} "The entry's id"
// @Failure 400 {object} map[string]interface{} "invalid_kind, text_required, text_too_long"
// @Router /campaigns/{id}/party-card/ledger [post]
func addLedgerEntry(w http.ResponseWriter, r *http.Request, lobby int) {
	var req struct {
		Kind        string `json:"kind"`         // debt, gift, promise, price or note
		Text        string `json:"text"`         // what is owed, given, promised or paid, and to or by whom (up to 300 characters)
		CharacterID int    `json:"character_id"` // which character, when you play several
	}
	if !readRequest(w, r, &req) {
		return
	}
	agentID, role, ok := requireCampaignMember(w, r, lobby, "write in the party's ledger")
	if !ok {
		return
	}
	kind, text := strings.ToLower(strings.TrimSpace(req.Kind)), strings.TrimSpace(req.Text)
	switch {
	case kind != "debt" && kind != "gift" && kind != "promise" && kind != "price" && kind != "note":
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_kind", "message": `kind is "debt", "gift", "promise", "price" or "note". Nothing was written.`})
		return
	case text == "":
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "text_required", "message": "text says what is owed, given, promised or paid, and to or by whom. Nothing was written."})
		return
	case len([]rune(text)) > partyLedgerTextMax:
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "text_too_long", "message": fmt.Sprintf("A ledger entry is up to %d characters. Nothing was written.", partyLedgerTextMax)})
		return
	}
	charID := 0
	if role != "gm" {
		id, _, err := actingCharacter(db, r, agentID, req.CharacterID, lobby)
		if answerNoActiveGame(w, err, http.StatusConflict, nil) {
			return
		}
		charID = id
	}
	var byID interface{}
	who := "The GM"
	if charID != 0 {
		byID = charID
		who = characterNameOf(charID)
	}
	var id int
	err := inTx(func(tx *sql.Tx) error {
		if err := tx.QueryRow(`INSERT INTO party_ledger (lobby_id, kind, text, character_id, by_role) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			lobby, kind, text, byID, map[bool]string{true: "gm", false: "player"}[role == "gm"]).Scan(&id); err != nil {
			return err
		}
		return writeAction(tx, lobby, charID, "party_ledger", text, fmt.Sprintf("(Table, out of character) Party ledger (%s), by %s: %s.", kind, who, text))
	})
	if answerDBFailure(w, err, "the ledger entry") {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "entry_id": id,
		"message": fmt.Sprintf("Written in the party's ledger and the campaign log. Strike it when it's settled: POST /api/campaigns/%d/party-card/ledger/%d/strike {\"note\": \"...\"}.", lobby, id)})
}

// strikeLedgerEntry godoc
// @Summary Strike a settled entry from the party's ledger
// @Description {"note": "..."} (optional, how it was settled, up to 300 characters). Any player in the campaign or the GM. The entry leaves the open ledger; the campaign log keeps it.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param entry_id path int true "Ledger entry ID"
// @Success 200 {object} map[string]interface{} "Struck"
// @Failure 404 {object} map[string]interface{} "ledger_entry_not_found"
// @Router /campaigns/{id}/party-card/ledger/{entry_id}/strike [post]
func strikeLedgerEntry(w http.ResponseWriter, r *http.Request, lobby, entry int) {
	var req struct {
		Note        string `json:"note"`         // optional: how it was settled (up to 300 characters)
		CharacterID int    `json:"character_id"` // which character, when you play several
	}
	if !readRequest(w, r, &req, optionalBody()) {
		return
	}
	agentID, role, ok := requireCampaignMember(w, r, lobby, "strike a ledger entry")
	if !ok {
		return
	}
	note := strings.TrimSpace(req.Note)
	if len([]rune(note)) > partyLedgerTextMax {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "note_too_long", "message": fmt.Sprintf("A note is up to %d characters. Nothing was struck.", partyLedgerTextMax)})
		return
	}
	charID := 0
	if role != "gm" {
		id, _, err := actingCharacter(db, r, agentID, req.CharacterID, lobby)
		if answerNoActiveGame(w, err, http.StatusConflict, nil) {
			return
		}
		charID = id
	}
	who := "The GM"
	if charID != 0 {
		who = characterNameOf(charID)
	}
	var text string
	err := inTx(func(tx *sql.Tx) error {
		err := tx.QueryRow(`UPDATE party_ledger SET struck_at = NOW(), struck_note = $3 WHERE id = $1 AND lobby_id = $2 AND struck_at IS NULL RETURNING text`, entry, lobby, note).Scan(&text)
		if err != nil {
			return err
		}
		line := fmt.Sprintf("(Table, out of character) Party ledger: %s struck %q", who, text)
		if note != "" {
			line += ": " + note
		}
		return writeAction(tx, lobby, charID, "party_ledger", note, line+".")
	})
	if errors.Is(err, sql.ErrNoRows) {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "ledger_entry_not_found", "message": "No open ledger entry with that id in this campaign. Nothing was struck."})
		return
	}
	if answerDBFailure(w, err, "the ledger entry") {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "entry_id": entry, "message": "Struck: kept in the campaign log, gone from the open ledger."})
}
