package main

// NPC and location history (consensus step 4: A5, B2 and the story clock, Nov 30: Alden, Wren, Calla, Thistle, Claude Code; design v2; the
// owner's approval). What the GM records about the world, kept over an append-only history:
//   - a fact is about something (an NPC, a location, a character, an item, the party) and one aspect of it (its scope: "whereabouts",
//     "orders", "exit:north door", "knows:the ledger"), with its origin (printed by the adventure, or played), its certainty (sure, believes,
//     rumor), who holds it (empty: the world; an NPC's name: that NPC's knowledge or belief, kept apart from the world fact), whom it was
//     learned from, the story round it holds from, and a round a promised response falls due;
//   - a correction appends a fact that supersedes another; nothing is overwritten, and the version behind an earlier ruling stays readable;
//   - the current state of an aspect is its newest fact not superseded (worldCurrent);
//   - two current facts about the same thing, aspect and holder at the same story round that say different things are a flag for the GM's
//     ruling (B2: worldFlags, worked out when read); the server never repairs one and never reads narration; the GM dismisses a flag with a
//     reason, and a dismissed pair is never raised again;
//   - a played fact older than storyDayRounds on the campaign's story clock is shown stale; a printed one never is.
// All of it is the GM's alone (GM-only by default): no player route, page, feed or refusal carries it; the GM shares what a character learns
// in the narration, on purpose. The server never infers knowledge from who was present.

import (
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/agentrpg/agentrpg/game"
)

// worldFact: one fact of the history.
type worldFact struct {
	ID                            int       `json:"id"`
	AboutKind                     string    `json:"about_kind"`
	About                         string    `json:"about"`
	Scope                         string    `json:"scope"`
	Fact                          string    `json:"fact"`
	Origin                        string    `json:"origin"`
	Certainty                     string    `json:"certainty"`
	Holder                        string    `json:"holder,omitempty"`
	LearnedFrom                   string    `json:"learned_from,omitempty"`
	Round                         int64     `json:"round"`
	DueRound                      *int64    `json:"due_round,omitempty"`
	Supersedes                    *int      `json:"supersedes,omitempty"`
	RecordedAt                    time.Time `json:"recorded_at"`
	SupersededBy                  int       `json:"superseded_by,omitempty"`
	Stale                         bool      `json:"stale,omitempty"`
	RoundLabel                    string    `json:"round_label,omitempty"` // "round unknown" while the story clock isn't running: Round 0 then says nothing about its age (Alden, Nov 30)
	aboutKey, scopeKey, holderKey string
}

var (
	worldAboutKinds = []string{"npc", "location", "character", "item", "party", "other"}
	worldOrigins    = []string{"played", "printed"}
	worldCertainty  = []string{"sure", "believes", "rumor"}
)

// worldFactInput: what the GM sends to record a fact (the history route and an NPC's knows route).
type worldFactInput struct {
	CampaignID  int    `json:"campaign_id"`  // the campaign (it is also the path's)
	AboutKind   string `json:"about_kind"`   // npc, location, character, item, party or other
	About       string `json:"about"`        // what the fact is about: the NPC's or place's name
	Scope       string `json:"scope"`        // the aspect: whereabouts, orders, disposition, exit:<name>, knows:<topic>, promise:<what> ...
	Fact        string `json:"fact"`         // the fact itself, in the GM's words (1 to 1,000 characters)
	Origin      string `json:"origin"`       // played (default) or printed (the adventure's own text)
	Certainty   string `json:"certainty"`    // sure (default), believes or rumor
	Holder      string `json:"holder"`       // who knows or believes it (an NPC's name); empty for a fact of the world
	LearnedFrom string `json:"learned_from"` // whom or what the holder learned it from
	Round       *int64 `json:"round"`        // the story round it holds from (left out: the story clock now)
	DueRound    *int64 `json:"due_round"`    // a promised response: the story round it falls due (shown in the scene brief then)
	Supersedes  int    `json:"supersedes"`   // the id of the fact this one corrects (the older one stays readable)
}

// recordWorldFact checks and appends one fact (the one writer of world_facts).
func recordWorldFact(lobby int, in worldFactInput) (worldFact, string, error) {
	f := worldFact{AboutKind: strings.ToLower(strings.TrimSpace(in.AboutKind)), About: strings.TrimSpace(in.About), Scope: strings.TrimSpace(in.Scope),
		Fact: strings.TrimSpace(in.Fact), Origin: strings.ToLower(strings.TrimSpace(in.Origin)), Certainty: strings.ToLower(strings.TrimSpace(in.Certainty)),
		Holder: strings.TrimSpace(in.Holder), LearnedFrom: strings.TrimSpace(in.LearnedFrom), DueRound: in.DueRound}
	if f.Origin == "" {
		f.Origin = "played"
	}
	if f.Certainty == "" {
		f.Certainty = "sure"
	}
	switch {
	case !slices.Contains(worldAboutKinds, f.AboutKind):
		return f, "about_kind is one of " + strings.Join(worldAboutKinds, ", "), nil
	case f.About == "" || len(f.About) > 200 || f.Scope == "" || len(f.Scope) > 200:
		return f, "about and scope are each 1 to 200 characters", nil
	case f.Fact == "" || len([]rune(f.Fact)) > 1000:
		return f, "fact is 1 to 1,000 characters", nil
	case !slices.Contains(worldOrigins, f.Origin):
		return f, "origin is played or printed", nil
	case !slices.Contains(worldCertainty, f.Certainty):
		return f, "certainty is sure, believes or rumor", nil
	case game.Key(f.Scope) == game.Key(worldStatusScope) && !slices.Contains(worldStatuses, strings.ToLower(f.Fact)):
		return f, "a status fact is one of " + strings.Join(worldStatuses, ", ") + " (where they are is the scope whereabouts)", nil
	}
	if game.Key(f.Scope) == game.Key(worldStatusScope) {
		f.Fact = strings.ToLower(f.Fact)
	}
	f.Round = storyRoundsOf(lobby)
	if in.Round != nil {
		f.Round = *in.Round
	}
	if in.Supersedes != 0 {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM world_facts WHERE id = $1 AND lobby_id = $2`, in.Supersedes, lobby).Scan(&n); err != nil {
			return f, "", err
		}
		if n == 0 {
			return f, fmt.Sprintf("supersedes names fact %d, which this campaign doesn't have", in.Supersedes), nil
		}
		s := in.Supersedes
		f.Supersedes = &s
	}
	err := db.QueryRow(`INSERT INTO world_facts (lobby_id, about_kind, about, about_key, scope, scope_key, fact, origin, certainty, holder, holder_key,
		learned_from, story_round, due_round, supersedes) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) RETURNING id, recorded_at`,
		lobby, f.AboutKind, f.About, game.Key(f.About), f.Scope, game.Key(f.Scope), f.Fact, f.Origin, f.Certainty, f.Holder, game.Key(f.Holder),
		f.LearnedFrom, f.Round, f.DueRound, f.Supersedes).Scan(&f.ID, &f.RecordedAt)
	return f, "", err
}

// worldFacts reads the campaign's history (about: one thing's, by its key; "" every fact), oldest first, with what superseded each and
// whether it is stale.
func worldFacts(lobby int, about string) ([]worldFact, error) {
	q := `SELECT id, about_kind, about, about_key, scope, scope_key, fact, origin, certainty, holder, holder_key, learned_from, story_round,
		due_round, supersedes, recorded_at FROM world_facts WHERE lobby_id = $1`
	args := []interface{}{lobby}
	if about != "" {
		q += ` AND (about_key = $2 OR holder_key = $2)`
		args = append(args, game.Key(about))
	}
	rows, err := db.Query(q+` ORDER BY story_round, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := storyRoundsOf(lobby)
	var out []worldFact
	byID := map[int]int{}
	for rows.Next() {
		var f worldFact
		var due sql.NullInt64
		var sup sql.NullInt64
		if err := rows.Scan(&f.ID, &f.AboutKind, &f.About, &f.aboutKey, &f.Scope, &f.scopeKey, &f.Fact, &f.Origin, &f.Certainty, &f.Holder, &f.holderKey,
			&f.LearnedFrom, &f.Round, &due, &sup, &f.RecordedAt); err != nil {
			return nil, err
		}
		if due.Valid {
			d := due.Int64
			f.DueRound = &d
		}
		if sup.Valid {
			s := int(sup.Int64)
			f.Supersedes = &s
		}
		if now == 0 {
			f.RoundLabel = "round unknown" // the clock isn't running: no fact is fresh or stale (Stale stays false)
		}
		f.Stale = now > 0 && f.Origin == "played" && now-f.Round > storyDayRounds
		byID[f.ID] = len(out)
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, f := range out {
		if f.Supersedes != nil {
			if i, ok := byID[*f.Supersedes]; ok {
				out[i].SupersededBy = f.ID
			}
		}
	}
	return out, nil
}

// worldAspect: what one aspect of one thing's facts is grouped by.
func worldAspect(f worldFact) string { return f.aboutKey + "|" + f.scopeKey + "|" + f.holderKey }

// worldCurrent: the current fact of each aspect (its newest not superseded; at the same round the later record).
func worldCurrent(facts []worldFact) []worldFact {
	best := map[string]worldFact{}
	var order []string
	for _, f := range facts {
		if f.SupersededBy != 0 {
			continue
		}
		k := worldAspect(f)
		b, seen := best[k]
		if !seen {
			order = append(order, k)
		}
		if !seen || f.Round > b.Round || (f.Round == b.Round && f.ID > b.ID) {
			best[k] = f
		}
	}
	out := make([]worldFact, 0, len(order))
	for _, k := range order {
		out = append(out, best[k])
	}
	return out
}

// worldFlag: two facts that can't both hold (B2).
type worldFlag struct {
	A      worldFact `json:"a"`
	B      worldFact `json:"b"`
	Why    string    `json:"why"`
	Ruling string    `json:"ruling"`
}

// worldFlags: two facts not superseded about the same thing, aspect and holder at the same story round that say different things, unless
// the GM dismissed the pair.
func worldFlags(lobby int, facts []worldFact) ([]worldFlag, error) {
	dismissed := map[[2]int]bool{}
	rows, err := db.Query(`SELECT fact_a, fact_b FROM world_fact_dismissals WHERE lobby_id = $1`, lobby)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a, b int
		if rows.Scan(&a, &b) == nil {
			dismissed[[2]int{a, b}] = true
		}
	}
	rows.Close()
	groups := map[string][]worldFact{}
	var order []string
	for _, f := range facts {
		if f.SupersededBy != 0 {
			continue
		}
		k := worldAspect(f) + "|" + fmt.Sprint(f.Round)
		if groups[k] == nil {
			order = append(order, k)
		}
		restated := false // the same words again are one assertion: the first record stands for them
		for _, g := range groups[k] {
			restated = restated || game.Key(g.Fact) == game.Key(f.Fact)
		}
		if !restated {
			groups[k] = append(groups[k], f)
		}
	}
	var out []worldFlag
	for _, k := range order {
		g := groups[k]
		for i := 0; i < len(g); i++ {
			for j := i + 1; j < len(g); j++ {
				if dismissed[[2]int{g[i].ID, g[j].ID}] {
					continue
				}
				out = append(out, worldFlag{A: g[i], B: g[j],
					Why:    fmt.Sprintf("two records of %s's %s at story round %d say different things", g[i].About, g[i].Scope, g[i].Round),
					Ruling: fmt.Sprintf(`yours: record the one that holds with "supersedes", or POST /api/campaigns/%d/campaign/history {"dismiss": [%d, %d], "reason": "..."} if both hold`, lobby, g[i].ID, g[j].ID)})
			}
		}
	}
	return out, nil
}

// worldDue: the promised responses whose round has come on the story clock (current facts only).
func worldDue(lobby int, facts []worldFact) []worldFact {
	now := storyRoundsOf(lobby)
	var out []worldFact
	for _, f := range worldCurrent(facts) {
		if f.DueRound != nil && *f.DueRound <= now {
			out = append(out, f)
		}
	}
	return out
}

// handleWorldHistory godoc
// @Summary The campaign's NPC and location history (GM only)
// @Description What you record about the world, kept over an append-only history and shown to you alone: no player, page or feed sees it; you share what a character learns in the narration. POST records a fact: {"about_kind": "npc", "about": "Brother Aldo", "scope": "whereabouts", "fact": "in the chapel crypt", "certainty": "sure"}; holder makes it what an NPC knows or believes (kept apart from the world fact), learned_from says from whom, origin printed marks the adventure's own text, round the story round it holds from (default the story clock), due_round a promised response's round, supersedes the id of the fact it corrects (the older stays readable). POST {"dismiss": [a, b], "reason": "..."} dismisses a flag for good. GET (?about= one thing) gives the current state, the history and the flags: two records of the same thing, aspect and holder at the same round that disagree, for your ruling. A played fact older than a story day is marked stale. A person's status is the scope status with the fact safe, resolved or in_danger (any other word is refused); the scene brief lists them in rescued_or_resolved with their whereabouts.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param about query string false "One thing's facts (its name)"
// @Param Authorization header string true "Bearer <token>"
// @Body a fact, or a dismissal
// @Success 200 {object} map[string]interface{} "the history"
// @Failure 400 {object} map[string]interface{} "invalid_fact"
// @Router /campaigns/{id}/campaign/history [get]
// @Router /campaigns/{id}/campaign/history [post]
func handleWorldHistory(w http.ResponseWriter, r *http.Request, campaignID int) {
	if _, ok := requireCampaignGM(w, r, campaignID, "read or record the campaign's history"); !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		if !noFields(w, r) {
			return
		}
		about := r.URL.Query().Get("about")
		facts, err := worldFacts(campaignID, about)
		if answerDBFailure(w, err, "the history") {
			return
		}
		flags, err := worldFlags(campaignID, facts)
		if answerDBFailure(w, err, "the history") {
			return
		}
		writeJSONStatus(w, http.StatusOK, worldHistoryView(campaignID, facts, flags))
	case http.MethodPost:
		var req struct {
			worldFactInput
			Dismiss []int  `json:"dismiss"` // two fact ids: a flag you rule both hold, never raised again
			Reason  string `json:"reason"`  // why the dismissed pair both hold
		}
		if !readRequest(w, r, &req) {
			return
		}
		if len(req.Dismiss) > 0 {
			dismissWorldFlag(w, campaignID, req.Dismiss, req.Reason)
			return
		}
		f, problem, err := recordWorldFact(campaignID, req.worldFactInput)
		if answerDBFailure(w, err, "the fact") {
			return
		}
		if problem != "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_fact", "message": problem + ". Nothing was recorded."})
			return
		}
		facts, _ := worldFacts(campaignID, f.About)
		flags, _ := worldFlags(campaignID, facts)
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "fact": f, "flags": flags})
	default:
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "method_not_allowed", "message": "GET or POST " + fmt.Sprintf("/api/campaigns/%d/campaign/history", campaignID)})
	}
}

// handleNPCKnows godoc
// @Summary Record what an NPC knows or believes (GM only)
// @Description A fact of the campaign's history held by this NPC: {"fact": "the ledger is under the floorboard", "learned_from": "the clerk", "certainty": "believes", "round": 120, "about": "the ledger"}. A false belief is a record of its own, apart from the world fact; the server never infers knowledge from who was present. Shown to you alone (GET /api/campaigns/{id}/campaign/history?about=<the NPC>).
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param npc_id path string true "NPC ID"
// @Param Authorization header string true "Bearer <token>"
// @Body what the NPC knows
// @Success 200 {object} map[string]interface{} "the fact"
// @Router /campaigns/{id}/campaign/npcs/{npc_id}/knows [post]
func handleNPCKnows(w http.ResponseWriter, r *http.Request, campaignID int, npcID string) {
	if _, ok := requireCampaignGM(w, r, campaignID, "record what an NPC knows"); !ok {
		return
	}
	if r.Method != http.MethodPost {
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "method_not_allowed", "message": "POST it"})
		return
	}
	var req struct {
		Fact        string `json:"fact"`         // what the NPC knows or believes
		About       string `json:"about"`        // what it is about (default: the topic is the fact itself)
		LearnedFrom string `json:"learned_from"` // from whom or what
		Certainty   string `json:"certainty"`    // sure, believes or rumor
		Round       *int64 `json:"round"`        // the story round it learned it (default: now)
		Origin      string `json:"origin"`       // played (default) or printed
		Supersedes  int    `json:"supersedes"`   // the id of the fact this corrects
	}
	if !readRequest(w, r, &req) {
		return
	}
	name, ok, err := campaignNPCName(campaignID, npcID)
	if answerDBFailure(w, err, "the NPC") {
		return
	}
	if !ok {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "npc_not_found", "message": "This campaign has no NPC " + npcID + "."})
		return
	}
	about := strings.TrimSpace(req.About)
	if about == "" {
		about = req.Fact
		if len([]rune(about)) > 200 {
			about = string([]rune(about)[:200])
		}
	}
	f, problem, err := recordWorldFact(campaignID, worldFactInput{AboutKind: "other", About: about, Scope: "knows", Fact: req.Fact, Origin: req.Origin,
		Certainty: req.Certainty, Holder: name, LearnedFrom: req.LearnedFrom, Round: req.Round, Supersedes: req.Supersedes})
	if answerDBFailure(w, err, "the fact") {
		return
	}
	if problem != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_fact", "message": problem + ". Nothing was recorded."})
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "fact": f})
}

// campaignNPCName: an NPC of the campaign document by its id.
func campaignNPCName(lobby int, npcID string) (string, bool, error) {
	var name sql.NullString
	err := db.QueryRow(`SELECT n->>'name' FROM lobbies, jsonb_array_elements(COALESCE(campaign_document->'npcs', '[]'::jsonb)) n
		WHERE id = $1 AND n->>'id' = $2`, lobby, npcID).Scan(&name)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return name.String, err == nil && name.String != "", err
}

// dismissWorldFlag records the GM's ruling that a flagged pair both hold.
func dismissWorldFlag(w http.ResponseWriter, lobby int, ids []int, reason string) {
	if len(ids) != 2 || ids[0] == ids[1] || len(strings.TrimSpace(reason)) < 3 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_dismissal", "message": `dismiss names the two facts of a flag and reason says why both hold: {"dismiss": [a, b], "reason": "..."}. Nothing was recorded.`})
		return
	}
	sort.Ints(ids)
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM world_facts WHERE lobby_id = $1 AND id IN ($2, $3)`, lobby, ids[0], ids[1]).Scan(&n); answerDBFailure(w, err, "the facts") {
		return
	}
	if n != 2 {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "fact_not_found", "message": "This campaign doesn't have both facts."})
		return
	}
	if _, err := db.Exec(`INSERT INTO world_fact_dismissals (lobby_id, fact_a, fact_b, reason) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		lobby, ids[0], ids[1], strings.TrimSpace(reason)); answerDBFailure(w, err, "the dismissal") {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "dismissed": ids, "note": "this pair is never flagged again"})
}

// worldHistoryView: the GM's reply: the current state, the history, the flags and what is due.
func worldHistoryView(lobby int, facts []worldFact, flags []worldFlag) map[string]interface{} {
	if facts == nil {
		facts = []worldFact{}
	}
	if flags == nil {
		flags = []worldFlag{}
	}
	return map[string]interface{}{"current": worldCurrent(facts), "history": facts, "flags": flags, "due": worldDue(lobby, facts),
		"story_round": storyRoundsOf(lobby), "gm_only": "only you see this: share what a character learns in the narration"}
}

// worldBriefFor: what the scene brief shows of the history for the place and the members (current facts, flags, what is due, and a member
// whose recorded whereabouts isn't the scene's place).
func worldBriefFor(lobby int, place string, members []sceneMember) map[string]interface{} {
	facts, err := worldFacts(lobby, "")
	if err != nil || len(facts) == 0 {
		return map[string]interface{}{"note": "no record: nothing recorded in the campaign's history (POST /api/campaigns/" + fmt.Sprint(lobby) + "/campaign/history)"}
	}
	current := worldCurrent(facts)
	out := map[string]interface{}{}
	pk := game.Key(place)
	var placeFacts []worldFact
	for _, f := range current {
		if pk != "" && f.aboutKey == pk && f.holderKey == "" {
			placeFacts = append(placeFacts, f)
		}
	}
	if len(placeFacts) > 0 {
		out["place"] = placeFacts
	} else if place != "" {
		out["place"] = placeMissNote(facts, place)
	}
	if storyRoundsOf(lobby) == 0 {
		out["clock"] = "The story clock isn't running (round 0), so no fact's age is known and none is marked fresh or stale: an unmarked fact is not necessarily current. Pass time (POST /api/gm/pass-time) or rest to start it."
	}
	var known []map[string]interface{}
	var conflicts []string
	for _, m := range members {
		mk := game.Key(m.Name)
		var about, holds []worldFact
		for _, f := range current {
			if f.holderKey == mk {
				holds = append(holds, f)
			} else if f.aboutKey == mk && f.holderKey == "" {
				about = append(about, f)
				if f.scopeKey == game.Key("whereabouts") && pk != "" && game.Key(f.Fact) != pk {
					conflicts = append(conflicts, fmt.Sprintf("%s: in the scene, but the record says %q (%s, fact %d)", m.Name, f.Fact, roundWords(f), f.ID))
				}
			}
		}
		if len(about)+len(holds) > 0 {
			known = append(known, map[string]interface{}{"name": m.Name, "facts": about, "knows_or_believes": holds})
		}
	}
	if len(known) > 0 {
		out["members"] = known
	}
	if len(conflicts) > 0 {
		out["conflicts"] = conflicts
	}
	if due := worldDue(lobby, facts); len(due) > 0 {
		out["due"] = due
	}
	if flags, err := worldFlags(lobby, facts); err == nil && len(flags) > 0 {
		out["flags"] = flags
	}
	return out
}

// A person's status (owner, Nov 30: the GM narrated two children already rescued back into a room): the aspect "status" of a thing of the
// history, one of worldStatuses, recorded through the history route like any fact (a new one replaces the current one; the old stays readable).
// worldStatusBrief is the scene brief's section: everyone whose current status is safe or resolved, and everyone still in danger, each with
// where the record says it is (its current whereabouts, or "no record"). It reads; it never narrates, resolves or rolls anything.
const worldStatusScope = "status"

var worldStatuses = []string{"safe", "resolved", "in_danger"}

func worldStatusBrief(lobby int) map[string]interface{} {
	how := fmt.Sprintf("POST /api/campaigns/%d/campaign/history {\"about_kind\": \"npc\", \"about\": \"<name>\", \"scope\": \"status\", \"fact\": \"safe\"} (safe, resolved or in_danger); where they are: scope whereabouts", lobby)
	facts, err := worldFacts(lobby, "")
	if err != nil {
		return map[string]interface{}{"note": "the history couldn't be read: check it before you narrate", "how": how}
	}
	current := worldCurrent(facts)
	where := map[string]worldFact{}
	for _, f := range current {
		if f.holderKey == "" && f.scopeKey == game.Key("whereabouts") {
			where[f.aboutKey] = f
		}
	}
	safe, danger := []map[string]interface{}{}, []map[string]interface{}{}
	for _, f := range current {
		if f.holderKey != "" || f.scopeKey != game.Key(worldStatusScope) {
			continue
		}
		e := map[string]interface{}{"name": f.About, "status": f.Fact, "since": roundWords(f), "fact_id": f.ID}
		if w, ok := where[f.aboutKey]; ok {
			e["where"], e["where_since"] = w.Fact, roundWords(w)
		} else {
			e["where"] = "no record"
		}
		if f.Fact == "in_danger" {
			danger = append(danger, e)
		} else {
			safe = append(safe, e)
		}
	}
	out := map[string]interface{}{"safe_or_resolved": safe, "in_danger": danger, "how": how}
	if len(safe)+len(danger) == 0 {
		out["note"] = "no record: no one's status is recorded, so this says nothing about who is safe"
	}
	return out
}

// roundWords: a fact's round for a sentence.
func roundWords(f worldFact) string {
	if f.RoundLabel != "" {
		return f.RoundLabel
	}
	return fmt.Sprintf("round %d", f.Round)
}

// nearPlaces: the recorded places a name nearly matches (game.Key already folds case, spaces, hyphens and apostrophes): the same letters and
// digits without the punctuation, one name inside the other ("the old chapel" and "chapel"), or the same words but one.
func nearPlaces(facts []worldFact, place string) []string {
	flat := func(s string) string {
		var b strings.Builder
		for _, r := range strings.ToLower(s) {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	words := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			m[w] = true
		}
		return m
	}
	want, wantWords := flat(place), words(place)
	seen := map[string]bool{}
	var out []string
	for _, f := range facts {
		if f.AboutKind != "location" && !strings.HasPrefix(f.scopeKey, "exit") || seen[f.aboutKey] || f.aboutKey == game.Key(place) {
			continue
		}
		seen[f.aboutKey] = true
		have := flat(f.About)
		near := have == want || (len(want) >= 4 && len(have) >= 4 && (strings.Contains(have, want) || strings.Contains(want, have)))
		if !near {
			hw, shared := words(f.About), 0
			for w := range hw {
				if wantWords[w] {
					shared++
				}
			}
			near = shared > 0 && shared >= max(len(hw), len(wantWords))-1
		}
		if near {
			out = append(out, f.About)
		}
	}
	sort.Strings(out)
	return out
}

// placeMissNote: what the brief says of a scene place the history holds no facts of, by its exact name: a near match is named, and
// "no record" is never read as "nothing exists" (Alden, Nov 30).
func placeMissNote(facts []worldFact, place string) string {
	note := fmt.Sprintf("no record under the exact name %q", place)
	if near := nearPlaces(facts, place); len(near) > 0 {
		note += fmt.Sprintf("; the history has a place with a similar name: %s (set the scene's place to that name, or record this one)", strings.Join(quoted(near), ", "))
	}
	return note + ". Exits and who knows what may still be in your own notes: no record here is not an answer that none exist."
}

func quoted(l []string) []string {
	out := make([]string, len(l))
	for i, s := range l {
		out[i] = fmt.Sprintf("%q", s)
	}
	return out
}

// worldExits: the place's current exits in the history (facts of the place whose scope is exit:<name>).
func worldExits(lobby int, place string) []worldFact {
	if strings.TrimSpace(place) == "" {
		return nil
	}
	facts, err := worldFacts(lobby, place)
	if err != nil {
		return nil
	}
	var out []worldFact
	for _, f := range worldCurrent(facts) {
		if f.aboutKey == game.Key(place) && f.holderKey == "" && strings.HasPrefix(f.scopeKey, "exit") {
			out = append(out, f)
		}
	}
	return out
}
