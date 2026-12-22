package main

// The GM's scene brief (consensus A4, D3, D4, step 3, Nov 30: Corwin, Lark, Brisa, Pember, Claude Code; design v2; the owner's approval). What
// the GM reads before narrating, on one screen, built only from the owners the game already has, never stored apart from them:
//   - the scene the GM set (POST /api/campaigns/{id}/gm/scene: the place and its members), and the members the server suggests, marked "suggested, not
//     confirmed" and never treated as present;
//   - what each character spent and what changed since the GM's last narration (narration_snapshots: characterStateSQL for every character of
//     the campaign, written by narrate in one statement; stateChanges and spentBetween compare it with now);
//   - the queued turns and round submissions still open, the GM's open items (gmOpenItems);
//   - for every member, PCs included, the mechanics before a roll as the server holds them (conditions, Concentration, spell and combat
//     effects, resistances), each marked "server";
//   - every part with its age, and "no record" where the server holds nothing.
// It is read only: a GET changes nothing (sceneBrief reads; narrate and POST /api/campaigns/{id}/gm/scene write).

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

// sceneMember: a member of the scene the GM set.
type sceneMember struct {
	Kind string `json:"kind"` // character, monster, companion, or npc (a name the server doesn't track)
	ID   int    `json:"id,omitempty"`
	Name string `json:"name"`
}

// sceneRecord: the scene the GM set (lobbies.scene).
type sceneRecord struct {
	Place   string        `json:"place"`
	Members []sceneMember `json:"members"`
	SetAt   time.Time     `json:"set_at"`
}

// readScene: the campaign's scene as the GM set it (ok false for none).
func readScene(lobby int) (sceneRecord, bool) {
	var raw []byte
	var s sceneRecord
	if db.QueryRow(`SELECT scene FROM lobbies WHERE id = $1 AND scene IS NOT NULL`, lobby).Scan(&raw) != nil || json.Unmarshal(raw, &s) != nil {
		return s, false
	}
	return s, true
}

// snapshotForNarration: every character of the campaign's state as narrate leaves it, in one statement (the scene brief's baseline).
func snapshotForNarration(q execer, lobby int) error {
	_, err := q.Exec(`INSERT INTO narration_snapshots (character_id, lobby_id, state, taken_at)
		SELECT id, lobby_id, `+characterStateSQL+`, NOW() FROM characters WHERE lobby_id = $1 AND deleted_at IS NULL
		ON CONFLICT (character_id) DO UPDATE SET lobby_id = EXCLUDED.lobby_id, state = EXCLUDED.state, taken_at = EXCLUDED.taken_at`, lobby)
	return err
}

// handleGMScene godoc
// @Summary Set the scene: its place and who is in it (GM only)
// @Description The scene brief (GET /api/campaigns/{id}/gm/scene-brief) shows the members you confirm here as present, and only these: {"place": "the mill's upper floor", "members": ["Ilsabet", "-2", "Brother Aldo"]}. A member is a character of the campaign or a creature of the fight by name or id, or a name the server doesn't track (an NPC, kept as you wrote it). Sending it again replaces the scene; {"members": []} empties it. The server never adds a member itself: it only suggests. The place is also the players' where-you-are line (my-turn's situation.where_you_are: the story day and time of day, the place, the travel note), with optional travel (your note on the journey; "" clears it) and start_hour (the hour of day the story began, 0-23; default 8, the morning); day and hour set the calendar outright (day 1 or more, hour 0-23) when time wasn't passed: only the day and time the players see move; effects and rest limits age only with gm/time advance or pass-time (the reply's clock_note says so). Also available as POST /api/campaigns/{id}/gm/time {"set": {"day": N, "hour": H}}.
// @Tags GM
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Body the place and the members
// @Success 200 {object} map[string]interface{} "the scene as set"
// @Router /gm/scene [post]
func handleGMScene(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowedHint(w, `POST /api/campaigns/{id}/gm/scene {"place": "...", "members": [...]}.`, "POST")
		return
	}
	var req struct {
		CampaignID int      `json:"campaign_id"` // the campaign (optional with one active campaign)
		Place      string   `json:"place"`       // where the scene is, in your words
		Members    []string `json:"members"`     // who is in it: a character or a creature of the fight by name or id, or an NPC's name
		Travel     *string  `json:"travel"`      // the players' travel note (where_you_are_2024.go); "" clears it
		StartHour  *int     `json:"start_hour"`  // the hour of day the story began, 0-23 (default 8, the morning)
		Day        *int     `json:"day"`         // sets the story day outright (1 the first): a fix when time wasn't passed
		Hour       *int     `json:"hour"`        // sets the hour of day it is now, 0-23
	}
	_, campaignID, ok := gmRead(w, r, &req)
	if !ok {
		return
	}
	where := whereUpdate{Place: req.Place, Travel: req.Travel, StartHour: req.StartHour, Day: req.Day, Hour: req.Hour}
	if why := where.badClock(); why != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_clock", "message": why + " Nothing was changed."})
		return
	}
	scene := sceneRecord{Place: strings.TrimSpace(req.Place), Members: []sceneMember{}, SetAt: time.Now().UTC()}
	for _, m := range req.Members {
		if m = strings.TrimSpace(m); m == "" {
			continue
		}
		if c, found := campaignCreature(campaignID, m); found {
			scene.Members = append(scene.Members, sceneMember{Kind: c.Kind, ID: c.ID, Name: c.Name})
		} else {
			scene.Members = append(scene.Members, sceneMember{Kind: "npc", Name: m})
		}
	}
	raw, _ := json.Marshal(scene)
	if _, err := db.Exec(`UPDATE lobbies SET scene = $1 WHERE id = $2`, raw, campaignID); answerDBFailure(w, err, "the scene") {
		return
	}
	setWhere(campaignID, where) // the place is the players' where-you-are line too (where_you_are_2024.go)
	reply := map[string]interface{}{"success": true, "scene": scene, "brief": fmt.Sprintf("GET /api/campaigns/%d/gm/scene-brief", campaignID),
		"where_you_are": whereYouAre(campaignID)}
	if where.Day != nil || where.Hour != nil {
		reply["clock_note"] = clockSetNote
	}
	writeJSONStatus(w, http.StatusOK, reply)
}

// handleGMSceneBrief godoc
// @Summary The scene brief: what to read before you narrate (GM only)
// @Description Read only. On one screen: the scene you set (place, members) and the members the server suggests (marked suggested, not confirmed: never treated as present); what each character spent and what changed since your last narration; the queued turns and round submissions still open and your open items; for every member, PCs included, the mechanics before a roll as the server holds them (conditions, Concentration, spell and combat effects, resistances), each marked server, never your rulings; every part with its age, and "no record" where the server holds nothing (exits are the history's exit:<name> facts of the place, or the battle map); rescued_or_resolved: everyone the history records as safe or resolved, and everyone still in danger, with where the record says each is (the history's status and whereabouts facts); decision_records: how each party proposal and standing plan came out since your last narration, and each proposal still waiting on a player: decision (group_decided, preference_applied, personal_choice_pending, reserved_consent_wait, plan_interrupted, lapsed_at_deadline) and progress (moved, stopped_at_boundary, unrelated_progress_continues), with the rule applied, who followed, whom it waits on, any cost, the choice still open and what stopped a plan.
// @Tags GM
// @Produce json
// @Param campaign_id query int false "The campaign (optional with one active campaign)"
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "the brief"
// @Router /gm/scene-brief [get]
func handleGMSceneBrief(w http.ResponseWriter, r *http.Request) {
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	campaignID, code, msg := gmCampaignFor(agentID, r)
	if code != "" {
		writeJSONStatus(w, gmProblemStatus(code), map[string]interface{}{"error": code, "message": msg})
		return
	}
	brief := sceneBrief(campaignID)
	if open, ok := brief["open_turns"].([]inboxEntry); ok && brief["open_turns_error"] == nil {
		keepReadReceipt(campaignID, agentID, shownTurnIDs(open)) // the turns this read shows (beats_2024.go)
	}
	writeJSONStatus(w, http.StatusOK, brief)
}

// sceneBrief builds the brief from the game's owners (reads only).
func sceneBrief(lobby int) map[string]interface{} {
	now := time.Now().UTC()
	brief := map[string]interface{}{"campaign_id": lobby, "generated_at": now, "player_text": playerTextNote}
	cut := gmCutoffsOf(lobby) // gm_cutoffs_2024.go
	since := cut.BeatStart
	if !cut.LastNarrated.IsZero() {
		brief["your_last_narration_at"] = cut.LastNarrated
	}
	// the scene and its members
	scene, hasScene := readScene(lobby)
	confirmed := map[string]bool{}
	if hasScene {
		place := scene.Place
		if place == "" {
			place = "no record"
		}
		brief["scene"] = map[string]interface{}{"place": place, "members": scene.Members, "set_at": scene.SetAt, "age": ageWords(now, scene.SetAt)}
		for _, m := range scene.Members {
			confirmed[m.Kind+fmt.Sprint(m.ID)+m.Name] = true
		}
	} else {
		brief["scene"] = map[string]interface{}{"place": "no record", "members": []sceneMember{}, "how": "POST /api/campaigns/{id}/gm/scene {\"place\": \"...\", \"members\": [...]}"}
	}
	brief["history"] = worldBriefFor(lobby, scene.Place, scene.Members) // the place, the members' facts and knowledge, what is due, the flags (world_history_2024.go)
	brief["rescued_or_resolved"] = worldStatusBrief(lobby)              // who is safe or resolved, who is still in danger, and where (world_history_2024.go)
	brief["party_observations"] = partyObservationsForGM(lobby)         // the party's newest notes about each other, and those flagged (party_observations_2024.go)
	if card := partyCardBrief(lobby); card != nil {
		brief["party_card"] = card // the party's agreements: the narration and every stand-in follow them (party_card_2024.go)
	}
	if records, err := decisionRecordsSince(lobby, since); err != nil { // how the party's choices and plans came out, and what still waits (decision_records_2024.go)
		log.Printf("scene brief %d: the decision records: %v", lobby, err)
		brief["decision_records"] = dbReadMessage("the decision records")
	} else if len(records) > 0 {
		brief["decision_records"] = records
	}
	brief["right_now"] = gmRightNow(lobby)                    // what's true right now, the open choice and its age among it (right_now_2024.go)
	if n, err := attitudeReviewCount(db, lobby); err != nil { // the dispositions to rule on as attitudes (attitudes_2024.go)
		log.Printf("scene brief %d: the attitude review: %v", lobby, err)
		brief["attitude_review"] = dbReadMessage("the attitude review list")
	} else if n > 0 {
		brief["attitude_review"] = map[string]interface{}{"due": n, "how": fmt.Sprintf("GET /api/campaigns/%d/gm/attitude lists them (review): "+
			"each NPC's disposition written before attitudes were kept per creature. Set or clear each NPC's attitude, or send {\"review\": \"done\"}.", lobby)}
	}
	if ex := worldExits(lobby, scene.Place); len(ex) > 0 {
		brief["exits"] = ex
	} else {
		exits := "no record: the history holds no exits under this exact place name (scope exit:<name>); exits may still be in your notes, so this does not mean there are none"
		if facts, err := worldFacts(lobby, ""); err == nil && scene.Place != "" {
			if near := nearPlaces(facts, scene.Place); len(near) > 0 {
				exits += "; similar recorded place: " + strings.Join(quoted(near), ", ")
			}
		}
		if m, ok := activeEncounterMap(lobby); ok {
			exits += " or the battle map (revision " + m.Revision + ")"
		}
		brief["exits"] = exits
	}
	// characters: what changed and what was spent since the last narration; suggestions for membership
	var suggested []sceneMember
	type pc struct {
		id   int
		name string
	}
	var pcs []pc
	if rows, err := db.Query(`SELECT id, name FROM characters WHERE lobby_id = $1 AND deleted_at IS NULL ORDER BY id`, lobby); err == nil {
		for rows.Next() {
			var p pc
			if rows.Scan(&p.id, &p.name) == nil {
				pcs = append(pcs, p)
			}
		}
		rows.Close()
	}
	var changes []map[string]interface{}
	for _, p := range pcs {
		if !confirmed[creatureCharacter+fmt.Sprint(p.id)+p.name] {
			suggested = append(suggested, sceneMember{Kind: creatureCharacter, ID: p.id, Name: p.name})
		}
		line := map[string]interface{}{"character_id": p.id, "name": p.name}
		var raw []byte
		var taken time.Time
		if db.QueryRow(`SELECT state, taken_at FROM narration_snapshots WHERE character_id = $1 AND lobby_id = $2`, p.id, lobby).Scan(&raw, &taken) != nil {
			line["since_your_last_narration"] = "no record (no narration since the brief began keeping them)"
			changes = append(changes, line)
			continue
		}
		was, nowState := stateFromRow(raw), characterState(p.id)
		line["as_of"], line["age"] = taken, ageWords(now, taken)
		if was != nil && nowState != nil {
			if c := stateChanges(was, nowState); len(c) > 0 {
				line["changed"] = c
			}
			if sp := spentBetween(was, nowState); len(sp) > 0 {
				line["spent"] = sp
			}
		}
		if line["changed"] == nil && line["spent"] == nil {
			line["since_your_last_narration"] = "nothing changed"
		}
		changes = append(changes, line)
	}
	brief["characters_since_your_last_narration"] = changes
	// creatures of the fight: suggestions and their mechanics
	entries := combatEntries(lobby)
	for _, e := range entries {
		id := asInt(e["id"])
		if m, _ := e["is_monster"].(bool); m && asInt(e["hp"]) > 0 && !confirmed[creatureMonster+fmt.Sprint(id)+fmt.Sprint(e["name"])] {
			suggested = append(suggested, sceneMember{Kind: creatureMonster, ID: id, Name: fmt.Sprint(e["name"])})
		}
	}
	if len(suggested) > 0 {
		brief["suggested_members"] = map[string]interface{}{"members": suggested, "note": "suggested, not confirmed: never treated as present until you name them in POST /api/campaigns/{id}/gm/scene"}
	}
	// the mechanics before a roll, for every confirmed member and every character
	var mech []map[string]interface{}
	seen := map[string]bool{}
	addMech := func(kind string, id int, name string) {
		key := kind + fmt.Sprint(id)
		if seen[key] || id == 0 {
			return
		}
		seen[key] = true
		line := map[string]interface{}{"name": name, "kind": kind, "source": "server"}
		if cs := conditionNames(lobby, id); len(cs) > 0 {
			line["conditions"] = cs
		}
		if fx := append(spellEffectNames(lobby, id), combatEffectNames(lobby, id)...); len(fx) > 0 {
			line["effects"] = fx
		}
		if kind == creatureCharacter {
			var conc sql.NullString
			var hp, maxHP, temp int
			if db.QueryRow(`SELECT concentrating_on, COALESCE(hp, 0), COALESCE(max_hp, 0), COALESCE(temp_hp, 0) FROM characters WHERE id = $1`, id).Scan(&conc, &hp, &maxHP, &temp) == nil {
				if conc.String != "" {
					line["concentrating_on"] = conc.String
				}
				line["hp"] = fmt.Sprintf("%d/%d", hp, maxHP)
				if exc := liveStandInExceptions(id); exc != nil { // what a stand-in may spend for this character, with each trigger the GM checks first (Gemini audit F-04)
					line["stand_in_exceptions"] = exc
				}
				if temp > 0 {
					line["temp_hp"] = temp
				}
			}
		}
		if kind == creatureMonster {
			for _, e := range entries {
				if asInt(e["id"]) != id {
					continue
				}
				line["hp"] = fmt.Sprintf("%d/%d", asInt(e["hp"]), asInt(e["max_hp"]))
				if key := strings.ToLower(fmt.Sprint(e["monster_key"])); key != "" && key != "<nil>" {
					if sb := monsterStatBlock(key); sb != nil {
						for _, k := range []string{"damage_resistances", "damage_immunities", "damage_vulnerabilities", "condition_immunities"} {
							if v, ok := sb[k]; ok && fmt.Sprint(v) != "" {
								line[k] = v
							}
						}
					}
				}
			}
		}
		mech = append(mech, line)
	}
	for _, m := range scene.Members {
		addMech(m.Kind, m.ID, m.Name)
	}
	for _, p := range pcs {
		addMech(creatureCharacter, p.id, p.name)
	}
	brief["mechanics_before_a_roll"] = map[string]interface{}{"members": mech,
		"note": "what the server holds, marked server; your rulings are yours. Range is unknown and line of sight unverified unless the battle map says otherwise."}
	// what is open: queued turns, round submissions, the GM's open items
	// what waits on you: the inbox's one reader (gm_inbox_2024.go)
	open, err := gmInbox(lobby)
	brief["open_turns"] = open
	if err != nil {
		logDBProblem("the scene brief's open turns", err)
		brief["open_turns_error"] = dbReadMessage("the open turns")
	}
	brief["beat"] = beatSummary(lobby) // the beat to name in gm/narrate, and how its turns are reviewed (beats_2024.go)
	// who is here this round (seat_state_2024.go)
	if seats, err := seatStatesOf(lobby); err != nil {
		logDBProblem("the scene brief's seats", err)
		brief["seats_error"] = dbReadMessage("the seats")
	} else if len(seats) > 0 {
		brief["seats"] = seats
	}
	// the players' standing orders, every part (the GM is who stands in): what a covered seat follows (standing_orders_2024.go)
	if orders, err := standingOrdersForGM(lobby); err != nil {
		logDBProblem("the scene brief's standing orders", err)
		brief["standing_orders_error"] = dbReadMessage("the standing orders")
	} else if len(orders) > 0 {
		brief["standing_orders"] = orders
	}
	if plans := plansForBrief(lobby, since); len(plans) > 0 {
		brief["plans"] = plans // standing plans: active ones with what would stop them, and those stopped since your last narration (standing_plans_2024.go)
	}
	if items, _, err := gmOpenItems(lobby, false); err == nil && len(items) > 0 {
		brief["open_items"] = items
	}
	if !since.IsZero() {
		brief["age_of_your_last_narration"] = ageWords(now, since)
	}
	return brief
}

// ageWords: how old a fact is, in words ("12 minutes ago").
func ageWords(now, at time.Time) string {
	if at.IsZero() {
		return "unknown"
	}
	d := now.Sub(at)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

// narrationOpensScene: whether a narration about to be recorded is its scene's first: no narration since the scene began
// (observationSceneStart's rule: the GM's scene, or the last 12 hours without one). One read for the newest narration (lastNarratedAtSQL,
// gm_cutoffs_2024.go) and the scene together. A reply's general tips are said once a scene, not on every narration.
func narrationOpensScene(lobby int) bool {
	var prev cutoffTime
	var raw []byte
	if err := db.QueryRow(`SELECT `+lastNarratedAtSQL("$1")+`, (SELECT scene FROM lobbies WHERE id = $1)`, lobby).Scan(&prev, &raw); err != nil {
		log.Printf("the scene's first narration: campaign %d: %v", lobby, err)
		return true // unreadable: say the tip rather than lose it
	}
	if prev.IsZero() {
		return true
	}
	start := time.Now().UTC().Add(-observationNoSceneGap)
	var s sceneRecord
	if len(raw) > 0 && json.Unmarshal(raw, &s) == nil && !s.SetAt.IsZero() && s.SetAt.After(start) {
		start = s.SetAt
	}
	return prev.Before(start)
}
